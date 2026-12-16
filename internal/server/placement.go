package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const transferTimeout = 3 * time.Hour

type placement struct {
	node    string
	group   string
	exclude string
	feature string
}

func onNode(node string) placement { return placement{node: node} }

func inGroup(group string) placement { return placement{group: api.GroupOrDefault(group)} }

func (p placement) matches(n api.Node) bool {
	if p.node != "" {
		return n.ID == p.node || n.Name == p.node
	}
	return n.ID != p.exclude && n.Group == p.group
}

const noRoomPrefix = "no worker can take this sandbox: "

var errNoWorkers = errors.New("no workers")

type noRoomError struct {
	msg  string
	fits *api.Size
}

func (e noRoomError) Error() string { return e.msg }

func fitsOf(err error) *api.Size {
	var nr noRoomError
	if errors.As(err, &nr) {
		return nr.fits
	}
	return nil
}

func largestFit(nodes []api.Node, want api.Size) *api.Size {
	if want.MemoryMB < minMemoryMB || want.CPUs < minCPUs {
		return nil
	}
	var best *api.Size
	for _, n := range nodes {
		disk := want.DiskGB
		if n.DiskShortfall(disk) != "" {
			disk = min(want.DiskGB, n.LargestDiskGB()/10*10)
			if want.DiskGB <= 0 || disk < minDiskGB || n.DiskShortfall(disk) != "" {
				continue
			}
		}
		size := api.Size{Name: "custom", CPUs: want.CPUs, MemoryMB: min(want.MemoryMB, n.FreeMemoryMB()/512*512), DiskGB: disk}
		if limit := n.Info.CPUs * api.CPUOvercommit; limit > 0 {
			size.CPUs = min(want.CPUs, limit-n.AllocCPUs)
		}
		if size.MemoryMB < minMemoryMB || size.CPUs < minCPUs || size.CPUs == want.CPUs && size.MemoryMB == want.MemoryMB && size.DiskGB == want.DiskGB {
			continue
		}
		if best == nil || size.MemoryMB > best.MemoryMB || size.MemoryMB == best.MemoryMB && (size.CPUs > best.CPUs || size.CPUs == best.CPUs && size.DiskGB > best.DiskGB) {
			best = &size
		}
	}
	return best
}

func (s *Server) schedule(ctx context.Context, want api.Size, at placement) (api.Node, error) {
	nodes, err := s.listNodeViews(ctx)
	if err != nil {
		return api.Node{}, err
	}
	if len(nodes) == 0 {
		return api.Node{}, fmt.Errorf("%w registered yet: add one from the Workers page or with 'ent worker add'", errNoWorkers)
	}
	var reasons []string
	var fits, short []api.Node
	for _, n := range nodes {
		if !at.matches(n) {
			continue
		}
		problem := n.Unavailable()
		if problem == "" && at.feature != "" && !n.Info.Supports(at.feature) {
			problem = n.Name + " runs an older ent; restart its ent-worker service to update it"
		}
		if problem == "" {
			if problem = n.Shortfall(want); problem != "" {
				short = append(short, n)
			}
		}
		if problem != "" {
			reasons = append(reasons, problem)
			continue
		}
		fits = append(fits, n)
	}
	if len(fits) == 0 {
		if len(reasons) == 0 {
			if at.node != "" {
				return api.Node{}, fmt.Errorf("there is no worker named %q; ent worker ls lists them", at.node)
			}
			return api.Node{}, fmt.Errorf("%w in group %q", errNoWorkers, at.group)
		}
		return api.Node{}, noRoomError{msg: noRoomPrefix + strings.Join(reasons, "; "), fits: largestFit(short, want)}
	}
	sort.SliceStable(fits, func(i, j int) bool { return fits[i].FreeMemoryMB() > fits[j].FreeMemoryMB() })
	return fits[0], nil
}

func (s *Server) elsewhere(ctx context.Context, rec store.SandboxRecord, want api.Size, node string) (api.Node, error) {
	at := placement{node: node, group: api.GroupOrDefault(rec.Group), exclude: rec.NodeID, feature: api.FeatureMove}
	if node != "" && (node == rec.NodeID || node == rec.NodeName) {
		return api.Node{}, failWith(http.StatusBadRequest, rec.Name+" is already on "+rec.NodeName)
	}
	src, err := s.nodeView(ctx, rec.NodeID)
	if err != nil {
		return api.Node{}, failWith(http.StatusConflict, "the worker that holds "+rec.Name+" is gone")
	}
	if !src.Connected {
		return api.Node{}, failWith(http.StatusServiceUnavailable, s.offline("the worker "+src.Name+" that holds "+rec.Name))
	}
	if !src.Info.Supports(api.FeatureMove) {
		return api.Node{}, failWith(http.StatusConflict, fmt.Sprintf("worker %s runs an older ent that cannot move sandboxes; restart its ent-worker service to update it", src.Name))
	}
	target, err := s.schedule(ctx, want, at)
	if err != nil {
		if shortfall, ok := strings.CutPrefix(err.Error(), noRoomPrefix); ok {
			return api.Node{}, failWith(http.StatusServiceUnavailable, "no other worker can take "+rec.Name+": "+shortfall)
		}
		return api.Node{}, failWith(http.StatusServiceUnavailable, err.Error())
	}
	return target, nil
}

func (s *Server) handleMoveSandbox(w http.ResponseWriter, r *http.Request) {
	var req api.MoveSandboxRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	if rec.State != api.SandboxStopped && rec.State != api.SandboxError {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s is %s; stop it before moving it", rec.Name, rec.State))
		return
	}
	target, err := s.elsewhere(r.Context(), rec, sizeOf(rec), strings.TrimSpace(req.Node))
	if err != nil {
		writeFailure(w, err)
		return
	}
	if err := s.beginMove(r.Context(), rec, target, nil); err != nil {
		writeFailure(w, err)
		return
	}
	s.auditForeignSandbox(r, rec, "sandbox.move", map[string]any{"to": target.Name})
	updated, _ := s.store.Sandbox(r.Context(), rec.ID)
	writeJSON(w, http.StatusAccepted, s.sandboxView(updated))
}

func (s *Server) beginMove(ctx context.Context, rec store.SandboxRecord, target api.Node, then func(store.SandboxRecord)) error {
	if err := s.backupBusy(rec.ID); err != nil {
		return err
	}
	claimed, err := s.store.SwapSandboxState(ctx, rec.ID, rec.State, api.SandboxMoving)
	if err != nil {
		return err
	}
	if !claimed {
		return failWith(http.StatusConflict, rec.Name+" changed state; try again")
	}
	s.publishSandbox(rec.ID)
	s.publishNode(rec.NodeID)
	go func() {
		moved, err := s.moveSandbox(rec, target)
		if err != nil {
			s.log.Warn("move failed", "sandbox", rec.Name, "to", target.Name, "err", err)
			failed := api.SandboxStopped
			if then != nil {
				failed = api.SandboxError
			}
			s.store.SetSandboxState(context.Background(), rec.ID, failed, nil, fmt.Sprintf("could not move to %s: %v", target.Name, err))
			s.publishSandbox(rec.ID)
			return
		}
		if then != nil {
			then(moved)
		}
	}()
	return nil
}

func (s *Server) moveSandbox(rec store.SandboxRecord, target api.Node) (store.SandboxRecord, error) {
	ctx := context.Background()
	s.log.Info("moving sandbox", "sandbox", rec.Name, "from", rec.NodeName, "to", target.Name)
	spec := api.SandboxSpec{ID: rec.ID, Name: rec.Name, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB}
	if err := s.transferDisk(ctx, rec.NodeID, rec.ID, target.ID, spec); err != nil {
		return rec, err
	}
	if err := s.store.MoveSandbox(ctx, rec.ID, target.ID); err != nil {
		return rec, err
	}
	s.publishSandbox(rec.ID)
	s.publishNode(rec.NodeID)
	s.publishNode(target.ID)
	deleteCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if _, err := s.hub.Request(deleteCtx, rec.NodeID, api.MsgDeleteSandbox, api.SandboxRef{ID: rec.ID, Force: true}); err != nil {
		s.log.Warn("the old copy stays until its worker reconnects", "sandbox", rec.Name, "node", rec.NodeName, "err", err)
	}
	return s.store.Sandbox(ctx, rec.ID)
}

func (s *Server) cloneAcross(src store.SandboxRecord, rec store.SandboxRecord, boot bool) {
	ctx := context.Background()
	spec := api.SandboxSpec{ID: rec.ID, Name: rec.Name, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB, From: src.ID}
	if err := s.transferDisk(ctx, src.NodeID, src.ID, rec.NodeID, spec); err != nil {
		s.failSandbox(rec.ID, err)
		return
	}
	if !boot {
		return
	}
	s.store.SetSandboxState(ctx, rec.ID, api.SandboxStarting, nil, "")
	s.publishSandbox(rec.ID)
	s.workerCall(rec.ID, rec.NodeID, api.MsgStartSandbox, api.SandboxRef{ID: rec.ID, Name: rec.Name}, 10*time.Minute)
}

func (s *Server) transferDisk(ctx context.Context, fromNode, sandboxID, toNode string, spec api.SandboxSpec) error {
	ctx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	export, err := s.hub.OpenStream(ctx, fromNode, api.StreamHeader{Export: sandboxID, Layers: s.takesLayers(ctx, fromNode, toNode)})
	if err != nil {
		return err
	}
	defer export.Close()
	exported := bufio.NewReader(export)
	if err := readResult(exported); err != nil {
		return err
	}
	imp, err := s.hub.OpenStream(ctx, toNode, api.StreamHeader{Import: &spec})
	if err != nil {
		return err
	}
	defer imp.Close()
	stop := context.AfterFunc(ctx, func() {
		abandon(export)
		abandon(imp)
	})
	defer stop()
	copied := new(atomic.Int64)
	s.diskCopies.Store(spec.ID, copied)
	defer s.diskCopies.Delete(spec.ID)
	done := make(chan struct{})
	defer close(done)
	go s.publishCopyProgress(spec.ID, done)
	go io.Copy(countingWriter{w: imp, n: copied}, exported)
	return readResult(bufio.NewReader(imp))
}

func (s *Server) takesLayers(ctx context.Context, fromNode, toNode string) bool {
	from, ferr := s.nodeView(ctx, fromNode)
	to, terr := s.nodeView(ctx, toNode)
	return ferr == nil && terr == nil && from.Info.Supports(api.FeatureLayers) && to.Info.Supports(api.FeatureLayers)
}

const copyProgressInterval = 2 * time.Second

func (s *Server) publishCopyProgress(sandboxID string, done <-chan struct{}) {
	t := time.NewTicker(copyProgressInterval)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			s.publishSandbox(sandboxID)
		}
	}
}

type countingWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

func readResult(r *bufio.Reader) error {
	var m api.WorkerMessage
	if err := agentproto.ReadJSONLine(r, &m); err != nil {
		return fmt.Errorf("worker stream: %w", err)
	}
	if m.Error != "" {
		return errors.New(m.Error)
	}
	return nil
}

func (s *Server) recoverMoves(ctx context.Context) {
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return
	}
	for _, rec := range recs {
		if rec.State == api.SandboxMoving {
			s.store.SetSandboxState(ctx, rec.ID, api.SandboxStopped, nil, "the control plane restarted while this sandbox was moving; it stayed on "+rec.NodeName)
		}
	}
}
