package godwit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const replayedCases = 1022

type contractCase struct {
	ID          string `json:"id"`
	BrowserOnly bool   `json:"browser_only"`
	Request     struct {
		Method string          `json:"method"`
		Path   string          `json:"path"`
		Body   json.RawMessage `json:"body"`
		Secret bool            `json:"secret"`
	} `json:"request"`
	Expect struct {
		Status  int                 `json:"status"`
		Body    json.RawMessage     `json:"body"`
		Headers map[string][]string `json:"headers"`
	} `json:"expect"`
}

func (c *contractCase) operation() string {
	target, _, _ := strings.Cut(c.Request.Path, "?")
	found := ""
	for name, route := range routes {
		if route.method != c.Request.Method {
			continue
		}
		if route.path == target {
			return name
		}
		prefix, _, templated := strings.Cut(route.path, "{")
		if rest, ok := strings.CutPrefix(target, prefix); templated && ok && !strings.Contains(rest, "/") {
			found = name
		}
	}
	return found
}

func (c *contractCase) arguments(t *testing.T) arguments {
	t.Helper()
	args := arguments{}
	if err := json.Unmarshal(c.Request.Body, &args); err != nil {
		t.Fatal(err)
	}
	if args == nil {
		args = arguments{}
	}
	target, query, _ := strings.Cut(c.Request.Path, "?")
	if _, parameter, templated := strings.Cut(routes[c.operation()].path, "{"); templated {
		value, err := url.PathUnescape(target[strings.LastIndex(target, "/")+1:])
		if err != nil {
			t.Fatal(err)
		}
		args[strings.TrimSuffix(parameter, "}")] = value
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	filters := map[string]any{}
	for name, value := range values {
		filters[name] = value[0]
	}
	args["query"] = filters
	return args
}

func contractCases(t *testing.T) []contractCase {
	t.Helper()
	cases := slices.DeleteFunc(readAll[contractCase](t, "../../api/admin/cases/*.json"), func(item contractCase) bool {
		return item.BrowserOnly || item.operation() == ""
	})
	if len(cases) != replayedCases {
		t.Fatalf("%d cases to replay, want %d", len(cases), replayedCases)
	}
	return cases
}

func validateSchema(t *testing.T, validator *process, operation string, status int, body []byte) string {
	t.Helper()
	request, err := json.Marshal(map[string]any{"operation": operation, "status": status, "body": json.RawMessage(body)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validator.input.Write(append(request, '\n')); err != nil {
		t.Fatal(err)
	}
	var verdict struct {
		Error string `json:"error"`
	}
	validator.readLine(t, &verdict)
	return verdict.Error
}

func TestSharedContractCases(t *testing.T) {
	validator := startProcess(t, buildBinary(t, "internal/tools", "."), "validate", contractFile)
	if validateSchema(t, validator, "accounts", http.StatusOK, []byte("{}")) == "" {
		t.Fatal("the schema check accepted an empty answer")
	}
	covered := map[string]bool{}
	for _, item := range contractCases(t) {
		covered[item.operation()] = true
		t.Run(item.ID, func(t *testing.T) {
			recorder.track(t, "case", item.ID)
			replay(t, validator, item)
		})
	}
	if len(covered) != len(routes) {
		t.Fatalf("the cases cover %d of %d operations", len(covered), len(routes))
	}
}

func TestPricesAndLiveStreamsAreLeftToTheBrowser(t *testing.T) {
	admin := reflect.TypeFor[*Admin]()
	for index := range admin.NumMethod() {
		if name := admin.Method(index).Name; name != "Pricing" && (strings.Contains(name, "Pric") || strings.Contains(name, "Live")) {
			t.Errorf("the SDK has the method %s", name)
		}
	}
	for _, name := range []string{"set_price_override", "delete_price_override", "live_stream", "my_live_stream"} {
		if _, known := routes[name]; known {
			t.Errorf("the SDK has the operation %s", name)
		}
	}
	for _, code := range []string{"revision_conflict", "price_not_convertible", "too_many_overrides", "live_streams_full", "live_unavailable"} {
		if slices.Contains(AdminReasonCodes, code) {
			t.Errorf("AdminReasonCodes has %s", code)
		}
	}
}

func replay(t *testing.T, validator *process, item contractCase) {
	t.Helper()
	type received struct {
		*http.Request
		body []byte
	}
	requests := make(chan received, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- received{r, body}
		for name, values := range item.Expect.Headers {
			w.Header()[http.CanonicalHeaderKey(name)] = values
		}
		w.WriteHeader(item.Expect.Status)
		_, _ = w.Write(item.Expect.Body)
	}))
	defer server.Close()
	client, err := New(server.URL, Options{
		APIKey: testAPIKey, AdminToken: testAdminToken, Project: "project", Policy: "policy", Deadline: 1,
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	name := item.operation()
	if !item.Request.Secret {
		t.Fatal("the case sends no management token")
	}
	result, err := invoke(t, client, name, item.arguments(t))
	if failure := validateSchema(t, validator, name, item.Expect.Status, item.Expect.Body); failure != "" {
		t.Error(failure)
	}
	if item.Expect.Status >= http.StatusMultipleChoices {
		checkFailure(t, item, err)
	} else {
		checkResult(t, validator, item, result, err)
	}

	if len(requests) != 1 {
		t.Fatalf("%d requests, want 1", len(requests))
	}
	sent := <-requests
	if sent.Method != item.Request.Method || sent.RequestURI != item.Request.Path {
		t.Errorf("sent %s %s", sent.Method, sent.RequestURI)
	}
	if got := sent.Header.Get("Authorization"); got != "Bearer "+testAdminToken {
		t.Errorf("Authorization is %q", got)
	}
	for header := range sent.Header {
		if strings.HasPrefix(header, "X-Godwit-") || slices.Contains([]string{"Origin", "Sec-Fetch-Site", "Cookie"}, header) {
			t.Errorf("unexpected header %s", header)
		}
	}
	if string(item.Request.Body) == nullText {
		if len(sent.body) != 0 || sent.Header.Get("Content-Type") != "" {
			t.Errorf("unexpected body %s", sent.body)
		}
	} else if sent.Header.Get("Content-Type") != "application/json" || !sameJSON(t, sent.body, item.Request.Body) {
		t.Errorf("sent body %s", sent.body)
	}
}

func checkFailure(t *testing.T, item contractCase, err error) {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(item.Expect.Body, &body); err != nil {
		t.Fatal(err)
	}
	var failure *Error
	if !errors.As(err, &failure) || !errors.Is(err, ErrAdmin) {
		t.Fatalf("got %v", err)
	}
	if failure.StatusCode != item.Expect.Status || failure.Code != body.Error.Code || failure.Attempts != 1 {
		t.Errorf("got %+v", failure)
	}
	if !slices.Contains(AdminReasonCodes, failure.Code) {
		t.Errorf("AdminReasonCodes lacks %s", failure.Code)
	}
	if !sameJSON(t, []byte(failure.BodyText), item.Expect.Body) {
		t.Errorf("BodyText is %s", failure.BodyText)
	}
}

func checkResult(t *testing.T, validator *process, item contractCase, result any, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rawAnswer(result), item.Expect.Body) {
		t.Errorf("Raw is %s", rawAnswer(result))
	}
	if capabilities, ok := result.(*Capabilities); ok {
		checkCapabilities(t, capabilities, item.Expect.Body)
		return
	}
	typed, err := json.Marshal(plainValue(reflect.ValueOf(result)))
	if err != nil {
		t.Fatal(err)
	}
	if !sameNumbers(t, typed, item.Expect.Body) {
		t.Errorf("the typed fields lost something:\n got %s\nwant %s", typed, item.Expect.Body)
	}
	if failure := validateSchema(t, validator, item.operation(), item.Expect.Status, typed); failure != "" {
		t.Error(failure)
	}
}

func checkCapabilities(t *testing.T, got *Capabilities, body []byte) {
	t.Helper()
	var want struct {
		Initialized        bool                 `json:"initialized"`
		Authenticated      bool                 `json:"authenticated"`
		MustChangePassword bool                 `json:"must_change_password"`
		Actor              *CapabilitiesActor   `json:"actor"`
		Features           CapabilitiesFeatures `json:"features"`
		Permissions        []string             `json:"permissions"`
	}
	if err := json.Unmarshal(body, &want); err != nil {
		t.Fatal(err)
	}
	if got.Initialized != want.Initialized || got.Authenticated != want.Authenticated ||
		got.MustChangePassword != want.MustChangePassword || got.Features != want.Features ||
		!reflect.DeepEqual(got.Actor, want.Actor) || !slices.Equal(got.Permissions, want.Permissions) {
		t.Errorf("got %+v from %s", got, body)
	}
}

func plainValue(value reflect.Value) any {
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		if value.IsNil() {
			return nil
		}
		return plainValue(value.Elem())
	case reflect.Slice:
		if value.Type() == rawType {
			return value.Interface()
		}
		if value.IsNil() {
			return nil
		}
		items := make([]any, value.Len())
		for index := range items {
			items[index] = plainValue(value.Index(index))
		}
		return items
	case reflect.Map:
		if value.IsNil() {
			return nil
		}
		items := map[string]any{}
		for entries := value.MapRange(); entries.Next(); {
			items[entries.Key().String()] = plainValue(entries.Value())
		}
		return items
	case reflect.Struct:
		if file, ok := value.Interface().(AccountFile); ok {
			return file.Raw
		}
		if item, ok := value.Interface().(CallPathItem); ok {
			for _, known := range []any{item.Attempt, item.Wait, item.Skip} {
				if !reflect.ValueOf(known).IsNil() {
					return plainValue(reflect.ValueOf(known))
				}
			}
			return nil
		}
		fields := map[string]any{}
		for index := range value.NumField() {
			name, optional := jsonName(value.Type().Field(index))
			if name != "-" && (!optional || !value.Field(index).IsZero()) {
				fields[name] = plainValue(value.Field(index))
			}
		}
		return fields
	}
	return value.Interface()
}

func sameNumbers(t *testing.T, left, right []byte) bool {
	t.Helper()
	var values [2]any
	for index, content := range [][]byte{left, right} {
		if err := json.Unmarshal(content, &values[index]); err != nil {
			t.Fatal(err)
		}
	}
	return reflect.DeepEqual(values[0], values[1])
}

func TestGeneratedTypesAreCurrent(t *testing.T) {
	output := filepath.Join(t.TempDir(), "types.gen.go")
	binary := buildBinary(t, "internal/tools", ".")
	startProcess(t, binary, "generate", contractFile, output).wait(t)
	want, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("types.gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("types.gen.go is out of date; run make -C sdk/go gen")
	}
}
