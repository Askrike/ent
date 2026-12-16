package server

import (
	"archive/tar"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/Askrike/ent/extend"
	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	backupManifest  = "manifest.json"
	backupExtension = ".ent-backup"
)

var backupFiles = map[string]bool{"vmlinuz": true, "disk.qcow2.sparse": true, "disk.raw.sparse": true, "base.raw.sparse": true}

type backupManifestData struct {
	Boot   string `json:"boot,omitempty"`
	DiskGB int    `json:"diskGB"`
	Layers bool   `json:"layers"`
}

func (s *Server) backupBusy(id string) error {
	if _, busy := s.backups.Load(id); busy {
		return failWith(http.StatusConflict, "a backup of this sandbox is downloading; try again when it has finished")
	}
	return nil
}

func (s *Server) handleBackupSandbox(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if rec.State != api.SandboxStopped {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s is %s; stop it before downloading a backup", rec.Name, rec.State))
		return
	}
	node, err := s.nodeView(ctx, rec.NodeID)
	if err != nil {
		writeError(w, http.StatusConflict, "the worker that holds "+rec.Name+" is gone")
		return
	}
	if !node.Connected {
		writeError(w, http.StatusServiceUnavailable, s.offline("the worker "+node.Name+" that holds "+rec.Name))
		return
	}
	if !node.Info.Supports(api.FeatureLayers) {
		writeError(w, http.StatusConflict, fmt.Sprintf("worker %s runs an older ent that cannot make backups; update it first", node.Name))
		return
	}
	if _, busy := s.backups.LoadOrStore(rec.ID, struct{}{}); busy {
		writeError(w, http.StatusConflict, "a backup of "+rec.Name+" is already downloading")
		return
	}
	defer s.backups.Delete(rec.ID)
	if current, err := s.store.Sandbox(ctx, rec.ID); err != nil || current.State != api.SandboxStopped {
		writeError(w, http.StatusConflict, rec.Name+" changed state; try again")
		return
	}
	stream, err := s.hub.OpenStream(ctx, rec.NodeID, api.StreamHeader{Export: rec.ID, Layers: true})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer stream.Close()
	stop := context.AfterFunc(ctx, func() { abandon(stream) })
	defer stop()
	exported := bufio.NewReader(stream)
	if err := readResult(exported); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.auditForeignSandbox(r, rec, "sandbox.backup", nil)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", backupFileName(rec.Name, time.Now())))
	w.Header().Set("Cache-Control", "no-store")
	zw, err := zstd.NewWriter(w, zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		return
	}
	if _, err := io.Copy(zw, exported); err != nil {
		s.log.Warn("backup download stopped", "sandbox", rec.Name, "err", err)
		return
	}
	zw.Close()
}

func backupFileName(name string, at time.Time) string {
	return name + "-" + at.UTC().Format("20060102-150405") + backupExtension
}

func (s *Server) handleRestoreSandbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	zr, err := zstd.NewReader(r.Body, zstd.WithDecoderConcurrency(1))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	defer zr.Close()
	backup := tar.NewReader(zr)
	manifest, err := readBackupManifest(backup)
	if err != nil {
		writeError(w, http.StatusBadRequest, "this is not an ent backup: "+err.Error())
		return
	}
	req := api.CreateSandboxRequest{Name: r.URL.Query().Get("name"), Size: r.URL.Query().Get("size"), Group: r.URL.Query().Get("group")}
	if req.Size == "" {
		req.Size = s.cfg.DefaultSize
	}
	size, ok := s.cfg.Sizes.ByName(req.Size)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown size %q; choose %s", req.Size, s.cfg.Sizes.Choices()))
		return
	}
	size.DiskGB = max(size.DiskGB, manifest.DiskGB)
	if problem := sizeProblem(size); problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}
	name, ok := s.claimSandboxName(ctx, w, req.Name, s.generateName)
	if !ok {
		return
	}
	owner := principalFrom(ctx).user
	rec, err := s.createRestoreRecord(ctx, owner, name, size, req.Group)
	if err != nil {
		writeFailure(w, err)
		return
	}
	if err := s.receiveBackup(ctx, rec, manifest, backup); err != nil {
		s.deleteSandboxRecord(context.WithoutCancel(ctx), rec.ID)
		writeError(w, http.StatusBadRequest, "could not restore the backup: "+err.Error())
		return
	}
	s.store.SetSandboxState(ctx, rec.ID, api.SandboxStopped, nil, "")
	s.publishSandbox(rec.ID)
	restored, _ := s.store.Sandbox(ctx, rec.ID)
	writeJSON(w, http.StatusCreated, s.sandboxView(restored))
}

func readBackupManifest(backup *tar.Reader) (backupManifestData, error) {
	var manifest backupManifestData
	hdr, err := backup.Next()
	if err != nil {
		return manifest, err
	}
	if hdr.Name != backupManifest {
		return manifest, errors.New("it does not start with a manifest")
	}
	if err := json.NewDecoder(io.LimitReader(backup, 1<<20)).Decode(&manifest); err != nil {
		return manifest, err
	}
	if !manifest.Layers {
		return manifest, errors.New("its manifest names no disk layers")
	}
	if manifest.DiskGB < 0 {
		return manifest, errors.New("its disk size is negative")
	}
	return manifest, nil
}

func (s *Server) createRestoreRecord(ctx context.Context, owner api.User, name string, size api.Size, group string) (store.SandboxRecord, error) {
	release, err := s.reserveQuota(ctx, owner.ID, 0, 0, size.DiskGB)
	if err != nil {
		return store.SandboxRecord{}, err
	}
	defer release()
	id := "sb" + randomID(10)
	if err := s.checkStart(ctx, extend.ActionCreate, owner.ID, extend.Sandbox{ID: id, Name: name, Size: size.Name, CPUs: size.CPUs, MemoryMB: size.MemoryMB, DiskGB: size.DiskGB}); err != nil {
		return store.SandboxRecord{}, err
	}
	at := inGroup(group)
	at.feature = api.FeatureLayers
	node, err := s.schedule(ctx, api.Size{DiskGB: size.DiskGB}, at)
	if err != nil {
		return store.SandboxRecord{}, failWith(http.StatusServiceUnavailable, "no worker can take the restored sandbox: "+strings.TrimPrefix(err.Error(), noRoomPrefix))
	}
	rec := store.SandboxRecord{
		Sandbox: api.Sandbox{
			ID:        id,
			Name:      name,
			NodeID:    node.ID,
			State:     api.SandboxCreating,
			Size:      size.Name,
			CPUs:      size.CPUs,
			MemoryMB:  size.MemoryMB,
			DiskGB:    size.DiskGB,
			Repos:     []string{},
			CreatedAt: time.Now().UTC(),
			ParentID:  principalFrom(ctx).sandboxID,
			UserID:    owner.ID,
		},
		CreatedByToken: creatorToken(principalFrom(ctx)),
	}
	if err := s.store.CreateSandbox(ctx, rec); err != nil {
		return store.SandboxRecord{}, nameTakenOr(err, rec.Name)
	}
	s.store.SetSandboxProvisioned(ctx, rec.ID)
	s.publishSandbox(rec.ID)
	s.publishNode(rec.NodeID)
	return s.store.Sandbox(ctx, rec.ID)
}

func (s *Server) receiveBackup(ctx context.Context, rec store.SandboxRecord, manifest backupManifestData, backup *tar.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	spec := api.SandboxSpec{ID: rec.ID, Name: rec.Name, CPUs: rec.CPUs, MemoryMB: rec.MemoryMB, DiskGB: rec.DiskGB, Restore: true}
	imp, err := s.hub.OpenStream(ctx, rec.NodeID, api.StreamHeader{Import: &spec})
	if err != nil {
		return err
	}
	defer imp.Close()
	stop := context.AfterFunc(ctx, func() { abandon(imp) })
	defer stop()
	copied := new(atomic.Int64)
	s.diskCopies.Store(rec.ID, copied)
	defer s.diskCopies.Delete(rec.ID)
	done := make(chan struct{})
	defer close(done)
	go s.publishCopyProgress(rec.ID, done)
	sent := make(chan error, 1)
	go func() {
		err := forwardBackup(countingWriter{w: imp, n: copied}, manifest, backup)
		if err != nil {
			cancel()
		}
		sent <- err
	}()
	var answer api.WorkerMessage
	readErr := agentproto.ReadJSONLine(bufio.NewReader(imp), &answer)
	if readErr == nil && answer.Error != "" {
		cancel()
		<-sent
		return errors.New(answer.Error)
	}
	if readErr != nil {
		cancel()
		if err := <-sent; err != nil {
			return err
		}
		return fmt.Errorf("worker stream: %w", readErr)
	}
	return <-sent
}

func forwardBackup(w io.Writer, manifest backupManifestData, backup *tar.Reader) error {
	tw := tar.NewWriter(w)
	body, _ := json.Marshal(manifest)
	if err := tw.WriteHeader(&tar.Header{Name: backupManifest, Mode: 0o600, Size: int64(len(body))}); err != nil {
		return err
	}
	if _, err := tw.Write(body); err != nil {
		return err
	}
	seen := map[string]bool{}
	for {
		hdr, err := backup.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if !backupFiles[hdr.Name] || seen[hdr.Name] || hdr.Typeflag != tar.TypeReg || hdr.Size < 0 {
			return fmt.Errorf("the backup holds an unexpected file %q", hdr.Name)
		}
		seen[hdr.Name] = true
		if err := tw.WriteHeader(&tar.Header{Name: hdr.Name, Mode: 0o600, Size: hdr.Size}); err != nil {
			return err
		}
		if _, err := io.Copy(tw, backup); err != nil {
			return err
		}
	}
	return tw.Close()
}
