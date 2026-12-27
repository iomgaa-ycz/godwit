package codex

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

type resetReading struct {
	quota contract.QuotaSignal
	count int
}

func newResetHTTPClient() *http.Client {
	client := httpsend.NewHTTP1SingleAttemptClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

type resetCredit struct {
	id    string
	until time.Time
}

func (a *adapter) resetJSON(ctx context.Context, acct contract.UpstreamAccount, path string, body []byte) ([]byte, error) {
	s := acct.Settings.(settings)
	tok, err := a.tokens.Get(ctx, acct.Credential.Reveal(), acct.ID, acct.Proxy)
	if err != nil {
		return nil, errors.New("codex reset tokens unavailable")
	}
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	for n := 0; n < 2; n++ {
		req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(s.BaseURL, "/codex")+"/wham/"+path, bytes.NewReader(body))
		if err != nil {
			return nil, errors.New("create codex reset request failed")
		}
		sign(req, tok, "", false)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req = httpsend.WithProxy(req, acct.Proxy)
		res, err := a.resetClient.Do(req) //nolint:bodyclose
		if err != nil {
			return nil, errors.New("codex reset connection failed")
		}
		b, readErr := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
		httpsend.CloseBody(ID, res.Body)
		if res.StatusCode == http.StatusUnauthorized && n == 0 {
			tok, err = a.tokens.Recover(ctx, acct.Credential.Reveal(), acct.ID, acct.Proxy, tok.AccessToken)
			if err != nil {
				return nil, errors.New("codex reset token recovery failed")
			}
			continue
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 || readErr != nil || len(b) > 1<<20 {
			return nil, fmt.Errorf("codex reset response failed (status %d)", res.StatusCode)
		}
		return b, nil
	}
	return nil, errors.New("codex reset retry exhausted")
}

func (a *adapter) resetRead(ctx context.Context, acct contract.UpstreamAccount) (resetReading, error) {
	b, err := a.resetJSON(ctx, acct, "usage", nil)
	if err != nil {
		return resetReading{}, err
	}
	q, err := quotaWindowsBody(b, a.resetState().now())
	if err != nil {
		return resetReading{}, errors.New("invalid codex reset usage response")
	}
	var root struct {
		Credits json.RawMessage `json:"rate_limit_reset_credits"`
	}
	var credits struct {
		Count json.RawMessage `json:"available_count"`
	}
	var count int
	if json.Unmarshal(b, &root) == nil && json.Unmarshal(root.Credits, &credits) == nil {
		if json.Unmarshal(credits.Count, &count) != nil || count < 0 {
			count = 0
		}
	}
	return resetReading{q, count}, nil
}

func (a *adapter) resetFirst(ctx context.Context, acct contract.UpstreamAccount) (resetCredit, error) {
	b, err := a.resetJSON(ctx, acct, "rate-limit-reset-credits", nil)
	if err != nil {
		return resetCredit{}, err
	}
	var wire struct {
		Credits []struct {
			ID      string          `json:"id"`
			Status  string          `json:"status"`
			Expires json.RawMessage `json:"expires_at"`
		} `json:"credits"`
	}
	if json.Unmarshal(b, &wire) != nil || bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return resetCredit{}, errors.New("invalid codex reset credits response")
	}
	var first resetCredit
	for _, c := range wire.Credits {
		if c.ID == "" || c.Status != "available" {
			continue
		}
		var value string
		var until time.Time
		if json.Unmarshal(c.Expires, &value) == nil {
			until, _ = time.Parse(time.RFC3339, value)
		}
		if first.id == "" || !until.IsZero() && (first.until.IsZero() || until.Before(first.until)) {
			first = resetCredit{c.ID, until}
		}
	}
	return first, nil
}

func (a *adapter) resetConsume(ctx context.Context, acct contract.UpstreamAccount, why string, credit resetCredit, state *resetState) (out contract.RestoreResult, err error) {
	code, windows := "unknown", 0
	defer func() {
		count := state.attempts.Add(1)
		attrs := []any{"account_id", acct.ID, "reason", why, "code", code, "windows_reset", windows, "count", count}
		if err != nil || !out.Restored {
			slog.WarnContext(ctx, "codex reset not restored", attrs...)
		} else {
			slog.InfoContext(ctx, "codex reset restored", attrs...)
		}
	}()
	if credit.id == "" {
		code = "no_credit"
		return out, nil
	}
	code, windows, err = a.redeemCredit(ctx, acct, credit, state)
	if err != nil {
		return out, err
	}
	if code == "unrecognized" {
		code = "unknown"
	}
	if code != "reset" {
		return out, nil
	}
	out.Restored = true
	state.note(acct.ID, why, windows)
	reading, readErr := a.resetRead(ctx, acct)
	if readErr != nil {
		slog.WarnContext(ctx, "codex reset succeeded but quota reread failed", "account_id", acct.ID, "count", state.rereadFailures.Add(1))
	} else {
		out.Quota = &reading.quota
	}
	return out, nil
}

func (a *adapter) redeemCredit(ctx context.Context, acct contract.UpstreamAccount, credit resetCredit, state *resetState) (string, int, error) {
	code, windows := "unknown", 0
	var uuid [16]byte
	if _, err := rand.Read(uuid[:]); err != nil {
		return code, windows, errors.New("generate codex reset request ID failed")
	}
	uuid[6], uuid[8] = uuid[6]&15|64, uuid[8]&63|128
	id := fmt.Sprintf("%x-%x-%x-%x-%x", uuid[:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:])
	body, _ := json.Marshal(map[string]string{"credit_id": credit.id, "redeem_request_id": id})
	b, err := a.resetJSON(ctx, acct, "rate-limit-reset-credits/consume", body)
	if err != nil {
		return code, windows, err
	}
	var wire struct {
		Code    string          `json:"code"`
		Windows json.RawMessage `json:"windows_reset"`
	}
	if json.Unmarshal(b, &wire) != nil || strings.TrimSpace(wire.Code) == "" {
		return code, windows, errors.New("invalid codex reset consume response")
	}

	code = "unrecognized"
	switch wire.Code {
	case "reset", "nothing_to_reset", "no_credit", "already_redeemed":
		code = wire.Code
	}

	if len(wire.Windows) > 0 && (json.Unmarshal(wire.Windows, &windows) != nil || windows < 0) {
		windows = 0
		slog.WarnContext(ctx, "codex reset window count invalid; using zero", "account_id", acct.ID, "count", state.invalidCounts.Add(1))
	}
	return code, windows, nil
}
