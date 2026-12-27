package admin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"time"
)

type BrowserConfig struct {
	Page           http.Handler
	TrustedProxies []netip.Prefix
}

func (h *Handler) ConfigureBrowser(c BrowserConfig) {
	h.page = c.Page
	h.proxies = c.TrustedProxies
}

func (h *Handler) browserRoute(w http.ResponseWriter, r *http.Request, a access) {
	if r.Method != http.MethodPost {
		writeError(w, 405, "method_not_allowed")
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		writeError(w, 400, "bad_request")
		return
	}
	if r.URL.Path == "/admin/v1/sign-in" {
		h.signIn(w, r, a)
		return
	}
	tokens, _ := sessionCookies(r)
	for _, token := range tokens {
		h.sessions.remove(token)
	}
	http.SetCookie(w, newSessionCookie("", a.secure))
	h.count("sign_out")
	writeJSON(w, 200, map[string]string{"result": "signed_out"})
}

func (h *Handler) signIn(w http.ResponseWriter, r *http.Request, a access) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64*1024+1))
	var fields map[string]json.RawMessage
	var secret string
	if err != nil || len(raw) > 64*1024 || !uniqueJSON(raw) || json.Unmarshal(raw, &fields) != nil || len(fields) != 1 || json.Unmarshal(fields["secret"], &secret) != nil || secret == "" {
		writeError(w, 400, "bad_request")
		return
	}
	a.now = h.now()
	if !h.verify(w, a, secret) {
		return
	}
	token, expires, err := h.sessions.create(a.now)
	if err != nil {
		h.log.Error("management session token failed")
		writeError(w, 500, "internal_error")
		return
	}
	http.SetCookie(w, newSessionCookie(token, a.secure))
	h.count("sign_in_succeeded")
	h.log.Info("management operation", "operation", "sign_in", "peer", r.RemoteAddr, "result", "signed_in")
	writeJSON(w, 200, map[string]string{"result": "signed_in", "expires_at": expires.UTC().Format(time.RFC3339)})
}
