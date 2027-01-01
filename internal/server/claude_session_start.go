package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/Askrike/ent/internal/claudelive"
	"io"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	sandboxHome           = "/home/user"
	sessionStartTimeout   = 20 * time.Second
	sessionPromptLimit    = 100 << 10
	exitFolderMissing     = 5
	exitOutOfMemory       = 7
	sessionStartMinFreeMB = 200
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

const channelFlag = `$(ent-agent channel-flag 2>/dev/null)`

type launchOptions struct {
	model          string
	subagentModel  string
	permissionMode string
	disallowed     []string
	name           string
	engine         string
	claudeToken    string
}

func (o launchOptions) flags() string {
	var out strings.Builder
	if o.model != "" {
		out.WriteString("--model " + o.model + " ")
	}
	if o.permissionMode != "" {
		out.WriteString("--permission-mode " + o.permissionMode + " ")
	}
	if name := sessionDisplayName(o.name); name != "" {
		out.WriteString("--name " + shellQuote(name) + " ")
	}
	for _, tool := range o.disallowed {
		out.WriteString("--disallowedTools " + tool + " ")
	}
	return out.String()
}

func subagentEnv(model string) string {
	if model == "" {
		return ""
	}
	return "CLAUDE_CODE_SUBAGENT_MODEL=" + model + " "
}

func sessionDisplayName(name string) string {
	var out strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" .,:;!?()&+-–—_/#@…", r) {
			out.WriteRune(r)
		} else {
			out.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func sessionStartScript(sid, cwd, prompt string, opts launchOptions, placeholder []byte) string {
	modelFlag := opts.flags()
	encoded := base64.StdEncoding.EncodeToString([]byte(prompt))
	dir := shellQuote(cwd)
	return fmt.Sprintf(`[ -d %[2]s ] || { echo "folder %[2]s does not exist" >&2; exit %[4]d; }
avail=$(awk '/^MemAvailable:/ { print int($2 / 1024) }' /proc/meminfo 2>/dev/null)
[ -z "$avail" ] || [ "$avail" -ge %[11]d ] || exit %[12]d
state="$HOME/.cache/ent/sessions"
mkdir -p "$state" || exit 1
printf %%s '%[3]s' | base64 -d > "$state/%[1]s.prompt" || exit 1
printf %%s '%[8]s' | base64 -d > "$state/%[1]s.starting" || exit 1
%[14]s
%[7]scat > "$state/%[1]s.sh" <<'SH'
state="$HOME/.cache/ent/sessions"
prompt=$(cat "$state/%[1]s.prompt")
rm -f "$state/%[1]s.prompt" "$state/%[1]s.sh"
%[15]s
%[13]s
%[10]s
SH
[ -f "$state/%[1]s.sh" ] || exit 1
setsid -f tmux new-session -d -s ent-%[5]s -x 160 -y 48 -c %[2]s "bash -l $state/%[1]s.sh" \; set-option -s escape-time 10 \; set-option -s focus-events on </dev/null >/dev/null 2>&1`, sid, dir, encoded, exitFolderMissing, sid[:8], modelFlag, projectTrustScript(dir), base64.StdEncoding.EncodeToString(placeholder), channelFlag, claudelive.InForeground(fmt.Sprintf(`%sclaude %s--session-id %s "$prompt" %s`, subagentEnv(opts.subagentModel), modelFlag, sid, channelFlag)), sessionStartMinFreeMB, exitOutOfMemory, startupGuardScript(sid), stageClaudeAccount(sid, opts.claudeToken), loadClaudeAccount(sid))
}

func startupGuardScript(sid string) string {
	return fmt.Sprintf(`ent-agent session prepare 2>/dev/null
{ ent-agent session await-start %[1]s 2>/dev/null || { sleep 90; rm -f "$state/%[1]s.starting"; }; } &`, sid)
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
	ctx := r.Context()
	user := principalFrom(ctx).user
	session, m, err := s.launchSession(ctx, rec, sessionLaunch{parent: req.Parent, prompt: req.Prompt, cwd: req.Cwd, opts: launchOptions{model: req.Model, subagentModel: req.SubagentModel, engine: req.Engine}, kind: api.KindPerson, author: cmpOr(user.Login, user.Name, "you"), origin: requestSource(r), claude: req.Claude})
	if err != nil {
		writeFailure(w, err)
		return
	}
	if req.Wait {
		settled := s.awaitMessage(ctx, m.ID, time.Duration(req.TimeoutSeconds)*time.Second)
		session.LastMessage = settled.Reply
		session.Working = !messageSettled(settled.Status)
		if settled.Status == api.MessageAnswered {
			session.Starting = false
		}
	}
	writeJSON(w, http.StatusCreated, session)
}

type sessionLaunch struct {
	parent      *api.ParentRef
	prompt      string
	cwd         string
	opts        launchOptions
	kind        api.MessageKind
	author      string
	runID       string
	origin      string
	originID    string
	originName  string
	messageText string
	claude      string
}

func (s *Server) startClaudeSession(ctx context.Context, rec store.SandboxRecord, req api.NewSession) (api.ClaudeSession, error) {
	user := principalFrom(ctx).user
	session, _, err := s.launchSession(ctx, rec, sessionLaunch{parent: req.Parent, prompt: req.Prompt, cwd: req.Cwd, opts: launchOptions{model: req.Model, subagentModel: req.SubagentModel, engine: req.Engine}, kind: api.KindPerson, author: cmpOr(user.Login, user.Name, "you"), origin: "dashboard", claude: req.Claude})
	return session, err
}

func (s *Server) launchSession(ctx context.Context, rec store.SandboxRecord, l sessionLaunch) (api.ClaudeSession, store.MessageRecord, error) {
	prompt := strings.TrimSpace(l.prompt)
	if prompt == "" {
		return api.ClaudeSession{}, store.MessageRecord{}, failWith(http.StatusBadRequest, "write what Claude should do")
	}
	if len(prompt) > sessionPromptLimit {
		return api.ClaudeSession{}, store.MessageRecord{}, failWith(http.StatusBadRequest, "prompt is too long")
	}
	cwd, err := sessionFolder(l.cwd)
	if err != nil {
		return api.ClaudeSession{}, store.MessageRecord{}, failWith(http.StatusBadRequest, err.Error())
	}
	opts := l.opts
	opts.model = strings.TrimSpace(opts.model)
	if opts.model == "" {
		opts.model = s.defaultSessionModel(ctx, rec.UserID)
	}
	if !validModel(opts.model) {
		return api.ClaudeSession{}, store.MessageRecord{}, failWith(http.StatusBadRequest, "invalid model")
	}
	opts.subagentModel = strings.TrimSpace(opts.subagentModel)
	if opts.subagentModel == "" {
		opts.subagentModel = s.defaultSubagentModel(ctx, rec.UserID)
	}
	if !validModel(opts.subagentModel) {
		return api.ClaudeSession{}, store.MessageRecord{}, failWith(http.StatusBadRequest, "invalid subagent model")
	}
	if opts.permissionMode != "" && !validPermissionMode(opts.permissionMode) {
		return api.ClaudeSession{}, store.MessageRecord{}, failWith(http.StatusBadRequest, "invalid permission mode")
	}
	if !validEngine(opts.engine) {
		return api.ClaudeSession{}, store.MessageRecord{}, failWith(http.StatusBadRequest, "engine must be terminal or acp")
	}
	guest, err := s.chooseSessionClaude(ctx, rec, l.claude)
	if err != nil {
		return api.ClaudeSession{}, store.MessageRecord{}, err
	}
	if guest.token != "" && opts.engine == engineACP {
		return api.ClaudeSession{}, store.MessageRecord{}, failWith(http.StatusBadRequest, "a session on your own Claude account runs in the terminal engine: leave the engine unset, or run it on the owner's account")
	}
	opts.claudeToken = guest.token
	now := time.Now().UTC()
	messageID := newMessageID()
	session := api.ClaudeSession{
		ID:            newSessionID(),
		SandboxID:     rec.ID,
		SandboxName:   rec.Name,
		Cwd:           cwd,
		FirstPrompt:   preview(displayText(prompt)),
		Model:         opts.model,
		SubagentModel: opts.subagentModel,
		StartedAt:     now,
		UpdatedAt:     now,
		Running:       true,
		Working:       true,
		Starting:      true,
	}
	if opts.engine == engineACP {
		session.ID, session.Engine = "", engineACP
		placeholder, _ := json.Marshal(session)
		sid, err := s.startACPSession(ctx, rec.ID, acpStartRequest{Cwd: cwd, Prompt: prompt, MessageID: messageID, Model: opts.model, SubagentModel: opts.subagentModel, PermissionMode: opts.permissionMode, Placeholder: placeholder})
		if err != nil {
			return api.ClaudeSession{}, store.MessageRecord{}, err
		}
		session.ID = sid
	}
	if l.parent != nil {
		parent, err := s.recordSessionParent(ctx, rec, session.ID, *l.parent)
		if err != nil {
			return api.ClaudeSession{}, store.MessageRecord{}, err
		}
		session.ParentSandboxID, session.ParentID = parent.SandboxID, parent.SessionID
	}
	reg, err := s.store.EnsureSession(ctx, store.SessionRecord{ID: newSessionKey(), ClaudeID: session.ID, UserID: rec.UserID, SandboxID: rec.ID, Cwd: cwd, Origin: cmpOr(l.origin, "dashboard"), OriginID: l.originID, OriginName: l.originName, SubagentModel: opts.subagentModel, ClaudeUserID: guest.userID})
	if err != nil {
		return api.ClaudeSession{}, store.MessageRecord{}, err
	}
	session.Key = reg.ID
	if guest.userID != "" {
		session.ClaudeOf = cmpOr(principalFrom(ctx).user.Login, principalFrom(ctx).user.Name)
	}
	if reg.Origin != "" && reg.Origin != "terminal" {
		session.Origin = &api.Origin{Kind: reg.Origin, ID: reg.OriginID, Name: reg.OriginName}
	}
	delivered := now
	m := store.MessageRecord{Message: api.Message{
		ID: messageID, SessionKey: reg.ID, ClaudeID: session.ID, Source: cmpOr(l.origin, "dashboard"), Kind: cmpKind(l.kind), Author: l.author,
		Text: prompt, Mode: api.DeliverQueue, RunID: l.runID, Status: api.MessageDelivered, Route: "argument", CreatedAt: now, DeliveredAt: &delivered,
	}, UserID: rec.UserID}
	if opts.engine == engineACP {
		m.Route = engineACP
	} else if err := s.runSessionStart(ctx, rec, session, cwd, prompt, opts); err != nil {
		return api.ClaudeSession{}, store.MessageRecord{}, err
	}
	if l.runID != "" {
		id, err := s.store.InsertMessageForRun(ctx, l.runID, m)
		if err != nil {
			return session, m, err
		}
		m.ID = id
	} else if _, _, err := s.store.InsertMessage(ctx, m); err != nil {
		return session, m, err
	}
	s.store.SetSessionTurn(ctx, reg.ID, "", string(m.Kind), m.ID, humanTurnText(m))
	s.publishMessage(ctx, m.ID)
	s.sessionsChanged(rec.ID)
	return session, m, nil
}

func (s *Server) runSessionStart(ctx context.Context, rec store.SandboxRecord, session api.ClaudeSession, cwd, prompt string, opts launchOptions) error {
	placeholder, _ := json.Marshal(session)
	sctx, cancel := context.WithTimeout(ctx, sessionStartTimeout)
	defer cancel()
	code, err := s.runInSandbox(sctx, rec.ID, sessionStartScript(session.ID, cwd, prompt, opts, placeholder), io.Discard)
	if code == exitFolderMissing {
		return failWith(http.StatusBadRequest, fmt.Sprintf("folder %s does not exist in %s", cwd, rec.Name))
	}
	if code == exitOutOfMemory {
		return failWith(http.StatusConflict, fmt.Sprintf("%s is almost out of memory, so Claude would not start; stop some of its sessions or programs first", rec.Name))
	}
	if err != nil {
		return failWith(http.StatusBadGateway, err.Error())
	}
	return nil
}

func cmpKind(k api.MessageKind) api.MessageKind {
	if k == "" {
		return api.KindPerson
	}
	return k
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

func sessionResumeScript(sid, prompt, subagentModel, claudeToken string) string {
	return fmt.Sprintf(`state="$HOME/.cache/ent/sessions"
tmux has-session -t "=ent-%[5]s" 2>/dev/null && exit %[3]d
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
ent-agent acp stop --forget %[1]s >/dev/null 2>&1
printf %%s '%[6]s' | base64 -d > "$state/%[1]s.prompt" || exit 1
touch "$state/%[1]s.starting" || exit 1
%[11]s
%[4]s
cat > "$state/%[1]s.sh" <<'SH'
state="$HOME/.cache/ent/sessions"
rm -f "$state/%[1]s.sh"
%[10]s
prompt=$(cat "$state/%[1]s.prompt")
options=$(cat "$state/%[1]s.options" 2>/dev/null)
rm -f "$state/%[1]s.prompt" "$state/%[1]s.options"
%[12]s
%[9]s
SH
[ -f "$state/%[1]s.sh" ] || exit 1
setsid -f tmux new-session -d -s ent-%[5]s -x 160 -y 48 -c "$dir" "bash -l $state/%[1]s.sh" \; set-option -s escape-time 10 \; set-option -s focus-events on </dev/null >/dev/null 2>&1`, sid, exitSessionMissing, exitSessionRunning, projectTrustScript(`"$dir"`), sid[:8], base64.StdEncoding.EncodeToString([]byte(prompt)), archivedSessionsDir, channelFlag, claudelive.InForeground(fmt.Sprintf(`if [ -n "$prompt" ]; then %[3]sclaude --resume %[1]s $options "$prompt" %[2]s; else %[3]sclaude --resume %[1]s $options %[2]s; fi`, sid, channelFlag, subagentEnv(subagentModel))), startupGuardScript(sid), stageClaudeAccount(sid, claudeToken), loadClaudeAccount(sid))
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
	code, err := s.runInSandbox(ctx, sandboxID, sessionResumeScript(sid, prompt, s.sessionSubagentModel(ctx, sandboxID, sid), s.resumeClaudeToken(ctx, sandboxID, sid)), io.Discard)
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
