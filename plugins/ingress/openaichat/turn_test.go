package openaichat

import "testing"

func chatBody(messages string) string {
	return `{"model":"m","messages":` + messages + `}`
}

func TestDecodeTurn(t *testing.T) {
	const (
		user    = `{"role":"user","content":"hello"}`
		asked   = `{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]}`
		asked2  = `{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}},{"id":"c2","type":"function","function":{"name":"g","arguments":"{}"}}]}`
		result1 = `{"role":"tool","tool_call_id":"c1","content":"42"}`
		result2 = `{"role":"tool","tool_call_id":"c2","content":"43"}`
		answer  = `{"role":"assistant","content":"done"}`
		image   = `{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}`
		file    = `{"role":"user","content":[{"type":"file","file":{"file_data":"data:application/pdf;base64,QUJD"}}]}`
		remind  = `{"role":"user","content":"<system-reminder>\nnote\n</system-reminder>"}`
	)
	cases := []struct {
		name     string
		messages string
		turn     int
		within   bool
	}{
		{"one user message", `[` + user + `]`, 1, false},
		{"a system message is no turn", `[{"role":"system","content":"be brief"},` + user + `]`, 1, false},

		{"a tool round", `[` + user + `,` + asked + `,` + result1 + `]`, 1, true},

		{"two tool results", `[` + user + `,` + asked2 + `,` + result1 + `,` + result2 + `]`, 1, true},

		{"the user speaks again after a tool round", `[` + user + `,` + asked + `,` + result1 + `,` + answer + `,` + user + `]`, 2, false},

		{"the user speaks right after a tool result", `[` + user + `,` + asked + `,` + result1 + `,` + user + `]`, 2, false},
		{"an image opens a turn", `[` + user + `,` + answer + `,` + image + `]`, 2, false},
		{"a file opens a turn", `[` + user + `,` + answer + `,` + file + `]`, 2, false},
		{"an image alone is the first turn", `[` + image + `]`, 1, false},

		{"a reminder after an answer goes on with the turn", `[` + user + `,` + answer + `,` + remind + `]`, 1, true},

		{"a reminder right after the user's message", `[` + user + `,` + remind + `]`, 1, false},

		{"a reminder after an answer, no turn yet", `[` + answer + `,` + remind + `]`, 0, false},

		{"a reminder right after the user spoke again", `[` + user + `,` + answer + `,{"role":"user","content":"q2"},` + remind + `]`, 2, false},
		{"a reminder cut out of the user's words", `[{"role":"user","content":"<system-reminder>r</system-reminder>\nfix the bug"}]`, 1, false},
		{"a reminder part beside a part of words", `[{"role":"user","content":[{"type":"text","text":"<system-reminder>r</system-reminder>"},{"type":"text","text":"hello"}]}]`, 1, false},

		{"an instruction file is no turn", `[{"role":"user","content":"# AGENTS.md instructions for /work\n\nbe kind"},{"role":"user","content":"do it"}]`, 1, false},
		{"a context message begins nothing", `[{"role":"user","content":"<environment_context>\n<cwd>/w</cwd>\n</environment_context>"}]`, 0, false},

		{"the words after an app's request heading", `[{"role":"user","content":"# Context from my IDE setup:\n- a.go\n\n## My request for Codex:\nfix it"}]`, 1, false},
		{"an app's request heading with no words after it", `[{"role":"user","content":"# Context from my IDE setup:\n\n## My request for Codex:\n"}]`, 0, false},
		{"a notification after an answer", `[` + user + `,` + answer + `,{"role":"user","content":"<task-notification>done</task-notification>"}]`, 1, true},

		{"an assistant first, then a tool result", `[` + answer + `,` + result1 + `]`, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, _ := decode(t, chatBody(c.messages))
			if d.Turn != c.turn || d.WithinTurn != c.within {
				t.Errorf("turn %d, within %v; want turn %d, within %v", d.Turn, d.WithinTurn, c.turn, c.within)
			}
		})
	}
}

func TestUserWords(t *testing.T) {
	cases := []struct {
		name, text, want string
	}{
		{"plain words", "fix the bug", "fix the bug"},
		{"trimmed", "  fix the bug \n", "fix the bug"},
		{"a reminder cut out", "<system-reminder>a\nb</system-reminder>\nhi", "hi"},
		{"a reminder with attributes", `hi <system-reminder source="x">a</system-reminder> there`, "hi  there"},
		{"only a reminder", "<system-reminder>a</system-reminder>", ""},
		{"an environment context", "<environment_context>\n<cwd>/w</cwd>\n</environment_context>", ""},
		{"a task notification after white space", "  <task-notification>x</task-notification>", ""},
		{"an agent list", "Available agent types for the Agent tool:\n- general", ""},
		{"a todo nudge", "The TodoWrite tool hasn't been used recently. Consider it.", ""},
		{"a rewind notice", "Conversation rewind applied.", ""},
		{"an instruction file", "# CLAUDE.md instructions for /work\n\nrules", ""},
		{"an opening that is not at the start", "please read <task-notification> in the docs", "please read <task-notification> in the docs"},
		{"a heading that is not an instruction file", "# Notes for the team\n\nhello", "# Notes for the team\n\nhello"},
		{"after the last request heading", "## My request for Codex:\nfirst\n## My request:\nsecond", "second"},
		{"empty", "", ""},
	}
	for _, c := range cases {
		if got := userWords(c.text); got != c.want {
			t.Errorf("%s: userWords(%q) = %q, want %q", c.name, c.text, got, c.want)
		}
	}
}
