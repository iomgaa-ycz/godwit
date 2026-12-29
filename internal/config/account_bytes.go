package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
)

type AccountValidationError struct {
	Message string
	cause   error
}

func (e *AccountValidationError) Error() string { return e.Message }
func (e *AccountValidationError) Unwrap() error { return e.cause }

func ValidAccountID(id string) bool {
	return accountIDRule.MatchString(id) && !strings.HasPrefix(id, ".")
}

func ParseAccountBytes(id string, raw []byte, lists ...account.ListsFunc) (account.Account, error) {
	if !ValidAccountID(id) {
		return account.Account{}, &AccountValidationError{"account: invalid", errors.New("invalid account ID")}
	}
	if !utf8.Valid(raw) {
		return account.Account{}, &AccountValidationError{"definition: invalid", errors.New("account file is not valid UTF-8")}
	}
	a, _, err := parseAccountData(id+accountSuffix, id, raw)
	message := "definition: invalid"
	if err == nil {
		switch {
		case a.Adapter == "":
			message = "adapter: required"
		case len(a.Models) == 0 && !a.AutoModels:
			message = "models: required"
		case a.Template && !a.Credential.IsZero():
			message = "credential: forbidden for template"
		}
		_, err = account.New([]account.Account{a}, lists...)
	}
	if err != nil {
		if message == "definition: invalid" {
			switch {
			case errors.Is(err, account.ErrModelsRequired):
				message = "models: required"
			case errors.Is(err, account.ErrExcludeNeedsAuto):
				message = "exclude_models: requires auto_models"
			case errors.Is(err, account.ErrAutoOnTemplate):
				message = "auto_models: forbidden for template"
			case errors.Is(err, account.ErrExcludeOnTemplate):
				message = "exclude_models: forbidden for template"
			case errors.Is(err, account.ErrExcludeInvalid):
				message = "exclude_models: invalid"
			case errors.Is(err, account.ErrAutoUnsupported):
				message = "auto_models: unsupported by adapter"
			case errors.Is(err, ErrFirstEventWait):
				message = "first_event_wait: invalid"
			case errors.Is(err, ErrEventGapWait):
				message = "event_gap_wait: invalid"
			case errors.Is(err, ErrSourceTags):
				message = "source_tags: invalid"
			case errors.Is(err, ErrSourceTagsOnTemplate):
				message = "source_tags: forbidden for template"
			}
		}
		return account.Account{}, &AccountValidationError{message, fmt.Errorf("validate account: %w", err)}
	}

	a.Settings = append(json.RawMessage(nil), a.Settings...)
	return a, nil
}
