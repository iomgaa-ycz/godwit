package session

import (
	"net/http"
	"strings"
	"testing"
)

func decodeSession(t *testing.T, h http.Header, body string) string {
	t.Helper()
	return ID(h, []byte(body))
}

const bs = "\\"

func chatBody(messages string) string {
	return `{"model":"m","messages":` + messages + `}`
}

func TestSessionFromHeader(t *testing.T) {
	body := chatBody(`[{"role":"user","content":"hello"}]`)
	long := strings.Repeat("s", 256)

	h := http.Header{}
	h.Set("X-Session-Id", long)
	if got := decodeSession(t, h, body); got != long {
		t.Errorf("session of %d bytes, want the %d sent", len(got), len(long))
	}

	cases := []struct {
		name string
		set  [][2]string
		want string
	}{
		{"trimmed", [][2]string{{"x-session-id", "  abc  "}}, "abc"},
		{"the first in the list wins", [][2]string{{"x-session-id", "late"}, {"x-opencode-session", "early"}}, "early"},
		{"the list's order, the middle of it", [][2]string{{"x-conversation-id", "later"}, {"x-claude-code-session-id", "sooner"}}, "sooner"},
		{"an empty value is passed over", [][2]string{{"x-opencode-session", ""}, {"x-session-affinity", "   "}, {"x-session-id", "abc"}}, "abc"},
		{"with an underscore", [][2]string{{"session_id", "u_1"}}, "u_1"},
		{"the last in the list", [][2]string{{"x-deepseek-harness-session-id", "d-1"}}, "d-1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := http.Header{}
			for _, kv := range c.set {
				h.Set(kv[0], kv[1])
			}
			if got := decodeSession(t, h, body); got != c.want {
				t.Errorf("session %q, want %q", got, c.want)
			}
		})
	}
}

func TestSessionFromFirstUserMessage(t *testing.T) {
	const (
		hello = "godwit-b5344ebd07750817371cf467"
		hullo = "godwit-27b5cb8d015acc365c71ab7c"
	)
	cases := []struct {
		name     string
		messages string
		want     string
	}{
		{"first user message among others", `[{"role":"system","content":"be brief"},{"role":"user","content":"hello"},{"role":"assistant","content":"hi"},{"role":"user","content":"more"}]`, hello},
		{"the same first message, other turns after it", `[{"role":"user","content":"hello"},{"role":"assistant","content":"x"},{"role":"user","content":"something else"}]`, hello},
		{"another first message", `[{"role":"user","content":"hullo"}]`, hullo},
		{"the bytes as the body has them, white space too", `[{"role": "user",  "content": "hello"}]`, "godwit-fd6970940ba6d6df52534f88"},
		{"non-ASCII characters as written", `[{"role":"user","content":"你好世"}]`, "godwit-0868abe6c1fc7f5969d01660"},

		{"an escape sequence stays as written", `[{"role":"user","content":"` + bs + `u4f60` + bs + `u597d"}]`, "godwit-97707e3c40989add82fcce66"},
		{"no user message: the first item", `[{"role":"system","content":"be brief"},{"role":"assistant","content":"hi"}]`, "godwit-8ee9986d7982deca4fba3dce"},

		{"a message with no role is no user's", `[{"content":"x"},{"role":"user","content":"hello"}]`, hello},
	}
	seen := map[string]string{}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := decodeSession(t, nil, chatBody(c.messages))
			if got != c.want {
				t.Errorf("session %q, want %q", got, c.want)
			}
			if !strings.HasPrefix(got, "godwit-") || len(got) != len("godwit-")+24 {
				t.Errorf("session %q is not godwit- and 24 hex digits", got)
			}
			seen[c.name] = got
		})
	}

	if seen[cases[0].name] != seen[cases[1].name] {
		t.Error("two turns of one conversation got different sessions")
	}
	if seen[cases[0].name] == seen[cases[2].name] {
		t.Error("two conversations got one session")
	}
}

func TestConversationIDShapes(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"contents: a turn with no role is a user's", `{"contents":[{"parts":[{"text":"a"}]},{"role":"model","parts":[]}]}`, "godwit-f1e215563b50b9fa5d218b94"},
		{"contents: the model's turn is passed over", `{"contents":[{"role":"model","parts":[]},{"parts":[{"text":"hi"}]}]}`, "godwit-d1a8b705a92d113a0ffbd497"},
		{"contents: an empty role is a user's", `{"contents":[{"role":"model"},{"role":"","parts":[{"text":"e"}]}]}`, "godwit-72ada4ff5df15780d1db03bb"},
		{"messages come before contents", `{"messages":[{"role":"user","content":"hello"}],"contents":[{"role":"user","content":"other"}]}`, "godwit-b5344ebd07750817371cf467"},
		{"contents that is no array is no turns", `{"contents":"x","messages":[{"role":"user","content":"hello"}]}`, "godwit-b5344ebd07750817371cf467"},
		{"input: the user's turn", `{"input":[{"role":"assistant","content":"first"},{"role":"user","content":"q"}]}`, "godwit-34089b3faae067b7f32794ad"},
		{"input: no user, the first turn", `{"input":[{"role":"assistant","content":"first"}]}`, "godwit-0377edb074974f9838f4339e"},
		{"input when messages is empty", `{"messages":[],"input":[{"role":"user","content":"q"}]}`, "godwit-34089b3faae067b7f32794ad"},
		{"input that is a string: the string itself, quotes too", `{"input":"just a string"}`, "godwit-3fe01def54b1c6cd795b2ebf"},
		{"a turn that is no object is no user's", `{"messages":["str",{"role":"user","content":"hello"}]}`, "godwit-b5344ebd07750817371cf467"},
		{"none of the fields: the whole body", `{"foo":1}`, "godwit-37a76343c8e3c695feeaadfe"},

		{"a body that does not decode: the whole body", `not json`, "godwit-7ccfa1fbf3940e6f0c0375d8"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ID(nil, []byte(c.body)); got != c.want {
				t.Errorf("session %q, want %q", got, c.want)
			}
		})
	}

	h := http.Header{}
	h.Set("x-session-id", "from-the-agent")
	if got := ID(h, []byte(`not json`)); got != "from-the-agent" {
		t.Errorf("session %q, want the header's", got)
	}
}

func TestSessionHeaderPassedOver(t *testing.T) {
	const hello = "godwit-b5344ebd07750817371cf467"
	body := chatBody(`[{"role":"user","content":"hello"}]`)
	long := strings.Repeat("s", 300)
	cases := []struct {
		name string
		set  [][2]string
		want string
	}{
		{"300 bytes, the next header is used", [][2]string{{"x-opencode-session", long}, {"x-session-id", "next"}}, "next"},
		{"257 bytes, the next header is used", [][2]string{{"x-opencode-session", strings.Repeat("s", 257)}, {"x-session-id", "next"}}, "next"},
		{"257 bytes of two-byte characters is over, 128 characters", [][2]string{{"x-opencode-session", strings.Repeat("é", 128) + "s"}, {"x-session-id", "next"}}, "next"},
		{"128 two-byte characters is 256 bytes, used", [][2]string{{"x-opencode-session", strings.Repeat("é", 128)}}, strings.Repeat("é", 128)},
		{"a control character in the middle", [][2]string{{"x-opencode-session", "a\x01b"}, {"x-session-id", "next"}}, "next"},
		{"a tab in the middle", [][2]string{{"x-opencode-session", "a\tb"}, {"x-session-id", "next"}}, "next"},
		{"a DEL character", [][2]string{{"x-opencode-session", "a\x7fb"}, {"x-session-id", "next"}}, "next"},
		{"a long one and a control one, then a good one", [][2]string{{"x-opencode-session", long}, {"x-session-affinity", "a\x00b"}, {"x-conversation-id", "last"}}, "last"},
		{"none usable: the first user message", [][2]string{{"x-opencode-session", long}, {"x-session-id", "a\x01b"}}, hello},
		{"the only header is too long: the first user message", [][2]string{{"x-session-id", long}}, hello},
		{"spaces do not count against the limit once trimmed", [][2]string{{"x-session-id", "  " + strings.Repeat("s", 256) + "  "}}, strings.Repeat("s", 256)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := http.Header{}
			for _, kv := range c.set {
				h.Set(kv[0], kv[1])
			}
			if got := decodeSession(t, h, body); got != c.want {
				t.Errorf("session %q, want %q", got, c.want)
			}
		})
	}
}
