package server

import (
	"net/http"
	"time"
)

const publicBodyReadTimeout = 20 * time.Second

var publicBodyLimits = map[string]int64{
	"POST /api/v1/auth/login":                   16 << 10,
	"POST /api/v1/auth/logout":                  16 << 10,
	"POST /api/v1/auth/device":                  16 << 10,
	"POST /api/v1/auth/device/poll":             16 << 10,
	"POST /auth/link":                           16 << 10,
	"POST /oauth/register":                      16 << 10,
	"POST /oauth/authorize":                     16 << 10,
	"POST /oauth/token":                         16 << 10,
	"POST /oauth/revoke":                        16 << 10,
	"POST /api/v1/workers/register":             256 << 10,
	"POST /api/v1/integrations/github/manifest": 16 << 10,
	"POST /hooks/r/{token}":                     webhookBodyLimit + 1,
	"POST /api/v1/integrations/github/webhook":  githubEventBodyLimit + 1,
	"POST /hooks/{token}":                       16 << 10,
	"POST /hooks/slack/events":                  1 << 20,
	"POST /hooks/slack/interactive":             1 << 20,
}

func limitPublicBodies(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody && r.Header.Get("Upgrade") == "" {
			if _, pattern := mux.Handler(r); pattern != "" {
				if limit, ok := publicBodyLimits[pattern]; ok {
					http.NewResponseController(w).SetReadDeadline(time.Now().Add(publicBodyReadTimeout))
					r.Body = http.MaxBytesReader(w, r.Body, limit)
				}
			}
		}
		mux.ServeHTTP(w, r)
	})
}
