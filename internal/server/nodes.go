package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const joinTokenTTL = time.Hour

var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

func (s *Server) nodeView(ctx context.Context, id string) (api.Node, error) {
	n, err := s.store.Node(ctx, id)
	if err != nil {
		return n, err
	}
	recs, err := s.store.ListSandboxes(ctx, n.ID)
	if err != nil {
		return n, err
	}
	s.decorateNode(&n, recs)
	return n, nil
}

func (s *Server) decorateNode(n *api.Node, recs []store.SandboxRecord) {
	n.Connected = s.hub.Connected(n.ID)
	if n.State != api.NodeDraining {
		if n.Connected {
			n.State = api.NodeOnline
		} else {
			n.State = api.NodeOffline
		}
	}
	for _, r := range recs {
		if r.NodeID != n.ID {
			continue
		}
		if r.TemplateCopy() {
			continue
		}
		n.Sandboxes++
		if r.State == api.SandboxRunning {
			n.Running++
		}
		if allocates(r.State) {
			n.DiskGrowthMB += n.DiskGrowthOf(r.ID, r.DiskGB)
			n.AllocCPUs += r.CPUs
			n.AllocMemMB += r.MemoryMB
		}
	}
	n.ReservedMemMB = n.HostMemoryMB()
	n.Stats.SandboxDiskMB = nil
	n.Stats.SandboxHost = nil
	n.Schedulable = n.Unavailable() == ""
}

func allocates(st api.SandboxState) bool {
	switch st {
	case api.SandboxStopped, api.SandboxError, api.SandboxDeleting, api.SandboxMoving:
		return false
	}
	return true
}

func (s *Server) listNodeViews(ctx context.Context) ([]api.Node, error) {
	nodes, err := s.store.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	recs, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return nil, err
	}
	for i := range nodes {
		s.decorateNode(&nodes[i], recs)
	}
	return nodes, nil
}

func memberNodeView(n api.Node) api.Node {
	n.Address = ""
	n.Info.Hostname = ""
	n.Info.Kernel = ""
	n.Info.OS = ""
	return n
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.listNodeViews(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !principalFrom(r.Context()).admin() {
		for i := range nodes {
			nodes[i] = memberNodeView(nodes[i])
		}
	}
	writeJSON(w, http.StatusOK, nodes)
}

func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	n, err := s.nodeView(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "worker not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, n)
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.Node(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "worker not found")
		return
	}
	var req api.UpdateNodeRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	auditTarget(r, "worker", n.ID, n.Name)
	auditDetail(r, "change", req)
	if req.Name != nil && !nameRe.MatchString(*req.Name) {
		writeError(w, http.StatusBadRequest, "names may contain lowercase letters, digits and dashes")
		return
	}
	if req.Group != nil && !nameRe.MatchString(*req.Group) {
		writeError(w, http.StatusBadRequest, "group names may contain lowercase letters, digits and dashes")
		return
	}
	if req.State != nil && *req.State != api.NodeDraining && *req.State != api.NodeOnline {
		writeError(w, http.StatusBadRequest, "state must be online or draining")
		return
	}
	if req.ReservedMemoryMB != nil {
		if problem := reservedMemoryProblem(*req.ReservedMemoryMB, n.Info.MemoryMB); problem != "" {
			writeError(w, http.StatusBadRequest, problem)
			return
		}
	}
	if err := s.store.UpdateNode(r.Context(), n.ID, req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.publishNode(n.ID)
	view, _ := s.nodeView(r.Context(), n.ID)
	writeJSON(w, http.StatusOK, view)
}

func reservedMemoryProblem(mb, totalMB int) string {
	switch {
	case mb < 0:
		return "the memory kept for the host cannot be negative; use 0 for the worker's own setting"
	case mb > 0 && mb < api.MinReservedMemoryMB/4:
		return fmt.Sprintf("keep at least %d MB of memory for the host", api.MinReservedMemoryMB/4)
	case totalMB > 0 && mb >= totalMB:
		return fmt.Sprintf("the worker has %d MB of memory; keep less than that for the host", totalMB)
	}
	return ""
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.Node(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "worker not found")
		return
	}
	auditTarget(r, "worker", n.ID, n.Name)
	recs, _ := s.store.ListSandboxes(r.Context(), n.ID)
	auditDetail(r, "sandboxes", len(recs))
	if len(recs) > 0 && r.URL.Query().Get("force") != "true" {
		writeError(w, http.StatusConflict, fmt.Sprintf("worker still has %d sandboxes; delete them first or pass force=true", len(recs)))
		return
	}
	for _, rec := range recs {
		s.store.DeleteSandbox(r.Context(), rec.ID)
		s.publishSandbox(rec.ID)
	}
	if c, err := s.hub.conn(n.ID); err == nil {
		c.sess.Close()
	}
	if err := s.store.DeleteNode(r.Context(), n.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.publishNode(n.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRebuildImage(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.Node(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "worker not found")
		return
	}
	auditTarget(r, "worker", n.ID, n.Name)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, err := s.hub.Request(ctx, n.ID, api.MsgBuildImage, struct{}{}); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (s *Server) joinCommand(token string) string {
	return fmt.Sprintf("export ENT_JOIN_TOKEN=%s; curl -fsSL %s/install.sh | sudo --preserve-env=ENT_JOIN_TOKEN sh -s --", token, s.cfg.BaseURL)
}

func (s *Server) handleCreateJoinToken(w http.ResponseWriter, r *http.Request) {
	raw := "entjoin_" + randomHex(20)
	now := time.Now().UTC()
	t := api.JoinToken{ID: randomID(10), Token: raw, CreatedAt: now, ExpiresAt: now.Add(joinTokenTTL)}
	if err := s.store.CreateJoinToken(r.Context(), t, hashToken(raw)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	t.Command = s.joinCommand(raw)
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleListJoinTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.store.ListJoinTokens(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}

func (s *Server) handleDeleteJoinToken(w http.ResponseWriter, r *http.Request) {
	s.store.DeleteJoinToken(r.Context(), r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req api.RegisterRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	nodeID := "node_" + randomID(10)
	if err := s.store.ConsumeJoinToken(ctx, hashToken(req.Token), nodeID); err != nil {
		writeError(w, http.StatusUnauthorized, "join token is invalid, expired or already used; create a new one in the dashboard")
		return
	}
	name := sanitizeName(req.Name)
	if name == "" {
		name = sanitizeName(req.Info.Hostname)
	}
	if name == "" {
		name = "worker"
	}
	base := name
	for i := 2; ; i++ {
		taken, err := s.store.NodeNameTaken(ctx, name)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !taken {
			break
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
	nodeToken := "entnode_" + randomHex(32)
	n := api.Node{ID: nodeID, Name: name, Group: sanitizeName(req.Group), State: api.NodeOnline, Info: req.Info, CreatedAt: time.Now().UTC()}
	if err := s.store.CreateNode(ctx, n, hashToken(nodeToken)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.log.Info("worker registered", "node", name, "id", nodeID)
	s.publishNode(nodeID)
	writeJSON(w, http.StatusCreated, api.RegisterResponse{NodeID: nodeID, NodeToken: nodeToken, Name: name})
}

func sanitizeName(in string) string {
	in = strings.ToLower(strings.TrimSpace(in))
	var b strings.Builder
	for _, r := range in {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == '.' || r == ' ':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	return out
}

var downloadRe = regexp.MustCompile(`^((ent(-agent)?-(linux|darwin)-(amd64|arm64)|ent-windows-(amd64|arm64)\.exe)(\.sig)?|ent-desktop-(linux-(x86_64|aarch64)|windows-(x86_64|aarch64)\.exe|macos-universal))$`)

func (s *Server) resolveDownload(name string) (string, bool) {
	if !downloadRe.MatchString(name) {
		return "", false
	}
	var candidates []string
	if s.cfg.DistDir != "" {
		candidates = append(candidates, filepath.Join(s.cfg.DistDir, name))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, name), filepath.Join(dir, "..", "dist", name))
		if name == fmt.Sprintf("ent-%s-%s", runtime.GOOS, runtime.GOARCH) {
			candidates = append(candidates, exe)
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.Mode().IsRegular() {
			return c, true
		}
	}
	return "", false
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	path, ok := s.resolveDownload(r.PathValue("name"))
	if !ok {
		writeError(w, http.StatusNotFound, "binary not available on this server")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename="+r.PathValue("name"))
	if sum, err := s.downloadSums.get(path); err == nil {
		w.Header().Set("ETag", `"`+sum+`"`)
	}
	http.ServeFile(w, r, path)
}

func (s *Server) handleInstallWorker(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Write([]byte(strings.ReplaceAll(installWorkerScript, "__ENT_URL__", s.cfg.BaseURL)))
}

func (s *Server) handleInstallCLI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Write([]byte(strings.ReplaceAll(installCLIScript, "__ENT_URL__", s.cfg.BaseURL)))
}

func (s *Server) handleInstallCLIPowerShell(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte(strings.ReplaceAll(installCLIPowerShellScript, "__ENT_URL__", s.cfg.BaseURL)))
}
