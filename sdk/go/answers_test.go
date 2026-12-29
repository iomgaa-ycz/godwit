package godwit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestAnswersMustHaveTheRequiredFields(t *testing.T) {
	body := ""
	client := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }, Options{})
	seen := map[string]bool{}
	for _, item := range contractCases(t) {
		name := item.operation()
		if item.Expect.Status != http.StatusOK || seen[name] || strings.Contains(string(item.Expect.Body), `"initialized":false`) {
			continue
		}
		seen[name] = true
		args := item.arguments(t)
		send := func(fields map[string]any) (any, error) {
			content, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			body = string(content)
			return invoke(t, client, name, args)
		}
		var fields map[string]any
		if err := json.Unmarshal(item.Expect.Body, &fields); err != nil {
			t.Fatal(err)
		}
		fields["brand_new"] = map[string]any{"a": 1}
		result, err := send(fields)
		if err != nil || !strings.Contains(string(rawAnswer(result)), "brand_new") {
			t.Fatalf("%s: an unknown field is refused or lost: %v", name, err)
		}
		delete(fields, "brand_new")
		for _, field := range reflect.VisibleFields(reflect.TypeOf(result).Elem()) {
			key, optional := jsonName(field)
			value, present := fields[key]
			if key == "-" || optional || !present {
				continue
			}
			delete(fields, key)
			if _, err := send(fields); !errors.Is(err, ErrResponseFormat) {
				t.Errorf("%s without %s: %v", name, key, err)
			}
			if field.Type.Kind() != reflect.Interface {
				fields[key] = []any{true}
				if _, err := send(fields); !errors.Is(err, ErrResponseFormat) {
					t.Errorf("%s with a wrong %s: %v", name, key, err)
				}
			}
			fields[key] = value
		}
	}
	if len(seen) != len(routes) {
		t.Fatalf("%d of %d operations have a success case", len(seen), len(routes))
	}
}

func TestUnknownCallPathStep(t *testing.T) {
	var items []CallPathItem
	const unknown = `{"kind":"detour","reason":"brand_new"}`
	wait := `{"kind":"wait","stage":"brand_new","start":"2026-01-01T00:00:00.000Z","account":null,"duration_ms":null}`
	if err := decodeBody([]byte("["+unknown+","+wait+"]"), &items); err != nil {
		t.Fatal(err)
	}
	if items[0].Kind != "detour" || string(items[0].Raw) != unknown || items[0].Wait != nil {
		t.Errorf("got %+v", items[0])
	}
	if items[1].Wait == nil || items[1].Wait.Stage != "brand_new" || items[1].Skip != nil {
		t.Errorf("got %+v", items[1])
	}
	for _, body := range []string{`[{}]`, `[{"kind":1}]`, `[{"kind":"wait"}]`, `[null]`} {
		if err := decodeBody([]byte(body), &items); err == nil {
			t.Errorf("%s was accepted", body)
		}
	}
}

func TestIntegers(t *testing.T) {
	for body, want := range map[string]int64{"0": 0, "-3": -3, "9223372036854775807": 9223372036854775807, "2.0": 2, "1e3": 1000} {
		var got int64
		if err := decodeBody([]byte(body), &got); err != nil || got != want {
			t.Errorf("%s: got %d, %v", body, got, err)
		}
	}
	for _, body := range []string{"1.5", `"1"`, "true", "null", "9223372036854775808", "1e400"} {
		var got int64
		if err := decodeBody([]byte(body), &got); err == nil {
			t.Errorf("%s was accepted as %d", body, got)
		}
	}
}

func TestAnswerNotUTF8(t *testing.T) {
	client := newTestClient(t, answerWith(strings.Replace(chatAnswer, "hello", "a\xff", 1)), Options{})
	_, err := client.Chat(t.Context(), simpleChat())
	wantFailure(t, err, ErrResponseFormat, 1)
}

func TestErrorKinds(t *testing.T) {
	missing := fmt.Errorf("wrapped: %w", &Error{kind: ErrModelNotFound, StatusCode: http.StatusNotFound, Code: "model_not_found"})
	if !errors.Is(missing, ErrModelNotFound) || !errors.Is(missing, ErrRequestRejected) || errors.Is(missing, ErrProjectFull) {
		t.Error("model not found matches the wrong kinds")
	}
	if got := missing.Error(); got != "wrapped: godwit: model not found (HTTP 404, model_not_found)" {
		t.Error(got)
	}
	unknown := &Error{StatusCode: http.StatusServiceUnavailable, Outcome: "brand_new"}
	for _, item := range kindNames {
		if errors.Is(unknown, item.kind) {
			t.Errorf("an unknown outcome matches %v", item.kind)
		}
	}
	if len(unknown.Unwrap()) != 0 {
		t.Error("an error without a kind unwraps to something")
	}
}

func TestSecretsAreRedactedInEveryForm(t *testing.T) {
	const secret = `p/ss+w"rd <é> \ %&`
	quoted, err := json.Marshal(secret)
	if err != nil {
		t.Fatal(err)
	}
	unescaped, err := encodeJSON(secret)
	if err != nil {
		t.Fatal(err)
	}
	forms := map[string]string{
		"raw": secret, "JSON": string(quoted[1 : len(quoted)-1]), "JSON without HTML escapes": string(unescaped[1 : len(unescaped)-1]),
		"query": url.QueryEscape(secret), "path": url.PathEscape(secret), "percent": percentEncode(secret),
		"ASCII JSON": escapeNonASCII(string(unescaped[1 : len(unescaped)-1])),
	}
	for name, form := range forms {
		t.Run(name, func(t *testing.T) {
			logs := captureLogs(t)
			client := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Godwit-Call-Id", "id-"+url.QueryEscape(secret))
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, "before "+form+" after")
			}, Options{})
			_, err := client.Admin.UpdateAccount(t.Context(), UpdateAccountRequest{
				Account: "a", Patch: map[string]any{"Credential": secret},
			})
			failure := wantFailure(t, err, ErrAdmin, 1)
			if failure.BodyText != "before [REDACTED] after" || failure.CallID != "id-[REDACTED]" {
				t.Errorf("got %+v", failure)
			}
			if strings.Contains(fmt.Sprintf("%+v %#v %s", err, err, logs), form) {
				t.Error("the secret is visible")
			}
		})
	}
}

func TestRedactionKeepsAnswersWithoutSecrets(t *testing.T) {
	const body = `{ "n": 9007199254740993, "text": "a < b" }`
	if got := newRedactor(testAPIKey).body([]byte(body)); got != body {
		t.Errorf("got %s", got)
	}
	if got := newRedactor("", "").text("text"); got != "text" {
		t.Errorf("got %s", got)
	}
}
