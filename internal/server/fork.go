package server

import (
	"context"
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
	if src.State != api.SandboxRunning && src.State != api.SandboxStopped {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s is %s; only running or stopped sandboxes can be forked", src.Name, src.State))
		return
	}
	node, err := s.store.Node(ctx, src.NodeID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !node.Info.Supports(api.FeatureFork) {
		writeError(w, http.StatusConflict, fmt.Sprintf("worker %s runs an older bat that cannot fork sandboxes; restart its bat-worker service to update it", node.Name))
		return
	}
	name, ok := s.claimSandboxName(ctx, w, req.Name, func(ctx context.Context) string { return s.forkName(ctx, src.Name) })
	if !ok {
		return
	}
	owner := principalFrom(ctx).user
	if err := s.checkQuota(ctx, owner.ID, src.CPUs, src.MemoryMB, src.DiskGB); err != nil {
		writeQuotaOrError(w, err)
		return
	}
	if _, err := s.schedule(ctx, api.Size{CPUs: src.CPUs, MemoryMB: src.MemoryMB, DiskGB: src.DiskGB}, src.NodeID); err != nil {
		writeError(w, http.StatusServiceUnavailable, fmt.Sprintf("a fork runs on the same worker as %s and needs %s of memory: %v", src.Name, formatMemory(src.MemoryMB), err))
		return
	}
	rec := store.SandboxRecord{
		Sandbox: api.Sandbox{
			ID:        "sb" + randomID(10),
			Name:      name,
			NodeID:    src.NodeID,
			State:     api.SandboxCreating,
			Size:      src.Size,
			CPUs:      src.CPUs,
			MemoryMB:  src.MemoryMB,
			DiskGB:    src.DiskGB,
			Repos:     slices.Clone(src.Repos),
			CreatedAt: time.Now().UTC(),
			ParentID:  principalFrom(ctx).sandboxID,
			UserID:    owner.ID,
		},
		Env: maps.Clone(src.Env),
	}
	if rec.Repos == nil {
		rec.Repos = []string{}
	}
	if err := s.store.CreateSandbox(ctx, rec); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.SetSandboxProvisioned(ctx, rec.ID)
	s.publishSandbox(rec.ID)
	s.publishNode(rec.NodeID)
	go s.workerCall(rec.ID, rec.NodeID, api.MsgCreateSandbox, api.SandboxSpec{
		ID: rec.ID, Name: rec.Name, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB, From: src.ID,
	}, 30*time.Minute)
	created, _ := s.store.Sandbox(ctx, rec.ID)
	writeJSON(w, http.StatusCreated, s.sandboxView(created))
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
