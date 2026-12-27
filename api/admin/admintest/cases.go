package admintest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Request struct {
	Method    string              `json:"method"`
	Path      string              `json:"path"`
	Body      json.RawMessage     `json:"body"`
	Secret    bool                `json:"secret"`
	Raw       *string             `json:"raw,omitempty"`
	RawRepeat int                 `json:"raw_repeat,omitempty"`
	Host      string              `json:"host,omitempty"`
	Headers   map[string][]string `json:"headers,omitempty"`
}

type Cookie struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Path     string `json:"path"`
	SameSite string `json:"same_site"`
	MaxAge   int    `json:"max_age"`
	Secure   bool   `json:"secure"`
	HTTPOnly bool   `json:"http_only"`
}

type Case struct {
	ID            string   `json:"id"`
	Fixture       string   `json:"fixture"`
	Request       Request  `json:"request"`
	BrowserOnly   bool     `json:"browser_only,omitempty"`
	ServerRequest *Request `json:"server_request,omitempty"`
	Expect        struct {
		Status  int                 `json:"status"`
		Body    json.RawMessage     `json:"body"`
		Compare []string            `json:"compare"`
		Headers map[string][]string `json:"headers,omitempty"`
		Cookies []Cookie            `json:"cookies,omitempty"`
	} `json:"expect"`
	CLI struct {
		Args  []string          `json:"args"`
		Files map[string]string `json:"files,omitempty"`
		Exit  int               `json:"exit"`
	} `json:"cli"`
}

func Cases() ([]Case, error) {
	root, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("locate management cases: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			return nil, fmt.Errorf("locate management cases: repository root not found")
		}
		root = parent
	}
	dir := filepath.Join(root, "api", "admin", "cases")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read management cases: %w", err)
	}
	var cases []Case
	for _, entry := range entries {
		b, err := os.ReadFile(filepath.Join(dir, entry.Name())) //nolint:gosec
		if err != nil {
			return nil, fmt.Errorf("read management case: %w", err)
		}
		var c Case
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("parse management case %s: %w", entry.Name(), err)
		}
		cases = append(cases, c)
	}
	return cases, nil
}

func Resolve(patterns []string, requestPath string) (string, bool) {
	path, _, _ := strings.Cut(requestPath, "?")
	parts := strings.Split(path, "/")
	best, found := "", false
	var bestShape []bool
	for _, pattern := range patterns {
		segments := strings.Split(pattern, "/")
		if len(segments) != len(parts) {
			continue
		}
		shape := make([]bool, len(segments))
		matched := true
		for i, segment := range segments {
			param := strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}")
			shape[i] = param
			if param && parts[i] == "" || !param && segment != parts[i] {
				matched = false
				break
			}
		}
		if matched && (!found || fewerParameters(shape, bestShape)) {
			best, bestShape, found = pattern, shape, true
		}
	}
	return best, found
}

func fewerParameters(a, b []bool) bool {
	for i := range a {
		if a[i] != b[i] {
			return !a[i]
		}
	}
	return false
}
