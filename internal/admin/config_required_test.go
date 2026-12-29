package admin

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestConfigAnswerFieldsAreAllRequired(t *testing.T) {
	config := contractDocument(t)["components"].(map[string]any)["schemas"].(map[string]any)["Config"].(map[string]any)
	project := config["properties"].(map[string]any)["projects"].(map[string]any)["items"].(map[string]any)
	var answer map[string]any
	for _, c := range sharedCases(t) {
		if c.ID == "config-success" {
			if err := json.Unmarshal(c.Expect.Body, &answer); err != nil {
				t.Fatal(err)
			}
		}
	}
	key := config["properties"].(map[string]any)["keys"].(map[string]any)["items"].(map[string]any)
	projects, _ := answer["projects"].([]any)
	keys, _ := answer["keys"].([]any)
	if len(projects) == 0 || len(keys) == 0 {
		t.Fatalf("config-success lists no projects or no keys: %v", answer)
	}
	for where, pair := range map[string][2]map[string]any{"config": {config, answer}, "config.projects[]": {project, projects[0].(map[string]any)}, "config.keys[]": {key, keys[0].(map[string]any)}} {
		required, _ := pair[0]["required"].([]any)
		for field := range pair[1] {
			if !slices.Contains(required, any(field)) {
				t.Errorf("%s.%s is in the answer but not required by the contract", where, field)
			}
		}
	}
}
