package server

import (
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const minCompressBytes = 1024

var compressibleTypes = map[string]bool{
	"text/html":                 true,
	"text/css":                  true,
	"text/javascript":           true,
	"text/plain":                true,
	"application/javascript":    true,
	"application/json":          true,
	"application/manifest+json": true,
	"image/svg+xml":             true,
}

var gzipWriters = sync.Pool{New: func() any {
	gz, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
	return gz
}}

func compressWeb(next http.Handler) http.Handler {
	return compressWhen(next, func(r *http.Request) bool { return !isAPIPath(r) }, never)
}

func compressAPI(next http.Handler) http.Handler {
	return compressWhen(next, isAPIPath, isTranscriptStream)
}

func never(*http.Request) bool { return false }

func isTranscriptStream(r *http.Request) bool {
	path := r.URL.Path
	if !strings.HasSuffix(path, "/events") {
		return false
	}
	return strings.HasPrefix(path, "/api/v1/shared/") || strings.HasPrefix(path, "/api/v1/sandboxes/") && strings.Contains(path, "/sessions/")
}

func isAPIPath(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, "/api/")
}

func compressWhen(next http.Handler, applies, eventStream func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !applies(r) || r.Header.Get("Upgrade") != "" || r.Header.Get("Range") != "" {
			next.ServeHTTP(w, r)
			return
		}
		cw := &compressWriter{ResponseWriter: w, gzipAccepted: acceptsGzip(r.Header.Get("Accept-Encoding")), headOnly: r.Method == http.MethodHead, eventStream: eventStream(r)}
		defer cw.close()
		next.ServeHTTP(cw, r)
	})
}

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		if coding != "gzip" && coding != "*" {
			continue
		}
		name, value, found := strings.Cut(strings.ReplaceAll(params, " ", ""), "=")
		if found && strings.EqualFold(name, "q") {
			if q, err := strconv.ParseFloat(value, 64); err == nil && q == 0 {
				continue
			}
		}
		return true
	}
	return false
}

type compressWriter struct {
	http.ResponseWriter
	gzipAccepted bool
	headOnly     bool
	eventStream  bool
	wroteHeader  bool
	gz           *gzip.Writer
}

func (cw *compressWriter) WriteHeader(code int) {
	if cw.wroteHeader {
		cw.ResponseWriter.WriteHeader(code)
		return
	}
	cw.wroteHeader = true
	if cw.shouldCompress(code) {
		h := cw.Header()
		h.Del("Content-Length")
		h.Set("Content-Encoding", "gzip")
		if etag := h.Get("ETag"); etag != "" && !strings.HasPrefix(etag, "W/") {
			h.Set("ETag", "W/"+etag)
		}
		if !cw.headOnly {
			cw.gz = gzipWriters.Get().(*gzip.Writer)
			cw.gz.Reset(cw.ResponseWriter)
		}
	}
	cw.ResponseWriter.WriteHeader(code)
}

func (cw *compressWriter) shouldCompress(code int) bool {
	h := cw.Header()
	if h.Get("Content-Encoding") != "" || h.Get("Content-Range") != "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || !compressibleTypes[mediaType] && !(cw.eventStream && mediaType == "text/event-stream") {
		return false
	}
	h.Add("Vary", "Accept-Encoding")
	if !cw.gzipAccepted || code < http.StatusOK || code == http.StatusNoContent || code == http.StatusNotModified {
		return false
	}
	if length, err := strconv.Atoi(h.Get("Content-Length")); err == nil && length < minCompressBytes {
		return false
	}
	return true
}

func (cw *compressWriter) Write(p []byte) (int, error) {
	if !cw.wroteHeader {
		if cw.Header().Get("Content-Type") == "" {
			cw.Header().Set("Content-Type", http.DetectContentType(p))
		}
		cw.WriteHeader(http.StatusOK)
	}
	if cw.gz != nil {
		return cw.gz.Write(p)
	}
	return cw.ResponseWriter.Write(p)
}

func (cw *compressWriter) Flush() {
	if cw.gz != nil {
		cw.gz.Flush()
	}
	http.NewResponseController(cw.ResponseWriter).Flush()
}

func (cw *compressWriter) Unwrap() http.ResponseWriter {
	return cw.ResponseWriter
}

func (cw *compressWriter) close() {
	if cw.gz == nil {
		return
	}
	cw.gz.Close()
	cw.gz.Reset(io.Discard)
	gzipWriters.Put(cw.gz)
	cw.gz = nil
}
