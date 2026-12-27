package chat_test

import (
	"net/http"
	"strings"
	"testing"
)

const versioned = "glm-5.3-flash-0927"

func TestReplyKeepsTheUpstreamsModelNonStream(t *testing.T) {
	sample := readSample(t, "glm_nonstream.json")
	if strings.Count(string(sample), `"model":"`+model+`"`) != 1 {
		t.Fatal("glm_nonstream.json does not name the model once, as recorded")
	}
	sent := strings.Replace(string(sample), `"model":"`+model+`"`, `"model":"`+versioned+`"`, 1)
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { jsonReply(w, http.StatusOK, sent) })
	w := worldOn(t, u, options{})
	r := w.call(request(false, ""))
	if r.status != http.StatusOK || string(r.body) != sent {
		t.Fatalf("status %d, body %q; want 200 and the upstream body, which names %s", r.status, r.body, versioned)
	}
	w.wantFailures()
}

func TestReplyKeepsTheUpstreamsModelStream(t *testing.T) {
	all, usageFrame := openAIFrames(t)
	sent := make([]string, len(all))
	for i, f := range all {
		sent[i] = strings.ReplaceAll(f, `"model":"`+model+`"`, `"model":"`+versioned+`"`)
	}
	if sent[0] == all[0] {
		t.Fatal("the frames do not name the model, as recorded")
	}
	u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { sse(w, sent...) })
	w := worldOn(t, u, options{})
	r := w.call(request(true, ""))
	want := strings.Replace(strings.Join(sent, ""), strings.ReplaceAll(usageFrame, `"model":"`+model+`"`, `"model":"`+versioned+`"`), "", 1)
	if r.status != http.StatusOK || string(r.body) != want {
		t.Fatalf("status %d, body\n%s\nwant\n%s", r.status, r.body, want)
	}
	w.wantFailures()
}
