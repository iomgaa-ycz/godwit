package admin

import (
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

const maxPeers = 4096

type attempt struct {
	failures          int
	bannedUntil, last time.Time
}

type Handler struct {
	digest            [sha256.Size]byte
	remote            bool
	writes            WriteConfig
	logins            loginManager
	writeMu           sync.Mutex
	backend           Backend
	calls             CallsConfig
	routes            *routeTable
	readFile          func(string) ([]byte, error)
	manual            Restorer
	watcher           Reloader
	reads             ReadConfig
	guard             *hook.Guard
	log               *slog.Logger
	now               func() time.Time
	mu                sync.Mutex
	peers             map[string]*attempt
	loopback          attempt
	summaryAt, fullAt time.Time
	summaryCount      uint64
	full              bool
	sessions          sessionTable
	page              http.Handler
	proxies           []netip.Prefix
	stop              chan struct{}
	done              chan struct{}
	closeOnce         sync.Once
}

func New(secret string, remote bool, backend Backend, manual Restorer, watcher Reloader, g *hook.Guard, log *slog.Logger, options ...Option) *Handler {
	h := &Handler{digest: sha256.Sum256([]byte(secret)), remote: remote, backend: backend, routes: defaultTable, readFile: readAccountFile, manual: manual, watcher: watcher, guard: g, log: log, now: time.Now, peers: make(map[string]*attempt), stop: make(chan struct{}), done: make(chan struct{})}
	h.logins.sessions = make(map[string]*loginSession)
	h.logins.active = make(map[string]*loginSession)
	h.sessions.entries = make(map[string]time.Time)
	h.calls.Location = time.Local
	for _, o := range options {
		o.apply(h)
	}
	go func() {
		defer close(h.done)
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		loginTick := time.NewTicker(time.Minute)
		defer loginTick.Stop()
		for {
			select {
			case <-h.stop:
				return
			case <-tick.C:
				h.cleanup(h.now())
			case <-loginTick.C:
				now := h.now()
				h.cleanupLogins(now)
				h.sessions.sweep(now)
			}
		}
	}()
	return h
}

func (h *Handler) Close() { h.closeOnce.Do(func() { h.StopLogins(); close(h.stop) }); <-h.done }

func (h *Handler) cleanup(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for key, a := range h.peers {
		if now.Sub(a.last) > 2*time.Hour && !now.Before(a.bannedUntil) {
			delete(h.peers, key)
		}
	}
	if len(h.peers) < maxPeers {
		h.full = false
	}
}

func present(headers http.Header, names ...string) bool {
	for key := range headers {
		for _, name := range names {
			if strings.EqualFold(key, name) {
				return true
			}
		}
	}
	return false
}

func localHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else {
		if strings.HasPrefix(host, "[") {
			if !strings.HasSuffix(host, "]") {
				return false
			}
			ip, err := netip.ParseAddr(host[1 : len(host)-1])
			return err == nil && ip == netip.IPv6Loopback()
		}
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && (ip.Is4() && ip.IsLoopback() || ip == netip.IPv6Loopback())
}

func peer(remote string) (ip netip.Addr, key string) {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return netip.Addr{}, "invalid"
	}
	ip, err = netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, "invalid"
	}
	ip = ip.Unmap()
	if ip.IsLoopback() {
		return ip, "loopback"
	}
	if ip.Is6() {
		return ip, netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip, ip.String()
}

func (h *Handler) count(reason string) { h.guard.Count(hook.Key{Slot: "admin", Event: reason}) }

func (h *Handler) quiet(reason string, now time.Time) {
	h.count(reason)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.summaryCount++
	if h.summaryAt.IsZero() || now.Sub(h.summaryAt) >= 10*time.Minute {
		h.log.Debug("management requests rejected", "count", h.summaryCount)
		h.summaryAt = now
		h.summaryCount = 0
	}
}

type access struct {
	ip     netip.Addr
	key    string
	now    time.Time
	secure bool
}

func (h *Handler) refuse(w http.ResponseWriter, now time.Time, status int, code string) bool {
	h.quiet(code, now)
	writeError(w, status, code)
	return false
}

func (h *Handler) blocked(key string, now time.Time) (*attempt, bool) {
	a := h.peers[key]
	if key == "loopback" {
		a = &h.loopback
	}
	if a != nil && !a.bannedUntil.IsZero() && !now.Before(a.bannedUntil) {
		a.failures = 0
		a.bannedUntil = time.Time{}
	}
	if a != nil && now.Before(a.bannedUntil) {
		return a, true
	}
	if a == nil && len(h.peers) >= maxPeers {
		if !h.full || now.Sub(h.fullAt) >= 10*time.Minute {
			h.log.Warn("management authentication table is full")
			h.fullAt = now
		}
		h.full = true
		return nil, true
	}
	return a, false
}

func (h *Handler) admit(w http.ResponseWriter, r *http.Request, api bool) (access, bool) {
	a := access{now: h.now()}
	if !h.remote && !localHost(r.Host) {
		return a, h.refuse(w, a.now, 403, "cross_origin")
	}
	a.ip, a.key = peer(r.RemoteAddr)
	if !h.remote && (!a.ip.IsValid() || !a.ip.IsLoopback() || present(r.Header, "Forwarded", "X-Forwarded-For", "X-Real-IP", "CF-Connecting-IP", "True-Client-IP", "Tailscale-User-Login")) {
		return a, h.refuse(w, a.now, 403, "remote_disabled")
	}
	h.mu.Lock()
	_, banned := h.blocked(a.key, a.now)
	h.mu.Unlock()
	if banned {
		return a, h.refuse(w, a.now, 403, "banned")
	}
	a.secure = h.secure(r, a.ip)
	if h.remote && !a.secure && needsTransport(r.URL.Path, r, api) {
		return a, h.refuse(w, a.now, 403, "insecure_transport")
	}
	if api && hasBrowserHeaders(r.Header) && !sameOrigin(r, a.secure) {
		return a, h.refuse(w, a.now, 403, "cross_origin")
	}
	return a, true
}

func (h *Handler) verify(w http.ResponseWriter, a access, secret string) bool {
	supplied := sha256.Sum256([]byte(secret))
	match := subtle.ConstantTimeCompare(supplied[:], h.digest[:]) == 1
	h.mu.Lock()
	at, banned := h.blocked(a.key, a.now)
	if banned {
		h.mu.Unlock()
		return h.refuse(w, a.now, 403, "banned")
	}
	if !match {
		if at == nil {
			at = &attempt{}
			h.peers[a.key] = at
			if len(h.peers) == maxPeers && !h.full {
				h.full = true
				h.fullAt = a.now
				h.log.Warn("management authentication table is full")
			}
		}
		at.failures++
		at.last = a.now
		h.count("invalid_secret")
		h.log.Warn("management key rejected", "peer", a.ip.String(), "reason", "unauthorized")
		if at.failures >= 5 {
			at.bannedUntil = a.now.Add(30 * time.Minute)
			h.count("ban_started")
			h.log.Warn("management peer banned", "peer", a.ip.String())
		}
		h.mu.Unlock()
		writeError(w, 401, "unauthorized")
		return false
	}
	if at != nil {
		at.failures = 0
		at.bannedUntil = time.Time{}
	}
	h.mu.Unlock()
	return true
}

func (h *Handler) credentials(w http.ResponseWriter, r *http.Request, a access) bool {
	if hasBrowserHeaders(r.Header) {
		tokens, _ := sessionCookies(r)
		if len(tokens) == 0 || !h.sessions.renew(tokens[0], a.now) {
			return h.refuse(w, a.now, 401, "unauthorized")
		}
		http.SetCookie(w, newSessionCookie(tokens[0], a.secure))
		return true
	}
	secret := r.Header.Get("X-Godwit-Admin-Secret")
	scheme, rest, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if strings.EqualFold(scheme, "Bearer") {
		secret = ""
		if found {
			secret = strings.TrimSpace(rest)
		}
	}
	if secret == "" {
		return h.refuse(w, a.now, 401, "unauthorized")
	}
	return h.verify(w, a, secret)
}
