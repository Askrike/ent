package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

var (
	adjectives = []string{"brisk", "calm", "mossy", "swift", "misty", "sunny", "leafy", "steady", "nimble", "quiet", "bold", "bright", "gentle", "lucky", "merry", "rapid", "silver", "golden", "amber", "russet", "ancient", "foggy", "frosty", "wild", "clever", "happy", "plucky", "jolly", "keen", "proud"}
	trees      = []string{"oak", "ash", "elm", "birch", "alder", "aspen", "beech", "cedar", "fir", "larch", "maple", "pine", "rowan", "spruce", "willow", "yew", "linden", "hazel", "holly", "juniper", "cypress", "sequoia", "redwood", "hemlock", "poplar", "sycamore", "hawthorn", "baobab", "banyan", "olive"}
	repoRe     = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	envKeyRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func pick(list []string) string {
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(list))))
	return list[n.Int64()]
}

func (s *Server) generateName(ctx context.Context) string {
	for i := 0; i < 50; i++ {
		name := pick(adjectives) + "-" + pick(trees)
		if taken, _ := s.store.SandboxNameTaken(ctx, name); !taken {
			return name
		}
	}
	return "sandbox-" + randomID(6)
}

func (s *Server) previewURL(id string, port int) string {
	return fmt.Sprintf("%s://%s-%d.%s", s.base.Scheme, id, port, s.cfg.PreviewDomain)
}

func (s *Server) sandboxView(rec store.SandboxRecord) api.Sandbox {
	sb := rec.Sandbox
	for i := range sb.Ports {
		sb.Ports[i].URL = s.previewURL(sb.ID, sb.Ports[i].Port)
		sb.Ports[i].TCPAddress = s.tcpAddress(sb.Ports[i].TCPPort)
	}
	if sb.Repos == nil {
		sb.Repos = []string{}
	}
	sb.WorkerOffline = !s.hub.Connected(rec.NodeID)
	if copied, ok := s.diskCopies.Load(rec.ID); ok {
		sb.CopiedBytes = copied.(*atomic.Int64).Load()
	}
	s.addLifecycle(&sb, rec)
	return sb
}

func (s *Server) lookupSandbox(w http.ResponseWriter, r *http.Request) (store.SandboxRecord, bool) {
	rec, err := s.store.Sandbox(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "sandbox not found")
		return rec, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return rec, false
	}
	if rec.TemplateCopy() {
		writeError(w, http.StatusNotFound, "sandbox not found")
		return rec, false
	}
	if s.manages(r.Context(), principalFrom(r.Context()), rec) {
		return rec, true
	}
	return rec, s.admitMember(w, r, rec)
}

func (s *Server) visibleSandboxes(ctx context.Context) ([]store.SandboxRecord, error) {
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return nil, err
	}
	p := principalFrom(ctx)
	visible := recs[:0]
	for _, rec := range recs {
		if !rec.TemplateCopy() && s.manages(ctx, p, rec) {
			visible = append(visible, rec)
		}
	}
	return visible, nil
}

type sandboxScope string

const (
	scopeEveryone sandboxScope = ""
	scopeMine     sandboxScope = "mine"
	scopeOthers   sandboxScope = "others"
	scopeShared   sandboxScope = "shared"
)

func requestedScope(r *http.Request) sandboxScope {
	switch sandboxScope(r.URL.Query().Get("scope")) {
	case scopeMine:
		return scopeMine
	case scopeOthers:
		return scopeOthers
	case scopeShared:
		return scopeShared
	}
	return scopeEveryone
}

func ownedByOthers(p principal, rec store.SandboxRecord) bool {
	return rec.UserID != "" && rec.UserID != p.user.ID
}

func (s *Server) scopedSandboxes(ctx context.Context, scope sandboxScope) ([]store.SandboxRecord, error) {
	recs, err := s.visibleSandboxes(ctx)
	if err != nil || scope == scopeEveryone {
		return recs, err
	}
	p := principalFrom(ctx)
	kept := recs[:0]
	for _, rec := range recs {
		if ownedByOthers(p, rec) == (scope == scopeOthers) {
			kept = append(kept, rec)
		}
	}
	return kept, nil
}

func (s *Server) handleListSandboxes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope := requestedScope(r)
	var recs []store.SandboxRecord
	var err error
	if scope != scopeShared {
		recs, err = s.scopedSandboxes(ctx, scope)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	out := make([]api.Sandbox, 0, len(recs))
	listed := map[string]bool{}
	for _, rec := range recs {
		out = append(out, s.sandboxView(rec))
		listed[rec.ID] = true
	}
	if scope == scopeEveryone || scope == scopeShared {
		shared, rights, err := s.sharedSandboxes(ctx, principalFrom(ctx))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, rec := range shared {
			if !listed[rec.ID] {
				out = append(out, s.sandboxViewAs(rec, rights[rec.ID]))
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetSandbox(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("followRename") == "1" {
		if _, err := s.store.Sandbox(r.Context(), r.PathValue("id")); errors.Is(err, store.ErrNotFound) {
			if id, _ := s.store.Setting(r.Context(), previousNameKey(r.PathValue("id"))); id != "" {
				r.SetPathValue("id", id)
			}
		}
	}
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.sandboxViewAs(rec, memberRight(r.Context())))
}

const (
	minCPUs     = 1
	maxCPUs     = 64
	minMemoryMB = 1024
	minDiskGB   = 20
)

func customized(size api.Size, req api.CreateSandboxRequest) api.Size {
	if req.CPUs > 0 {
		size.CPUs, size.Name = req.CPUs, api.CustomSizeName
	}
	if req.MemoryMB > 0 {
		size.MemoryMB, size.Name = req.MemoryMB, api.CustomSizeName
	}
	if req.DiskGB > 0 {
		size.DiskGB, size.Name = req.DiskGB, api.CustomSizeName
	}
	return size
}

func (s *Server) offeredFit(fit *api.Size) *api.Size {
	if fit == nil || !s.cfg.NoCustomSizes {
		return fit
	}
	var best *api.Size
	for _, size := range s.cfg.Sizes {
		if size.CPUs > fit.CPUs || size.MemoryMB > fit.MemoryMB || size.DiskGB > fit.DiskGB {
			continue
		}
		if best == nil || size.MemoryMB > best.MemoryMB {
			named := size
			best = &named
		}
	}
	return best
}

func (s *Server) customSizeRefusal(req api.CreateSandboxRequest) string {
	if !s.cfg.NoCustomSizes || (req.CPUs <= 0 && req.MemoryMB <= 0 && req.DiskGB <= 0) {
		return ""
	}
	return fmt.Sprintf("This server offers only the sizes %s; custom sizes are turned off.", strings.Replace(s.cfg.Sizes.Choices(), " or ", " and ", 1))
}

func sizeProblem(size api.Size) string {
	switch {
	case size.CPUs < minCPUs || size.CPUs > maxCPUs:
		return fmt.Sprintf("a sandbox has from %d to %d vCPUs, not %d", minCPUs, maxCPUs, size.CPUs)
	case size.MemoryMB < minMemoryMB:
		return fmt.Sprintf("a sandbox needs at least %d MB of memory, not %d", minMemoryMB, size.MemoryMB)
	case size.DiskGB < minDiskGB:
		return fmt.Sprintf("a sandbox needs at least %d GB of disk, not %d", minDiskGB, size.DiskGB)
	}
	return ""
}

func (s *Server) pinnedWorkerProblem(ctx context.Context, err error, size api.Size, group string, at placement) string {
	if at.node == "" || !strings.HasPrefix(err.Error(), noRoomPrefix) {
		return err.Error()
	}
	other, oerr := s.schedule(ctx, size, inGroup(group))
	if oerr != nil {
		return err.Error()
	}
	return fmt.Sprintf("the worker you picked cannot take this sandbox: %s. %s has room: pick it, or let ent choose the worker", strings.TrimPrefix(err.Error(), noRoomPrefix), other.Name)
}

const noRoomForSize = "There's no room for a sandbox this size right now. Stop a sandbox you aren't using, pick a smaller size, or try again in a few minutes."

const noRoomForAnySize = "There's no room for a new sandbox right now, whatever its size. Stop a sandbox you aren't using, or try again in a few minutes."

const noRoomForSizeWithNothingRunning = "There's no room for a sandbox this size right now. Pick a smaller size, or try again in a few minutes."

const noRoomWithNothingRunning = "There's no room for a new sandbox right now. Try again in a few minutes."

func (s *Server) runsASandbox(ctx context.Context, userID string) bool {
	owned, err := s.store.ListUserSandboxes(ctx, userID)
	if err != nil {
		return true
	}
	for _, rec := range owned {
		if rec.State == api.SandboxRunning || rec.State == api.SandboxStarting {
			return true
		}
	}
	return false
}

func (s *Server) plainNoRoom(ctx context.Context, userID string, fits bool) string {
	running := s.runsASandbox(ctx, userID)
	switch {
	case fits && running:
		return noRoomForSize
	case fits:
		return noRoomForSizeWithNothingRunning
	case running:
		return noRoomForAnySize
	}
	return noRoomWithNothingRunning
}

func noRoomToStart(name string) string {
	return fmt.Sprintf("There's no room to start %s right now. Stop a sandbox you aren't using, or try again in a few minutes.", name)
}

func noRoomForCopy(subject string) string {
	return fmt.Sprintf("There's no room for a copy of %s right now. Stop a sandbox you aren't using, or try again in a few minutes.", subject)
}

const reconnectGrace = time.Minute

const reconnectingWorkerSeenWithin = 10 * time.Minute

func (s *Server) mayStillReconnect(ctx context.Context, nodeID string) bool {
	node, err := s.store.Node(ctx, nodeID)
	if err != nil {
		return true
	}
	return node.LastSeenAt != nil && node.LastSeenAt.After(s.started.Add(-reconnectingWorkerSeenWithin))
}

func (s *Server) offline(worker string) string {
	if time.Since(s.started) < reconnectGrace {
		return worker + " is reconnecting after an ent update; try again in a few seconds"
	}
	return worker + " is offline"
}

func previousNameKey(name string) string {
	return "sandbox-previous-name:" + name
}

func (s *Server) handleCreateSandbox(w http.ResponseWriter, r *http.Request) {
	var req api.CreateSandboxRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	if err := api.ValidateTools(req.Tools); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	autoStop, err := requestedAutoStop(req.AutoStop)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.From) != "" {
		s.createFromTemplate(w, r, req)
		return
	}
	if req.Size == "" {
		req.Size = s.cfg.DefaultSize
	}
	size, ok := s.cfg.Sizes.ByName(req.Size)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown size %q; choose %s", req.Size, s.cfg.Sizes.Choices()))
		return
	}
	if problem := s.customSizeRefusal(req); problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}
	size = customized(size, req)
	if problem := sizeProblem(size); problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}
	for _, repo := range req.Repos {
		if !repoRe.MatchString(repo) {
			writeError(w, http.StatusBadRequest, "repos must look like owner/name: "+repo)
			return
		}
	}
	for k := range req.Env {
		if !envKeyRe.MatchString(k) {
			writeError(w, http.StatusBadRequest, "invalid environment variable name "+k+": use letters, digits and _, not starting with a digit")
			return
		}
		if sandboxOwnedEnv(k) {
			writeError(w, http.StatusBadRequest, k+" is set by the sandbox itself and cannot be overridden; pick another name")
			return
		}
	}
	name, ok := s.claimSandboxName(ctx, w, req.Name, s.generateName)
	if !ok {
		return
	}
	owner := principalFrom(ctx).user
	release, err := s.reserveQuota(ctx, owner.ID, size.CPUs, size.MemoryMB, size.DiskGB)
	if err != nil {
		writeQuotaOrError(w, err)
		return
	}
	defer release()
	sandboxID := "sb" + randomID(10)
	if err := s.checkStart(ctx, extend.ActionCreate, owner.ID, extend.Sandbox{ID: sandboxID, Name: name, Size: size.Name, CPUs: size.CPUs, MemoryMB: size.MemoryMB, DiskGB: size.DiskGB}); err != nil {
		writeFailure(w, err)
		return
	}
	at := inGroup(req.Group)
	if node := strings.TrimSpace(req.Node); node != "" {
		at = onNode(node)
	}
	node, err := s.schedule(ctx, size, at)
	if err != nil {
		problem := s.pinnedWorkerProblem(ctx, err, size, req.Group, at)
		refusal := api.Error{Error: problem}
		if problem == err.Error() {
			refusal.Fits = s.offeredFit(fitsOf(err))
		}
		if strings.HasPrefix(err.Error(), noRoomPrefix) {
			refusal.Code = api.ErrorNoRoom
			if !principalFrom(ctx).admin() {
				refusal.Error = s.plainNoRoom(ctx, owner.ID, refusal.Fits != nil)
			}
		}
		if errors.Is(err, errNoWorkers) && !principalFrom(ctx).admin() {
			refusal.Code = api.ErrorNoRoom
			refusal.Error = s.plainNoRoom(ctx, owner.ID, false)
		}
		writeJSON(w, http.StatusServiceUnavailable, refusal)
		return
	}
	rec := store.SandboxRecord{
		Sandbox: api.Sandbox{
			ID:        sandboxID,
			Name:      name,
			NodeID:    node.ID,
			State:     api.SandboxCreating,
			Size:      size.Name,
			CPUs:      size.CPUs,
			MemoryMB:  size.MemoryMB,
			DiskGB:    size.DiskGB,
			Repos:     req.Repos,
			CreatedAt: time.Now().UTC(),
			ParentID:  principalFrom(r.Context()).sandboxID,
			UserID:    owner.ID,
			Clean:     req.Clean,
		},
		Env:            req.Env,
		DisabledTools:  api.ApplyTools(nil, req.Tools),
		AutoStop:       autoStop,
		CreatedByToken: creatorToken(principalFrom(r.Context())),
	}
	if rec.Repos == nil {
		rec.Repos = []string{}
	}
	if err := s.store.CreateSandbox(ctx, rec); err != nil {
		writeFailure(w, nameTakenOr(err, rec.Name))
		return
	}
	s.publishSandbox(rec.ID)
	s.publishNode(node.ID)
	go s.workerCall(rec.ID, node.ID, api.MsgCreateSandbox, api.SandboxSpec{
		ID: rec.ID, Name: rec.Name, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB,
	}, 15*time.Minute)
	created, _ := s.store.Sandbox(ctx, rec.ID)
	writeJSON(w, http.StatusCreated, s.sandboxView(created))
}

func requireRunning(w http.ResponseWriter, sb api.Sandbox) bool {
	if sb.State == api.SandboxRunning {
		return true
	}
	writeError(w, http.StatusConflict, notRunningMessage(sb))
	return false
}

func notRunningMessage(sb api.Sandbox) string {
	switch sb.State {
	case api.SandboxStopped:
		return sb.Name + " is stopped; start it first"
	case api.SandboxCreating, api.SandboxStarting:
		return sb.Name + " is still starting; try again in a few seconds"
	case api.SandboxError:
		return sb.Name + " is in an error state; restart it first"
	}
	return fmt.Sprintf("%s is %s", sb.Name, sb.State)
}

const sandboxNameRule = "names may contain lowercase letters, digits and dashes (max 40) and need at least one letter, so they never look like a port number"

func validSandboxName(name string) bool {
	return nameRe.MatchString(name) && strings.ContainsFunc(name, func(r rune) bool { return r >= 'a' && r <= 'z' })
}

func (s *Server) claimSandboxName(ctx context.Context, w http.ResponseWriter, requested string, generate func(context.Context) string) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(requested))
	if name == "" {
		return generate(ctx), true
	}
	if !validSandboxName(name) {
		writeError(w, http.StatusBadRequest, sandboxNameRule)
		return "", false
	}
	if taken, _ := s.store.SandboxNameTaken(ctx, name); taken {
		writeError(w, http.StatusConflict, nameTakenMessage(name))
		return "", false
	}
	return name, true
}

func (s *Server) workerCall(sandboxID, nodeID, typ string, payload any, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	raw, err := s.hub.Request(ctx, nodeID, typ, payload)
	if err != nil {
		s.log.Warn("worker call failed", "type", typ, "sandbox", sandboxID, "err", err)
		if errors.Is(err, context.DeadlineExceeded) {
			err = workerCallTimeout(typ)
		}
		s.failSandbox(sandboxID, err)
		return err
	}
	var ws api.WorkerSandbox
	if json.Unmarshal(raw, &ws) == nil && ws.ID != "" {
		s.applyWorkerSandbox(nodeID, ws)
	}
	return nil
}

func workerCallTimeout(typ string) error {
	switch typ {
	case api.MsgStopSandbox:
		return errors.New("Stopping took too long, so ent gave up waiting; it may be out of memory. Press Start to boot it again")
	case api.MsgStartSandbox:
		return errors.New("Starting took too long, so ent gave up waiting. Press Start to try again")
	default:
		return errors.New("Creating it took too long, so ent gave up waiting. Delete it and create it again")
	}
}

func (s *Server) failSandbox(sandboxID string, err error) {
	ctx := context.Background()
	if rec, gerr := s.store.Sandbox(ctx, sandboxID); gerr == nil && rec.State != api.SandboxDeleting {
		s.store.SetSandboxState(ctx, sandboxID, api.SandboxError, nil, err.Error())
		s.publishSandbox(sandboxID)
		s.settleTemplateCopy(ctx, sandboxID)
	}
}

func (s *Server) handleUpdateSandbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	var req api.UpdateSandboxRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Admin != nil && *req.Admin && rec.Clean {
		writeError(w, http.StatusBadRequest, cleanAdminRefusal(rec))
		return
	}
	if req.Name != nil {
		name := strings.ToLower(strings.TrimSpace(*req.Name))
		if !validSandboxName(name) {
			writeError(w, http.StatusBadRequest, sandboxNameRule)
			return
		}
		if name != rec.Name {
			if taken, _ := s.store.SandboxNameTaken(r.Context(), name); taken {
				writeError(w, http.StatusConflict, nameTakenMessage(name))
				return
			}
			if err := s.store.RenameSandbox(r.Context(), rec.ID, name); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			s.store.SetSetting(r.Context(), previousNameKey(rec.Name), rec.ID)
			rec.Name = name
			s.reconfigureIfRunning(rec)
		}
	}
	if err := api.ValidateTools(req.Tools); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Tools) > 0 {
		if err := s.setSandboxTools(r.Context(), rec, api.ApplyTools(rec.DisabledTools, req.Tools)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if req.AutoStop != nil {
		autoStop, err := requestedAutoStop(*req.AutoStop)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.store.SetSandboxAutoStop(r.Context(), rec.ID, autoStop); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if req.Admin != nil && *req.Admin != rec.Admin {
		if principalFrom(r.Context()).restricted() {
			writeError(w, http.StatusForbidden, "only a token with full access can change admin access")
			return
		}
		if err := s.setSandboxAdmin(r.Context(), rec, *req.Admin); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.publishSandbox(rec.ID)
	updated, _ := s.store.Sandbox(r.Context(), rec.ID)
	writeJSON(w, http.StatusOK, s.sandboxView(updated))
}

func (s *Server) reconfigureIfRunning(rec store.SandboxRecord) {
	if rec.State != api.SandboxRunning {
		return
	}
	go func() {
		if err := s.configure(context.Background(), rec); err != nil {
			s.log.Warn("reconfigure failed", "sandbox", rec.Name, "err", err)
		}
	}()
}

func (s *Server) setSandboxTools(ctx context.Context, rec store.SandboxRecord, disabled []string) error {
	if slices.Equal(disabled, rec.DisabledTools) {
		return nil
	}
	if err := s.store.SetSandboxTools(ctx, rec.ID, disabled); err != nil {
		return err
	}
	rec.DisabledTools = disabled
	s.reconfigureIfRunning(rec)
	return nil
}

func cleanAdminRefusal(rec store.SandboxRecord) string {
	return rec.Name + " is a clean sandbox: an admin sandbox gets a token with full access to your account, so a clean one cannot be made one"
}

func (s *Server) setSandboxAdmin(ctx context.Context, rec store.SandboxRecord, admin bool) error {
	if admin && rec.Clean {
		return failWith(http.StatusBadRequest, cleanAdminRefusal(rec))
	}
	if err := s.store.SetSandboxAdmin(ctx, rec.ID, admin); err != nil {
		return err
	}
	if !admin && !s.sandboxAccessEnabled(ctx, rec.UserID) {
		if err := s.store.DeleteSandboxTokens(ctx, rec.ID); err != nil {
			return err
		}
	}
	rec.Admin = admin
	s.reconfigureIfRunning(rec)
	return nil
}

func (s *Server) handleStartSandbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	updated, started, err := s.startSandbox(r.Context(), rec)
	if err != nil {
		writeFailure(w, forCaller(r.Context(), err))
		return
	}
	s.auditForeignSandbox(r, rec, "sandbox.start", nil)
	status := http.StatusOK
	if started {
		status = http.StatusAccepted
	}
	writeJSON(w, status, s.sandboxView(updated))
}

func (s *Server) startSandbox(ctx context.Context, rec store.SandboxRecord) (store.SandboxRecord, bool, error) {
	if rec.State == api.SandboxRunning || rec.State == api.SandboxStarting {
		return rec, false, nil
	}
	if rec.State != api.SandboxStopped && rec.State != api.SandboxError {
		return rec, false, failWith(http.StatusConflict, "sandbox is "+string(rec.State))
	}
	if err := s.backupBusy(rec.ID); err != nil {
		return rec, false, err
	}
	if !s.hub.Connected(rec.NodeID) {
		return rec, false, noRoomFailure(s.offline("the worker "+rec.NodeName), fmt.Sprintf("%s can't start right now because the machine it runs on is offline. Try again in a few minutes.", rec.Name))
	}
	defer s.lockQuota(rec.UserID)()
	current, err := s.store.Sandbox(ctx, rec.ID)
	if err != nil || current.State != rec.State {
		return current, false, err
	}
	if err := s.checkQuota(ctx, rec.UserID, rec.CPUs, rec.MemoryMB, 0); err != nil {
		return rec, false, err
	}
	if err := s.checkStart(ctx, extend.ActionStart, rec.UserID, extensionSandbox(rec)); err != nil {
		return rec, false, err
	}
	home, err := s.nodeView(ctx, rec.NodeID)
	if err != nil {
		return rec, false, err
	}
	shortfall := home.Shortfall(sizeOf(rec).AlreadyOnDisk())
	if shortfall != "" || home.State == api.NodeDraining {
		target, err := s.elsewhere(ctx, rec, sizeOf(rec), "")
		if err == nil {
			if err := s.beginMove(ctx, rec, target, s.launch); err != nil {
				return rec, false, err
			}
			updated, err := s.store.Sandbox(ctx, rec.ID)
			return updated, true, err
		}
		if shortfall != "" {
			if others, ok := strings.CutPrefix(err.Error(), "no other worker can take "+rec.Name+": "); ok {
				return rec, false, noRoomFailure(fmt.Sprintf("no worker has room to start %s: %s; %s", rec.Name, shortfall, others), noRoomToStart(rec.Name))
			}
			return rec, false, noRoomFailure(fmt.Sprintf("%s cannot start because %s, and it cannot move: %v", rec.Name, shortfall, err), noRoomToStart(rec.Name))
		}
	}
	s.launch(rec)
	updated, err := s.store.Sandbox(ctx, rec.ID)
	return updated, true, err
}

func (s *Server) launch(rec store.SandboxRecord) {
	s.store.SetSandboxState(context.Background(), rec.ID, api.SandboxStarting, nil, "")
	s.publishSandbox(rec.ID)
	go s.workerCall(rec.ID, rec.NodeID, api.MsgStartSandbox, api.SandboxRef{ID: rec.ID, Name: rec.Name}, 10*time.Minute)
}

func (s *Server) handleStopSandbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	updated, stopping, err := s.stopSandbox(r.Context(), rec, r.URL.Query().Get("force") == "true")
	if err != nil {
		writeFailure(w, err)
		return
	}
	s.auditForeignSandbox(r, rec, "sandbox.stop", nil)
	status := http.StatusOK
	if stopping {
		status = http.StatusAccepted
	}
	writeJSON(w, status, s.sandboxView(updated))
}

func (s *Server) stopSandbox(ctx context.Context, rec store.SandboxRecord, force bool) (store.SandboxRecord, bool, error) {
	return s.stopSandboxBecause(ctx, rec, force, "")
}

func (s *Server) stopSandboxBecause(ctx context.Context, rec store.SandboxRecord, force bool, reason string) (store.SandboxRecord, bool, error) {
	if rec.State == api.SandboxStopped {
		return rec, false, nil
	}
	if busy(rec.State) {
		return rec, false, failWith(http.StatusConflict, "sandbox is "+string(rec.State))
	}
	if !s.hub.Connected(rec.NodeID) {
		return rec, false, failWith(http.StatusServiceUnavailable, s.offline("the worker "+rec.NodeName))
	}
	s.store.SetSandboxState(ctx, rec.ID, api.SandboxStopping, nil, "")
	s.store.SetSandboxStopReason(ctx, rec.ID, reason)
	s.publishSandbox(rec.ID)
	go s.workerCall(rec.ID, rec.NodeID, api.MsgStopSandbox, api.SandboxRef{ID: rec.ID, Force: force}, 3*time.Minute)
	updated, err := s.store.Sandbox(ctx, rec.ID)
	return updated, true, err
}

func (s *Server) handleRestartSandbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	if !allocates(rec.State) {
		s.handleStartSandbox(w, r)
		return
	}
	if busy(rec.State) {
		writeError(w, http.StatusConflict, "sandbox is "+string(rec.State))
		return
	}
	if !s.hub.Connected(rec.NodeID) {
		writeError(w, http.StatusServiceUnavailable, s.offline("the worker "+rec.NodeName))
		return
	}
	defer s.lockQuota(rec.UserID)()
	current, err := s.store.Sandbox(r.Context(), rec.ID)
	if err != nil {
		writeFailure(w, err)
		return
	}
	if busy(current.State) {
		writeError(w, http.StatusConflict, "sandbox is "+string(current.State))
		return
	}
	s.store.SetSandboxState(r.Context(), rec.ID, api.SandboxStopping, nil, "")
	s.publishSandbox(rec.ID)
	s.auditForeignSandbox(r, rec, "sandbox.restart", nil)
	s.restarting.Store(rec.ID, true)
	go func() {
		err := s.workerCall(rec.ID, rec.NodeID, api.MsgStopSandbox, api.SandboxRef{ID: rec.ID}, 3*time.Minute)
		s.restarting.Delete(rec.ID)
		if err != nil {
			return
		}
		s.store.SetSandboxState(context.Background(), rec.ID, api.SandboxStarting, nil, "")
		s.publishSandbox(rec.ID)
		s.workerCall(rec.ID, rec.NodeID, api.MsgStartSandbox, api.SandboxRef{ID: rec.ID, Name: rec.Name}, 10*time.Minute)
	}()
	updated, _ := s.store.Sandbox(r.Context(), rec.ID)
	writeJSON(w, http.StatusAccepted, s.sandboxView(updated))
}

func busy(st api.SandboxState) bool {
	return st == api.SandboxCreating || st == api.SandboxPending || st == api.SandboxDeleting || st == api.SandboxMoving
}

func (s *Server) handleDeleteSandbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	if rec.State == api.SandboxMoving {
		writeError(w, http.StatusConflict, rec.Name+" is moving to another worker; delete it once it has arrived")
		return
	}
	if err := s.backupBusy(rec.ID); err != nil {
		writeFailure(w, err)
		return
	}
	s.auditForeignSandbox(r, rec, "sandbox.delete", nil)
	if s.removeSandbox(r.Context(), rec, r.URL.Query().Get("force") == "true") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) removeSandbox(ctx context.Context, rec store.SandboxRecord, force bool) (gone bool) {
	if _, err := s.store.Node(ctx, rec.NodeID); errors.Is(err, store.ErrNotFound) || force && !s.hub.Connected(rec.NodeID) {
		s.pauseRoutinesIn(ctx, rec)
		s.deleteSandboxRecord(ctx, rec.ID)
		return true
	}
	s.store.SetSandboxState(ctx, rec.ID, api.SandboxDeleting, nil, "")
	s.publishSandbox(rec.ID)
	go s.finishDelete(rec.ID)
	return false
}

func (s *Server) finishDelete(id string) {
	rec, err := s.store.Sandbox(context.Background(), id)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if _, err := s.hub.Request(ctx, rec.NodeID, api.MsgDeleteSandbox, api.SandboxRef{ID: id, Force: true}); err != nil {
		s.log.Warn("delete pending until worker is reachable", "sandbox", rec.Name, "err", err)
		return
	}
	s.pauseRoutinesIn(context.Background(), rec)
	s.deleteSandboxRecord(context.Background(), id)
	s.publishNode(rec.NodeID)
}

func (s *Server) handleExec(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	var req api.ExecRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.Command) == "" {
		writeError(w, http.StatusBadRequest, "command is required")
		return
	}
	timeout := time.Duration(req.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if timeout > 30*time.Minute {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	conn, err := s.hub.DialSandbox(ctx, rec.ID)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.auditForeignSandbox(r, rec, "sandbox.exec", map[string]any{"command": clip(req.Command, 200)})
	defer conn.Close()
	go func() {
		<-ctx.Done()
		conn.Close()
	}()
	var stdout, stderr limitedBuffer
	stdout.limit, stderr.limit = 4<<20, 4<<20
	code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: req.Command, Cwd: req.Cwd, Env: req.Env, User: req.User}, agentproto.ExecIO{Stdout: &stdout, Stderr: &stderr})
	res := api.ExecResult{ExitCode: code, Stdout: stdout.String(), Stderr: stderr.String()}
	switch {
	case ctx.Err() != nil:
		res.TimedOut = true
		res.ExitCode = 124
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

func (s *Server) handleSandboxStats(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	req := agentproto.Request{Op: agentproto.OpStats}
	if from := r.URL.Query().Get("usageFrom"); from != "" {
		t, err := strconv.ParseInt(from, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "usageFrom must be a unix time in seconds")
			return
		}
		req.UsageFrom = &t
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	conn, err := s.hub.DialSandbox(ctx, rec.ID)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, resp, err := agentproto.Handshake(conn, req)
	if err == nil && resp.Stats == nil {
		err = errors.New("the sandbox agent returned no stats")
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp.Stats)
}

func (s *Server) handleListeningPorts(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	if !requireRunning(w, rec.Sandbox) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	conn, err := s.hub.DialSandbox(ctx, rec.ID)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, resp, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpListening})
	if err != nil {
		if strings.Contains(resp.Error, "unknown op") {
			writeError(w, http.StatusNotImplemented, "the sandbox agent is too old to detect ports: restart the sandbox to update it")
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if resp.Listening == nil {
		resp.Listening = []api.ListeningPort{}
	}
	writeJSON(w, http.StatusOK, resp.Listening)
}

func (s *Server) handleHostPort(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	s.serveHostPort(w, r, rec)
}

func (s *Server) serveHostPort(w http.ResponseWriter, r *http.Request, rec store.SandboxRecord) {
	var req api.HostPortRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	port, err := s.hostPort(r.Context(), rec, req)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, port)
}

func (s *Server) hostPort(ctx context.Context, rec store.SandboxRecord, req api.HostPortRequest) (api.Port, error) {
	if req.Port < 1 || req.Port > 65535 {
		return api.Port{}, failWith(http.StatusBadRequest, "port must be between 1 and 65535")
	}
	if req.TCP {
		return s.hostTCPPort(ctx, rec, req)
	}
	if err := s.checkNewSharedPort(ctx, rec, req.Port); err != nil {
		return api.Port{}, err
	}
	before, err := s.store.PortAccess(ctx, rec.ID, req.Port)
	if err := s.store.SetPort(ctx, rec.ID, req.Port, req.Public, randomHex(16)); err != nil {
		return api.Port{}, err
	}
	if err == nil && before.Public != req.Public {
		s.previewConns.closePort(rec.ID, req.Port)
	}
	s.publishSandbox(rec.ID)
	s.warmPreviewCertificate(rec.ID, req.Port)
	return s.sharedPortView(ctx, rec.ID, req.Port)
}

func (s *Server) hostTCPPort(ctx context.Context, rec store.SandboxRecord, req api.HostPortRequest) (api.Port, error) {
	if err := s.checkNewTCPPort(ctx, rec, req.Port); err != nil {
		return api.Port{}, err
	}
	if err := s.checkNewSharedPort(ctx, rec, req.Port); err != nil {
		return api.Port{}, err
	}
	alreadyShared := slices.ContainsFunc(rec.Ports, func(p api.Port) bool { return p.Port == req.Port })
	if req.Public {
		if err := s.store.SetPort(ctx, rec.ID, req.Port, true, randomHex(16)); err != nil {
			return api.Port{}, err
		}
	} else if _, err := s.store.AddPrivatePort(ctx, rec.ID, req.Port, randomHex(16)); err != nil {
		return api.Port{}, err
	}
	if _, err := s.assignTCPPort(ctx, rec, req.Port); err != nil {
		if !alreadyShared {
			s.store.DeletePort(context.WithoutCancel(ctx), rec.ID, req.Port)
		}
		return api.Port{}, err
	}
	s.publishSandbox(rec.ID)
	s.warmPreviewCertificate(rec.ID, req.Port)
	return s.sharedPortView(ctx, rec.ID, req.Port)
}

func (s *Server) sharedPortView(ctx context.Context, sandboxID string, port int) (api.Port, error) {
	ports, err := s.store.Ports(ctx, sandboxID)
	if err != nil {
		return api.Port{}, err
	}
	i := slices.IndexFunc(ports, func(p api.Port) bool { return p.Port == port })
	if i < 0 {
		return api.Port{}, failWith(http.StatusNotFound, "port is not shared")
	}
	p := ports[i]
	p.URL = s.previewURL(sandboxID, port)
	p.TCPAddress = s.tcpAddress(p.TCPPort)
	if !p.Public {
		access, err := s.store.PortAccess(ctx, sandboxID, port)
		if err != nil {
			return api.Port{}, err
		}
		p.URL = s.signedPreviewURL(sandboxID, port, access.Secret, previewLinkTTLFor(ctx))
	}
	return p, nil
}

func (s *Server) handleUnhostPort(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	s.serveUnhostPort(w, r, rec)
}

func (s *Server) serveUnhostPort(w http.ResponseWriter, r *http.Request, rec store.SandboxRecord) {
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		writeError(w, http.StatusBadRequest, "port must be between 1 and 65535")
		return
	}
	if err := s.store.DeletePort(r.Context(), rec.ID, port); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.previewConns.closePort(rec.ID, port)
	s.tcpConns.closePort(rec.ID, port)
	s.publishSandbox(rec.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePortURL(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		writeError(w, http.StatusBadRequest, "invalid port")
		return
	}
	link, err := s.privatePortLink(r.Context(), rec, port)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.AccessURL{URL: link, ExpiresAt: time.Now().Add(previewLinkTTLFor(r.Context())).UTC()})
}

func (s *Server) privatePortLink(ctx context.Context, rec store.SandboxRecord, port int) (string, error) {
	if err := s.checkNewSharedPort(ctx, rec, port); err != nil {
		return "", err
	}
	sandboxID := rec.ID
	added, err := s.store.AddPrivatePort(ctx, sandboxID, port, randomHex(16))
	if err != nil {
		return "", err
	}
	if added {
		s.publishSandbox(sandboxID)
	}
	access, err := s.store.PortAccess(ctx, sandboxID, port)
	if err != nil {
		return "", err
	}
	return s.signedPreviewURL(sandboxID, port, access.Secret, previewLinkTTLFor(ctx)), nil
}

func (s *Server) handleOpenPort(w http.ResponseWriter, r *http.Request) {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		writeError(w, http.StatusForbidden, "open ports from the ent dashboard")
		return
	}
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		writeError(w, http.StatusBadRequest, "invalid port")
		return
	}
	link, err := s.privatePortLink(r.Context(), rec, port)
	if err != nil {
		writeFailure(w, err)
		return
	}
	http.Redirect(w, r, previewLinkAt(link, r.URL.Query().Get("path")), http.StatusFound)
}

func previewLinkAt(link, target string) string {
	u, err := url.Parse(link)
	if err != nil {
		return link
	}
	dest, err := url.Parse(target)
	if err != nil || !strings.HasPrefix(dest.Path, "/") || strings.HasPrefix(dest.Path, "//") || dest.Host != "" || dest.Scheme != "" || hasDotSegment(dest.Path) {
		return link
	}
	query := dest.Query()
	query.Set(previewTokenParam, previewTokenFrom(u.Query()))
	u.Path = dest.Path
	u.RawQuery = query.Encode()
	u.Fragment = dest.Fragment
	return u.String()
}

const previewLinkTTL = 7 * 24 * time.Hour

func previewLinkTTLFor(ctx context.Context) time.Duration {
	if memberRight(ctx) != rightNone {
		return sharedPreviewLinkTTL
	}
	return previewLinkTTL
}

func (s *Server) previewSignature(id string, port int, secret, exp string) string {
	parts := []string{"preview", id, strconv.Itoa(port), exp}
	if secret != "" {
		parts = append(parts, secret)
	}
	return s.sign(parts...)
}

func (s *Server) signedPreviewURL(id string, port int, secret string, ttl time.Duration) string {
	exp := strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)
	return s.previewURL(id, port) + "/?" + previewTokenParam + "=" + exp + "." + s.previewSignature(id, port, secret, exp)
}

const previewTokenParam = "_ent"

func previewTokenFrom(query url.Values) string {
	return query.Get(previewTokenParam)
}

func (s *Server) handleReprovision(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	if !requireRunning(w, rec.Sandbox) {
		return
	}
	if err := s.configureSandbox(r.Context(), rec, true); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func nameTakenMessage(name string) string {
	return "the name " + name + " is already taken on this server: pick another"
}

func nameTakenOr(err error, name string) error {
	if errors.Is(err, store.ErrNameTaken) {
		return failWith(http.StatusConflict, nameTakenMessage(name))
	}
	return err
}

func hasDotSegment(p string) bool {
	for _, segment := range strings.Split(p, "/") {
		if segment == "." || segment == ".." {
			return true
		}
	}
	return false
}
