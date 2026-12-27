package modellist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

const (
	MaxNames   = 4096
	MaxPages   = 20
	PageLimit  = 1000
	PageBytes  = 8 << 20
	CodexBytes = 4 << 20

	FailureProtocol = "model-list"
)

var nonChatWords = []string{
	"embed", "-tts", "image", "audio", "-live", "robotics", "computer-use",
	"deep-research", "transcribe", "realtime", "moderation", "whisper", "dall-e", "sora",
}

var imageWords = []string{
	"imagen", "imagine", "flux", "seedream", "cogview", "stable-diffusion",
	"sdxl", "wanx", "kolors", "hidream", "banana",
}

func ChatModel(name string) bool {
	lower := strings.ToLower(name)
	for _, word := range nonChatWords {
		if strings.Contains(lower, word) {
			return false
		}
	}
	for _, word := range imageWords {
		if strings.Contains(lower, word) {
			return false
		}
	}
	return true
}

func Filter(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if ChatModel(name) {
			out = append(out, name)
		}
	}
	return out
}

func Listed(names []string) []contract.ListedModel {
	out := make([]contract.ListedModel, 0, len(names))
	for _, name := range names {
		out = append(out, contract.ListedModel{Name: name})
	}
	return out
}

type row struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type pageBody struct {
	Data    []row  `json:"data"`
	Models  []row  `json:"models"`
	HasMore bool   `json:"has_more"`
	LastID  string `json:"last_id"`
}

type Page struct {
	Names   []string
	HasMore bool
	LastID  string
	Items   int
}

func ParsePage(b []byte) (Page, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(b, &probe); err != nil {
		return Page{}, fmt.Errorf("decode the model list: %w", err)
	}
	if probe == nil {
		return Page{}, errors.New("the model list answer is not a JSON object")
	}
	_, hasData := probe["data"]
	_, hasModels := probe["models"]
	if !hasData && !hasModels {
		return Page{}, errors.New("the model list answer has neither data nor models")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(probe["data"]), []byte("[")) && !bytes.HasPrefix(bytes.TrimSpace(probe["models"]), []byte("[")) {
		return Page{}, errors.New("the model list answer has no array of models")
	}
	var body pageBody
	if err := json.Unmarshal(b, &body); err != nil {
		return Page{}, fmt.Errorf("decode the model list: %w", err)
	}
	rows := body.Data
	if len(rows) == 0 {
		rows = body.Models
	}
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		name := r.ID
		if name == "" {
			name = r.Name
		}
		if name == "" {
			continue
		}
		names = append(names, name)
	}
	return Page{Names: names, HasMore: body.HasMore, LastID: body.LastID, Items: len(rows)}, nil
}

func ParseCodex(b []byte) ([]string, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(b, &probe); err != nil {
		return nil, fmt.Errorf("decode the model list: %w", err)
	}
	if probe == nil {
		return nil, errors.New("the model list answer is not a JSON object")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(probe["models"]), []byte("[")) {
		return nil, errors.New("the model list answer has no models array")
	}
	var body struct {
		Models []struct {
			Slug       string  `json:"slug"`
			Visibility string  `json:"visibility"`
			Priority   float64 `json:"priority"`
		} `json:"models"`
	}
	if err := json.Unmarshal(b, &body); err != nil {
		return nil, fmt.Errorf("decode the model list: %w", err)
	}
	rows := body.Models
	if len(rows) > MaxNames {
		return nil, fmt.Errorf("the model list has more than %d models", MaxNames)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Priority < rows[j].Priority })
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Slug == "" || r.Visibility == "hide" {
			continue
		}
		names = append(names, r.Slug)
	}
	return names, nil
}

func ReadBody(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read the model list page: %w", err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("the model list page is over %d bytes", limit)
	}
	return b, nil
}

func NoRedirect(c *http.Client) *http.Client {
	out := *c
	out.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &out
}

func PageURL(base string, after string) string {
	if after == "" {
		return base
	}
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	q.Set("after_id", after)
	q.Set("limit", fmt.Sprint(PageLimit))
	u.RawQuery = q.Encode()
	return u.String()
}

type Next func(ctx context.Context, after string) (*http.Response, error)

func Collect(ctx context.Context, maxBytes int64, keys []contract.Credential, next Next) ([]string, error) {
	var names []string
	items := 0
	after := ""
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("list models: %w", err)
		}
		res, err := next(ctx, after) //nolint:bodyclose
		if err != nil {
			return nil, err
		}
		var pageProxies []*url.URL
		if res.Request != nil {
			pageProxies = httpsend.Proxies(res.Request)
		}
		body, readErr := ReadBody(res.Body, maxBytes)
		httpsend.CloseBody("modellist", res.Body)
		if res.StatusCode != http.StatusOK {
			f := &contract.Failure{
				Category: contract.Transient,
				Status:   res.StatusCode,
				Message:  fmt.Sprintf("listing models returned HTTP status %d", res.StatusCode),
				Raw:      httpsend.ErrorBody(body),
				Protocol: FailureProtocol,
			}
			httpsend.RedactFailureAll(f, keys, pageProxies...)
			return nil, f
		}
		if readErr != nil {
			if cerr := ctx.Err(); cerr != nil {
				return nil, fmt.Errorf("list models: %w", cerr)
			}
			return nil, fmt.Errorf("list models: %w", httpsend.RedactErrAll(readErr, keys, pageProxies...))
		}
		p, err := ParsePage(body)
		if err != nil {
			return nil, fmt.Errorf("list models: %w", httpsend.RedactErrAll(err, keys, pageProxies...))
		}
		items += p.Items
		names = append(names, p.Names...)
		if items > MaxNames {
			return nil, fmt.Errorf("the model list has more than %d models", MaxNames)
		}
		if !p.HasMore {
			return names, nil
		}
		if page >= MaxPages {
			return nil, fmt.Errorf("the model list has more than %d pages", MaxPages)
		}
		if p.LastID == "" || p.LastID == after {
			return nil, errors.New("the model list has more pages but gives no new position to continue from")
		}
		after = p.LastID
	}
}
