package glmcoding

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func convertDeepSeek(body []byte, observed time.Time) (contract.QuotaSignal, error) {
	var r struct {
		Available *bool `json:"is_available"`
		Infos     *[]struct {
			Currency string `json:"currency"`
			Total    string `json:"total_balance"`
			Granted  string `json:"granted_balance"`
			ToppedUp string `json:"topped_up_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return contract.QuotaSignal{}, errors.New("invalid balance response")
	}
	if r.Available == nil || r.Infos == nil {
		return contract.QuotaSignal{}, errors.New("balance response requires is_available and balance_infos")
	}
	sig := contract.QuotaSignal{ObservedAt: observed, Complete: true}
	for _, b := range *r.Infos {
		sig.Balances = append(sig.Balances, contract.QuotaBalance{Currency: b.Currency, Total: b.Total, Granted: b.Granted, ToppedUp: b.ToppedUp})
	}
	if !*r.Available {
		sig.Windows = []contract.QuotaWindow{{Name: "balance", Used: 100}}
	}
	if err := contract.ValidateQuota(sig); err != nil {
		return contract.QuotaSignal{}, errors.New("invalid balance amounts")
	}
	return sig, nil
}
