package sandboxtools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var browserWindowsDir = filepath.Join(BrowserOutputDir, "windows")

type windowRecord struct {
	Session string   `json:"session"`
	PID     int      `json:"pid"`
	Targets []string `json:"targets"`
}

type windowRegistry struct {
	dir     string
	session string
	pid     int
}

func currentSession() string {
	if id := os.Getenv("CLAUDE_CODE_SESSION_ID"); id != "" {
		return id
	}
	return "parent-" + strconv.Itoa(os.Getppid())
}

func newWindowRegistry() *windowRegistry {
	return &windowRegistry{dir: browserWindowsDir, session: currentSession(), pid: os.Getpid()}
}

func (r *windowRegistry) path() string {
	return filepath.Join(r.dir, strconv.Itoa(r.pid)+".json")
}

func (r *windowRegistry) save(targets []string) error {
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(windowRecord{Session: r.session, PID: r.pid, Targets: targets})
	if err != nil {
		return err
	}
	tmp := r.path() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path())
}

func (r *windowRegistry) remove() {
	os.Remove(r.path())
}

func readWindowRecords(dir string) map[string]windowRecord {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	records := map[string]windowRecord{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var rec windowRecord
		if json.Unmarshal(b, &rec) == nil && rec.PID > 0 {
			records[path] = rec
		}
	}
	return records
}

type toolWindows struct {
	mine     map[string]bool
	others   map[string]bool
	contexts []string
}

func browserToolWindows(dir, session string, contexts []string) toolWindows {
	w := toolWindows{mine: map[string]bool{}, others: map[string]bool{}, contexts: contexts}
	for _, rec := range readWindowRecords(dir) {
		if !processAlive(rec.PID) {
			continue
		}
		for _, id := range rec.Targets {
			if rec.Session == session {
				w.mine[id] = true
			} else {
				w.others[id] = true
			}
		}
	}
	return w
}

func (w toolWindows) isMine(p cdpTarget) bool {
	return w.mine[p.TargetID]
}

func (w toolWindows) isTool(p cdpTarget) bool {
	if w.mine[p.TargetID] || w.others[p.TargetID] {
		return true
	}
	for _, id := range w.contexts {
		if id == p.BrowserContextID {
			return true
		}
	}
	return false
}

func abandonedWindows(dir string) (targets []string, files []string) {
	for path, rec := range readWindowRecords(dir) {
		if processAlive(rec.PID) {
			continue
		}
		targets = append(targets, rec.Targets...)
		files = append(files, path)
	}
	return targets, files
}
