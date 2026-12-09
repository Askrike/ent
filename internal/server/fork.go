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

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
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
		writeFailure(w, err)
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
	return s.copySandbox(ctx, sandboxCopy{src: src, name: name, owner: owner, parentID: parentID, size: sizeOf(src)})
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

func (s *Server) copySandbox(ctx context.Context, c sandboxCopy) (store.SandboxRecord, error) {
	src := c.src
	if err := forkable(src); err != nil {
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
		return store.SandboxRecord{}, failWith(http.StatusConflict, fmt.Sprintf("worker %s runs an older bat that cannot fork sandboxes; restart its bat-worker service to update it", node.Name))
	}
	if c.noBoot && !node.Info.Supports(api.FeatureTemplate) {
		return store.SandboxRecord{}, failWith(http.StatusConflict, fmt.Sprintf("worker %s runs an older bat that cannot save templates; restart its bat-worker service to update it", node.Name))
	}
	c.size.DiskGB = max(c.size.DiskGB, src.DiskGB)
	release, err := s.reserveQuota(ctx, c.owner.ID, c.cpus(), c.memoryMB(), c.size.DiskGB)
	if err != nil {
		return store.SandboxRecord{}, err
	}
	defer release()
	if _, err := s.schedule(ctx, api.Size{CPUs: c.cpus(), MemoryMB: c.memoryMB(), DiskGB: c.size.DiskGB}, src.NodeID); err != nil {
		if c.noBoot {
			return store.SandboxRecord{}, failWith(http.StatusServiceUnavailable, fmt.Sprintf("a template is saved on the same worker as %s: %v", src.Name, err))
		}
		return store.SandboxRecord{}, failWith(http.StatusServiceUnavailable, fmt.Sprintf("a copy of %s runs on the same worker and needs %s of memory: %v", s.copySubject(c), formatMemory(c.size.MemoryMB), err))
	}
	if c.id == "" {
		c.id = "sb" + randomID(10)
	}
	rec := store.SandboxRecord{
		Sandbox: api.Sandbox{
			ID:        c.id,
			Name:      c.name,
			NodeID:    src.NodeID,
			State:     api.SandboxCreating,
			Size:      c.size.Name,
			CPUs:      c.size.CPUs,
			MemoryMB:  c.size.MemoryMB,
			DiskGB:    c.size.DiskGB,
			Repos:     slices.Clone(src.Repos),
			CreatedAt: time.Now().UTC(),
			ParentID:  c.parentID,
			UserID:    c.owner.ID,
		},
		Env:           maps.Clone(src.Env),
		BackingFor:    c.backingFor,
		DisabledTools: api.ApplyTools(src.DisabledTools, c.tools),
	}
	if rec.Repos == nil {
		rec.Repos = []string{}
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
	go s.workerCall(rec.ID, rec.NodeID, api.MsgCreateSandbox, api.SandboxSpec{
		ID: rec.ID, Name: rec.Name, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB, From: src.ID, NoBoot: c.noBoot,
	}, 30*time.Minute)
	return s.store.Sandbox(ctx, rec.ID)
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
