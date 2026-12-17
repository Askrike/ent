package server

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const (
	memoryFileLimit    = 256 << 10
	memoryProjectLimit = 60
	memoryOutputLimit  = 16 << 20
)

var memoryListScript = `emit() {
  [ -f "$3" ] && [ -r "$3" ] || return 0
  printf '\036file\t%s\t%s\t%s\t%s\n' "$1" "$2" "$(stat -c '%Y %s' -- "$3" | tr ' ' '\t')" "$3"
  head -c ` + strconv.Itoa(memoryFileLimit) + ` -- "$3"
}
emit policy "" /etc/claude-code/CLAUDE.md
emit user "" "$HOME/.claude/CLAUDE.md"
folder_of_key() {
  [ -z "$2" ] && { printf '%s' "$1"; return 0; }
  for entry in "$1"/* "$1"/.[!.]*; do
    name=${entry##*/}
    case "$2" in
      "-${name%%[!A-Za-z0-9]*}"*) ;;
      *) continue ;;
    esac
    [ -d "$entry" ] || continue
    name=$(printf '%s' "$name" | tr -c 'A-Za-z0-9' '-')
    case "$2" in
      "-$name"|"-$name"-*) folder_of_key "$entry" "${2#"-$name"}" && return 0 ;;
    esac
  done
  return 1
}
cd "$HOME/.claude/projects" 2>/dev/null || exit 0
ls -td -- */ 2>/dev/null | head -n ` + strconv.Itoa(memoryProjectLimit) + ` | while IFS= read -r d; do
  d=${d%/}
  latest=$(ls -t -- "$d"/*.jsonl 2>/dev/null | head -n 1)
  cwd=""
  active=0
  if [ -n "$latest" ]; then
    cwd=$(grep -m1 -o '"cwd":"[^"]*"' -- "$latest" | cut -d'"' -f4)
    active=$(stat -c %Y -- "$latest")
  fi
  if [ -z "$cwd" ]; then
    cwd=$(folder_of_key "" "$d")
  fi
  printf '\036project\t%s\t%s\t%s\n' "$d" "$active" "$cwd"
  for m in "$PWD/$d"/memory/*.md; do emit auto "$d" "$m"; done
  if [ -n "$cwd" ] && [ -d "$cwd" ]; then
    emit project "$d" "$cwd/CLAUDE.md"
    emit project "$d" "$cwd/.claude/CLAUDE.md"
    emit local "$d" "$cwd/CLAUDE.local.md"
    parent=$(dirname -- "$cwd")
    while [ "$parent" != "/" ]; do
      emit parent "$d" "$parent/CLAUDE.md"
      parent=$(dirname -- "$parent")
    done
  fi
done
true`

func (s *Server) handleListMemories(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	if !requireRunning(w, rec.Sandbox) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionListTimeout)
	defer cancel()
	out, err := s.sandboxOutput(ctx, rec.ID, memoryListScript, memoryOutputLimit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, parseMemoryListing(out))
}

func parseMemoryListing(out string) api.ClaudeMemories {
	result := api.ClaudeMemories{Global: []api.ClaudeMemory{}, Projects: []api.ClaudeMemoryProject{}}
	projects := map[string]*api.ClaudeMemoryProject{}
	var order []string
	for _, record := range strings.Split(out, recordSeparator) {
		header, body, _ := strings.Cut(record, "\n")
		fields := strings.Split(header, "\t")
		switch fields[0] {
		case "project":
			if len(fields) < 4 || projects[fields[1]] != nil {
				continue
			}
			projects[fields[1]] = &api.ClaudeMemoryProject{Key: fields[1], Dir: fields[3], ActiveAt: unixTime(fields[2]), Memories: []api.ClaudeMemory{}}
			order = append(order, fields[1])
		case "file":
			if len(fields) < 6 {
				continue
			}
			memory := memoryFile(api.MemoryScope(fields[1]), fields[5], fields[3], fields[4], body)
			if fields[2] == "" {
				result.Global = append(result.Global, memory)
			} else if project := projects[fields[2]]; project != nil {
				project.Memories = append(project.Memories, memory)
			}
		}
	}
	for _, key := range order {
		project := projects[key]
		if len(project.Memories) == 0 {
			continue
		}
		sortMemories(project.Memories)
		result.Projects = append(result.Projects, *project)
	}
	sort.SliceStable(result.Projects, func(i, j int) bool {
		a, b := result.Projects[i], result.Projects[j]
		if hasAutoMemory(a) != hasAutoMemory(b) {
			return hasAutoMemory(a)
		}
		return a.ActiveAt.After(b.ActiveAt)
	})
	return result
}

func memoryFile(scope api.MemoryScope, path, mtime, size, body string) api.ClaudeMemory {
	bytes, _ := strconv.ParseInt(size, 10, 64)
	memory := api.ClaudeMemory{
		Path:      path,
		Scope:     scope,
		Size:      bytes,
		Truncated: bytes > int64(len(body)),
		UpdatedAt: unixTime(mtime),
	}
	frontmatter, content := splitFrontmatter(strings.ToValidUTF8(body, ""))
	memory.Content = content
	memory.Name = frontmatter["name"]
	memory.Description = frontmatter["description"]
	memory.Type = frontmatter["type"]
	if scope == api.MemoryAuto && memory.Type == "" && strings.HasSuffix(path, "/MEMORY.md") {
		memory.Type = "index"
	}
	return memory
}

func splitFrontmatter(text string) (map[string]string, string) {
	fields := map[string]string{}
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return fields, text
	}
	head, body, ok := strings.Cut(rest, "\n---")
	if !ok {
		return fields, text
	}
	for _, line := range strings.Split(head, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		value = unquoteFrontmatterValue(strings.TrimSpace(value))
		if value != "" {
			fields[strings.TrimSpace(key)] = value
		}
	}
	_, body, _ = strings.Cut(body, "\n")
	return fields, strings.TrimLeft(body, "\n")
}

func unquoteFrontmatterValue(value string) string {
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
		return value[1 : len(value)-1]
	}
	if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
		return strings.ReplaceAll(value[1:len(value)-1], "''", "'")
	}
	return value
}

var memoryScopeOrder = map[api.MemoryScope]int{
	api.MemoryProject: 0,
	api.MemoryLocal:   1,
	api.MemoryParent:  2,
	api.MemoryAuto:    3,
}

func sortMemories(memories []api.ClaudeMemory) {
	sort.SliceStable(memories, func(i, j int) bool {
		a, b := memories[i], memories[j]
		if a.Scope != b.Scope {
			return memoryScopeOrder[a.Scope] < memoryScopeOrder[b.Scope]
		}
		if (a.Type == "index") != (b.Type == "index") {
			return a.Type == "index"
		}
		return a.UpdatedAt.After(b.UpdatedAt)
	})
}

func hasAutoMemory(project api.ClaudeMemoryProject) bool {
	for _, memory := range project.Memories {
		if memory.Scope == api.MemoryAuto {
			return true
		}
	}
	return false
}

func unixTime(field string) time.Time {
	seconds, err := strconv.ParseInt(field, 10, 64)
	if err != nil || seconds <= 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}

var (
	memoryProjectPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
	memoryFilePattern    = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*\.md$`)
)

const memoryMissingExit = 4

func memoryDeleteScript(project, file string) string {
	return `cd "$HOME/.claude/projects/"` + shellQuote(project) + `/memory 2>/dev/null || exit ` + strconv.Itoa(memoryMissingExit) + `
file=` + shellQuote(file) + `
[ -f "$file" ] || exit ` + strconv.Itoa(memoryMissingExit) + `
rm -f -- "$file"
if [ -f MEMORY.md ]; then
  grep -vF -- "]($file)" MEMORY.md > MEMORY.md.ent-tmp
  cat MEMORY.md.ent-tmp > MEMORY.md
  rm -f MEMORY.md.ent-tmp
fi
true`
}

func validMemoryTarget(project, file string) bool {
	return memoryProjectPattern.MatchString(project) && memoryFilePattern.MatchString(file) && file != "MEMORY.md"
}

func (s *Server) handleDeleteMemory(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	var body struct {
		Project string `json:"project"`
		File    string `json:"file"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !validMemoryTarget(body.Project, body.File) {
		writeError(w, http.StatusBadRequest, "only memories Claude saved in ~/.claude/projects/<project>/memory can be deleted, not the MEMORY.md index")
		return
	}
	if !requireRunning(w, rec.Sandbox) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sessionListTimeout)
	defer cancel()
	code, err := s.runInSandbox(ctx, rec.ID, memoryDeleteScript(body.Project, body.File), nil)
	if code == memoryMissingExit {
		writeError(w, http.StatusNotFound, "that memory no longer exists")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
