package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/acme/autocert"
)

func (s *Server) webHandler() http.Handler {
	if s.cfg.WebUpstream == "" {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			previewError(w, http.StatusServiceUnavailable, "Dashboard not running", "The ent API is up, but no dashboard is configured. Start the server with --web-dir or --web-upstream.")
		})
	}
	target, err := url.Parse(s.cfg.WebUpstream)
	if err != nil {
		panic(err)
	}
	return compressWeb(&httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			w.Header().Set("Retry-After", "3")
			errorPage(w, http.StatusBadGateway, "Dashboard is starting", "The dashboard is restarting after an update. This page reloads by itself in a few seconds.", `<meta http-equiv="refresh" content="3">`)
		},
	})
}

func (s *Server) StartWeb(ctx context.Context) error {
	if s.cfg.WebDir == "" {
		return nil
	}
	dir, err := filepath.Abs(s.cfg.WebDir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "server.ts")); err != nil {
		return fmt.Errorf("web dir %s has no server.ts", dir)
	}
	u, err := url.Parse(s.cfg.WebUpstream)
	if err != nil {
		return err
	}
	apiURL := "http://" + internalAddr
	if !s.cfg.AutoTLS {
		host, port, err := net.SplitHostPort(s.cfg.Addr)
		if err != nil {
			return err
		}
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		apiURL = "http://" + net.JoinHostPort(host, port)
	}
	node := os.Getenv("ENT_NODE")
	if node == "" {
		node = "node"
	}
	go func() {
		for ctx.Err() == nil {
			cmd := exec.CommandContext(ctx, node, "--import", "remix/node-tsx", "server.ts")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(),
				"NODE_ENV=production",
				"PORT="+u.Port(),
				"HOST=127.0.0.1",
				"ENT_API_URL="+apiURL,
				"ENT_PUBLIC_URL="+s.cfg.BaseURL,
			)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			s.log.Info("starting dashboard", "dir", dir, "upstream", s.cfg.WebUpstream)
			err := cmd.Run()
			if ctx.Err() != nil {
				return
			}
			s.log.Warn("dashboard exited, restarting", "err", err)
			time.Sleep(2 * time.Second)
		}
	}()
	return nil
}

func (s *Server) runTLS(ctx context.Context, srv *http.Server) error {
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Email:      s.cfg.ACMEEmail,
		Cache:      autocert.DirCache(s.certDir()),
		HostPolicy: s.allowedTLSHost,
	}
	s.certificates.Store(m)
	httpAddr := s.cfg.ACMEAddr
	if httpAddr == "" {
		httpAddr = ":80"
	}
	redirect := m.HTTPHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := "https://" + strings.Split(r.Host, ":")[0] + r.URL.RequestURI()
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	}))
	httpSrv := &http.Server{Addr: httpAddr, Handler: redirect, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Error("http listener failed", "err", err)
		}
	}()
	srv.TLSConfig = &tls.Config{GetCertificate: m.GetCertificate, NextProtos: []string{"h2", "http/1.1", "acme-tls/1"}}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
		httpSrv.Shutdown(shutdownCtx)
	}()
	s.log.Info("ent server listening with automatic TLS", "addr", srv.Addr, "url", s.cfg.BaseURL)
	err := srv.ListenAndServeTLS("", "")
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) allowedTLSHost(ctx context.Context, host string) error {
	if host == s.base.Hostname() {
		return nil
	}
	if id, port, ok := s.previewTarget(host); ok {
		if s.hasCachedCertificate(host) {
			return nil
		}
		if _, err := s.store.PortAccess(ctx, id, port); err == nil {
			if wait := s.newCertificates.take(host, time.Now()); wait > 0 {
				return errors.New(certificateLimitMessage(wait))
			}
			return nil
		}
	}
	return errors.New("host not allowed: " + host)
}

const previewCertificateWait = 9 * time.Second

func (s *Server) warmPreviewCertificate(id string, port int) {
	m := s.certificates.Load()
	if m == nil {
		return
	}
	host := s.previewHost(id, port)
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		m.GetCertificate(&tls.ClientHelloInfo{
			ServerName:       host,
			SupportedCurves:  []tls.CurveID{tls.CurveP256},
			SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
			CipherSuites:     []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
		})
	}()
	select {
	case <-ready:
	case <-time.After(previewCertificateWait):
	}
}

func (s *Server) certDir() string {
	return filepath.Join(s.cfg.DataDir, "certs")
}

func (s *Server) hasCachedCertificate(host string) bool {
	if strings.ContainsAny(host, `/\`) {
		return false
	}
	_, err := os.Stat(filepath.Join(s.certDir(), host))
	return err == nil
}

func (s *Server) handleTLSAsk(w http.ResponseWriter, r *http.Request) {
	if err := s.allowedTLSHost(r.Context(), r.URL.Query().Get("domain")); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	w.Write([]byte("ok"))
}
