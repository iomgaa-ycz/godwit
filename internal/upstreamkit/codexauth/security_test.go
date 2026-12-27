package codexauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

func TestRefreshPreservesOmittedTokens(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"access_token":"replacement"}`)
	})
	old, _ := ParseSeed(seedOf(t, "old-access", "old-refresh", testNow))
	got, err := c.refresh(context.Background(), old, "direct", Forced)
	if err != nil || string(got.RefreshToken.Reveal()) != "old-refresh" || string(got.IDToken.Reveal()) != "marked-id-token" || !got.LastRefresh.Equal(testNow) {
		t.Fatal("omitted tokens not preserved")
	}
}

func TestCredentialFailureOutputBoundaries(t *testing.T) {
	var log concurrentBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	seed := seedOf(t, "marked-access-token", "marked-refresh-token", testNow)
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(401)
		_, _ = io.WriteString(w, `{"marked-refresh-token":"marked-access-token","error":{"message":"marked-id-token"}}`)
	})
	s := storeFor(t, t.TempDir(), newState(), c)
	_, refreshErr := s.Get(context.Background(), seed, "account-id", "direct")
	_, seedErr := s.Get(context.Background(), []byte("marked-refresh-token"), "account-id", "direct")
	_, loginErr := c.Start(context.Background(), "direct")
	r, _ := ParseSeed(seed)
	output := fmt.Sprintf("%v %v %v %+v %#v", refreshErr, seedErr, loginErr, r, r) + log.String()
	for _, marker := range []string{"marked-access-token", "marked-refresh-token", "marked-id-token"} {
		if strings.Contains(output, marker) {
			t.Fatalf("credential marker leaked: %s", marker)
		}
	}
	if !strings.Contains(log.String(), `"account_id":"account-id"`) || !strings.Contains(log.String(), `"level":"ERROR"`) {
		t.Fatal("missing safe account diagnostic")
	}
}

func TestMissingAccountIDSerializesNull(t *testing.T) {
	r := Record{AccessToken: secret("access"), RefreshToken: secret("refresh"), IDToken: secret("opaque"), LastRefresh: testNow}
	b, err := r.AuthJSON()
	if err != nil {
		t.Fatal(err)
	}
	var a authJSON
	if json.Unmarshal(b, &a) != nil || a.Tokens.AccountID != nil || !strings.Contains(string(b), `"account_id":null`) {
		t.Fatal("missing account ID is not null")
	}
}
