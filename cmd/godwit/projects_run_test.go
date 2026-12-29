package main

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestRunRefusesInvalidProjectsBeforeListening(t *testing.T) {
	for _, tc := range []struct {
		name, projects, want string
		line, records        int
	}{
		{"undefined_policy", "projects:\n  eval:\n    policy: nope\n", `projects.eval: policy "nope" is not defined`, 0, 6},
		{"null_project", "projects:\n  eval: null\n", "", 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := taken.Close(); err != nil {
					t.Error(err)
				}
			}()
			d := deploy(t, taken.Addr().String(), allPlugins, nil)
			before := strings.Count(readFile(t, d.config), "\n")
			write(t, d.config, readFile(t, d.config)+tc.projects)
			want := tc.want
			if tc.line > 0 {
				want = fmt.Sprintf("load configuration %s: projects is invalid (line %d)", d.config, before+tc.line)
			}
			requireStartupFailure(t, d.config, want, tc.records, false)
		})
	}
}

const personalProject = `{"name":"~admin","origin":"store","policy":null,"deadline":null,"models":null,"max_concurrency":null,"queue_limit":null,"queue_wait_s":null,"accounts":null}`

func projectsOf(s adminServer, t *testing.T) string {
	t.Helper()
	a := s.fetch(t, "GET", "/admin/v1/config", s.bearer)
	if a.status != 200 {
		t.Fatalf("config: %d %s", a.status, a.body)
	}
	return gjson.Get(a.body, "projects").Raw
}

func TestProjectsReloadAppliesOrRefusesAsAWhole(t *testing.T) {
	s, d := eventsServer(t, "", "projects:\n  eval:\n    policy: standard\n    deadline: 6h\n")
	const first = `[{"name":"eval","origin":"config","policy":"standard","deadline":"6h0m0s","models":null,"max_concurrency":null,"queue_limit":null,"queue_wait_s":null,"accounts":null},` + personalProject + `]`
	if got := projectsOf(s, t); got != first {
		t.Fatalf("projects %s, want %s", got, first)
	}
	base := readFile(t, d.config)
	const block = "eval:\n    policy: standard\n    deadline: 6h\n"
	reload := func(replace string) string {
		t.Helper()
		atomicWrite(t, d.config, strings.Replace(base, block, replace, 1))
		a := s.fetch(t, "POST", "/admin/v1/reload", s.bearer)
		if a.status != 200 {
			t.Fatalf("reload: %d %s", a.status, a.body)
		}
		return gjson.Get(a.body, "results.0").Raw
	}
	if got, want := reload("eval:\n    policy: nope\n"), `{"source":"config.yaml","result":"refused","reason":null}`; got != want {
		t.Fatalf("undefined policy: %s, want %s", got, want)
	}
	if got := projectsOf(s, t); got != first {
		t.Fatalf("after the refusal projects %s, want %s", got, first)
	}
	got := reload("eval:\n")
	if gjson.Get(got, "result").Str != "invalid" || !strings.HasPrefix(gjson.Get(got, "reason").Str, "projects is invalid (line ") {
		t.Fatalf("a project with no settings: %s", got)
	}
	if got := projectsOf(s, t); got != first {
		t.Fatalf("after the invalid file projects %s, want %s", got, first)
	}
	atomicWrite(t, d.config, strings.Replace(base, block, "eval:\n    deadline: none\n", 1))
	if a := s.fetch(t, "POST", "/admin/v1/reload", s.bearer); gjson.Get(a.body, "results.0.result").Str != "applied" {
		t.Fatalf("reload: %d %s", a.status, a.body)
	}
	if got, want := projectsOf(s, t), `[{"name":"eval","origin":"config","policy":null,"deadline":"none","models":null,"max_concurrency":null,"queue_limit":null,"queue_wait_s":null,"accounts":null},`+personalProject+`]`; got != want {
		t.Fatalf("projects %s, want %s", got, want)
	}
}

func TestProjectRequiredServedByTheRunningGateway(t *testing.T) {
	up, _ := upstream(t, nil)
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": accountFile(up.URL)})
	body := readFile(t, d.config)
	body = strings.Replace(body, "          key: "+callerKey+"\n", "          key: "+callerKey+"\n          projects: [eval]\n", 1)
	body = strings.Replace(body, "      keys:\n", "      no_project: reject\n      keys:\n", 1)
	adminYAML, key := adminConfig(t)
	write(t, d.config, body+adminYAML)
	r := start(t, d.config)
	s := adminServer{addr: r.started(t), key: key, run: r}
	status, answer, err := postChat(s.addr)
	if err != nil {
		t.Fatal(err)
	}
	if status != 400 || gjson.Get(answer, "error.code").Str != "project_required" {
		t.Fatalf("a call without a project: %d %s", status, answer)
	}
	list := s.fetch(t, "GET", "/v1/models", func(q *http.Request) { q.Header.Set("Authorization", "Bearer "+callerKey) })
	if list.status != 400 || gjson.Get(list.body, "error.code").Str != "project_required" {
		t.Fatalf("a list without a project: %d %s", list.status, list.body)
	}
	cfg := s.fetch(t, "GET", "/admin/v1/config", s.bearer)
	if got := gjson.Get(cfg.body, "keys.0.no_project").Raw; got != `"reject"` {
		t.Fatalf("keys.0.no_project %s in %s", got, cfg.body)
	}
}
