package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

func (s *Server) handleForkSandbox(w http.ResponseWriter, r *http.Request) {
	var req api.ForkSandboxRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	src, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if err := forkable(src); err != nil {
		writeFailure(w, err)
		return
	}
	name, ok := s.claimSandboxName(ctx, w, req.Name, func(ctx context.Context) string { return s.forkName(ctx, src.Name) })
	if !ok {
		return
	}
	p := principalFrom(ctx)
	created, err := s.forkSandbox(ctx, src, name, p.user, p.sandboxID)
	if err != nil {
		writeFailure(w, forCaller(ctx, err))
		return
	}
	writeJSON(w, http.StatusCreated, s.sandboxView(created))
}

func forkable(src store.SandboxRecord) error {
	if src.State != api.SandboxRunning && src.State != api.SandboxStopped {
		return failWith(http.StatusConflict, fmt.Sprintf("%s is %s; only running or stopped sandboxes can be forked or saved as templates", src.Name, src.State))
	}
	return nil
}

func (s *Server) forkSandbox(ctx context.Context, src store.SandboxRecord, name string, owner api.User, parentID string) (store.SandboxRecord, error) {
	return s.copySandbox(ctx, sandboxCopy{src: src, name: name, owner: owner, parentID: parentID, size: sizeOf(src), fork: true, autoStop: src.AutoStop})
}

type sandboxCopy struct {
	id         string
	src        store.SandboxRecord
	name       string
	owner      api.User
	parentID   string
	size       api.Size
	noBoot     bool
	backingFor string
	template   *store.TemplateRecord
	tools      map[string]bool
	node       string
	fork       bool
	autoStop   *time.Duration
}

func sizeOf(rec store.SandboxRecord) api.Size {
	return api.Size{Name: rec.Size, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB}
}

func (c sandboxCopy) memoryMB() int {
	if c.noBoot {
		return 0
	}
	return c.size.MemoryMB
}

func (c sandboxCopy) cpus() int {
	if c.noBoot {
		return 0
	}
	return c.size.CPUs
}

func (c sandboxCopy) startAction() extend.Action {
	if c.fork {
		return extend.ActionFork
	}
	return extend.ActionCreate
}

func (s *Server) copySandbox(ctx context.Context, c sandboxCopy) (store.SandboxRecord, error) {
	src := c.src
	if err := forkable(src); err != nil {
		return store.SandboxRecord{}, err
	}
	if err := s.backupBusy(src.ID); err != nil {
		return store.SandboxRecord{}, err
	}
	node, err := s.store.Node(ctx, src.NodeID)
	if errors.Is(err, store.ErrNotFound) {
		return store.SandboxRecord{}, failWith(http.StatusConflict, fmt.Sprintf("the worker that held %s is gone, so it cannot be copied", s.copySubject(c)))
	}
	if err != nil {
		return store.SandboxRecord{}, err
	}
	if !node.Info.Supports(api.FeatureFork) {
		return store.SandboxRecord{}, failWith(http.StatusConflict, fmt.Sprintf("worker %s runs an older ent that cannot fork sandboxes; restart its ent-worker service to update it", node.Name))
	}
	if c.noBoot && !node.Info.Supports(api.FeatureTemplate) {
		return store.SandboxRecord{}, failWith(http.StatusConflict, fmt.Sprintf("worker %s runs an older ent that cannot save templates; restart its ent-worker service to update it", node.Name))
	}
	c.size.DiskGB = max(c.size.DiskGB, src.DiskGB)
	release, err := s.reserveQuota(ctx, c.owner.ID, c.cpus(), c.memoryMB(), c.size.DiskGB)
	if err != nil {
		return store.SandboxRecord{}, err
	}
	defer release()
	if c.id == "" {
		c.id = "sb" + randomID(10)
	}
	if !c.noBoot {
		if err := s.checkStart(ctx, c.startAction(), c.owner.ID, extend.Sandbox{ID: c.id, Name: c.name, Size: c.size.Name, CPUs: c.size.CPUs, MemoryMB: c.size.MemoryMB, DiskGB: c.size.DiskGB}); err != nil {
			return store.SandboxRecord{}, err
		}
	}
	target, err := s.placeCopy(ctx, c)
	if err != nil {
		return store.SandboxRecord{}, err
	}
	rec := store.SandboxRecord{
		Sandbox: api.Sandbox{
			ID:        c.id,
			Name:      c.name,
			NodeID:    target.ID,
			State:     api.SandboxCreating,
			Size:      c.size.Name,
			CPUs:      c.size.CPUs,
			MemoryMB:  c.size.MemoryMB,
			DiskGB:    c.size.DiskGB,
			Repos:     slices.Clone(src.Repos),
			CreatedAt: time.Now().UTC(),
			ParentID:  c.parentID,
			UserID:    c.owner.ID,
			Clean:     src.Clean,
		},
		Env:           maps.Clone(src.Env),
		BackingFor:    c.backingFor,
		DisabledTools: api.ApplyTools(src.DisabledTools, c.tools),
		AutoStop:      c.autoStop,
	}
	if c.backingFor == "" {
		rec.CreatedByToken = creatorToken(principalFrom(ctx))
	}
	if rec.Repos == nil {
		rec.Repos = []string{}
	}
	if c.fork {
		rec.ForkedFrom = &api.ForkOrigin{ID: src.ID, Name: src.Name}
	}
	if c.template != nil {
		rec.TemplateID, rec.TemplateVersion = c.template.ID, c.template.Version
		if c.template.Setup != "" {
			rec.Setup = &api.SandboxSetup{Command: c.template.Setup, State: api.SetupPending}
		}
	}
	if err := s.store.CreateSandbox(ctx, rec); err != nil {
		return store.SandboxRecord{}, nameTakenOr(err, rec.Name)
	}
	s.store.SetSandboxProvisioned(ctx, rec.ID)
	s.publishSandbox(rec.ID)
	s.publishNode(rec.NodeID)
	if target.ID != src.NodeID {
		go s.cloneAcross(src, rec, !c.noBoot)
	} else {
		go s.workerCall(rec.ID, rec.NodeID, api.MsgCreateSandbox, api.SandboxSpec{
			ID: rec.ID, Name: rec.Name, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB, From: src.ID, NoBoot: c.noBoot,
		}, 30*time.Minute)
	}
	return s.store.Sandbox(ctx, rec.ID)
}

func (s *Server) placeCopy(ctx context.Context, c sandboxCopy) (api.Node, error) {
	want := api.Size{CPUs: c.cpus(), MemoryMB: c.memoryMB(), DiskGB: c.size.DiskGB}
	src := c.src
	if c.backingFor != "" {
		want.DiskGB = s.diskInUseGB(ctx, src)
	}
	if c.node != "" && c.node != src.NodeID && c.node != src.NodeName {
		if src.State != api.SandboxStopped {
			return api.Node{}, failWith(http.StatusConflict, fmt.Sprintf("%s is running on %s; stop it to copy it to another worker", src.Name, src.NodeName))
		}
		return s.elsewhere(ctx, src, want, c.node)
	}
	target, err := s.schedule(ctx, want, onNode(src.NodeID))
	if err == nil {
		return target, nil
	}
	shortfall := strings.TrimPrefix(err.Error(), noRoomPrefix)
	if c.node == "" && !c.noBoot && src.State == api.SandboxStopped {
		other, oerr := s.elsewhere(ctx, src, want, "")
		if oerr == nil {
			return other, nil
		}
		if c.template != nil {
			return api.Node{}, noRoomFailure(fmt.Sprintf("a copy of %s runs on the same worker and needs %s, but %s", s.copySubject(c), copyNeeds(c.size), shortfall), noRoomForCopy(s.copySubject(c)))
		}
		there := strings.TrimPrefix(oerr.Error(), "no other worker can take "+src.Name+": ")
		if there == oerr.Error() {
			return api.Node{}, noRoomFailure(fmt.Sprintf("no worker has room for a copy of %s, which needs %s: %s", src.Name, copyNeeds(c.size), shortfall), noRoomForCopy(s.copySubject(c)))
		}
		return api.Node{}, noRoomFailure(fmt.Sprintf("no worker has room for a copy of %s, which needs %s: %s; %s", src.Name, copyNeeds(c.size), shortfall, there), noRoomForCopy(s.copySubject(c)))
	}
	if c.noBoot {
		return api.Node{}, noRoomFailure(fmt.Sprintf("a template is saved on the same worker as %s, but %s", src.Name, shortfall), noRoomForCopy(s.copySubject(c)))
	}
	if c.template == nil && src.State == api.SandboxRunning && c.node == "" {
		room := placement{group: api.GroupOrDefault(src.Group), exclude: src.NodeID, feature: api.FeatureMove}
		if other, oerr := s.schedule(ctx, want, room); oerr == nil {
			return api.Node{}, noRoomFailure(fmt.Sprintf("a copy of running %s needs %s on its own worker, and %s. Stop %s and fork it again to copy it to %s, which has room", src.Name, copyNeeds(c.size), shortfall, src.Name, other.Name), fmt.Sprintf("There's no room for a copy of %s while it runs. Stop %s and fork it again, or try again in a few minutes.", src.Name, src.Name))
		}
		return api.Node{}, noRoomFailure(fmt.Sprintf("a copy of running %s needs %s on its own worker, and %s", src.Name, copyNeeds(c.size), shortfall), fmt.Sprintf("There's no room for a copy of %s while it runs. Stop %s and fork it again, or try again in a few minutes.", src.Name, src.Name))
	}
	return api.Node{}, noRoomFailure(fmt.Sprintf("a copy of %s runs on the same worker and needs %s, but %s", s.copySubject(c), copyNeeds(c.size), shortfall), noRoomForCopy(s.copySubject(c)))
}

func (s *Server) diskInUseGB(ctx context.Context, rec store.SandboxRecord) int {
	home, err := s.store.Node(ctx, rec.NodeID)
	if err != nil {
		return rec.DiskGB
	}
	return home.DiskUsedGB(rec.ID, rec.DiskGB)
}

func (s *Server) copySubject(c sandboxCopy) string {
	if c.template != nil {
		return "template " + c.template.Name
	}
	return c.src.Name
}

func (s *Server) forkName(ctx context.Context, source string) string {
	for i := 1; i < 100; i++ {
		suffix := "-fork"
		if i > 1 {
			suffix = fmt.Sprintf("-fork-%d", i)
		}
		name := strings.TrimRight(source[:min(len(source), 40-len(suffix))], "-") + suffix
		if taken, _ := s.store.SandboxNameTaken(ctx, name); !taken {
			return name
		}
	}
	return s.generateName(ctx)
}

func formatMemory(mb int) string {
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%.1f GB", float64(mb)/1024)
}

func copyNeeds(size api.Size) string {
	if size.DiskGB <= 0 {
		return formatMemory(size.MemoryMB) + " of memory"
	}
	return fmt.Sprintf("%s of memory and a %d GB disk", formatMemory(size.MemoryMB), size.DiskGB)
}
