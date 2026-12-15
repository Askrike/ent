package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/api"
)

const (
	uploadMaxBytes  = 50 << 20
	uploadTimeout   = 2 * time.Minute
	uploadNameLimit = 100
	uploadRoot      = "/home/user/.ent/uploads"
)

var uploadDirPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

var inlineUploadTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func uploadFileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	var b strings.Builder
	dash := false
	for _, r := range name {
		keep := r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_')
		if keep {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	clean := strings.Trim(b.String(), ".-")
	if len(clean) > uploadNameLimit {
		ext := path.Ext(clean)
		if len(ext) > 16 {
			ext = ""
		}
		clean = strings.TrimRight(clean[:uploadNameLimit-len(ext)], ".-") + ext
	}
	if clean == "" {
		return "file"
	}
	return clean
}

func uploadScript(target string) string {
	q := shellQuote(target)
	return fmt.Sprintf("set -e\numask 077\nmkdir -p \"$(dirname %[1]s)\"\ncat > %[1]s\nchmod 600 %[1]s", q)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, uploadMaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("files can be at most %d MB", uploadMaxBytes>>20))
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target := path.Join(uploadRoot, time.Now().UTC().Format("20060102-150405")+"-"+randomHex(3), uploadFileName(r.URL.Query().Get("name")))
	ctx, cancel := context.WithTimeout(r.Context(), uploadTimeout)
	defer cancel()
	conn, err := s.hub.DialSandbox(ctx, rec.ID)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { abandon(conn) })
	defer stop()
	var stderr limitedBuffer
	stderr.limit = 16 << 10
	code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: uploadScript(target), User: "user"}, agentproto.ExecIO{Stdin: bytes.NewReader(body), Stdout: io.Discard, Stderr: &stderr})
	if err == nil && code != 0 {
		err = errors.New(strings.TrimSpace(stderr.String()))
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not save the file in the sandbox: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, api.Upload{Path: target, Size: len(body)})
}

func uploadContentType(name string) (string, bool) {
	kind := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	kind, _, _ = strings.Cut(kind, ";")
	if inlineUploadTypes[kind] {
		return kind, true
	}
	return "application/octet-stream", false
}

func (s *Server) handleGetUpload(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.lookupSandbox(w, r)
	if !ok {
		return
	}
	dir, name := r.PathValue("dir"), r.PathValue("name")
	if !uploadDirPattern.MatchString(dir) || name == "" || uploadFileName(name) != name {
		writeError(w, http.StatusBadRequest, "invalid upload path")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), uploadTimeout)
	defer cancel()
	var out limitedBuffer
	out.limit = uploadMaxBytes
	if _, err := s.runInSandbox(ctx, rec.ID, "cat -- "+shellQuote(path.Join(uploadRoot, dir, name)), &out); err != nil {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	kind, inline := uploadContentType(name)
	w.Header().Set("Content-Type", kind)
	if !inline {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	w.Write(out.Bytes())
}
