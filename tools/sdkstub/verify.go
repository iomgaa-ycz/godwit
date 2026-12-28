package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	deadlineHeader = "X-Godwit-Deadline"
	controlPrefix  = "X-Godwit-"
	bodyTextLimit  = 2048
)

var (
	errorKeys        = []string{"kinds", "status_code", "outcome", "code", "call_id", "body_text", "reason", "retry_after_s"}
	forbiddenHeaders = []string{"Origin", "Sec-Fetch-Site", "Cookie", "Proxy-Authorization"}
)

type observation struct {
	InvalidArgument bool           `json:"invalid_argument"`
	Result          map[string]any `json:"result"`
	Error           map[string]any `json:"error"`
	Attempts        *int           `json:"attempts"`
	SleepsS         []float64      `json:"sleeps_s"`
	Text            string         `json:"text"`
}

type checker struct {
	scenario scenario
	failures []string
}

func (c *checker) failf(format string, values ...any) {
	c.failures = append(c.failures, fmt.Sprintf(format, values...))
}

func (c *checker) equal(what string, got, want any) {
	if !reflect.DeepEqual(got, want) {
		c.failf("%s: got %s, want %s", what, show(got), show(want))
	}
}

func (c *checker) near(what string, got, want []float64) {
	same := len(got) == len(want)
	for index := 0; same && index < len(want); index++ {
		same = math.Abs(got[index]-want[index]) <= 1e-9*max(1, math.Abs(want[index]))
	}
	if !same {
		c.failf("%s: got %v, want %v", what, got, want)
	}
}

func show(value any) string {
	content, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	if len(content) > 300 {
		return string(content[:150]) + "..." + string(content[len(content)-150:])
	}
	return string(content)
}

func (r *run) verify(seen observation) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	check := &checker{scenario: r.scenario, failures: slices.Clone(r.failures)}
	check.requests(r.requests)
	check.outcome(seen)
	check.near("sleeps_s", seen.SleepsS, r.scenario.Expect.SleepsS)
	check.secrets(seen)
	return check.failures
}

func (c *checker) requests(got []received) {
	expect := c.scenario.Expect
	c.equal("number of requests", len(got), expect.Requests)
	if len(got) == 0 || expect.Request == nil {
		return
	}
	c.request(got[0], *expect.Request)
	var deadlines []float64
	for index, request := range got {
		for _, value := range request.header.Values(deadlineHeader) {
			seconds, err := strconv.ParseFloat(value, 64)
			if err != nil {
				c.failf("request %d: %s %q is not a number", index+1, deadlineHeader, value)
			}
			deadlines = append(deadlines, seconds)
		}
		if index > 0 {
			c.sameRequest(index+1, request, got[0])
		}
	}
	c.near(deadlineHeader, deadlines, expect.DeadlinesS)
}

func (c *checker) request(got received, want expectedCall) {
	c.equal("method", got.method, want.Method)
	rawPath, rawQuery, _ := strings.Cut(got.target, "?")
	c.equal("path", rawPath, want.Path)
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		c.failf("query %q: %v", rawQuery, err)
	}
	wanted := url.Values{}
	for name, value := range want.Query {
		wanted.Set(name, value)
	}
	c.equal("query", values, wanted)

	token := c.scenario.Client.APIKey
	if c.scenario.admin() {
		token = c.scenario.Client.AdminToken
	}
	if !slices.Equal(got.header.Values("Authorization"), []string{"Bearer " + token}) {
		c.failf("Authorization is not one Bearer header with the expected token")
	}
	for _, name := range forbiddenHeaders {
		if got.header.Get(name) != "" {
			c.failf("the request carries %s", name)
		}
	}
	controls := map[string]string{}
	for name, values := range got.header {
		if strings.HasPrefix(name, controlPrefix) && name != deadlineHeader {
			controls[name] = strings.Join(values, "|")
		}
	}
	wantControls := map[string]string{}
	maps.Copy(wantControls, want.Headers)
	c.equal("control headers", controls, wantControls)

	if want.Body == nil {
		c.equal("body length", len(got.body), 0)
		return
	}
	c.equal("Content-Type", got.header.Get("Content-Type"), "application/json")
	var body any
	if err := decodeStrict(bytes.NewReader(got.body), &body); err != nil {
		c.failf("body: %v", err)
		return
	}
	c.equal("body", body, want.Body)
}

func (c *checker) sameRequest(number int, got, first received) {
	stable := func(header http.Header) http.Header {
		header = header.Clone()
		header.Del(deadlineHeader)
		return header
	}
	if got.method != first.method || got.target != first.target || !bytes.Equal(got.body, first.body) ||
		!reflect.DeepEqual(stable(got.header), stable(first.header)) {
		c.failf("request %d differs from the first one in more than %s", number, deadlineHeader)
	}
}

func (c *checker) outcome(seen observation) {
	expect := c.scenario.Expect
	c.equal("invalid argument", seen.InvalidArgument, expect.InvalidArgument)
	c.equal("has a result", seen.Result != nil, expect.Result != nil)
	c.equal("has an error", seen.Error != nil, expect.Error != nil)
	switch {
	case expect.Result != nil && seen.Result != nil:
		c.result(seen)
	case expect.Error != nil && seen.Error != nil:
		c.failure(seen)
	case expect.InvalidArgument:
		c.attempts(seen.Attempts, nil)
	}
}

func (c *checker) attempts(got, want *int) {
	if (got == nil) != (want == nil) || got != nil && *got != *want {
		c.failf("attempts: got %s, want %s", show(got), show(want))
	}
}

func (c *checker) result(seen observation) {
	keys := append(slices.Clone(resultKeys[c.scenario.Call.Operation]), "body")
	c.keys("result", seen.Result, keys)
	for _, key := range keys {
		if key != "body" {
			c.equal("result "+key, seen.Result[key], c.scenario.Expect.Result[key])
		}
	}
	var body any
	if err := json.Unmarshal(c.lastBody(), &body); err != nil {
		c.failf("the last server step is not JSON: %v", err)
	}
	c.equal("result body", seen.Result["body"], body)
	want := c.scenario.attempts()
	if c.scenario.admin() {
		c.attempts(seen.Attempts, nil)
		return
	}
	c.attempts(seen.Attempts, &want)
}

func (c *checker) failure(seen observation) {
	want := c.scenario.Expect.Error
	c.keys("error", seen.Error, errorKeys)
	kinds := []any{}
	for kind := want.Kind; kind != ""; kind = parentKinds[kind] {
		kinds = append(kinds, kind)
	}
	c.equal("error kinds", seen.Error["kinds"], kinds)
	status := any(nil)
	if want.StatusCode != nil {
		status = float64(*want.StatusCode)
	}
	c.equal("error status_code", seen.Error["status_code"], status)
	for name, value := range map[string]*string{"outcome": want.Outcome, "code": want.Code, "call_id": want.CallID, "reason": want.Reason} {
		expected := any(nil)
		if value != nil {
			expected = *value
		}
		c.equal("error "+name, seen.Error[name], expected)
	}
	wait, numeric := seen.Error["retry_after_s"].(float64)
	if want.RetryAfterS == nil {
		c.equal("error retry_after_s", seen.Error["retry_after_s"], nil)
	} else if !numeric || wait < want.RetryAfterS.Min || wait > want.RetryAfterS.Max {
		c.failf("error retry_after_s: got %s, want %s", show(seen.Error["retry_after_s"]), show(want.RetryAfterS))
	}
	c.bodyText(seen.Error["body_text"], want)
	attempts := c.scenario.attempts()
	c.attempts(seen.Attempts, &attempts)
}

func (c *checker) bodyText(value any, want *expectedError) {
	got, ok := value.(string)
	if !ok {
		c.failf("error body_text is not text")
		return
	}
	if length := utf8.RuneCountInString(got); length > bodyTextLimit {
		c.failf("error body_text has %d code points", length)
	}
	switch {
	case want.BodyJSON != nil:
		var body any
		if err := json.Unmarshal([]byte(got), &body); err != nil {
			c.failf("error body_text is not JSON: %v", err)
			return
		}
		c.equal("error body_text", body, want.BodyJSON)
	case want.BodyText != nil:
		c.equal("error body_text", got, string(*want.BodyText))
	case want.StatusCode == nil:
		c.equal("error body_text", got, "")
	default:
		c.equal("error body_text", got, string(c.lastBody()))
	}
}

func (c *checker) lastBody() []byte {
	if len(c.scenario.Server) == 0 {
		return nil
	}
	return c.scenario.Server[len(c.scenario.Server)-1].content()
}

func (c *checker) keys(what string, got map[string]any, want []string) {
	names := slices.Sorted(maps.Keys(got))
	wanted := slices.Sorted(slices.Values(want))
	c.equal(what+" fields", names, wanted)
}

func (c *checker) secrets(seen observation) {
	surfaces := []string{seen.Text}
	collect(seen.Error, &surfaces)
	secrets := append([]string{c.scenario.Client.APIKey, c.scenario.Client.AdminToken}, c.scenario.Secrets...)
	for index, secret := range secrets {
		quoted, err := json.Marshal(secret)
		if err != nil {
			c.failf("encode secret %d: %v", index+1, err)
			continue
		}
		for _, form := range []string{secret, strings.Trim(string(quoted), `"`), percentEncode(secret)} {
			if slices.ContainsFunc(surfaces, func(surface string) bool { return strings.Contains(surface, form) }) {
				c.failf("secret %d appears in the error or the logs", index+1)
				break
			}
		}
	}
}

func collect(value any, into *[]string) {
	switch typed := value.(type) {
	case string:
		*into = append(*into, typed)
	case []any:
		for _, item := range typed {
			collect(item, into)
		}
	case map[string]any:
		for _, item := range typed {
			collect(item, into)
		}
	}
}

func percentEncode(value string) string {
	var encoded strings.Builder
	for _, b := range []byte(value) {
		if b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte("-_.~", b) >= 0 {
			encoded.WriteByte(b)
		} else {
			fmt.Fprintf(&encoded, "%%%02X", b)
		}
	}
	return encoded.String()
}
