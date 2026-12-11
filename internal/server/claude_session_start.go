package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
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

func projectTrustScript(dir string) string {
	return fmt.Sprintf(`root=$(git -C %[1]s rev-parse --show-toplevel 2>/dev/null || printf %%s %[1]s)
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
`, dir)
}

func sessionStartScript(sid, cwd, model, prompt string, placeholder []byte) string {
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
printf %%s '%[8]s' | base64 -d > "$state/%[1]s.starting" || exit 1
%[7]scat > "$state/%[1]s.sh" <<'SH'
state="$HOME/.cache/bat/sessions"
prompt=$(cat "$state/%[1]s.prompt")
rm -f "$state/%[1]s.prompt" "$state/%[1]s.sh"
(sleep 90; rm -f "$state/%[1]s.starting") &
exec claude %[6]s--session-id %[1]s "$prompt"
SH
[ -f "$state/%[1]s.sh" ] || exit 1
setsid -f tmux new-session -d -s bat-%[5]s -x 160 -y 48 -c %[2]s "bash -l $state/%[1]s.sh" </dev/null >/dev/null 2>&1`, sid, dir, encoded, exitFolderMissing, sid[:8], modelFlag, projectTrustScript(dir), base64.StdEncoding.EncodeToString(placeholder))
}

func (s *Server) handleStartSession(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	if !requireRunning(w, rec.Sandbox) {
		return
	}
	var req api.NewSession
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	session, err := s.startClaudeSession(r.Context(), rec, req)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, session)
}

func (s *Server) startClaudeSession(ctx context.Context, rec store.SandboxRecord, req api.NewSession) (api.ClaudeSession, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return api.ClaudeSession{}, failWith(http.StatusBadRequest, "write what Claude should do")
	}
	if len(prompt) > sessionPromptLimit {
		return api.ClaudeSession{}, failWith(http.StatusBadRequest, "prompt is too long")
	}
	cwd, err := sessionFolder(req.Cwd)
	if err != nil {
		return api.ClaudeSession{}, failWith(http.StatusBadRequest, err.Error())
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = s.defaultSessionModel(ctx, rec.UserID)
	}
	if !validModel(model) {
		return api.ClaudeSession{}, failWith(http.StatusBadRequest, "invalid model")
	}
	now := time.Now().UTC()
	session := api.ClaudeSession{
		ID:          newSessionID(),
		SandboxID:   rec.ID,
		SandboxName: rec.Name,
		Cwd:         cwd,
		FirstPrompt: preview(prompt),
		Model:       model,
		StartedAt:   now,
		UpdatedAt:   now,
		Running:     true,
		Working:     true,
		Starting:    true,
	}
	if req.Parent != nil {
		parent, err := s.recordSessionParent(ctx, rec, session.ID, *req.Parent)
		if err != nil {
			return api.ClaudeSession{}, err
		}
		session.ParentSandboxID, session.ParentID = parent.SandboxID, parent.SessionID
	}
	placeholder, _ := json.Marshal(session)
	ctx, cancel := context.WithTimeout(ctx, sessionStartTimeout)
	defer cancel()
	code, err := s.runInSandbox(ctx, rec.ID, sessionStartScript(session.ID, cwd, model, prompt, placeholder), io.Discard)
	if code == exitFolderMissing {
		return api.ClaudeSession{}, failWith(http.StatusBadRequest, fmt.Sprintf("folder %s does not exist in %s", cwd, rec.Name))
	}
	if err != nil {
		return api.ClaudeSession{}, failWith(http.StatusBadGateway, err.Error())
	}
	s.sessionsChanged(rec.ID)
	return session, nil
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
	out, err := s.sandboxOutput(ctx, rec.ID, sessionFoldersScript, 1<<20)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			folders.Folders = append(folders.Folders, sandboxHome+"/"+line)
		}
	}
	writeJSON(w, http.StatusOK, folders)
}

const (
	exitSessionMissing = 4
	exitSessionRunning = 6
)

func sessionResumeScript(sid, prompt string) string {
	return fmt.Sprintf(`state="$HOME/.cache/bat/sessions"
f=$(ls -- "$HOME"/.claude/projects/*/%[1]s.jsonl 2>/dev/null | head -n 1)
[ -n "$f" ] || exit %[2]d
for p in "$HOME"/.claude/sessions/*.json; do
  [ -f "$p" ] || continue
  [ -d "/proc/$(basename "$p" .json)" ] || continue
  grep -q '"sessionId":"%[1]s"' -- "$p" && exit %[3]d
done
mkdir -p "$state" || exit 1
dir=$(python3 - "$f" "$state/%[1]s.options" <<'PY'
import json, re, sys
cwd = mode = model = ""
safe = re.compile(r"^[A-Za-z0-9.\[\]-]+$")
with open(sys.argv[1], errors="replace") as fh:
    for raw in fh:
        if '"type":"api-request' in raw[:200]:
            continue
        if cwd and '"permission-mode"' not in raw and '"model":"claude-' not in raw:
            continue
        try:
            line = json.loads(raw)
        except ValueError:
            continue
        cwd = cwd or line.get("cwd") or ""
        if line.get("type") == "permission-mode" and safe.match(line.get("permissionMode") or ""):
            mode = line["permissionMode"]
        if line.get("type") == "assistant" and not line.get("isSidechain"):
            candidate = line.get("message", {}).get("model") or ""
            if candidate.startswith("claude-") and safe.match(candidate):
                model = candidate
options = []
if mode:
    options += ["--permission-mode", mode]
if model:
    options += ["--model", model]
with open(sys.argv[2], "w") as out:
    out.write(" ".join(options))
print(cwd)
PY
)
[ -d "$dir" ] || dir="$HOME"
rm -f "$HOME/%[7]s/%[1]s"
printf %%s '%[6]s' | base64 -d > "$state/%[1]s.prompt" || exit 1
touch "$state/%[1]s.starting" || exit 1
%[4]s
cat > "$state/%[1]s.sh" <<'SH'
state="$HOME/.cache/bat/sessions"
rm -f "$state/%[1]s.sh"
(sleep 90; rm -f "$state/%[1]s.starting") &
prompt=$(cat "$state/%[1]s.prompt")
options=$(cat "$state/%[1]s.options" 2>/dev/null)
rm -f "$state/%[1]s.prompt" "$state/%[1]s.options"
[ -n "$prompt" ] && exec claude --resume %[1]s $options "$prompt"
exec claude --resume %[1]s $options
SH
[ -f "$state/%[1]s.sh" ] || exit 1
setsid -f tmux new-session -d -s bat-%[5]s -x 160 -y 48 -c "$dir" "bash -l $state/%[1]s.sh" </dev/null >/dev/null 2>&1`, sid, exitSessionMissing, exitSessionRunning, projectTrustScript(`"$dir"`), sid[:8], base64.StdEncoding.EncodeToString([]byte(prompt)), archivedSessionsDir)
}

func (s *Server) handleResumeSession(w http.ResponseWriter, r *http.Request) {
	rec, sid, ok := s.sessionTarget(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionStartTimeout)
	defer cancel()
	s.resumeSession(ctx, w, rec.ID, sid, "")
}

func (s *Server) resumeSession(ctx context.Context, w http.ResponseWriter, sandboxID, sid, prompt string) {
	code, err := s.runInSandbox(ctx, sandboxID, sessionResumeScript(sid, prompt), io.Discard)
	switch {
	case code == exitSessionMissing:
		writeError(w, http.StatusNotFound, "session transcript not found")
	case code == exitSessionRunning:
		writeError(w, http.StatusConflict, "this session is already running")
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
	case code != 0:
		writeError(w, http.StatusBadGateway, "could not start Claude in the sandbox")
	default:
		s.sessionsChanged(sandboxID)
		w.WriteHeader(http.StatusNoContent)
	}
}
