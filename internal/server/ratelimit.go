package server

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

type bucketRate struct {
	burst float64
	every time.Duration
}

type bucket struct {
	tokens float64
	seen   time.Time
}

type limiter struct {
	mu      sync.Mutex
	rate    bucketRate
	buckets map[string]*bucket
	maxKeys int
}

func newLimiter(rate bucketRate, maxKeys int) *limiter {
	return &limiter{rate: rate, buckets: map[string]*bucket{}, maxKeys: maxKeys}
}

func (l *limiter) refill(b *bucket, now time.Time) {
	if l.rate.every > 0 {
		b.tokens = min(l.rate.burst, b.tokens+float64(now.Sub(b.seen))/float64(l.rate.every))
	}
	b.seen = now
}

func (l *limiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxKeys {
			l.forgetFull(now)
		}
		b = &bucket{tokens: l.rate.burst, seen: now}
		l.buckets[key] = b
	}
	l.refill(b, now)
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) * float64(l.rate.every))
	}
	b.tokens--
	return true, 0
}

func (l *limiter) forgetFull(now time.Time) {
	for key, b := range l.buckets {
		l.refill(b, now)
		if b.tokens >= l.rate.burst {
			delete(l.buckets, key)
		}
	}
	if len(l.buckets) >= l.maxKeys {
		clear(l.buckets)
	}
}

type gate struct {
	perIP  *limiter
	global *limiter
}

func newGate(perIP, global bucketRate) *gate {
	return &gate{perIP: newLimiter(perIP, 10000), global: newLimiter(global, 1)}
}

func (g *gate) allow(ip string, now time.Time) (bool, time.Duration) {
	if ok, wait := g.perIP.allow(ip, now); !ok {
		return false, wait
	}
	return g.global.allow("", now)
}

type gates struct {
	login    *gate
	device   *gate
	poll     *gate
	link     *gate
	register *gate
	oauth    *gate
	webhooks *limiter
}

func newGates(webhookRate bucketRate) gates {
	return gates{
		login:    newGate(bucketRate{burst: 5, every: 12 * time.Second}, bucketRate{burst: 30, every: time.Second}),
		device:   newGate(bucketRate{burst: 10, every: 30 * time.Second}, bucketRate{burst: 60, every: time.Second}),
		poll:     newGate(bucketRate{burst: 40, every: 500 * time.Millisecond}, bucketRate{burst: 400, every: 10 * time.Millisecond}),
		link:     newGate(bucketRate{burst: 10, every: 6 * time.Second}, bucketRate{burst: 60, every: time.Second}),
		register: newGate(bucketRate{burst: 10, every: 6 * time.Second}, bucketRate{burst: 60, every: time.Second}),
		oauth:    newGate(bucketRate{burst: 60, every: time.Second}, bucketRate{burst: 120, every: 100 * time.Millisecond}),
		webhooks: newLimiter(webhookRate, 100000),
	}
}

const defaultWebhooksPerMinute = 60

func webhookRate(perMinute int) bucketRate {
	if perMinute <= 0 {
		perMinute = defaultWebhooksPerMinute
	}
	return bucketRate{burst: float64(perMinute), every: time.Minute / time.Duration(perMinute)}
}

func tooManyRequests(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(wait.Round(time.Second)/time.Second))))
	writeError(w, http.StatusTooManyRequests, "too many requests; try again in a moment")
}

func (s *Server) limited(g *gate, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := g.allow(s.clientIP(r), time.Now()); !ok {
			tooManyRequests(w, wait)
			return
		}
		next(w, r)
	}
}

func parseTrustedProxies(list []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range list {
		for _, part := range strings.Split(item, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if !strings.Contains(part, "/") {
				addr, err := netip.ParseAddr(part)
				if err != nil {
					return nil, err
				}
				out = append(out, netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()))
				continue
			}
			prefix, err := netip.ParsePrefix(part)
			if err != nil {
				return nil, err
			}
			out = append(out, prefix.Masked())
		}
	}
	return out, nil
}

func (s *Server) trustedProxy(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() {
		return true
	}
	for _, prefix := range s.trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func peerAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) clientIP(r *http.Request) string {
	peer := peerAddr(r)
	addr, err := netip.ParseAddr(peer)
	if err != nil || !s.trustedProxy(addr) {
		return peer
	}
	hops := r.Header.Values("X-Forwarded-For")
	var chain []string
	for _, h := range hops {
		for _, part := range strings.Split(h, ",") {
			if part = strings.TrimSpace(part); part != "" {
				chain = append(chain, part)
			}
		}
	}
	client := peer
	for i := len(chain) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(chain[i])
		if err != nil {
			return client
		}
		client = hop.Unmap().String()
		if !s.trustedProxy(hop) {
			return client
		}
	}
	return client
}
