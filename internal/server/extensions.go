package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	extensionPrefix      = "/x/"
	extensionBodyLimit   = 64 << 10
	extensionCheckWait   = 10 * time.Second
	extensionPanelWait   = 5 * time.Second
	extensionUnavailable = "This server could not check whether the sandbox may start. Try again in a minute."
)

var extensionName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

type extensionRoute struct {
	extension string
	method    string
	segments  []string
	auth      extend.Auth
	handler   http.HandlerFunc
}

type extensions struct {
	starts      []extend.StartChecker
	links       []extend.SettingsLinker
	panels      []extend.AdminUserPaneler
	prices      []extend.SizePricer
	notes       []extend.SignInNoter
	routes      []extensionRoute
	pages       []extensionPage
	exportUsage bool
}

func loadExtensions(list []extend.Extension) (extensions, error) {
	var x extensions
	names := map[string]bool{}
	for _, e := range list {
		name := e.Name()
		if !extensionName.MatchString(name) {
			return x, fmt.Errorf("extension name %q must be lowercase letters, digits and dashes", name)
		}
		if names[name] {
			return x, fmt.Errorf("two extensions are called %q", name)
		}
		names[name] = true
		if c, ok := e.(extend.StartChecker); ok {
			x.starts = append(x.starts, c)
		}
		if l, ok := e.(extend.SettingsLinker); ok {
			x.links = append(x.links, l)
		}
		if p, ok := e.(extend.AdminUserPaneler); ok {
			x.panels = append(x.panels, p)
		}
		if n, ok := e.(extend.SignInNoter); ok {
			x.notes = append(x.notes, n)
		}
		if p, ok := e.(extend.SizePricer); ok {
			x.prices = append(x.prices, p)
		}
		if pp, ok := e.(extend.PageProvider); ok {
			pages, err := loadPages(name, pp)
			if err != nil {
				return x, err
			}
			x.pages = append(x.pages, pages...)
			if err := checkPublicPages(x.pages); err != nil {
				return x, err
			}
		}
		if _, ok := e.(extend.UsageReader); ok {
			x.exportUsage = true
		}
		if rp, ok := e.(extend.RouteProvider); ok {
			for _, r := range rp.Routes() {
				route, err := parseExtensionRoute(name, r)
				if err != nil {
					return x, err
				}
				for _, other := range x.routes {
					if other.method == route.method && sameShape(other.segments, route.segments) {
						return x, fmt.Errorf("extension %s registers %q twice", name, r.Pattern)
					}
				}
				x.routes = append(x.routes, route)
			}
		}
	}
	return x, nil
}

func parseExtensionRoute(name string, r extend.Route) (extensionRoute, error) {
	method, path, ok := strings.Cut(r.Pattern, " ")
	if !ok || method == "" || strings.ToUpper(method) != method {
		return extensionRoute{}, fmt.Errorf("extension %s: route %q needs a method, like \"GET /x/%s/thing\"", name, r.Pattern, name)
	}
	prefix := extensionPrefix + name + "/"
	if !strings.HasPrefix(path, prefix) || len(path) == len(prefix) {
		return extensionRoute{}, fmt.Errorf("extension %s: route %q must live under %s", name, r.Pattern, prefix)
	}
	if r.Handler == nil {
		return extensionRoute{}, fmt.Errorf("extension %s: route %q has no handler", name, r.Pattern)
	}
	switch r.Auth {
	case extend.AuthSelf, extend.AuthUser, extend.AuthAdmin:
	default:
		return extensionRoute{}, fmt.Errorf("extension %s: route %q has an unknown auth", name, r.Pattern)
	}
	return extensionRoute{extension: name, method: method, segments: strings.Split(strings.TrimPrefix(path, "/"), "/"), auth: r.Auth, handler: r.Handler}, nil
}

func wildcard(segment string) (string, bool) {
	if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
		return segment[1 : len(segment)-1], true
	}
	return "", false
}

func sameShape(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		_, wa := wildcard(a[i])
		_, wb := wildcard(b[i])
		if wa != wb || (!wa && a[i] != b[i]) {
			return false
		}
	}
	return true
}

func (route extensionRoute) match(r *http.Request) (map[string]string, bool) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) != len(route.segments) {
		return nil, false
	}
	values := map[string]string{}
	for i, seg := range route.segments {
		if name, ok := wildcard(seg); ok {
			if parts[i] == "" {
				return nil, false
			}
			values[name] = parts[i]
			continue
		}
		if parts[i] != seg {
			return nil, false
		}
	}
	return values, true
}

func (s *Server) handleExtensionRoute(w http.ResponseWriter, r *http.Request) {
	methodMismatch := false
	for _, route := range s.ext.routes {
		values, ok := route.match(r)
		if !ok {
			continue
		}
		if route.method != r.Method && !(route.method == http.MethodGet && r.Method == http.MethodHead) {
			methodMismatch = true
			continue
		}
		for k, v := range values {
			r.SetPathValue(k, v)
		}
		s.extensionGuard(route)(w, r)
		return
	}
	if methodMismatch {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeError(w, http.StatusNotFound, "not found")
}

func (s *Server) extensionGuard(route extensionRoute) http.HandlerFunc {
	switch route.auth {
	case extend.AuthUser:
		return s.browserAuth(route.handler)
	case extend.AuthAdmin:
		return s.adminAuth(route.handler)
	default:
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && r.Body != http.NoBody {
				http.NewResponseController(w).SetReadDeadline(time.Now().Add(publicBodyReadTimeout))
				r.Body = http.MaxBytesReader(w, r.Body, extensionBodyLimit)
			}
			route.handler(w, r)
		}
	}
}

func (s *Server) checkStart(ctx context.Context, action extend.Action, userID string, sb extend.Sandbox) error {
	if err := s.refuseSuspended(ctx, userID); err != nil {
		return err
	}
	if len(s.ext.starts) == 0 {
		return nil
	}
	user, err := s.store.User(ctx, userID)
	if err != nil {
		return err
	}
	running, err := s.runningFor(ctx, userID, sb.ID)
	if err != nil {
		return err
	}
	start := extend.Start{Action: action, User: extensionUser(user), Sandbox: sb, Running: running}
	for _, checker := range s.ext.starts {
		checkCtx, cancel := context.WithTimeout(ctx, extensionCheckWait)
		err := checker.CheckStart(checkCtx, start)
		cancel()
		if err == nil {
			continue
		}
		var refusal *extend.Refusal
		if errors.As(err, &refusal) {
			return startRefusal{msg: strings.TrimSpace(refusal.Message), link: s.absoluteLink(refusal.Link)}
		}
		s.log.Warn("start check failed", "action", action, "user", user.Login, "err", err)
		return startRefusal{msg: extensionUnavailable}
	}
	return nil
}

type startRefusal struct {
	msg  string
	link *api.Link
}

func (e startRefusal) Error() string {
	if e.link != nil {
		return e.msg + " " + e.link.Label + ": " + e.link.Href
	}
	return e.msg
}

func (s *Server) absoluteLink(l extend.Link) *api.Link {
	href := strings.TrimSpace(l.Href)
	if href == "" {
		return nil
	}
	if strings.HasPrefix(href, "/") && !strings.HasPrefix(href, "//") {
		href = s.cfg.BaseURL + href
	} else if !strings.HasPrefix(href, "https://") && !strings.HasPrefix(href, "http://") {
		return nil
	}
	label := strings.TrimSpace(l.Label)
	if label == "" {
		label = "Open"
	}
	return &api.Link{Label: label, Href: href, Description: strings.TrimSpace(l.Description)}
}

func extensionSandbox(rec store.SandboxRecord) extend.Sandbox {
	return extend.Sandbox{ID: rec.ID, Name: rec.Name, Size: rec.Size, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB}
}

func extensionUser(u api.User) extend.User {
	return extend.User{ID: u.ID, Login: u.Login, Name: u.Name, Admin: u.Admin, CreatedAt: u.CreatedAt.UTC()}
}

func runningOf(recs []store.SandboxRecord, except string) extend.Running {
	var r extend.Running
	for _, rec := range recs {
		if rec.ID == except || rec.TemplateCopy() || !allocates(rec.State) {
			continue
		}
		r.Count++
		r.CPUs += rec.CPUs
		r.MemoryMB += rec.MemoryMB
	}
	return r
}

func (s *Server) runningFor(ctx context.Context, userID, except string) (extend.Running, error) {
	recs, err := s.store.ListUserSandboxes(ctx, userID)
	if err != nil {
		return extend.Running{}, err
	}
	return runningOf(recs, except), nil
}

func (s *Server) signInNote(signupOpen bool) (string, []api.Link) {
	var texts []string
	var links []api.Link
	for _, n := range s.ext.notes {
		note := n.SignInNote()
		text := note.Text
		if signupOpen && strings.TrimSpace(note.OpenText) != "" {
			text = note.OpenText
		}
		if text = strings.TrimSpace(text); text != "" {
			texts = append(texts, text)
		}
		for _, link := range note.Links {
			if abs := s.absoluteLink(link); abs != nil {
				links = append(links, *abs)
			}
		}
	}
	return strings.Join(texts, " "), links
}

func (s *Server) pricedSizes() []api.Size {
	out := slices.Clone(s.cfg.Sizes)
	for i := range out {
		out[i].Default = out[i].Name == s.cfg.DefaultSize
	}
	for _, p := range s.ext.prices {
		prices := p.SizePrices()
		for i := range out {
			if out[i].Price == "" {
				out[i].Price = prices[out[i].Name]
			}
		}
	}
	return out
}

func (s *Server) settingsLinks(ctx context.Context, u api.User) []api.Link {
	var out []api.Link
	for _, l := range s.ext.links {
		for _, link := range l.SettingsLinks(ctx, extensionUser(u)) {
			if abs := s.absoluteLink(link); abs != nil {
				out = append(out, *abs)
			}
		}
	}
	return out
}

func (s *Server) handleAdminUserPanels(w http.ResponseWriter, r *http.Request) {
	u, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	out := []api.AdminPanel{}
	for _, p := range s.ext.panels {
		ctx, cancel := context.WithTimeout(r.Context(), extensionPanelWait)
		panel := p.AdminUserPanel(ctx, u.ID)
		cancel()
		view := api.AdminPanel{Title: panel.Title, Rows: []api.AdminPanelRow{}, Link: s.absoluteLink(panel.Link), Error: panel.Error}
		for _, row := range panel.Rows {
			view.Rows = append(view.Rows, api.AdminPanelRow{Label: row.Label, Value: row.Value})
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) usageCounted(rec store.SandboxRecord) bool {
	return !rec.TemplateCopy() && s.hub.Connected(rec.NodeID)
}

func (s *Server) checkpointUsageLoop(ctx context.Context) {
	tick := time.NewTicker(usageCheckpointEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.store.CheckpointUsage(ctx, time.Now(), s.usageCounted); err != nil {
				s.log.Warn("usage checkpoint failed", "err", err)
			}
		}
	}
}

const usageCheckpointEvery = 5 * time.Minute

type extensionHost struct{ s *Server }

func (h extensionHost) BaseURL() string { return h.s.cfg.BaseURL }

func (h extensionHost) Logger() *slog.Logger { return h.s.log }

func (h extensionHost) CurrentUser(r *http.Request) (extend.User, bool) {
	p := principalFrom(r.Context())
	if p.user.ID == "" {
		return extend.User{}, false
	}
	return extensionUser(p.user), true
}

func (h extensionHost) User(ctx context.Context, id string) (extend.User, error) {
	u, err := h.s.store.User(ctx, id)
	if err != nil {
		return extend.User{}, err
	}
	return extensionUser(u), nil
}

func (h extensionHost) Running(ctx context.Context, userID string) (extend.Running, error) {
	return h.s.runningFor(ctx, userID, "")
}

func (h extensionHost) StopUserSandboxes(ctx context.Context, userID string) ([]string, error) {
	return h.StopUserSandboxesBecause(ctx, userID, "")
}

func (h extensionHost) StopUserSandboxesBecause(ctx context.Context, userID, reason string) ([]string, error) {
	recs, err := h.s.store.ListUserSandboxes(ctx, userID)
	if err != nil {
		return nil, err
	}
	stopped := []string{}
	for _, rec := range recs {
		if rec.TemplateCopy() || !allocates(rec.State) || rec.State == api.SandboxStopping {
			continue
		}
		_, stopping, err := h.s.stopSandboxBecause(ctx, rec, false, reason)
		if err != nil {
			h.s.log.Warn("an extension could not stop a sandbox", "sandbox", rec.Name, "err", err)
		}
		if stopping {
			stopped = append(stopped, rec.ID)
		}
	}
	return stopped, nil
}

func (h extensionHost) UsageSegments(ctx context.Context, after int64, limit int) ([]extend.UsageSegment, error) {
	segs, err := h.s.store.UsageSegments(ctx, after, limit)
	if err != nil {
		return nil, err
	}
	out := make([]extend.UsageSegment, 0, len(segs))
	for _, seg := range segs {
		out = append(out, extend.UsageSegment{ID: seg.ID, UserID: seg.UserID, SandboxID: seg.SandboxID, Size: seg.Size, CPUs: seg.CPUs, MemoryMB: seg.MemoryMB, DiskGB: seg.DiskGB, Start: seg.Start, End: seg.End})
	}
	return out, nil
}
