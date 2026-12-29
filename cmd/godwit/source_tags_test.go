package main

import (
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

var probedSourceTags atomic.Pointer[authapi.AccountSourceTags]

func init() {
	contract.Register(contract.Manifest{ID: "source-tags-probe", Slots: []string{}, Requires: []string{authapi.AccountSourceTagsService}, Apply: func(ctx contract.Ctx) error {
		v, _ := ctx.Service(authapi.AccountSourceTagsService)
		tags, ok := v.(authapi.AccountSourceTags)
		if !ok {
			return fmt.Errorf("source-tags-probe: the service is %T", v)
		}
		probedSourceTags.Store(&tags)
		return nil
	}})
}

func taggedAccount(t *testing.T, tags string) string {
	t.Helper()
	body, ok := strings.CutSuffix(accountFile("https://upstream.invalid"), "}")
	if !ok {
		t.Fatal("unexpected account fixture")
	}
	return body + `,"source_tags":` + tags + `}`
}

func TestRunProvidesAccountSourceTagsAndRefreshesThem(t *testing.T) {
	d := deploy(t, "127.0.0.1:0", allPlugins+"  - id: source-tags-probe\n", map[string]string{
		"a": taggedAccount(t, `["standard"]`),
		"b": accountFile("https://upstream.invalid"),
		"t": `{"adapter":"openai-compat","models":["test-model"],"template":true,"settings":{"base_url":"https://upstream.invalid/v1"}}`,
	})
	r := startAndWait(t, d.config)
	r.started(t)
	service := *probedSourceTags.Load()
	first := service.AccountSourceTags()
	if first.Generation == 0 || !reflect.DeepEqual(first.ByAccount, map[string][]string{"a": {"standard"}, "b": nil}) {
		t.Fatalf("snapshot at start %+v", first)
	}
	atomicWrite(t, d.accounts+"/a.json", taggedAccount(t, `["vip","eu"]`))
	eventually(t, r, "the reload of the tags", func() bool { return service.AccountSourceTags().Generation > first.Generation })
	second := service.AccountSourceTags()
	if !reflect.DeepEqual(second.ByAccount["a"], []string{"vip", "eu"}) || !reflect.DeepEqual(first.ByAccount["a"], []string{"standard"}) {
		t.Fatalf("snapshots %+v then %+v", first, second)
	}
	atomicWrite(t, d.accounts+"/a.json", taggedAccount(t, `["VIP"]`))
	eventually(t, r, "the refusal of a bad tag", func() bool { return len(r.records("ERROR", "account file refused")) == 1 })
	if got := service.AccountSourceTags(); !reflect.DeepEqual(got, second) {
		t.Fatalf("a refused file changed the snapshot to %+v", got)
	}
}

func TestRunWithoutAConsumerDoesNotWarnAboutSourceTags(t *testing.T) {
	d := deploy(t, "127.0.0.1:0", allPlugins, map[string]string{"a": taggedAccount(t, `["standard"]`)})
	r := startAndWait(t, d.config)
	r.started(t)
	if strings.Contains(r.logs.String(), authapi.AccountSourceTagsService) {
		t.Fatalf("the log names the host service:\n%s", r.logs)
	}
}
