package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
	"github.com/Askrike/ent/internal/store"
)

const (
	fileLinkTTL      = 7 * 24 * time.Hour
	fileStatTimeout  = 20 * time.Second
	sandboxFileOwner = "user"
)

var fileLinkTokenPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

var (
	errFileMissing    = errors.New("no such file")
	errFileNotRegular = errors.New("not a regular file")
	errFileUnreadable = errors.New("not readable by " + sandboxFileOwner)
)

type sharedFile struct {
	size        int64
	modifiedAt  time.Time
	contentType string
}

func fileStatScript(file string) string {
	return fmt.Sprintf(`f=%s
[ -e "$f" ] || exit 4
[ -f "$f" ] || exit 5
[ -r "$f" ] || exit 6
stat -L -c '%%s %%Y' -- "$f"
file -b -L --mime-type -- "$f" 2>/dev/null || true`, shellQuote(file))
}

func fileReadScript(file string, start, length int64, whole bool) string {
	if whole {
		return "exec cat -- " + shellQuote(file)
	}
	return fmt.Sprintf("tail -c +%d -- %s | head -c %d", start+1, shellQuote(file), length)
}

func textualType(kind string) bool {
	kind, _, _ = strings.Cut(kind, ";")
	return strings.HasPrefix(kind, "text/") || strings.HasSuffix(kind, "json") || strings.HasSuffix(kind, "xml") || strings.HasSuffix(kind, "javascript")
}

func sharedFileType(name, sniffed string) string {
	byExtension := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	if strings.HasPrefix(sniffed, "text/") && !textualType(byExtension) {
		return "text/plain; charset=utf-8"
	}
	if byExtension != "" {
		return byExtension
	}
	if sniffed != "" && sniffed != "inode/x-empty" {
		return sniffed
	}
	return "application/octet-stream"
}

func parseFileStat(out, name string) (sharedFile, error) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	fields := strings.Fields(lines[0])
	if len(fields) != 2 {
		return sharedFile{}, fmt.Errorf("unexpected stat output %q", out)
	}
	size, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return sharedFile{}, err
	}
	modified, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return sharedFile{}, err
	}
	sniffed := ""
	if len(lines) > 1 {
		sniffed = strings.TrimSpace(lines[1])
	}
	return sharedFile{size: size, modifiedAt: time.Unix(modified, 0).UTC(), contentType: sharedFileType(name, sniffed)}, nil
}

func (s *Server) runAsOwner(ctx context.Context, sandboxID, script string, stdout io.Writer) (int, error) {
	conn, err := s.hub.DialSandbox(ctx, sandboxID)
	if err != nil {
		return -1, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { abandon(conn) })
	defer stop()
	return agentproto.RunExec(conn, agentproto.Exec{Shell: script, User: sandboxFileOwner}, agentproto.ExecIO{Stdout: stdout, Stderr: io.Discard})
}

func (s *Server) statSandboxFile(ctx context.Context, sandboxID, file string) (sharedFile, error) {
	ctx, cancel := context.WithTimeout(ctx, fileStatTimeout)
	defer cancel()
	var out limitedBuffer
	out.limit = 4 << 10
	code, err := s.runAsOwner(ctx, sandboxID, fileStatScript(file), &out)
	switch {
	case err != nil:
		return sharedFile{}, err
	case code == 4:
		return sharedFile{}, errFileMissing
	case code == 5:
		return sharedFile{}, errFileNotRegular
	case code == 6:
		return sharedFile{}, errFileUnreadable
	case code != 0:
		return sharedFile{}, fmt.Errorf("exit %d", code)
	}
	return parseFileStat(out.String(), path.Base(file))
}

func (s *Server) fileLinkURL(link store.FileLink) string {
	return s.cfg.BaseURL + "/files/" + link.ID + "/" + url.PathEscape(path.Base(link.Path))
}

func (s *Server) handleMetaFileLink(w http.ResponseWriter, r *http.Request) {
	rec := metaSandbox(r)
	var req api.FileLinkRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	file := path.Clean(req.Path)
	if !path.IsAbs(file) || file == "/" {
		writeError(w, http.StatusBadRequest, "give an absolute path to a file")
		return
	}
	info, err := s.statSandboxFile(r.Context(), rec.ID, file)
	switch {
	case errors.Is(err, errFileMissing):
		writeError(w, http.StatusNotFound, "no such file: "+file)
		return
	case errors.Is(err, errFileNotRegular):
		archive := "/tmp/" + path.Base(file) + ".tar.gz"
		writeError(w, http.StatusBadRequest, file+" is not a regular file. To share a folder, archive it first, then share the archive: tar czf "+shellQuote(archive)+" -C "+shellQuote(path.Dir(file))+" "+shellQuote(path.Base(file))+" && share "+shellQuote(archive))
		return
	case errors.Is(err, errFileUnreadable):
		writeError(w, http.StatusForbidden, file+" is "+errFileUnreadable.Error()+", so the link could not serve it")
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, "could not read the file: "+err.Error())
		return
	}
	now := time.Now().UTC()
	link := store.FileLink{ID: randomHex(16), SandboxID: rec.ID, Path: file, CreatedAt: now, ExpiresAt: now.Add(fileLinkTTL)}
	if err := s.store.PutFileLink(r.Context(), link); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, s.fileLinkView(link, rec, api.FileReady, info))
}

func (s *Server) fileLinkView(link store.FileLink, rec store.SandboxRecord, state api.FileLinkState, info sharedFile) api.FileLink {
	view := api.FileLink{
		URL:         s.fileLinkURL(link),
		Name:        path.Base(link.Path),
		State:       state,
		ExpiresAt:   link.ExpiresAt,
		SandboxName: rec.Name,
	}
	if state == api.FileReady {
		modified := info.modifiedAt
		view.Size = info.size
		view.ContentType = info.contentType
		view.ModifiedAt = &modified
	}
	return view
}

type fileLinkProblem struct {
	status  int
	message string
}

func (s *Server) openFileLink(ctx context.Context, token string) (store.FileLink, store.SandboxRecord, *fileLinkProblem) {
	gone := &fileLinkProblem{http.StatusNotFound, "This link doesn't exist. It may be incomplete, or its sandbox was deleted."}
	if !fileLinkTokenPattern.MatchString(token) {
		return store.FileLink{}, store.SandboxRecord{}, gone
	}
	link, err := s.store.FileLink(ctx, token)
	if errors.Is(err, store.ErrNotFound) {
		return link, store.SandboxRecord{}, gone
	}
	if err != nil {
		return link, store.SandboxRecord{}, &fileLinkProblem{http.StatusInternalServerError, err.Error()}
	}
	if time.Now().After(link.ExpiresAt) {
		return link, store.SandboxRecord{}, &fileLinkProblem{http.StatusGone, "This link expired. Ask Claude in the sandbox for a new one."}
	}
	rec, err := s.store.Sandbox(ctx, link.SandboxID)
	if errors.Is(err, store.ErrNotFound) {
		return link, rec, gone
	}
	if err != nil {
		return link, rec, &fileLinkProblem{http.StatusInternalServerError, err.Error()}
	}
	return link, rec, nil
}

func (s *Server) handleFileLinkInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	link, rec, problem := s.openFileLink(r.Context(), r.PathValue("token"))
	if problem != nil {
		writeError(w, problem.status, problem.message)
		return
	}
	if rec.State != api.SandboxRunning {
		writeJSON(w, http.StatusOK, s.fileLinkView(link, rec, api.FileStopped, sharedFile{}))
		return
	}
	info, err := s.statSandboxFile(r.Context(), rec.ID, link.Path)
	if errors.Is(err, errFileMissing) || errors.Is(err, errFileNotRegular) || errors.Is(err, errFileUnreadable) {
		writeJSON(w, http.StatusOK, s.fileLinkView(link, rec, api.FileMissing, sharedFile{}))
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not reach the sandbox: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.fileLinkView(link, rec, api.FileReady, info))
}

func wantsFilePage(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Dest") == "document" && !r.URL.Query().Has("download")
}

func fileProblem(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	fmt.Fprintln(w, message)
}

func (s *Server) handleFileLinkDownload(w http.ResponseWriter, r *http.Request) {
	if wantsFilePage(r) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		s.web.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	link, rec, problem := s.openFileLink(r.Context(), r.PathValue("token"))
	if problem != nil {
		fileProblem(w, problem.status, problem.message)
		return
	}
	if rec.State != api.SandboxRunning {
		fileProblem(w, http.StatusServiceUnavailable, "The sandbox "+rec.Name+" that holds this file is stopped. Start it from the ent dashboard and try again.")
		return
	}
	info, err := s.statSandboxFile(r.Context(), rec.ID, link.Path)
	if errors.Is(err, errFileMissing) || errors.Is(err, errFileNotRegular) || errors.Is(err, errFileUnreadable) {
		fileProblem(w, http.StatusNotFound, "The file is no longer in the sandbox. It was moved or deleted after the link was made.")
		return
	}
	if err != nil {
		fileProblem(w, http.StatusBadGateway, "Could not reach the sandbox: "+err.Error())
		return
	}
	start, length, partial, satisfiable := parseByteRange(r.Header.Get("Range"), info.size)
	if !satisfiable {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", info.size))
		fileProblem(w, http.StatusRequestedRangeNotSatisfiable, "The requested range is outside the file.")
		return
	}
	header := w.Header()
	header.Set("Content-Type", info.contentType)
	header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(link.Path)}))
	header.Set("Content-Length", strconv.FormatInt(length, 10))
	header.Set("Last-Modified", info.modifiedAt.Format(http.TimeFormat))
	header.Set("Accept-Ranges", "bytes")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	status := http.StatusOK
	if partial {
		header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+length-1, info.size))
		status = http.StatusPartialContent
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead || length == 0 {
		return
	}
	code, err := s.runAsOwner(r.Context(), rec.ID, fileReadScript(link.Path, start, length, !partial), w)
	if (err != nil || code != 0) && r.Context().Err() == nil {
		s.log.Debug("file link download", "sandbox", rec.Name, "code", code, "err", err)
	}
}

func parseByteRange(header string, size int64) (start, length int64, partial, satisfiable bool) {
	spec, ok := strings.CutPrefix(strings.TrimSpace(header), "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return 0, size, false, true
	}
	first, last, ok := strings.Cut(strings.TrimSpace(spec), "-")
	if !ok {
		return 0, size, false, true
	}
	if first == "" {
		suffix, err := strconv.ParseInt(last, 10, 64)
		if err != nil || suffix < 0 {
			return 0, size, false, true
		}
		if suffix == 0 || size == 0 {
			return 0, 0, false, false
		}
		suffix = min(suffix, size)
		return size - suffix, suffix, true, true
	}
	from, err := strconv.ParseInt(first, 10, 64)
	if err != nil || from < 0 {
		return 0, size, false, true
	}
	if from >= size {
		return 0, 0, false, false
	}
	to := size - 1
	if last != "" {
		end, err := strconv.ParseInt(last, 10, 64)
		if err != nil || end < from {
			return 0, size, false, true
		}
		to = min(end, size-1)
	}
	return from, to - from + 1, true, true
}
