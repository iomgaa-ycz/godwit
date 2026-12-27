package anthropic

import (
	"net/http"
	"regexp"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/tidwall/gjson"
)

type prefillKey struct {
	accountID string
	model     string
}

var prefillRefusal = regexp.MustCompile(`(?i)does not support (?:assistant message )?prefill|requests ending with a model turn are not supported`)

func (a *adapter) Prefill(account contract.UpstreamAccount, model string) bool {
	a.prefillMu.RLock()
	defer a.prefillMu.RUnlock()
	return !a.refusedPrefills[prefillKey{accountID: account.ID, model: model}]
}

func (a *adapter) rememberPrefillRefusal(status int, response, request []byte, accountID, model string) {
	if (status != http.StatusBadRequest && status != http.StatusUnprocessableEntity) ||
		!prefillRefusal.Match(response) || !endsWithAssistant(request) {
		return
	}
	a.prefillMu.Lock()
	defer a.prefillMu.Unlock()
	if a.refusedPrefills == nil {
		a.refusedPrefills = make(map[prefillKey]bool)
	}
	a.refusedPrefills[prefillKey{accountID: accountID, model: model}] = true
}

func endsWithAssistant(body []byte) bool {
	messages := gjson.GetBytes(body, "messages").Array()
	if len(messages) == 0 {
		return false
	}
	last := messages[len(messages)-1]
	if last.Get("role").String() != "assistant" {
		return false
	}
	for _, block := range last.Get("content").Array() {
		if block.Get("type").String() == "tool_use" {
			return false
		}
	}
	return true
}

func resumedText(value any) bool {
	r, ok := value.(*ir.Request)
	if !ok || r == nil || !r.Resume || len(r.Messages) == 0 {
		return false
	}
	last := r.Messages[len(r.Messages)-1]
	if last.Role == "assistant" {
		for _, part := range last.Parts {
			if part.Kind == ir.Text && part.Text != "" {
				return true
			}
		}
	}
	return false
}
