package openaichat

import (
	"regexp"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/ir/chat"
)

func turnIn(msgs []chat.Message) (turn int, within bool) {
	answered := false
	for _, m := range msgs {
		if m.Role == "assistant" {
			answered = true
		}
		if m.Role != "user" {
			continue
		}
		said, result := saysAnything(m), false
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

const (
	reminderOpen = "<system-reminder"

	requestHeading = "## My request"
)

var (
	reminders = regexp.MustCompile(`(?s)<system-reminder(?:\s[^>]*)?>.*?</system-reminder>`)

	myRequest = regexp.MustCompile(`(?m)^## My request(?: for Codex)?:[ \t]*\n?`)

	agentsFor = regexp.MustCompile(`^# (\S+\.md) instructions for (\S.*?)[ \t]*\n`)

	injected = []string{
		"<system-reminder", "<environment_context>", "<user_instructions>", "<turn_aborted>",
		"<user_shell_command>", "<subagent_notification>", "<in-app-browser-context",
		"<task-notification>", "<subagent-notification>", "<plugin_reference>",
		"Available agent types for the Agent tool:", "Available agent types and the tools they have access to:",
		"New agent types are now available for the Agent tool:",
		"The TodoWrite tool hasn't been used recently.", "The task tools haven't been used recently.",
		"Conversation rewind applied.", "Workspace rewind applied.",
	}
)

func withoutReminders(text string) string {
	i := strings.Index(text, reminderOpen)
	if i < 0 {
		return text
	}
	return text[:i] + reminders.ReplaceAllString(text[i:], "")
}

func userWords(text string) string {
	t := strings.TrimSpace(withoutReminders(text))
	if strings.Contains(t, requestHeading) {
		if at := myRequest.FindAllStringIndex(t, -1); len(at) > 0 {
			t = strings.TrimSpace(t[at[len(at)-1][1]:])
		}
	}
	if t == "" || agentsFor.MatchString(t) {
		return ""
	}
	for _, lead := range injected {
		if strings.HasPrefix(t, lead) {
			return ""
		}
	}
	return t
}

func saysAnything(m chat.Message) bool {
	for _, p := range m.Parts {
		if p.Kind == chat.Text && userWords(p.Text) != "" {
			return true
		}
	}
	return false
}
