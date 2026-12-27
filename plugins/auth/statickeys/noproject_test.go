package statickeys

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

const projectRequiredMessage = "this key must name a project in X-Godwit-Project"

func noProjectConfig(plugin, key string) string {
	entry := `{"id": "a", "key": "` + keyA + `", "projects": ["p1"]`
	if key != "" {
		entry += `, "no_project": ` + key
	}
	cfg := `{"keys": [` + entry + `}]`
	if plugin != "" {
		cfg += `, "no_project": ` + plugin
	}
	return cfg + `}`
}

func TestNoProjectEffectiveValue(t *testing.T) {
	for _, plugin := range []string{"", `"allow"`, `"reject"`} {
		for _, key := range []string{"", `"allow"`, `"reject"`} {
			want := "allow"
			if key != "" {
				want = strings.Trim(key, `"`)
			} else if plugin != "" {
				want = strings.Trim(plugin, `"`)
			}
			t.Run("plugin "+plugin+" key "+key, func(t *testing.T) {
				cfg := noProjectConfig(plugin, key)
				infos, err := providedLister(t, cfg).ListKeys(context.Background())
				if err != nil || len(infos) != 1 || infos[0].NoProject != want {
					t.Fatalf("ListKeys %+v %v, want %q", infos, err, want)
				}
				c, err := applyConfig(t, cfg)
				if err != nil {
					t.Fatal(err)
				}
				v := verdict(t, c.reg.auth, nil, keyA)
				if refused := v.Reject != nil && v.Reject.Code == "project_required"; refused != (want == "reject") {
					t.Fatalf("effective %q but verdict %+v", want, v)
				}
			})
		}
	}
}

func TestNoProjectRefusalShape(t *testing.T) {
	c, err := applyConfig(t, noProjectConfig(`"reject"`, ""))
	if err != nil {
		t.Fatal(err)
	}
	v := verdict(t, c.reg.auth, nil, keyA)
	want := &contract.Reject{Status: http.StatusBadRequest, Code: "project_required", Message: projectRequiredMessage}
	if !reflect.DeepEqual(v.Reject, want) || v.KeyID != "a" || v.DeclaredProject != "" || v.Caller != nil {
		t.Fatalf("verdict %+v reject %+v", v, v.Reject)
	}
	if v.Reject.Type != "" {
		t.Fatalf("type %q", v.Reject.Type)
	}
	if v := verdict(t, c.reg.auth, header("p1"), keyA); v.Reject != nil || v.Caller == nil || v.Caller.Tags[contract.TagProject] != "p1" {
		t.Fatalf("a call that names its project was refused: %+v", v)
	}
}

func TestNoProjectInvalidValuesAreRefusedWithoutEchoingThem(t *testing.T) {
	const generic, personal = "no_project must be allow or reject", "no_project: personal is not supported in this version; use allow or reject"
	for _, tc := range []struct{ name, value, want string }{
		{"null", `null`, generic},
		{"empty", `""`, generic},
		{"number", `1`, generic},
		{"capitalized", `"Reject"`, generic},
		{"look-alike secret", `"secret-looking-value"`, generic},
		{"personal", `"personal"`, personal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for level, cfg := range map[string]string{
				"plugin": noProjectConfig(tc.value, ""),
				"key":    noProjectConfig("", tc.value),
			} {
				_, err := applyConfig(t, cfg)
				want := "static-keys: " + tc.want
				if level == "key" {
					want = `static-keys: keys[0] (id "a"): ` + tc.want
				}
				if err == nil || err.Error() != want {
					t.Fatalf("%s level: error %v, want %q", level, err, want)
				}
			}
		})
	}
	if _, err := applyConfig(t, `{"keys": [{"id": "a", "key": "`+keyA+`"}], "extra": 1}`); err == nil || !strings.Contains(err.Error(), "no_project") {
		t.Fatalf("the unknown-field error does not name no_project: %v", err)
	}
	if _, err := applyConfig(t, `{"keys": [], "no_project": "reject"}`); err == nil || !strings.Contains(err.Error(), "keys is empty") {
		t.Fatalf("an empty key list: %v", err)
	}
}

func TestNoProjectRefusesWhenAnyPresentedKeyRequiresAProject(t *testing.T) {
	cfg := `{"keys": [{"id": "open", "key": "` + keyA + `", "no_project": "allow"}, {"id": "strict", "key": "` + keyB + `", "no_project": "reject"}]}`
	c, err := applyConfig(t, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, keys := range [][]string{{keyA, keyB}, {keyB, keyA}} {
		v := verdict(t, c.reg.auth, nil, keys...)
		if v.Reject == nil || v.Reject.Code != "project_required" || v.KeyID != "strict" || v.Caller != nil {
			t.Fatalf("keys %v: verdict %+v", keys, v)
		}
	}
}

func TestNoProjectKeepsTheHeaderErrors(t *testing.T) {
	strict, err := applyConfig(t, noProjectConfig(`"reject"`, ""))
	if err != nil {
		t.Fatal(err)
	}
	open, err := applyConfig(t, noProjectConfig("", ""))
	if err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]http.Header{
		"empty":         header(""),
		"twice":         header("p1", "p1"),
		"none":          header("none"),
		"not allowed":   header("other"),
		"none and some": header("none", "p1"),
	} {
		t.Run(name, func(t *testing.T) {
			got, want := verdict(t, strict.reg.auth, h, keyA), verdict(t, open.reg.auth, h, keyA)
			if got.Reject == nil || got.Reject.Code == "project_required" || !reflect.DeepEqual(got, want) {
				t.Fatalf("with no_project reject: %+v, without: %+v", got, want)
			}
		})
	}
}

func TestApplyWarnsOnlyOfARejectingKeyWithNoProjects(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	cfg := `{"keys": [
		{"id": "a", "key": "` + keyA + `", "no_project": "reject"},
		{"id": "b", "key": "` + keyB + `", "projects": ["p1"], "no_project": "reject"},
		{"id": "c", "key": "sk-test-c1", "no_project": "allow"}
	]}`
	if _, err := applyConfig(t, cfg); err != nil {
		t.Fatal(err)
	}
	var hits []map[string]any
	for line := range strings.SplitSeq(logs.String(), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "key must name a project but lists none; every call with it is refused" {
			hits = append(hits, record)
		}
	}
	if len(hits) != 1 || hits[0]["key"] != "a" || hits[0]["plugin"] != ID {
		t.Fatalf("warnings %v", hits)
	}
}

func TestNoProjectListsTheEffectiveValueOnly(t *testing.T) {
	infos, err := providedLister(t, `{"no_project": "reject", "keys": [{"id": "a", "key": "`+keyA+`", "no_project": "allow"}, {"id": "b", "key": "`+keyB+`"}]}`).ListKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []authapi.KeyInfo{{ID: "a", Projects: []string{}, NoProject: "allow"}, {ID: "b", Projects: []string{}, NoProject: "reject"}}
	if !reflect.DeepEqual(infos, want) {
		t.Fatalf("ListKeys %+v, want %+v", infos, want)
	}
}
