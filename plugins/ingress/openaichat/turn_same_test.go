package openaichat

import (
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
)

var (
	beforeReminders = regexp.MustCompile(`(?s)<system-reminder(?:\s[^>]*)?>.*?</system-reminder>`)

	beforeMyRequest = regexp.MustCompile(`(?m)^## My request(?: for Codex)?:[ \t]*\n?`)

	beforeAgentsFor = regexp.MustCompile(`^# (\S+\.md) instructions for (\S.*?)[ \t]*\n`)

	beforeInjected = []string{
		"<system-reminder", "<environment_context>", "<user_instructions>", "<turn_aborted>",
		"<user_shell_command>", "<subagent_notification>", "<in-app-browser-context",
		"<task-notification>", "<subagent-notification>", "<plugin_reference>",
		"Available agent types for the Agent tool:", "Available agent types and the tools they have access to:",
		"New agent types are now available for the Agent tool:",
		"The TodoWrite tool hasn't been used recently.", "The task tools haven't been used recently.",
		"Conversation rewind applied.", "Workspace rewind applied.",
	}
)

func beforeUserWords(text string) string {
	t := strings.TrimSpace(beforeReminders.ReplaceAllString(text, ""))
	if at := beforeMyRequest.FindAllStringIndex(t, -1); len(at) > 0 {
		t = strings.TrimSpace(t[at[len(at)-1][1]:])
	}
	if t == "" || beforeAgentsFor.MatchString(t) {
		return ""
	}
	for _, lead := range beforeInjected {
		if strings.HasPrefix(t, lead) {
			return ""
		}
	}
	return t
}

func beforeUserSaid(m chat.Message) string {
	var said []string
	for _, p := range m.Parts {
		if p.Kind == chat.Text {
			if w := beforeUserWords(p.Text); w != "" {
				said = append(said, w)
			}
		}
	}
	return strings.Join(said, "\n")
}

func beforeTurnIn(msgs []chat.Message) (turn int, within bool) {
	answered := false
	for _, m := range msgs {
		if m.Role == "assistant" {
			answered = true
		}
		if m.Role != "user" {
			continue
		}
		said, result := beforeUserSaid(m) != "", false
		for _, p := range m.Parts {
			switch p.Kind {
			case chat.Image, chat.File:
				said = true
			case chat.ToolResult:
				result = true
			}
		}
		switch {
		case result:
			within = true
		case said:
			turn++
			within = false
		case answered:
			within = turn > 0
		}
		answered = false
	}
	return turn, within
}

var longPlain = strings.Repeat("The quick brown fox jumps over the lazy dog. ", 200000/45+1)[:200000]

var sameWords = []string{
	"",
	" ",
	"\n\t ",
	"fix the bug",
	"  fix the bug \n",
	"<system-reminder>a\nb</system-reminder>\nhi",
	`hi <system-reminder source="x">a</system-reminder> there`,
	"<system-reminder>a</system-reminder>",
	"<system-reminder>a</system-reminder><system-reminder>b</system-reminder>",
	"x<system-reminder>a</system-reminder>y<system-reminder\tk=v>b</system-reminder>z",
	"<system-reminder>unclosed",
	"<system-reminderX>a</system-reminder> words",
	"<system-reminder >a</system-reminder> words",
	"<system-reminder\n>a</system-reminder> words",
	"<system-reminder a>b<system-reminder>c</system-reminder>d</system-reminder> tail",
	"<system-reminder>a</system-reminder",
	"<System-Reminder>a</System-Reminder> hi",
	"<System-Reminder>a</System-Reminder><system-reminder>b</system-reminder> hi",
	"</system-reminder> alone",
	"<system-reminde>near miss</system-reminder>",
	"<<system-reminder>a</system-reminder>",
	"words <system-reminder> then <system-reminder>x</system-reminder>",
	"<system-reminder>\n<task-notification>x</task-notification>\n</system-reminder>\n<task-notification>y",
	"<environment_context>\n<cwd>/w</cwd>\n</environment_context>",
	"  <task-notification>x</task-notification>",
	"Available agent types for the Agent tool:\n- general",
	"The TodoWrite tool hasn't been used recently. Consider it.",
	"Conversation rewind applied.",
	"# CLAUDE.md instructions for /work\n\nrules",
	"# CLAUDE.md instructions for /work",
	"# CLAUDE.md instructions for  \nrules",
	"please read <task-notification> in the docs",
	"# Notes for the team\n\nhello",
	"## My request for Codex:\nfirst\n## My request:\nsecond",
	"## My request:",
	"## My request:\n",
	"## My request:   \t\n  after",
	"## My request for Codex: inline words",
	"text ## My request: not at a line start",
	"a\n## My request for Codex:\nfix it",
	"a\r\n## My request:\r\nfix it",
	"## My request\nno colon",
	"## My request for Codex:\n<system-reminder>r</system-reminder>",
	"<system-reminder>r</system-reminder>\n## My request:\nwords",
	"## My request:\n<system-reminder>r</system-reminder>\n# AGENTS.md instructions for /x\n",
	"## My request:\n# AGENTS.md instructions for /x\nrules",
	"## My request:\n## My request:\n",
	"<system-reminder>## My request:\nhidden</system-reminder>shown",
	"## My <system-reminder>x</system-reminder>request:\nwords",
	"## My request: <system-reminder>x</system-reminder>\nwords",
	"日本語のテキスト <system-reminder>注意</system-reminder> 続き",
	" <system-reminder>x</system-reminder> ",
	"\xff\xfe<system-reminder>x</system-reminder>\xff",
	longPlain,
	"<system-reminder>\n" + strings.Repeat("context line\n", 2000) + "</system-reminder>\n" + longPlain,
	longPlain + "\n## My request:\nthe ask",
	longPlain + "<system-reminder>tail</system-reminder>",
}

func TestUserWordsSameAsBefore(t *testing.T) {
	cases := slices.Clone(sameWords)
	for _, lead := range beforeInjected {
		cases = append(cases, lead, lead+" words", lead+"\n"+lead, "<system-reminder>r</system-reminder>"+lead)
	}
	for _, s := range cases {
		if got, want := userWords(s), beforeUserWords(s); got != want {
			t.Errorf("userWords(%.60q) = %.60q, before %.60q", s, got, want)
		}
	}
}

func TestTurnInSameAsBefore(t *testing.T) {
	text := func(s string) chat.Part { return chat.Part{Kind: chat.Text, Text: s} }
	parts := [][]chat.Part{
		nil,
		{text("")},
		{text("hello")},
		{text("<system-reminder>r</system-reminder>")},
		{text("<system-reminder>r</system-reminder>"), text("hello")},
		{text("<environment_context>x"), text("## My request:\n")},
		{text(longPlain[:2048])},
		{{Kind: chat.Image}},
		{{Kind: chat.File}},
		{{Kind: chat.ToolResult, CallID: "c1", Text: "42"}},
		{text("hello"), {Kind: chat.ToolResult, CallID: "c1"}},
	}
	roles := []string{"user", "assistant", "system", "tool"}
	var msgs []chat.Message
	for i := range 300 {
		msgs = append(msgs, chat.Message{Role: roles[(i*7+i/5)%len(roles)], Parts: parts[(i*3+i/7)%len(parts)]})
		for start := range min(len(msgs), 3) {
			turn, within := turnIn(msgs[start:])
			wantTurn, wantWithin := beforeTurnIn(msgs[start:])
			if turn != wantTurn || within != wantWithin {
				t.Fatalf("messages %d..%d: turn %d within %v, before turn %d within %v", start, len(msgs), turn, within, wantTurn, wantWithin)
			}
		}
	}
}

func TestUserWordsPlainTextAllocatesLittle(t *testing.T) {
	const runs = 50
	msg := chat.Message{Role: "user", Parts: []chat.Part{{Kind: chat.Text, Text: longPlain}}}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for range runs {
		_, _ = turnIn([]chat.Message{msg})
	}
	runtime.ReadMemStats(&after)
	if per := (after.TotalAlloc - before.TotalAlloc) / runs; per > 16<<10 {
		t.Fatalf("turnIn over %d bytes of plain words allocates %d bytes, want at most %d", len(longPlain), per, 16<<10)
	}
}

func FuzzUserWordsSameAsBefore(f *testing.F) {
	for _, s := range sameWords {
		if len(s) < 4096 {
			f.Add(s)
		}
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got, want := userWords(s), beforeUserWords(s); got != want {
			t.Fatalf("userWords(%q) = %q, before %q", s, got, want)
		}
	})
}
