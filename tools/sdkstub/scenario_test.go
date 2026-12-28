package main

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

const validScenario = `{
	"id": "x",
	"client": {"api_key": "test-api-key", "admin_token": "gwa_test-admin-token"},
	"call": {"operation": "chat", "args": {"model": "m", "messages": []}},
	"server": [{"status": 200, "body": {"model": "m"}}],
	"expect": {
		"result": {"text": "answer"},
		"request": {"method": "POST", "path": "/v1/chat/completions", "body": {"model": "m", "messages": []}},
		"requests": 1
	}
}`

func TestCommittedScenariosLoad(t *testing.T) {
	loaded, err := loadScenarios(os.DirFS("../../api/sdk/scenarios"))
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	for _, item := range loaded {
		for _, answer := range item.Server {
			covered[answer.Fault] = true
		}
		if item.Refuse {
			covered["refuse"] = true
		}
		if item.Expect.Error != nil {
			covered[item.Expect.Error.Kind] = true
		}
	}
	wanted := append(append([]string{"refuse"}, headerFaults...), bodyFaults...)
	for kind := range parentKinds {
		wanted = append(wanted, kind)
	}
	for _, name := range wanted {
		if !covered[name] {
			t.Errorf("no scenario uses %s", name)
		}
	}
}

func TestLoaderAcceptsAValidScenario(t *testing.T) {
	loaded, err := loadScenarios(fstest.MapFS{"x.json": {Data: []byte(validScenario)}})
	if err != nil || len(loaded) != 1 {
		t.Fatalf("got %d scenarios, %v", len(loaded), err)
	}
}

func TestLoaderRejectsMistakes(t *testing.T) {
	tests := []struct {
		name string
		from string
		to   string
	}{
		{"notJSON", "{", ""},
		{"trailing", "\"requests\": 1\n\t}\n}", "\"requests\": 1}} {}"},
		{"unknownField", `"id": "x",`, `"id": "x", "extra": 1,`},
		{"idMismatch", `"id": "x"`, `"id": "y"`},
		{"unknownOperation", `"operation": "chat"`, `"operation": "sign_in"`},
		{"noArguments", `, "args": {"model": "m", "messages": []}`, ``},
		{"noKey", `"api_key": "test-api-key", `, ``},
		{"noOutcome", `"result": {"text": "answer"},`, ``},
		{"twoOutcomes", `"result"`, `"invalid_argument": true, "result"`},
		{"requestCount", `"requests": 1`, `"requests": 2`},
		{"noRequest", `"request": {"method": "POST", "path": "/v1/chat/completions", "body": {"model": "m", "messages": []}},`, ``},
		{"refusedWithServer", `"id": "x",`, `"id": "x", "refuse": true,`},
		{"deadlineCount", `"requests": 1`, `"requests": 1, "deadlines_s": [1, 2]`},
		{"unknownResultField", `{"text": "answer"}`, `{"restored": true}`},
		{"unknownKind", `"result": {"text": "answer"}`, `"error": {"kind": "OtherError"}`},
		{"badWait", `"result": {"text": "answer"}`, `"error": {"kind": "GodwitError", "retry_after_s": "1"}`},
		{"unknownFault", `"status": 200,`, `"status": 200, "fault": "explode",`},
		{"headerFaultWithStatus", `"status": 200,`, `"status": 200, "fault": "torn_headers",`},
		{"status", `"status": 200`, `"status": 99`},
		{"twoBodies", `"status": 200,`, `"status": 200, "body_text": "x",`},
		{"tornNothing", `"status": 200, "body": {"model": "m"}`, `"status": 200, "fault": "torn_body"`},
		{"negativeDelay", `"status": 200,`, `"status": 200, "delay_body_ms": -1,`},
		{"repeatZero", `"body": {"model": "m"}}]`, `"body_text": [{"text": "x", "repeat": 0}]}]`},
		{"bodyTextNumber", `"body": {"model": "m"}}]`, `"body_text": 1}]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			changed := strings.Replace(validScenario, test.from, test.to, 1)
			if changed == validScenario {
				t.Fatal("the edit changed nothing")
			}
			if _, err := loadScenarios(fstest.MapFS{"x.json": {Data: []byte(changed)}}); err == nil {
				t.Fatal("the scenario loaded")
			}
		})
	}
	refused := `{"id":"x","client":{"api_key":"k","admin_token":"t"},"call":{"operation":"reload","args":{}},"refuse":true,"expect":{"error":{"kind":"GodwitTransportError"},"requests":0}}`
	if _, err := loadScenarios(fstest.MapFS{"x.json": {Data: []byte(refused)}}); err == nil {
		t.Fatal("a refused scenario without attempts loaded")
	}
	if _, err := loadScenarios(fstest.MapFS{}); err == nil {
		t.Fatal("an empty directory loaded")
	}
}
