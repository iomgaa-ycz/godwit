package failclass

import (
	"encoding/json"
	"net/http"
	"regexp"
)

func MiniMaxError(body []byte) (int, string, bool) {
	var r struct {
		Base *struct {
			Code *int            `json:"status_code"`
			Msg  json.RawMessage `json:"status_msg"`
		} `json:"base_resp"`
	}
	if json.Unmarshal(body, &r) != nil || r.Base == nil || r.Base.Code == nil || *r.Base.Code == 0 {
		return 0, "", false
	}
	var message string
	if err := json.Unmarshal(r.Base.Msg, &message); err != nil {
		return *r.Base.Code, "", true
	}
	return *r.Base.Code, message, true
}

var miniMaxAuthWords = regexp.MustCompile(`(?i)login fail|invalid.?api.?key|invalid key|authentication|unauthorized|key.*(invalid|expired)|鉴权|认证失败|密钥.*(无效|过期)`)

func MiniMaxStatus(code int, message string) int {
	if code == 1004 || code == 2049 {
		return http.StatusUnauthorized
	}
	body := []byte(message)
	switch {
	case tooLong(http.StatusBadRequest, message):
		return http.StatusBadRequest
	case creditWords.Match(body):
		return http.StatusPaymentRequired
	case usedUpWords.Match(body), rateWords.Match(body):
		return http.StatusTooManyRequests
	case miniMaxAuthWords.Match(body):
		return http.StatusUnauthorized
	default:
		return http.StatusBadGateway
	}
}
