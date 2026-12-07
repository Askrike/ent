package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
)

const (
	sandboxHome         = "/home/user"
	sessionStartTimeout = 20 * time.Second
	sessionPromptLimit  = 100 << 10
	exitFolderMissing   = 5
)

func newSessionID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func sessionFolder(cwd string) (string, error) {
	cwd = strings.TrimSpace(cwd)
	switch {
	case cwd == "" || cwd == "~":
		return sandboxHome, nil
	case strings.HasPrefix(cwd, "~/"):
		cwd = sandboxHome + cwd[1:]
	case !strings.HasPrefix(cwd, "/"):
		cwd = sandboxHome + "/" + cwd
	}
	cwd = path.Clean(cwd)
	if strings.ContainsAny(cwd, "\x00\n") {
		return "", fmt.Errorf("invalid folder")
	}
	return cwd, nil
}

func sessionStartScript(sid, cwd, model, prompt string) string {
	modelFlag := ""
	if model != "" {
		modelFlag = "--model " + model + " "
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(prompt))
	dir := shellQuote(cwd)
	return fmt.Sprintf(`[ -d %[2]s ] || { echo "folder %[2]s does not exist" >&2; exit %[4]d; }
state="$HOME/.cache/bat/sessions"
mkdir -p "$state" || exit 1
printf %%s '%[3]s' | base64 -d > "$state/%[1]s.prompt" || exit 1
touch "$state/%[1]s.starting" || exit 1
root=$(git -C %[2]s rev-parse --show-toplevel 2>/dev/null || printf %%s %[2]s)
python3 - "$root" <<'PY'
import json, os, sys, tempfile
root = os.path.realpath(sys.argv[1])
path = os.path.expanduser("~/.claude.json")
try:
    with open(path) as f:
        config = json.load(f)
except (OSError, ValueError):
    config = {}
projects = config.setdefault("projects", {})
if not projects.get(root, {}).get("hasTrustDialogAccepted"):
    projects.setdefault(root, {}).update(hasTrustDialogAccepted=True, hasCompletedProjectOnboarding=True)
    fd, tmp = tempfile.mkstemp(dir=os.path.dirname(path))
    with os.fdopen(fd, "w") as f:
        json.dump(config, f, indent=2)
    os.chmod(tmp, 0o600)
    os.replace(tmp, path)
PY
cat > "$state/%[1]s.sh" <<'SH'
state="$HOME/.cache/bat/sessions"
prompt=$(cat "$state/%[1]s.prompt")
rm -f "$state/%[1]s.prompt" "$state/%[1]s.sh"
(sleep 90; rm -f "$state/%[1]s.starting") &
exec claude %[6]s--session-id %[1]s "$prompt"
SH
[ -f "$state/%[1]s.sh" ] || exit 1
setsid -f tmux new-session -d -s bat-%[5]s -x 160 -y 48 -c %[2]s "bash -l $state/%[1]s.sh" </dev/null >/dev/null 2>&1`, sid, dir, encoded, exitFolderMissing, sid[:8], modelFlag)
}

func (s *Server) handleStartSession(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	if rec.State != api.SandboxRunning {
		writeError(w, http.StatusConflict, "sandbox is not running")
		return
	}
	var req api.NewSession
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		writeError(w, http.StatusBadRequest, "write what Claude should do")
		return
	}
	if len(prompt) > sessionPromptLimit {
		writeError(w, http.StatusBadRequest, "prompt is too long")
		return
	}
	cwd, err := sessionFolder(req.Cwd)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = s.defaultSessionModel(r.Context())
	}
	if !validModel(model) {
		writeError(w, http.StatusBadRequest, "invalid model")
		return
	}
	sid := newSessionID()
	ctx, cancel := context.WithTimeout(r.Context(), sessionStartTimeout)
	defer cancel()
	code, err := s.runInSandbox(ctx, rec.ID, sessionStartScript(sid, cwd, model, prompt), io.Discard)
	if code == exitFolderMissing {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("folder %s does not exist in %s", cwd, rec.Name))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	now := time.Now().UTC()
	writeJSON(w, http.StatusCreated, api.ClaudeSession{
		ID:          sid,
		SandboxID:   rec.ID,
		SandboxName: rec.Name,
		Cwd:         cwd,
		FirstPrompt: preview(prompt),
		Model:       model,
		StartedAt:   now,
		UpdatedAt:   now,
		Running:     true,
		Working:     true,
	})
}

const sessionFoldersScript = `cd "$HOME" || exit 0
for d in */ */*/; do
  [ -d "$d/.git" ] && printf '%s\n' "${d%/}"
done 2>/dev/null | head -n 100
true`

func (s *Server) handleSessionFolders(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	folders := api.SessionFolders{Home: sandboxHome, Folders: []string{}}
	if rec.State != api.SandboxRunning {
		writeJSON(w, http.StatusOK, folders)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var out limitedBuffer
	out.limit = 1 << 20
	if _, err := s.runInSandbox(ctx, rec.ID, sessionFoldersScript, &out); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			folders.Folders = append(folders.Folders, sandboxHome+"/"+line)
		}
	}
	writeJSON(w, http.StatusOK, folders)
}
