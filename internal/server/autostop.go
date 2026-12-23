package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	autoStopKey          = "auto_stop"
	retentionSinceKey    = "stopped_retention_since"
	busyCPUPercent       = 10.0
	sandboxScanWorkers   = 8
	autoStopStatsTimeout = 10 * time.Second
)

const (
	activityAPI      = "API call"
	activityTerminal = "terminal"
	activityDesktop  = "desktop viewer"
	activityPreview  = "preview traffic"
	activitySession  = "Claude session"
	activityRoutine  = "routine run"
	activityMessage  = "message for a Claude session"
	activityCPU      = "CPU use"
	activityStart    = "start"
	activityRestored = "activity before the server restarted"
)

type activityEntry struct {
	last      time.Time
	lastKind  string
	holds     map[string]int
	idleSince time.Time
}

type activityTracker struct {
	mu      sync.Mutex
	entries map[string]*activityEntry
}

func (t *activityTracker) entry(id string) *activityEntry {
	if t.entries == nil {
		t.entries = map[string]*activityEntry{}
	}
	e := t.entries[id]
	if e == nil {
		e = &activityEntry{holds: map[string]int{}}
		t.entries[id] = e
	}
	return e
}

func (t *activityTracker) touchAt(id, kind string, at time.Time) {
	if id == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.entry(id)
	if at.After(e.last) {
		e.last, e.lastKind = at, kind
	}
}

func (t *activityTracker) touch(id, kind string) {
	t.touchAt(id, kind, time.Now())
}

type inputConn struct {
	net.Conn
	isInput func([]byte) bool
	touch   func()
}

func (c inputConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.isInput(p[:n]) {
		c.touch()
	}
	return n, err
}

func (t *activityTracker) touchOnInput(id, kind string, c net.Conn, isInput func([]byte) bool) net.Conn {
	t.touch(id, kind)
	return inputConn{Conn: c, isInput: isInput, touch: func() { t.touch(id, kind) }}
}

func anyBytes([]byte) bool { return true }

func notOnlyFramebufferUpdateRequests(b []byte) bool {
	const requestType, requestLen = 3, 10
	if len(b)%requestLen != 0 {
		return true
	}
	for i := 0; i < len(b); i += requestLen {
		if b[i] != requestType {
			return true
		}
	}
	return false
}

func (t *activityTracker) hold(id, kind string) (release func()) {
	t.mu.Lock()
	t.entry(id).holds[kind]++
	t.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			e := t.entry(id)
			if e.holds[kind]--; e.holds[kind] <= 0 {
				delete(e.holds, kind)
			}
			if now := time.Now(); now.After(e.last) {
				e.last, e.lastKind = now, kind
			}
			t.mu.Unlock()
		})
	}
}

func (t *activityTracker) observe(id string) (last time.Time, kind string, holding []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.entries[id]
	if !ok {
		return time.Time{}, "", nil
	}
	for k := range e.holds {
		holding = append(holding, k)
	}
	sort.Strings(holding)
	return e.last, e.lastKind, holding
}

func (t *activityTracker) setIdleSince(id string, since time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entry(id).idleSince = since
}

func (t *activityTracker) idleSince(id string) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.entries[id]; ok {
		return e.idleSince
	}
	return time.Time{}
}

func (t *activityTracker) keepOnly(ids map[string]bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, e := range t.entries {
		if !ids[id] && len(e.holds) == 0 {
			delete(t.entries, id)
		}
	}
}

type sandboxActivity struct {
	Since        time.Time
	SinceKind    string
	LastTouched  time.Time
	TouchedBy    string
	Holding      []string
	Sessions     []idleCandidate
	OpenRuns     int
	OpenMessages int
	SetupRunning bool
	CPUBusyAt    time.Time
}

func (a sandboxActivity) activeNow(now time.Time) string {
	if len(a.Holding) > 0 {
		return "in use: " + strings.Join(a.Holding, ", ")
	}
	if a.SetupRunning {
		return "its template setup command is running"
	}
	if a.OpenRuns > 0 {
		return "a routine is running in it"
	}
	if a.OpenMessages > 0 {
		return "a message is waiting for a Claude session"
	}
	for _, c := range a.Sessions {
		if reason := sessionKeepsSandboxUp(c, now); reason != "" {
			return reason
		}
	}
	return ""
}

func sessionKeepsSandboxUp(c idleCandidate, now time.Time) string {
	switch {
	case c.Status == "busy":
		return "Claude session " + c.SessionID + " is working"
	case len(c.OpenTasks) > 0:
		return "Claude session " + c.SessionID + " has background tasks"
	case c.WakeupAt > 0 && now.Before(millis(c.WakeupAt).Add(timerGrace)):
		return "Claude session " + c.SessionID + " has a scheduled wakeup"
	}
	for _, cron := range c.Crons {
		if cronPending(cron, now) {
			return "Claude session " + c.SessionID + " has a scheduled cron job"
		}
	}
	return ""
}

func (a sandboxActivity) lastActive() (time.Time, string) {
	last, kind := a.Since, a.SinceKind
	if kind == "" {
		kind = activityStart
	}
	consider := func(at time.Time, what string) {
		if at.After(last) {
			last, kind = at, what
		}
	}
	consider(a.LastTouched, a.TouchedBy)
	consider(a.CPUBusyAt, activityCPU)
	for _, c := range a.Sessions {
		if c.StatusUpdatedAt > 0 {
			consider(millis(c.StatusUpdatedAt), activitySession)
		}
	}
	return last, kind
}

func autoStopVerdict(a sandboxActivity, after time.Duration, now time.Time) (stop bool, idleSince time.Time, reason string) {
	if after <= 0 {
		return false, time.Time{}, "auto-stop is off"
	}
	if why := a.activeNow(now); why != "" {
		return false, time.Time{}, why
	}
	last, kind := a.lastActive()
	if idle := now.Sub(last); idle < after {
		return false, last, "last " + kind + " " + api.HumanDuration(idle) + " ago"
	}
	return true, last, "idle since " + kind + " at " + last.UTC().Format(time.RFC3339)
}

func autoStopReason(after time.Duration) string {
	return "Stopped after " + api.HumanDuration(after) + " idle"
}

func requestedAutoStop(raw string) (*time.Duration, error) {
	after, set, err := api.ParseAutoStop(raw)
	if err != nil || !set {
		return nil, err
	}
	return &after, nil
}

func effectiveAutoStop(sandbox, user *time.Duration, server time.Duration) (time.Duration, string) {
	switch {
	case sandbox != nil:
		return *sandbox, api.AutoStopFromBox
	case user != nil:
		return *user, api.AutoStopFromUser
	}
	return server, api.AutoStopFromServer
}

type autoStopSetting struct {
	Seconds *int64 `json:"seconds"`
}

func (s *Server) userAutoStop(ctx context.Context, userID string) *time.Duration {
	if userID == "" {
		return nil
	}
	if cached, ok := s.userAutoStops.Load(userID); ok {
		return cached.(*time.Duration)
	}
	var setting autoStopSetting
	var after *time.Duration
	if s.userSetting(ctx, userID, autoStopKey, &setting) && setting.Seconds != nil {
		d := time.Duration(*setting.Seconds) * time.Second
		after = &d
	}
	s.userAutoStops.Store(userID, after)
	return after
}

func (s *Server) setUserAutoStop(ctx context.Context, userID string, after *time.Duration) error {
	var setting autoStopSetting
	if after != nil {
		seconds := int64(*after / time.Second)
		setting.Seconds = &seconds
	}
	if err := s.setUserSetting(ctx, userID, autoStopKey, setting); err != nil {
		return err
	}
	s.userAutoStops.Store(userID, after)
	return nil
}

func (s *Server) sandboxAutoStop(ctx context.Context, rec store.SandboxRecord) (time.Duration, string) {
	return effectiveAutoStop(rec.AutoStop, s.userAutoStop(ctx, rec.UserID), s.cfg.AutoStopDefault)
}

func (s *Server) fallbackAutoStopSeconds(ctx context.Context, rec store.SandboxRecord) int64 {
	after, _ := effectiveAutoStop(nil, s.userAutoStop(ctx, rec.UserID), s.cfg.AutoStopDefault)
	return int64(after / time.Second)
}

func (s *Server) autoStopSettings(ctx context.Context, userID string) api.AutoStopSettings {
	out := api.AutoStopSettings{ServerDefault: api.FormatAutoStop(s.cfg.AutoStopDefault)}
	if after := s.userAutoStop(ctx, userID); after != nil {
		out.AutoStop = api.FormatAutoStop(*after)
	}
	if s.cfg.StoppedRetention > 0 {
		out.StoppedRetention = api.FormatAutoStop(s.cfg.StoppedRetention)
	}
	return out
}

func (s *Server) handleSetAutoStop(w http.ResponseWriter, r *http.Request) {
	var req api.AutoStopRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	after, err := requestedAutoStop(req.AutoStop)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	userID := currentUserID(r)
	if userID == "" {
		writeError(w, http.StatusBadRequest, "no user")
		return
	}
	if err := s.setUserAutoStop(r.Context(), userID, after); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.publishUserSandboxes(r.Context(), userID)
	writeJSON(w, http.StatusOK, s.autoStopSettings(r.Context(), userID))
}

func (s *Server) publishUserSandboxes(ctx context.Context, userID string) {
	recs, err := s.store.ListUserSandboxes(ctx, userID)
	if err != nil {
		return
	}
	for _, rec := range recs {
		if !rec.TemplateCopy() {
			s.publishSandbox(rec.ID)
		}
	}
}

func (s *Server) touchedBy(kind string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rec, err := s.store.Sandbox(r.Context(), r.PathValue("id")); err == nil && !rec.TemplateCopy() && s.manages(r.Context(), principalFrom(r.Context()), rec) {
			defer s.activity.hold(rec.ID, kind)()
		}
		next(w, r)
	}
}

func deletionDate(stoppedAt time.Time, retention time.Duration, retentionSince time.Time) time.Time {
	at := stoppedAt.Add(retention)
	if earliest := retentionSince.Add(api.DeletionNotice); at.Before(earliest) {
		return earliest
	}
	return at
}

func deletionWarning(deleteAt, now time.Time) bool {
	return !now.Before(deleteAt.Add(-api.DeletionNotice))
}

func retained(rec store.SandboxRecord) bool {
	return rec.State == api.SandboxStopped && !rec.TemplateCopy() && rec.StoppedAt != nil
}

func (s *Server) deletionDateOf(rec store.SandboxRecord) (time.Time, bool) {
	if s.cfg.StoppedRetention <= 0 || !retained(rec) {
		return time.Time{}, false
	}
	return deletionDate(*rec.StoppedAt, s.cfg.StoppedRetention, s.retentionSince), true
}

func dueForDeletion(recs []store.SandboxRecord, retention time.Duration, retentionSince, now time.Time) []store.SandboxRecord {
	if retention <= 0 {
		return nil
	}
	var due []store.SandboxRecord
	for _, rec := range recs {
		if retained(rec) && !now.Before(deletionDate(*rec.StoppedAt, retention, retentionSince)) {
			due = append(due, rec)
		}
	}
	return due
}

func (s *Server) addLifecycle(sb *api.Sandbox, rec store.SandboxRecord) {
	after, from := s.sandboxAutoStop(context.Background(), rec)
	sb.AutoStopSeconds, sb.AutoStopFrom = int64(after/time.Second), from
	if rec.AutoStop != nil {
		sb.AutoStop = api.FormatAutoStop(*rec.AutoStop)
		fallback := s.fallbackAutoStopSeconds(context.Background(), rec)
		sb.AutoStopDefaultSeconds = &fallback
	}
	if after > 0 && rec.State == api.SandboxRunning {
		if since := s.activity.idleSince(rec.ID); !since.IsZero() {
			sb.IdleSince = &since
		}
	}
	if at, ok := s.deletionDateOf(rec); ok {
		sb.DeleteAt = &at
		sb.DeleteWarning = deletionWarning(at, time.Now())
	}
}

func (s *Server) initRetention(ctx context.Context) error {
	if s.cfg.StoppedRetention <= 0 {
		return s.store.DeleteSetting(ctx, retentionSinceKey)
	}
	raw, err := s.store.Setting(ctx, retentionSinceKey)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if unix, perr := strconv.ParseInt(raw, 10, 64); raw != "" && perr == nil {
		s.retentionSince = time.Unix(unix, 0)
		return nil
	}
	s.retentionSince = time.Now()
	return s.store.SetSetting(ctx, retentionSinceKey, strconv.FormatInt(s.retentionSince.Unix(), 10))
}

func (s *Server) cpuBusyAt(ctx context.Context, id string, from time.Time) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, autoStopStatsTimeout)
	defer cancel()
	conn, err := s.hub.DialSandbox(ctx, id)
	if err != nil {
		return time.Time{}, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(autoStopStatsTimeout))
	since := from.Unix()
	_, resp, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpStats, UsageFrom: &since})
	if err != nil {
		return time.Time{}, err
	}
	if resp.Stats == nil {
		return time.Time{}, errors.New("the sandbox agent returned no stats")
	}
	return busiestSampleTime(resp.Stats.Usage), nil
}

func busiestSampleTime(samples []agentproto.UsageSample) time.Time {
	var last time.Time
	for _, sample := range samples {
		if at := time.Unix(sample.Time, 0); sample.CPU >= busyCPUPercent && at.After(last) {
			last = at
		}
	}
	return last
}

func (s *Server) scanSandboxesLoop(ctx context.Context) {
	ticker := time.NewTicker(idleSessionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.scanSandboxes(ctx)
		}
	}
}

func (s *Server) scanSandboxes(ctx context.Context) {
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		s.log.Warn("sandbox scan: list sandboxes", "err", err)
		return
	}
	known := map[string]bool{}
	running := make(chan store.SandboxRecord)
	var wg sync.WaitGroup
	for range sandboxScanWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rec := range running {
				s.scanRunningSandbox(ctx, rec)
			}
		}()
	}
	for _, rec := range recs {
		known[rec.ID] = true
		if rec.State == api.SandboxRunning && !rec.TemplateCopy() {
			running <- rec
		}
	}
	close(running)
	wg.Wait()
	s.activity.keepOnly(known)
	s.deleteExpiredSandboxes(ctx, recs)
}

func (s *Server) scanRunningSandbox(ctx context.Context, rec store.SandboxRecord) {
	ctx, cancel := context.WithTimeout(ctx, idleScanTimeout)
	defer cancel()
	after, _ := s.sandboxAutoStop(ctx, rec)
	minIdle := idleSessionTimeout
	if after > 0 {
		minIdle = min(minIdle, after)
	}
	out, err := s.sandboxOutput(ctx, rec.ID, idleScanScript(minIdle), 1<<20)
	if err != nil {
		s.log.Debug("sandbox scan", "sandbox", rec.Name, "err", err)
		return
	}
	candidates := parseIdleCandidates(out)
	s.stopIdleSessionsIn(ctx, rec.Sandbox, candidates)
	a := s.activityOf(ctx, rec, candidates)
	if after > 0 {
		s.autoStopIfIdle(ctx, rec, after, &a)
	}
	s.rememberActivity(ctx, rec, a, time.Now())
}

func (s *Server) rememberActivity(ctx context.Context, rec store.SandboxRecord, a sandboxActivity, now time.Time) {
	last, _ := a.lastActive()
	if a.activeNow(now) != "" {
		last = now
	}
	if rec.ActiveAt != nil && last.Unix() <= rec.ActiveAt.Unix() {
		return
	}
	if err := s.store.SetSandboxActiveAt(ctx, rec.ID, last); err != nil {
		s.log.Warn("sandbox scan: remember activity", "sandbox", rec.Name, "err", err)
	}
}

func activityBaseline(rec store.SandboxRecord, serverStarted time.Time) (time.Time, string) {
	since, kind := serverStarted, activityStart
	if rec.ActiveAt != nil {
		since, kind = *rec.ActiveAt, activityRestored
	}
	if rec.StartedAt != nil && rec.StartedAt.After(since) {
		since, kind = *rec.StartedAt, activityStart
	}
	return since, kind
}

func (s *Server) activityOf(ctx context.Context, rec store.SandboxRecord, sessions []idleCandidate) sandboxActivity {
	a := sandboxActivity{Sessions: sessions, SetupRunning: rec.Setup != nil && (rec.Setup.State == api.SetupRunning || rec.Setup.State == api.SetupPending)}
	a.Since, a.SinceKind = activityBaseline(rec, s.started)
	a.LastTouched, a.TouchedBy, a.Holding = s.activity.observe(rec.ID)
	if runs, err := s.store.SandboxOpenRuns(ctx, rec.ID); err == nil {
		a.OpenRuns = len(runs)
	}
	if n, err := s.store.SandboxOpenMessages(ctx, rec.ID); err == nil {
		a.OpenMessages = n
	}
	return a
}

func (s *Server) autoStopIfIdle(ctx context.Context, rec store.SandboxRecord, after time.Duration, a *sandboxActivity) {
	now := time.Now()
	stop, since, reason := autoStopVerdict(*a, after, now)
	if stop {
		busy, err := s.cpuBusyAt(ctx, rec.ID, now.Add(-after))
		if err != nil {
			s.log.Debug("auto-stop: cpu", "sandbox", rec.Name, "err", err)
			s.activity.setIdleSince(rec.ID, since)
			return
		}
		a.CPUBusyAt = busy
		stop, since, reason = autoStopVerdict(*a, after, now)
	}
	s.activity.setIdleSince(rec.ID, since)
	if !stop {
		s.log.Debug("auto-stop: keeping", "sandbox", rec.Name, "reason", reason)
		return
	}
	current, err := s.store.Sandbox(ctx, rec.ID)
	if err != nil || current.State != api.SandboxRunning {
		return
	}
	if _, _, err := s.stopSandboxBecause(ctx, current, false, autoStopReason(after)); err != nil {
		s.log.Warn("auto-stop", "sandbox", rec.Name, "err", err)
		return
	}
	s.log.Info("stopped idle sandbox", "sandbox", rec.Name, "after", api.FormatAutoStop(after), "reason", reason)
}

func (s *Server) deleteExpiredSandboxes(ctx context.Context, recs []store.SandboxRecord) {
	for _, rec := range dueForDeletion(recs, s.cfg.StoppedRetention, s.retentionSince, time.Now()) {
		if !s.hub.Connected(rec.NodeID) {
			continue
		}
		current, err := s.store.Sandbox(ctx, rec.ID)
		if err != nil || !retained(current) {
			continue
		}
		s.log.Info("deleting sandbox stopped longer than the retention", "sandbox", rec.Name, "owner", rec.Owner, "stopped_at", rec.StoppedAt.UTC().Format(time.RFC3339), "retention", api.FormatAutoStop(s.cfg.StoppedRetention))
		s.removeSandbox(ctx, current, false)
	}
}
