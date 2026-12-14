package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	overviewFlags    = 10
	overviewTopUsers = 10
	usageDays        = 30
)

func (s *Server) adminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/admin/overview", s.adminAuth(s.handleAdminOverview))
	mux.HandleFunc("GET /api/v1/admin/users", s.adminAuth(s.handleAdminUsers))
	mux.HandleFunc("GET /api/v1/admin/users/{id}", s.adminAuth(s.handleAdminUserDetail))
	mux.HandleFunc("PATCH /api/v1/admin/users/{id}", s.adminAuth(s.handleUpdateUser))
	mux.HandleFunc("DELETE /api/v1/admin/users/{id}", s.adminAuth(s.handleAdminDeleteUser))
	mux.HandleFunc("GET /api/v1/admin/users/{id}/billing", s.adminAuth(s.handleAdminUserBilling))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/suspend", s.adminAuth(s.handleSuspendUser))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/unsuspend", s.adminAuth(s.handleUnsuspendUser))
	mux.HandleFunc("GET /api/v1/admin/flags", s.adminAuth(s.handleAdminFlags))
	mux.HandleFunc("POST /api/v1/admin/flags/{id}/dismiss", s.adminAuth(s.handleDismissFlag))
	mux.HandleFunc("GET /api/v1/admin/audit", s.adminAuth(s.handleAdminAudit))
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	out := api.AdminOverview{Thresholds: s.cfg.Abuse.view()}
	var err error
	fail := func(err error) {
		writeError(w, http.StatusInternalServerError, err.Error())
	}
	if out.Signups, err = s.store.DailyCounts(ctx, "signups", usageDays, now); err != nil {
		fail(err)
		return
	}
	counts, err := s.store.CountUserActivity(ctx, now)
	if err != nil {
		fail(err)
		return
	}
	out.Users, out.Active7d, out.Active30d, out.Suspended = counts.Total, counts.Active7, counts.Active30, counts.Suspended
	nodes, err := s.listNodeViews(ctx)
	if err != nil {
		fail(err)
		return
	}
	for _, n := range nodes {
		out.Workers++
		if !n.Connected {
			continue
		}
		out.WorkersOnline++
		out.CapacityCPUs += n.Info.CPUs
		out.CapacityMemMB += max(0, n.Info.MemoryMB-n.ReservedMemMB)
	}
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		fail(err)
		return
	}
	for _, rec := range recs {
		if rec.TemplateCopy() || !allocates(rec.State) {
			continue
		}
		if rec.State == api.SandboxRunning {
			out.Running++
		}
		out.RunningCPUs += rec.CPUs
		out.RunningMemoryMB += rec.MemoryMB
	}
	if out.StartedToday, err = s.store.DailyCount(ctx, "sandbox_starts", now); err != nil {
		fail(err)
		return
	}
	if out.CreatedToday, err = s.store.DailyCount(ctx, "sandbox_creates", now); err != nil {
		fail(err)
		return
	}
	if out.TopUsers, err = s.store.TopUsersByRunningHours(ctx, startOfWeek(now), now, overviewTopUsers); err != nil {
		fail(err)
		return
	}
	if out.Flags, err = s.store.OpenFlags(ctx, overviewFlags); err != nil {
		fail(err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func startOfWeek(now time.Time) time.Time {
	day := now.UTC().Truncate(24 * time.Hour)
	back := (int(day.Weekday()) + 6) % 7
	return day.AddDate(0, 0, -back)
}

func userQuery(r *http.Request) (store.UserQuery, error) {
	q := r.URL.Query()
	out := store.UserQuery{Search: q.Get("q"), Sort: q.Get("sort"), Desc: q.Get("order") != "asc"}
	if out.Sort == "login" && q.Get("order") == "" {
		out.Desc = false
	}
	if out.Sort != "" && !store.UserSortKnown(out.Sort) {
		return out, failWith(http.StatusBadRequest, "sort by login, created, seen, hours, sandboxes or running")
	}
	switch status := api.UserStatus(q.Get("status")); status {
	case "", "all":
	case api.UserActive, api.UserInvited, api.UserSuspended:
		out.Status = status
	default:
		return out, failWith(http.StatusBadRequest, "status is active, invited or suspended")
	}
	for name, dest := range map[string]*int{"offset": &out.Offset, "limit": &out.Limit} {
		if raw := q.Get(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				return out, failWith(http.StatusBadRequest, name+" must be a positive number")
			}
			*dest = n
		}
	}
	var err error
	for name, dest := range map[string]**time.Time{"created_after": &out.CreatedAfter, "created_before": &out.CreatedBefore, "seen_after": &out.SeenAfter, "seen_before": &out.SeenBefore} {
		if *dest, err = queryTime(q.Get(name)); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	q, err := userQuery(r)
	if err != nil {
		writeFailure(w, err)
		return
	}
	users, total, err := s.store.UserPage(r.Context(), q, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	writeJSON(w, http.StatusOK, api.AdminUserPage{Users: users, Total: total, Offset: q.Offset, Limit: min(limit, store.UserPageMax)})
}

func lastActive(rec store.SandboxRecord, now time.Time) *time.Time {
	switch {
	case rec.State == api.SandboxRunning:
		return &now
	case rec.StoppedAt != nil:
		return rec.StoppedAt
	}
	return rec.StartedAt
}

func (s *Server) handleAdminUserDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now().UTC()
	row, err := s.store.AdminUserRow(ctx, r.PathValue("id"), now)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := api.AdminUserDetail{AdminUser: row, Billing: s.billing != nil, SandboxList: []api.AdminSandbox{}}
	out.User = s.userView(ctx, out.User)
	recs, err := s.store.ListUserSandboxes(ctx, row.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sent, err := s.store.SentBytesSince(ctx, row.ID, now.Add(-24*time.Hour))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, rec := range recs {
		out.SandboxList = append(out.SandboxList, api.AdminSandbox{
			ID: rec.ID, Name: rec.Name, State: rec.State, Size: rec.Size, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB,
			NodeName: rec.NodeName, CreatedAt: rec.CreatedAt, LastActiveAt: lastActive(rec, now), SentBytes24h: sent[rec.ID], Template: rec.TemplateCopy(),
		})
	}
	if out.HoursByDay, err = s.store.UserRunningHoursByDay(ctx, row.ID, usageDays, now); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if out.SignIns, err = s.store.SignIns(ctx, row.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if out.Flags, err = s.store.UserFlags(ctx, row.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type adminDeleteRequest struct {
	Confirm string `json:"confirm"`
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	var req adminDeleteRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(req.Confirm), "@"), u.Login) || u.Login == "" {
		writeError(w, http.StatusBadRequest, "type the user's GitHub login to confirm")
		return
	}
	s.handleDeleteUser(w, r)
}

func (s *Server) handleAdminFlags(w http.ResponseWriter, r *http.Request) {
	flags, err := s.store.OpenFlags(r.Context(), store.FlagsListedAtMost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, flags)
}

func (s *Server) handleDismissFlag(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "flag not found")
		return
	}
	flag, err := s.store.DismissFlag(r.Context(), id, time.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "flag not found or already dismissed")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	auditTarget(r, "sandbox", flag.SandboxID, flag.SandboxName)
	auditDetail(r, "kind", flag.Kind)
	auditDetail(r, "reason", flag.Reason)
	auditDetail(r, "owner", flag.Login)
	writeJSON(w, http.StatusOK, flag)
}

func (s *Server) handleAdminUserBilling(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	if s.billing == nil {
		writeJSON(w, http.StatusOK, api.AdminBilling{})
		return
	}
	summary, err := s.billing.userSummary(r.Context(), u.ID)
	if err != nil {
		s.log.Warn("billing summary failed", "user", u.Login, "err", err)
		writeJSON(w, http.StatusOK, api.AdminBilling{Available: true, Error: "Billing unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, api.AdminBilling{Available: true, Summary: &summary})
}

func (b *billingClient) userSummary(ctx context.Context, userID string) (api.BillingSummary, error) {
	var out api.BillingSummary
	ctx, cancel := context.WithTimeout(ctx, billingAuthorizeWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.url+"/v1/users/"+url.PathEscape(userID)+"/summary", nil)
	if err != nil {
		return out, err
	}
	req.Header.Set(billingSignatureHeader, signBilling(b.secret, time.Now(), nil))
	resp, err := b.http.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("billing answered %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, billingBodyLimit)).Decode(&out); err != nil {
		return out, fmt.Errorf("billing summary: %w", err)
	}
	if out.Link != "" {
		link, err := url.Parse(out.Link)
		if err != nil || (link.Scheme != "https" && link.Scheme != "http") || link.Host == "" {
			out.Link = ""
		}
	}
	return out, nil
}
