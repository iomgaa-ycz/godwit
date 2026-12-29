package openaichat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func newRequest(t *testing.T, target, body string, h map[string]string) *http.Request {
	t.Helper()
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, target, strings.NewReader(body))
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return r
}

func asReject(t *testing.T, err error) *contract.Reject {
	t.Helper()
	var rej *contract.Reject
	if !errors.As(err, &rej) {
		t.Fatalf("error %v is not a *contract.Reject", err)
	}
	return rej
}

func keysOf(env contract.Envelope) []string {
	var out []string
	for _, k := range env.Keys {
		out = append(out, string(k.Reveal()))
	}
	return out
}

func TestReceiveKeyPlaces(t *testing.T) {
	cases := []struct {
		name   string
		target string
		h      map[string]string
	}{
		{"authorization bearer", Path, map[string]string{"Authorization": "Bearer k-auth"}},
		{"x-api-key", Path, map[string]string{"x-api-key": "k-auth"}},
		{"x-goog-api-key", Path, map[string]string{"x-goog-api-key": "k-auth"}},
		{"url key", Path + "?key=k-auth", nil},
		{"x-godwit-key", Path, map[string]string{contract.HeaderKey: "k-auth"}},
		{"bearer in another case, spaces", Path, map[string]string{"Authorization": "  bearer   k-auth "}},
	}
	in := newIngress(bodyLimit)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, err := in.Receive(context.Background(), newRequest(t, c.target, `{}`, c.h))
			if err != nil {
				t.Fatalf("Receive: %v", err)
			}
			if got := keysOf(env); !reflect.DeepEqual(got, []string{"k-auth"}) {
				t.Errorf("keys %q, want the one sent", got)
			}
			if env.Kind != Kind || string(env.Body) != `{}` {
				t.Errorf("envelope kind %q body %q", env.Kind, env.Body)
			}
			if !env.UpstreamKey.IsZero() {
				t.Error("an upstream key is set without the BYOK flag")
			}
		})
	}
}

func TestReceiveKeyOrder(t *testing.T) {
	cases := []struct {
		name   string
		target string
		h      map[string]string
		want   []string
	}{
		{"all five", Path + "?key=k4", map[string]string{"Authorization": "Bearer k1", "x-api-key": "k2", "x-goog-api-key": "k3", contract.HeaderKey: "k0"}, []string{"k0", "k1", "k2", "k3", "k4"}},
		{"authorization first", Path + "?key=k4", map[string]string{"Authorization": "Bearer k1", "x-api-key": "k2", "x-goog-api-key": "k3"}, []string{"k1", "k2", "k3", "k4"}},
		{"x-api-key before goog and url", Path + "?key=k4", map[string]string{"x-api-key": "k2", "x-goog-api-key": "k3"}, []string{"k2", "k3", "k4"}},
		{"goog before url", Path + "?key=k4", map[string]string{"x-goog-api-key": "k3"}, []string{"k3", "k4"}},
		{"bare bearer passed over", Path, map[string]string{"Authorization": "Bearer ", "x-api-key": "k2"}, []string{"k2"}},
		{"bearer word passed over", Path, map[string]string{"Authorization": "Bearer", "x-api-key": "k2"}, []string{"k2"}},
		{"a repeat left out", Path, map[string]string{"Authorization": "Bearer k1", "x-api-key": "k1"}, []string{"k1"}},
	}
	in := newIngress(bodyLimit)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, err := in.Receive(context.Background(), newRequest(t, c.target, `{}`, c.h))
			if err != nil {
				t.Fatalf("Receive: %v", err)
			}
			if got := keysOf(env); !reflect.DeepEqual(got, c.want) {
				t.Errorf("keys %q, want %q", got, c.want)
			}
		})
	}
}

func TestReceiveNoKey(t *testing.T) {
	env, err := newIngress(bodyLimit).Receive(context.Background(), newRequest(t, Path, `{}`, nil))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if len(env.Keys) != 0 {
		t.Error("a key is set with none sent")
	}
	if env.PeerIP != netip.MustParseAddr("192.0.2.1") {
		t.Errorf("peer %v, want the address of the connection", env.PeerIP)
	}
}

func TestReceiveHeader(t *testing.T) {
	h := map[string]string{
		"Authorization":        "Bearer k-auth",
		"X-Api-Key":            "k-api",
		contract.HeaderKey:     "k-godwit",
		"X-Session-Id":         "s-1",
		"X-Godwit-Project":     "p1",
		"Content-Type":         "application/json",
		"X-Forwarded-User":     "someone",
		"X-Amz-Security-Token": "t-1",
	}
	env, err := newIngress(bodyLimit).Receive(context.Background(), newRequest(t, Path, `{}`, h))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	for _, gone := range []string{"Authorization", "X-Api-Key", contract.HeaderKey, "X-Amz-Security-Token"} {
		if _, has := env.Header[http.CanonicalHeaderKey(gone)]; has {
			t.Errorf("the envelope's header has %s", gone)
		}
	}
	for name, want := range map[string]string{"X-Session-Id": "s-1", contract.HeaderProject: "p1", "Content-Type": "application/json", "X-Forwarded-User": "someone"} {
		if got := env.Header.Get(name); got != want {
			t.Errorf("header %s is %q, want %q", name, got, want)
		}
	}

	r := newRequest(t, Path, `{}`, h)
	env, err = newIngress(bodyLimit).Receive(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	env.Header.Set("X-Session-Id", "changed")
	if r.Header.Get("X-Session-Id") != "s-1" {
		t.Error("the envelope's header is the request's own map")
	}
}

func TestReceiveDirectKey(t *testing.T) {
	in := newIngress(bodyLimit)
	env, err := in.Receive(context.Background(), newRequest(t, Path, `{}`, map[string]string{
		contract.HeaderDirectKey: "true", contract.HeaderKey: "k-godwit", "Authorization": "Bearer up-1",
	}))
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if got := keysOf(env); !reflect.DeepEqual(got, []string{"k-godwit"}) {
		t.Errorf("keys %q, want the Godwit key alone", got)
	}
	if string(env.UpstreamKey.Reveal()) != "up-1" {
		t.Error("the upstream key is not the one in Authorization")
	}
	if got := env.Header.Get(contract.HeaderDirectKey); got != "true" {
		t.Errorf("the flag header is %q in the envelope, want it kept (it is no credential)", got)
	}

	for name, h := range map[string]map[string]string{
		"flag yes":          {contract.HeaderDirectKey: "yes", "Authorization": "Bearer up-1"},
		"flag True":         {contract.HeaderDirectKey: "True", "Authorization": "Bearer up-1"},
		"flag empty":        {contract.HeaderDirectKey: "", "Authorization": "Bearer up-1"},
		"flag with no key":  {contract.HeaderDirectKey: "true", contract.HeaderKey: "k-godwit"},
		"flag, only godwit": {contract.HeaderDirectKey: "true", contract.HeaderKey: "k-godwit", "Authorization": "Bearer k-godwit"},
	} {
		_, err := in.Receive(context.Background(), newRequest(t, Path, `{}`, h))
		if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, rej.Status)
		}
	}
}

func TestReceiveControls(t *testing.T) {
	in := newIngress(bodyLimit)
	_, err := in.Receive(context.Background(), newRequest(t, Path, `{}`, map[string]string{contract.HeaderDeadline: "soon"}))
	if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
		t.Errorf("status %d, want 400", rej.Status)
	}
	_, err = in.Receive(context.Background(), newRequest(t, Path, `{}`, map[string]string{contract.HeaderCacheBypass: "maybe"}))
	if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
		t.Errorf("status %d, want 400", rej.Status)
	}
	env, err := in.Receive(context.Background(), newRequest(t, Path, `{}`, map[string]string{contract.HeaderCacheNamespace: "exp-1"}))
	if err != nil || env.Controls.CacheNamespace != "exp-1" {
		t.Errorf("controls %+v, err %v", env.Controls, err)
	}
}

type unreadBody struct{ t *testing.T }

func (b unreadBody) Read([]byte) (int, error) {
	b.t.Helper()
	b.t.Fatal("Receive read the body of a request that its headers refuse")
	return 0, io.EOF
}

func (unreadBody) Close() error { return nil }

func TestReceiveRefusesBeforeReadingTheBody(t *testing.T) {
	for name, h := range map[string]map[string]string{
		"BYOK flag yes":    {contract.HeaderDirectKey: "yes", "Authorization": "Bearer up-1"},
		"BYOK, no key":     {contract.HeaderDirectKey: "true"},
		"bad control":      {contract.HeaderDeadline: "soon"},
		"bad cache bypass": {contract.HeaderCacheBypass: "maybe"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRequest(t, Path, ``, h)
			r.Body, r.ContentLength = unreadBody{t}, -1
			_, err := newIngress(bodyLimit).Receive(context.Background(), r)
			if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
				t.Errorf("status %d, want 400", rej.Status)
			}
		})
	}
}

func TestReceiveBodyLimit(t *testing.T) {
	in := newIngress(8)
	if _, err := in.Receive(context.Background(), newRequest(t, Path, `12345678`, nil)); err != nil {
		t.Fatalf("a body at the limit: %v", err)
	}
	_, err := in.Receive(context.Background(), newRequest(t, Path, `123456789`, nil))
	if rej := asReject(t, err); rej.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", rej.Status)
	}

	r := newRequest(t, Path, `123456789`, nil)
	r.ContentLength = -1
	_, err = in.Receive(context.Background(), r)
	if rej := asReject(t, err); rej.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", rej.Status)
	}
}

func TestRegisteredAndConfig(t *testing.T) {
	found := false
	for _, m := range contract.Registered() {
		found = found || m.ID == ID
	}
	if !found {
		t.Errorf("%s is not registered", ID)
	}
	for _, ok := range []string{``, `null`, `{}`, ` {} `} {
		if err := checkConfig([]byte(ok)); err != nil {
			t.Errorf("config %q: %v", ok, err)
		}
	}
	for _, bad := range []string{`{"x":1}`, `[]`, `{} {}`, `1`} {
		if err := checkConfig([]byte(bad)); err == nil {
			t.Errorf("config %q taken", bad)
		}
	}
}

func TestReceivePolicyControl(t *testing.T) {
	for _, values := range [][]string{{"experiment"}, {""}, {"  "}, {"experiment", "online"}} {
		r := newRequest(t, Path, `{}`, nil)
		for _, value := range values {
			r.Header.Add(contract.HeaderPolicy, value)
		}
		env, err := newIngress(bodyLimit).Receive(t.Context(), r)
		if len(values) == 1 && values[0] == "experiment" {
			if err != nil || env.Controls.Policy != "experiment" {
				t.Errorf("policy = %q, err %v", env.Controls.Policy, err)
			}
		} else if rej := asReject(t, err); rej.Status != http.StatusBadRequest {
			t.Errorf("policy %q: status %d, want 400", values, rej.Status)
		}
	}
}
