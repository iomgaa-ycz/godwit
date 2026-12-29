package godwit

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	chatAnswer = `{"model":"served","choices":[{"message":{"content":"hello"},"finish_reason":"stop"}]}`
)

func answerWith(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }
}

func counted(count *atomic.Int64, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		next(w, r)
	}
}

func simpleChat() ChatRequest {
	return ChatRequest{Model: "alias", Messages: []Message{{Role: "user", Content: "hi"}}}
}

func wantFailure(t *testing.T, err, kind error, attempts int) *Error {
	t.Helper()
	var failure *Error
	if !errors.As(err, &failure) || !errors.Is(err, kind) || failure.Attempts != attempts {
		t.Fatalf("got %+v, want %v after %d attempts", err, kind, attempts)
	}
	return failure
}

func wantInvalid(t *testing.T, name string, err error) {
	t.Helper()
	var failure *Error
	if err == nil || errors.As(err, &failure) {
		t.Errorf("%s: got %v, want a plain error", name, err)
	}
}

func TestNewRejectsInvalidOptions(t *testing.T) {
	const address = "http://127.0.0.1:1"
	for _, base := range []string{
		"", "127.0.0.1:1", "ftp://host", "http://", "http://:80", "http://user:pass-word@host", "http://host?pass-word",
		"http://host#pass-word", "http://host/?", "http://host/%zzpass-word", "http://pass-word host",
	} {
		_, err := New(base, Options{})
		wantInvalid(t, base, err)
		if err != nil && strings.Contains(err.Error(), "pass-word") {
			t.Errorf("the error repeats the address: %v", err)
		}
	}
	for name, opts := range map[string]Options{
		"key with a line break": {APIKey: "sk-\nsecret"},
		"key with a space":      {APIKey: "sk secret"},
		"token not ASCII":       {AdminToken: "gwa_sécret"},
		"negative attempts":     {MaxAttempts: -1},
		"negative deadline":     {Deadline: -time.Second},
		"longest deadline":      {Deadline: math.MaxInt64},
		"blank project":         {Project: " \t"},
		"project not UTF-8":     {Project: "a\xff"},
		"policy with a break":   {Policy: "a\nb"},
	} {
		_, err := New(address, opts)
		wantInvalid(t, name, err)
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("the error repeats the key: %v", err)
		}
	}
}

func TestMissingKeysAreInvalidArguments(t *testing.T) {
	client, err := New("http://127.0.0.1:1", Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Chat(t.Context(), simpleChat())
	wantInvalid(t, "chat", err)
	_, err = client.SystemOne(t.Context(), SystemOneRequest{Model: "alias"})
	wantInvalid(t, "systemone", err)
	_, err = client.Admin.Accounts(t.Context())
	wantInvalid(t, "accounts", err)
}

func TestInvalidArgumentsSendNothing(t *testing.T) {
	var requests atomic.Int64
	client := newTestClient(t, counted(&requests, answerWith(chatAnswer)), Options{Project: "default"})
	const broken = "a\xffb"
	negative, zero := -time.Second, time.Duration(0)
	chats := map[string]ChatRequest{
		"empty project":       {Project: Ptr("")},
		"empty policy":        {Policy: Ptr("")},
		"project not UTF-8":   {Project: Ptr(broken)},
		"zero deadline":       {Deadline: &zero},
		"negative deadline":   {Deadline: &negative},
		"stream":              {Extra: map[string]any{"stream": false}},
		"model twice":         {Extra: map[string]any{"model": "other"}},
		"messages twice":      {Extra: map[string]any{"messages": nil}},
		"role twice":          {Messages: []Message{{Role: "user", Extra: map[string]any{"role": "x"}}}},
		"not JSON":            {Extra: map[string]any{"temperature": math.NaN()}},
		"model not UTF-8":     {Model: broken},
		"content not UTF-8":   {Messages: []Message{{Role: "user", Content: broken}}},
		"part not UTF-8":      {Messages: []Message{{Role: "user", Content: []map[string]string{{"text": broken}}}}},
		"extra key not UTF-8": {Extra: map[string]any{broken: 1}},
		"raw JSON not UTF-8":  {Extra: map[string]any{"tools": json.RawMessage(`"` + broken + `"`)}},
	}
	for name, request := range chats {
		_, err := client.Chat(t.Context(), request)
		wantInvalid(t, name, err)
	}
	_, err := client.SystemOne(t.Context(), SystemOneRequest{Model: "alias", State: struct{ Text *string }{Ptr(broken)}})
	wantInvalid(t, "state not UTF-8", err)

	admin, ctx := client.Admin, t.Context()
	calls := map[string]func() error{
		"empty account id":     func() error { _, err := admin.Account(ctx, ""); return err },
		"empty call id":        func() error { _, err := admin.Call(ctx, ""); return err },
		"event id not UTF-8":   func() error { _, err := admin.Event(ctx, broken); return err },
		"filter not UTF-8":     func() error { _, err := admin.Calls(ctx, &CallsParams{Project: Ptr(broken)}); return err },
		"empty token id":       func() error { _, err := admin.RevokeMyToken(ctx, ""); return err },
		"empty account":        func() error { _, err := admin.Restore(ctx, ""); return err },
		"account not UTF-8":    func() error { _, err := admin.ClearCooldown(ctx, broken); return err },
		"no definition":        func() error { _, err := admin.CreateAccount(ctx, CreateAccountRequest{Account: "a"}); return err },
		"no patch":             func() error { _, err := admin.UpdateAccount(ctx, UpdateAccountRequest{Account: "a"}); return err },
		"empty session":        func() error { _, err := admin.CodexLoginStatus(ctx, ""); return err },
		"zero interval":        func() error { _, err := admin.CodexLoginWait(ctx, "s", 0); return err },
		"empty model name":     func() error { return startLogin(ctx, admin, CodexLoginModel{}) },
		"model name not UTF-8": func() error { return startLogin(ctx, admin, CodexLoginModel{Name: broken}) },
	}
	for name, call := range calls {
		wantInvalid(t, name, call())
	}
	if requests.Load() != 0 {
		t.Fatalf("%d requests were sent", requests.Load())
	}
}

func startLogin(ctx context.Context, admin *Admin, model CodexLoginModel) error {
	_, err := admin.CodexLoginStart(ctx, CodexLoginRequest{Account: "a", Models: []CodexLoginModel{model}})
	return err
}

func TestSeconds(t *testing.T) {
	for _, seconds := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 0, -1, 0.9e-9, 9223372036.9, 1e300} {
		if got, err := Seconds(seconds); err == nil {
			t.Errorf("Seconds(%v) = %v", seconds, got)
		}
	}
	for seconds, want := range map[float64]time.Duration{1e-9: 1, 0.29: 290 * time.Millisecond, 1.5: 1500 * time.Millisecond} {
		if got, err := Seconds(seconds); err != nil || got != want {
			t.Errorf("Seconds(%v) = %v, %v", seconds, got, err)
		}
	}
}

func TestGzipAnswers(t *testing.T) {
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	_, _ = io.WriteString(writer, chatAnswer)
	_ = writer.Close()
	whole := packed.Bytes()
	for name, body := range map[string][]byte{"whole": whole, "cut": whole[:len(whole)-12], "not gzip": []byte(chatAnswer)} {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int64
			client := newTestClient(t, counted(&requests, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Accept-Encoding") != "gzip" {
					t.Errorf("Accept-Encoding is %q", r.Header.Get("Accept-Encoding"))
				}
				w.Header().Set("Content-Encoding", "gzip")
				_, _ = w.Write(body)
			}), Options{})
			response, err := client.Chat(t.Context(), simpleChat())
			switch {
			case name != "whole":
				wantFailure(t, err, ErrTransport, 1)
			case err != nil || *response.Text != "hello" || string(response.Raw) != chatAnswer:
				t.Errorf("got %+v, %v", response, err)
			}
			if requests.Load() != 1 {
				t.Errorf("%d requests, want 1", requests.Load())
			}
		})
	}
}

func TestRedirectsAreRefused(t *testing.T) {
	var strayed atomic.Int64
	elsewhere := httptest.NewServer(counted(&strayed, answerWith(chatAnswer)))
	defer elsewhere.Close()
	follow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
	for name, test := range map[string]struct {
		location string
		chat     error
		admin    error
	}{
		"other host":  {elsewhere.URL, ErrRequestRejected, ErrAdmin},
		"unparseable": {"http://[::1", ErrTransport, ErrTransport},
		"none":        {"", ErrRequestRejected, ErrAdmin},
	} {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int64
			client := newTestClient(t, counted(&requests, func(w http.ResponseWriter, _ *http.Request) {
				if test.location != "" {
					w.Header().Set("Location", test.location)
				}
				w.WriteHeader(http.StatusTemporaryRedirect)
			}), Options{HTTPClient: follow})
			_, err := client.Chat(t.Context(), simpleChat())
			wantFailure(t, err, test.chat, 1)
			_, err = client.Admin.Accounts(t.Context())
			wantFailure(t, err, test.admin, 1)
			if requests.Load() != 2 {
				t.Errorf("%d requests, want 2", requests.Load())
			}
		})
	}
	if strayed.Load() != 0 {
		t.Fatal("a redirect was followed")
	}
}

func TestCookiesAreNotKept(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if len(r.Cookies()) != 0 {
			t.Error("a cookie was sent")
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "x"})
		_, _ = io.WriteString(w, chatAnswer)
	}, Options{HTTPClient: &http.Client{Jar: jar}})
	for range 2 {
		if _, err := client.Chat(t.Context(), simpleChat()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProxyEnvironmentIsIgnored(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://proxy.invalid:3128")
	t.Setenv("http_proxy", "http://proxy.invalid:3128")
	server := httptest.NewServer(answerWith(chatAnswer))
	defer server.Close()
	for name, opts := range map[string]Options{
		"default": {APIKey: testAPIKey}, "client without transport": {APIKey: testAPIKey, HTTPClient: &http.Client{}},
	} {
		client, err := New("http://gateway.invalid", opts)
		if err != nil {
			t.Fatal(err)
		}
		if client.http.Transport != defaultTransport {
			t.Fatalf("%s: the client does not use its own transport", name)
		}
		transport := defaultTransport.(*http.Transport).Clone()
		dialed := ""
		transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			dialed = address
			return new(net.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
		}
		client.http.Transport = transport
		_, err = client.Chat(t.Context(), simpleChat())
		transport.CloseIdleConnections()
		if err != nil || dialed != "gateway.invalid:80" {
			t.Errorf("%s: dialed %s: %v", name, dialed, err)
		}
	}
}

func hang(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	w.WriteHeader(http.StatusOK)
	_ = http.NewResponseController(w).Flush()
	<-r.Context().Done()
}

func TestReadTimeout(t *testing.T) {
	var requests atomic.Int64
	client := newTestClient(t, counted(&requests, hang), Options{})
	client.timing.adminLimit = 50 * time.Millisecond
	_, err := client.Admin.Accounts(t.Context())
	failure := wantFailure(t, err, ErrTransport, 3)
	if errors.Is(err, context.DeadlineExceeded) || failure.StatusCode != 0 {
		t.Errorf("got %+v", failure)
	}
	_, err = client.Admin.Reload(t.Context())
	wantFailure(t, err, ErrTransport, 1)
	if requests.Load() != 4 {
		t.Errorf("%d requests, want 4", requests.Load())
	}
}

func TestLocalLimitEndsModelCall(t *testing.T) {
	var requests atomic.Int64
	client := newTestClient(t, counted(&requests, hang), Options{Deadline: 30 * time.Millisecond})
	client.timing.localMargin = 30 * time.Millisecond
	_, err := client.Chat(t.Context(), simpleChat())
	wantFailure(t, err, ErrTransport, 1)
	if errors.Is(err, context.DeadlineExceeded) || requests.Load() != 1 {
		t.Errorf("got %v after %d requests", err, requests.Load())
	}
}

func TestLongDeadlineDoesNotOverflow(t *testing.T) {
	client := newTestClient(t, answerWith(chatAnswer), Options{Deadline: 9223372036 * time.Second})
	if _, err := client.Chat(t.Context(), simpleChat()); err != nil {
		t.Fatal(err)
	}
}

func TestContextEndsCall(t *testing.T) {
	refused, err := New("http://127.0.0.1:1", Options{APIKey: testAPIKey, AdminToken: testAdminToken})
	if err != nil {
		t.Fatal(err)
	}
	refused.timing.random = func() float64 { return 30 }
	var requests atomic.Int64
	hanging := newTestClient(t, counted(&requests, hang), Options{})
	hanging.timing.adminLimit = time.Hour
	pending := newTestClient(t, answerWith(`{"session":"s","status":"pending","account":"a"}`), Options{})
	pending.timing.sleep = sleep
	calls := map[string]struct {
		attempts int
		call     func(context.Context) error
	}{
		"chat body":     {1, func(ctx context.Context) error { _, err := hanging.Chat(ctx, simpleChat()); return err }},
		"admin body":    {1, func(ctx context.Context) error { _, err := hanging.Admin.Accounts(ctx); return err }},
		"chat backoff":  {1, func(ctx context.Context) error { _, err := refused.Chat(ctx, simpleChat()); return err }},
		"admin backoff": {1, func(ctx context.Context) error { _, err := refused.Admin.Accounts(ctx); return err }},
		"login wait": {0, func(ctx context.Context) error {
			_, err := pending.Admin.CodexLoginWait(ctx, "s", time.Hour)
			return err
		}},
	}
	for name, test := range calls {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(100*time.Millisecond, cancel)
			err := test.call(ctx)
			wantFailure(t, err, ErrTransport, test.attempts)
			if !errors.Is(err, context.Canceled) {
				t.Errorf("got %v, want context.Canceled", err)
			}
			limited, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer stop()
			err = test.call(limited)
			wantFailure(t, err, ErrTransport, test.attempts)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("got %v, want context.DeadlineExceeded", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	before := requests.Load()
	_, err = hanging.Chat(ctx, simpleChat())
	wantFailure(t, err, ErrTransport, 0)
	if !errors.Is(err, context.Canceled) || requests.Load() != before {
		t.Errorf("got %v", err)
	}
}

func TestConcurrentCalls(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Godwit-Project") != "shared" {
			t.Error("the project is missing")
		}
		_, _ = io.WriteString(w, chatAnswer)
	}, Options{Project: "shared", Deadline: time.Minute})
	var group sync.WaitGroup
	for range 50 {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := client.Chat(t.Context(), simpleChat()); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
}

func TestChatBody(t *testing.T) {
	var sent []byte
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		sent, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, chatAnswer)
	}, Options{})
	_, err := client.Chat(t.Context(), ChatRequest{
		Model: "alias",
		Messages: []Message{
			{Role: "assistant", Extra: map[string]any{"tool_calls": []any{}}},
			{Role: "user", Content: "a < b �"},
		},
		Extra: map[string]any{"seed": int64(9007199254740993)},
	})
	want := `{"messages":[{"role":"assistant","tool_calls":[]},{"content":"a < b ` + "�" + `","role":"user"}],"model":"alias","seed":9007199254740993}`
	if err != nil || string(sent) != want {
		t.Fatalf("sent %s: %v", sent, err)
	}
}

func TestClientFormattingRedactsCredentials(t *testing.T) {
	const (
		apiSecret   = "gwk_demo-format-secret"
		adminSecret = "gwa_demo-format-secret"
	)
	client, err := New("http://127.0.0.1:8317", Options{APIKey: apiSecret, AdminToken: adminSecret})
	if err != nil {
		t.Fatal(err)
	}
	type holder struct {
		c *Client
		a *Admin
	}
	wrapped := holder{c: client, a: client.Admin}
	wrappedAny := any(wrapped)
	var slogBuf, stdLogBuf bytes.Buffer
	slog.New(slog.NewTextHandler(&slogBuf, nil)).Info("start", "client", client, "value", *client, "admin", client.Admin, "adminValue", *client.Admin, "wrapped", wrapped)
	stdLog := log.New(&stdLogBuf, "", 0)
	stdLog.Printf("client=%s admin=%s adminq=%q wrapped=%s", client, client.Admin, client.Admin, wrappedAny)
	outputs := []string{
		fmt.Sprint(client),
		fmt.Sprint(*client),
		fmt.Sprintf("%v", client),
		fmt.Sprintf("%+v", client),
		fmt.Sprintf("%#v", client),
		fmt.Sprintf("%#v", *client),
		fmt.Sprintf("%s", client),
		fmt.Sprintf("%q", client),
		fmt.Sprint(client.Admin),
		fmt.Sprint(*client.Admin),
		fmt.Sprintf("%v", client.Admin),
		fmt.Sprintf("%+v", client.Admin),
		fmt.Sprintf("%#v", client.Admin),
		fmt.Sprintf("%#v", *client.Admin),
		fmt.Sprintf("%s", client.Admin),
		fmt.Sprintf("%q", client.Admin),
		fmt.Sprintf("%v", wrapped),
		fmt.Sprintf("%+v", wrapped),
		fmt.Sprintf("%#v", wrapped),
		fmt.Sprintf("%s", wrappedAny),
		fmt.Sprintf("%q", wrappedAny),
		slogBuf.String(),
		stdLogBuf.String(),
	}
	for _, out := range outputs {
		if strings.Contains(out, apiSecret) || strings.Contains(out, adminSecret) {
			t.Fatalf("credential leaked in formatted output: %s", out)
		}
	}
	for _, out := range []string{
		fmt.Sprint(client),
		fmt.Sprint(*client),
		fmt.Sprintf("%#v", client),
		fmt.Sprint(client.Admin),
		fmt.Sprint(*client.Admin),
		fmt.Sprintf("%#v", client.Admin),
	} {
		if !strings.Contains(out, "http://127.0.0.1:8317") {
			t.Fatalf("base URL missing from formatted client/admin: %s", out)
		}
	}
	var zeroAdmin Admin
	if zeroAdmin.String() != "godwit.Admin()" || zeroAdmin.GoString() != "godwit.Admin{}" {
		t.Fatalf("zero Admin formatting: %q / %q", zeroAdmin.String(), zeroAdmin.GoString())
	}
}

func TestUpstreamRequestIDDeterministicOrder(t *testing.T) {
	headers := http.Header{
		"X-Ms-Client-Request-Id": {"ms-id"},
		"Apim-Request-Id":        {"apim-id"},
		"X-Godwit-Request-Id":    {"godwit-id"},
	}
	for range 30 {
		if got := identity(headers).UpstreamRequestID; got != "apim-id" {
			t.Fatalf("got %q, want apim-id", got)
		}
	}
}
