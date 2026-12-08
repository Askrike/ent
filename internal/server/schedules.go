package server

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/cronexpr"
)

//go:embed schedules_scan.py
var schedulesScanSource string

const (
	scheduleScanTimeout   = 30 * time.Second
	scheduleWindow        = 7 * 24 * time.Hour
	scheduleUpcomingLimit = 500
	claudeCronMaxAge      = 30 * 24 * time.Hour
	claudeCronGrace       = 5 * time.Minute
)

var clockTimePattern = regexp.MustCompile(`\d\d:\d\d`)

var schedulesScanScript = "python3 - <<'PY'\n" + schedulesScanSource + "PY\n"

type scanRecord struct {
	Type             string        `json:"type"`
	Name             string        `json:"name"`
	Active           bool          `json:"active"`
	SessionID        string        `json:"sessionId"`
	Title            string        `json:"title"`
	Live             bool          `json:"live"`
	ProcessStartedAt int64         `json:"processStartedAt"`
	Jobs             []scannedCron `json:"jobs"`
	Owner            string        `json:"owner"`
	Source           string        `json:"source"`
	Text             string        `json:"text"`
	UserField        bool          `json:"userField"`
	Scope            string        `json:"scope"`
	Unit             string        `json:"unit"`
	Description      string        `json:"description"`
	Expression       string        `json:"expression"`
	Next             int64         `json:"next"`
	Last             int64         `json:"last"`
	Command          string        `json:"command"`
	Runs             []cronRun     `json:"runs"`
}

type cronRun struct {
	Owner   string `json:"owner"`
	Command string `json:"command"`
	At      int64  `json:"at"`
}

type scannedCron struct {
	ID         string `json:"id"`
	Cron       string `json:"cron"`
	Prompt     string `json:"prompt"`
	Recurring  bool   `json:"recurring"`
	CreatedAt  int64  `json:"createdAt"`
	NextFireAt int64  `json:"nextFireAt"`
	MaxAgeMs   int64  `json:"maxAgeMs"`
	Deleted    bool   `json:"deleted"`
	LastRunAt  int64  `json:"lastRunAt"`
}

type scheduleParser struct {
	sb         api.Sandbox
	now        time.Time
	loc        *time.Location
	zone       string
	cronActive bool
	cronRuns   map[string]time.Time
	schedules  []api.Schedule
}

func parseSchedules(out string, sb api.Sandbox, now time.Time) []api.Schedule {
	p := &scheduleParser{sb: sb, now: now, loc: time.UTC, zone: "UTC", cronActive: true, cronRuns: map[string]time.Time{}}
	for _, line := range strings.Split(out, "\n") {
		var rec scanRecord
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		switch rec.Type {
		case "timezone":
			if loc, err := time.LoadLocation(rec.Name); err == nil {
				p.loc, p.zone = loc, rec.Name
			}
		case "cron-daemon":
			p.cronActive = rec.Active
		case "cron-runs":
			for _, run := range rec.Runs {
				p.cronRuns[run.Owner+"\x00"+run.Command] = msTime(run.At)
			}
		case "claude":
			p.addClaude(rec)
		case "crontab":
			p.addCrontab(rec)
		case "timer":
			p.addTimer(rec)
		}
	}
	return p.schedules
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func msTime(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

func (p *scheduleParser) base(kind api.ScheduleKind, id string) api.Schedule {
	return api.Schedule{
		ID:          p.sb.ID + ":" + string(kind) + ":" + id,
		Kind:        kind,
		SandboxID:   p.sb.ID,
		SandboxName: p.sb.Name,
		Timezone:    p.zone,
		State:       api.ScheduleActive,
		Upcoming:    []time.Time{},
	}
}

func (p *scheduleParser) zoned(summary string) string {
	if !clockTimePattern.MatchString(summary) {
		return summary
	}
	abbreviation := p.now.In(p.loc).Format("MST")
	if p.loc == time.UTC || strings.HasSuffix(p.zone, "UTC") {
		abbreviation = "UTC"
	}
	return summary + " " + abbreviation
}

func (p *scheduleParser) applyCron(s *api.Schedule, expr string, until time.Time) bool {
	parsed, err := cronexpr.Parse(expr)
	if err != nil {
		return false
	}
	s.Expression = expr
	s.Summary = p.zoned(parsed.Describe())
	end := p.now.Add(scheduleWindow)
	if !until.IsZero() && until.Before(end) {
		end = until
	}
	local := p.now.In(p.loc)
	s.Upcoming = parsed.Between(local, end, scheduleUpcomingLimit)
	s.MoreUpcoming = len(s.Upcoming) == scheduleUpcomingLimit
	if next := parsed.Next(local); !next.IsZero() && (until.IsZero() || next.Before(until)) {
		s.NextRunAt = timePtr(next)
	}
	return true
}

func (p *scheduleParser) addClaude(rec scanRecord) {
	for _, job := range rec.Jobs {
		if job.Deleted {
			continue
		}
		created := msTime(job.CreatedAt)
		lastRun := msTime(job.LastRunAt)
		s := p.base(api.ScheduleClaude, rec.SessionID+":"+job.ID)
		s.Command = job.Prompt
		s.SessionID = rec.SessionID
		s.SessionTitle = rec.Title
		s.Source = "CronCreate in a Claude session"
		s.Recurring = job.Recurring
		s.CreatedAt = timePtr(created)
		s.LastRunAt = timePtr(lastRun)
		var until time.Time
		if job.Recurring {
			maxAge := claudeCronMaxAge
			if job.MaxAgeMs > 0 {
				maxAge = time.Duration(job.MaxAgeMs) * time.Millisecond
			}
			until = created.Add(maxAge)
			if !p.now.Before(until) {
				continue
			}
			s.ExpiresAt = timePtr(until)
		} else {
			fire := msTime(job.NextFireAt)
			if !lastRun.IsZero() || (!fire.IsZero() && p.now.After(fire.Add(claudeCronGrace))) {
				continue
			}
			until = fire.Add(time.Minute)
		}
		if !p.applyCron(&s, job.Cron, until) {
			s.Expression = job.Cron
		}
		if !job.Recurring && !msTime(job.NextFireAt).IsZero() {
			fire := msTime(job.NextFireAt)
			s.NextRunAt = timePtr(fire)
			s.Upcoming = []time.Time{fire}
		}
		switch {
		case !rec.Live:
			p.orphan(&s, "The Claude session that made this job has stopped, so it will not run again. Session-only jobs end with their session.")
		case rec.ProcessStartedAt > 0 && job.CreatedAt > 0 && job.CreatedAt < rec.ProcessStartedAt:
			p.orphan(&s, "The Claude session was restarted after this job was made. Session-only jobs do not survive a restart.")
		}
		p.schedules = append(p.schedules, s)
	}
}

func (p *scheduleParser) orphan(s *api.Schedule, reason string) {
	s.State = api.ScheduleOrphaned
	s.StateReason = reason
	s.NextRunAt = nil
	s.Upcoming = []time.Time{}
	s.MoreUpcoming = false
}

func (p *scheduleParser) addCrontab(rec scanRecord) {
	for i, raw := range strings.Split(rec.Text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		expr, rest, ok := splitCronLine(line)
		if !ok {
			continue
		}
		owner := rec.Owner
		if rec.UserField {
			user, command, found := strings.Cut(strings.TrimSpace(rest), " ")
			if !found {
				continue
			}
			owner, rest = user, command
		}
		s := p.base(api.ScheduleCrontab, rec.Source+":"+strconv.Itoa(i+1))
		s.Command = strings.TrimSpace(rest)
		s.Owner = owner
		s.Source = rec.Source
		s.Recurring = true
		s.LastRunAt = timePtr(p.cronRuns[owner+"\x00"+s.Command])
		if strings.EqualFold(expr, "@reboot") {
			s.Expression = expr
			s.Summary = "At every boot"
		} else if !p.applyCron(&s, expr, time.Time{}) {
			continue
		}
		if !p.cronActive {
			s.State = api.ScheduleInactive
			s.StateReason = "The cron service is not running in this sandbox, so crontab entries do not run."
			s.NextRunAt = nil
			s.Upcoming = []time.Time{}
		}
		p.schedules = append(p.schedules, s)
	}
}

func splitCronLine(line string) (string, string, bool) {
	if strings.HasPrefix(line, "@") {
		macro, rest, found := strings.Cut(line, " ")
		return macro, rest, found
	}
	fields := strings.Fields(line)
	if len(fields) < 6 {
		return "", "", false
	}
	expr := strings.Join(fields[:5], " ")
	if _, err := cronexpr.Parse(expr); err != nil {
		return "", "", false
	}
	rest := line
	for range 5 {
		rest = strings.TrimLeft(rest, " \t")
		if i := strings.IndexAny(rest, " \t"); i >= 0 {
			rest = rest[i:]
		}
	}
	return expr, strings.TrimSpace(rest), true
}

func (p *scheduleParser) addTimer(rec scanRecord) {
	s := p.base(api.ScheduleTimer, rec.Scope+":"+rec.Unit)
	s.Expression = rec.Expression
	s.Summary = p.zoned(cronexpr.DescribeCalendar(rec.Expression))
	if rec.Description != rec.Unit {
		s.Name = rec.Description
	}
	if s.Summary == "" {
		s.Summary, s.Name = s.Name, ""
	}
	s.Command = rec.Command
	s.Owner = rec.Scope
	s.Source = rec.Source
	s.Recurring = true
	s.LastRunAt = timePtr(msTime(rec.Last))
	if next := msTime(rec.Next); !next.IsZero() {
		s.NextRunAt = timePtr(next)
		if next.Before(p.now.Add(scheduleWindow)) {
			s.Upcoming = []time.Time{next}
		}
	}
	if !rec.Active {
		s.State = api.ScheduleInactive
		s.StateReason = "This systemd timer is not started."
		s.NextRunAt = nil
		s.Upcoming = []time.Time{}
	}
	p.schedules = append(p.schedules, s)
}

func sortSchedules(schedules []api.Schedule) {
	sort.SliceStable(schedules, func(i, j int) bool {
		a, b := schedules[i], schedules[j]
		if (a.State == api.ScheduleActive) != (b.State == api.ScheduleActive) {
			return a.State == api.ScheduleActive
		}
		switch {
		case a.NextRunAt == nil && b.NextRunAt == nil:
			return a.ID < b.ID
		case a.NextRunAt == nil:
			return false
		case b.NextRunAt == nil:
			return true
		}
		return a.NextRunAt.Before(*b.NextRunAt)
	})
}

func (s *Server) sandboxSchedules(ctx context.Context, sb api.Sandbox) ([]api.Schedule, error) {
	ctx, cancel := context.WithTimeout(ctx, scheduleScanTimeout)
	defer cancel()
	var out limitedBuffer
	out.limit = 8 << 20
	if _, err := s.runInSandbox(ctx, sb.ID, schedulesScanScript, &out); err != nil {
		return nil, err
	}
	return parseSchedules(out.String(), sb, time.Now()), nil
}

func (s *Server) handleListAllSchedules(w http.ResponseWriter, r *http.Request) {
	recs, err := s.visibleSandboxes(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	all := []api.Schedule{}
	for _, rec := range recs {
		if rec.State != api.SandboxRunning {
			continue
		}
		wg.Add(1)
		go func(sb api.Sandbox) {
			defer wg.Done()
			schedules, err := s.sandboxSchedules(r.Context(), sb)
			if err != nil {
				s.log.Debug("list schedules", "sandbox", sb.Name, "err", err)
				return
			}
			mu.Lock()
			all = append(all, schedules...)
			mu.Unlock()
		}(rec.Sandbox)
	}
	wg.Wait()
	sortSchedules(all)
	writeJSON(w, http.StatusOK, all)
}

func (s *Server) handleListSandboxSchedules(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	schedules := []api.Schedule{}
	if rec.State == api.SandboxRunning {
		found, err := s.sandboxSchedules(r.Context(), rec.Sandbox)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		schedules = append(schedules, found...)
	}
	sortSchedules(schedules)
	writeJSON(w, http.StatusOK, schedules)
}
