package server

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/selfupdate"
	"github.com/anforsm/bat.dev/internal/store"
	"github.com/anforsm/bat.dev/internal/version"
)

const (
	agentUpdateInterval  = time.Minute
	agentUpdateBackoff   = 30 * time.Minute
	agentUpdateMinUptime = 2 * time.Minute
	agentUpdateParallel  = 4
	agentUpdateTimeout   = 3 * time.Minute
	agentRestartWait     = 45 * time.Second
	agentMaxDeferral     = 24 * time.Hour
)

type agentUpdateMode int

const (
	agentUpdateDeferred agentUpdateMode = iota
	agentUpdateHandover
	agentUpdateRestart
)

type agentUpdates struct {
	mu        sync.Mutex
	busy      map[string]agentUpdateMode
	failed    map[string]agentUpdateFailure
	deferred  map[string]time.Time
	handovers map[string]string
}

type agentUpdateFailure struct {
	version string
	at      time.Time
}

func planAgentUpdate(handover, handoverFailed bool, openStreams int, deferredSince, now time.Time) agentUpdateMode {
	if handover && !handoverFailed {
		return agentUpdateHandover
	}
	if openStreams == 0 {
		return agentUpdateRestart
	}
	if !deferredSince.IsZero() && now.Sub(deferredSince) >= agentMaxDeferral {
		return agentUpdateRestart
	}
	return agentUpdateDeferred
}

func (u *agentUpdates) plan(id, target string, handover bool, openStreams int, now time.Time) agentUpdateMode {
	u.mu.Lock()
	defer u.mu.Unlock()
	mode := planAgentUpdate(handover, u.handovers[id] == target, openStreams, u.deferred[id], now)
	switch mode {
	case agentUpdateDeferred:
		if u.deferred == nil {
			u.deferred = map[string]time.Time{}
		}
		if _, ok := u.deferred[id]; !ok {
			u.deferred[id] = now
		}
	default:
		if u.busy == nil {
			u.busy = map[string]agentUpdateMode{}
		}
		u.busy[id] = mode
	}
	return mode
}

type fileSums struct {
	mu    sync.Mutex
	cache map[string]fileSum
}

type fileSum struct {
	size    int64
	modTime time.Time
	sum     string
}

func (f *fileSums) get(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	cached, ok := f.cache[path]
	f.mu.Unlock()
	if ok && cached.size == st.Size() && cached.modTime.Equal(st.ModTime()) {
		return cached.sum, nil
	}
	sum, err := selfupdate.FileSum(path)
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	if f.cache == nil {
		f.cache = map[string]fileSum{}
	}
	f.cache[path] = fileSum{size: st.Size(), modTime: st.ModTime(), sum: sum}
	f.mu.Unlock()
	return sum, nil
}

func (u *agentUpdates) claim(id, target string, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, busy := u.busy[id]; busy {
		return false
	}
	if f, ok := u.failed[id]; ok && f.version == target && now.Sub(f.at) < agentUpdateBackoff {
		return false
	}
	if u.busy == nil {
		u.busy = map[string]agentUpdateMode{}
	}
	u.busy[id] = agentUpdateDeferred
	return true
}

func (u *agentUpdates) release(id, target string, err error, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	mode := u.busy[id]
	delete(u.busy, id)
	if err == nil {
		if mode != agentUpdateDeferred {
			delete(u.failed, id)
			delete(u.deferred, id)
			delete(u.handovers, id)
		}
		return
	}
	if u.failed == nil {
		u.failed = map[string]agentUpdateFailure{}
	}
	u.failed[id] = agentUpdateFailure{version: target, at: now}
	if mode == agentUpdateHandover {
		if u.handovers == nil {
			u.handovers = map[string]string{}
		}
		u.handovers[id] = target
	}
}

func agentUpdateCandidate(rec store.SandboxRecord, connected bool) bool {
	setupRunning := rec.Setup != nil && !rec.Setup.State.Finished()
	return connected && rec.State == api.SandboxRunning && rec.Provisioned && !rec.TemplateCopy() && !setupRunning
}

func agentReadyForUpdate(agentVersion string, uptimeSeconds float64, target string) bool {
	return selfupdate.Wanted(agentVersion, target) && uptimeSeconds >= agentUpdateMinUptime.Seconds()
}

func (s *Server) agentUpdateLoop(ctx context.Context) {
	if !selfupdate.Wanted("", version.Version) {
		return
	}
	t := time.NewTicker(agentUpdateInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.updateAgents(ctx)
		}
	}
}

func (s *Server) updateAgents(ctx context.Context) {
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return
	}
	sem := make(chan struct{}, agentUpdateParallel)
	var wg sync.WaitGroup
	for _, rec := range recs {
		if !agentUpdateCandidate(rec, s.hub.Connected(rec.NodeID)) {
			continue
		}
		if !s.agentUpdates.claim(rec.ID, version.Version, time.Now()) {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(rec store.SandboxRecord) {
			defer wg.Done()
			defer func() { <-sem }()
			updated, err := s.updateAgent(ctx, rec, version.Version)
			s.agentUpdates.release(rec.ID, version.Version, err, time.Now())
			switch {
			case err != nil:
				s.log.Warn("bat-agent update failed", "sandbox", rec.Name, "version", version.Version, "err", err)
			case updated:
				s.log.Info("bat-agent updated", "sandbox", rec.Name, "version", version.Version)
			}
		}(rec)
	}
	wg.Wait()
}

func (s *Server) agentStats(ctx context.Context, id string) (agentproto.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := s.hub.DialSandbox(ctx, id)
	if err != nil {
		return agentproto.Response{}, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, resp, err := agentproto.Handshake(conn, agentproto.Request{Op: agentproto.OpStats})
	if err == nil && resp.Stats == nil {
		err = errors.New("the sandbox agent returned no stats")
	}
	return resp, err
}

func (s *Server) updateAgent(ctx context.Context, rec store.SandboxRecord, target string) (bool, error) {
	resp, err := s.agentStats(ctx, rec.ID)
	if err != nil {
		return false, nil
	}
	if !agentReadyForUpdate(resp.Version, resp.Stats.Uptime, target) {
		return false, nil
	}
	mode := s.agentUpdates.plan(rec.ID, target, resp.Handover, s.hub.OpenStreams(rec.ID), time.Now())
	if mode == agentUpdateDeferred {
		s.log.Debug("bat-agent update deferred until the sandbox has no open streams", "sandbox", rec.Name, "streams", s.hub.OpenStreams(rec.ID))
		return false, nil
	}
	node, err := s.store.Node(ctx, rec.NodeID)
	if err != nil || node.Info.Arch == "" {
		return false, nil
	}
	path, ok := s.resolveDownload("bat-agent-linux-" + node.Info.Arch)
	if !ok {
		return false, nil
	}
	sum, err := s.downloadSums.get(path)
	if err != nil {
		return false, err
	}
	binary, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer binary.Close()
	runCtx, cancel := context.WithTimeout(ctx, agentUpdateTimeout)
	defer cancel()
	conn, err := s.hub.DialSandbox(runCtx, rec.ID)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(agentUpdateTimeout))
	var out limitedBuffer
	out.limit = 16 << 10
	code, runErr := agentproto.RunExec(conn, agentproto.Exec{
		User: "root",
		Cwd:  "/",
		Cmd:  []string{"/bin/sh", "-c", selfupdate.InstallScript(target, sum, mode == agentUpdateHandover)},
	}, agentproto.ExecIO{Stdin: binary, Stdout: &out, Stderr: &out})
	if runErr == nil && code != 0 {
		return false, errors.New(strings.TrimSpace(out.String()))
	}
	deadline := time.Now().Add(agentRestartWait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(2 * time.Second):
		}
		if resp, err := s.agentStats(ctx, rec.ID); err == nil && resp.Version == target {
			return true, nil
		}
	}
	detail := strings.TrimSpace(out.String())
	if runErr != nil {
		detail = strings.TrimSpace(runErr.Error() + " " + detail)
	}
	return false, errors.New("the agent did not come back on the new version: " + detail)
}
