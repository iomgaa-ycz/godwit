package failclass

import (
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func TestDeepSeekAuthenticationError(t *testing.T) {
	f := Classify(401, nil, []byte(`{"error":{"message":"Authentication Fails, local placeholder is invalid","type":"authentication_error","param":null,"code":"invalid_request_error"}}`), "deepseek-flash", time.Now())
	if f.Category != contract.SourceDead || f.Status != 401 {
		t.Fatalf("authentication failure treated as request error: %+v", f)
	}
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
}
