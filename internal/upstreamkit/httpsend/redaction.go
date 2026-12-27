package httpsend

import (
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/redact"
)

const masked = redact.Masked

func keyForms(key contract.Credential) []string { return redact.KeyForms(key) }
