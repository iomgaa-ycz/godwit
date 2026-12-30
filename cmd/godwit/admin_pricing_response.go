package main

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
)

const rateAttribution = "Derived from European Central Bank euro reference rates, converted to a US dollar base: https://www.ecb.europa.eu/stats/policy_and_exchange_rates/euro_reference_exchange_rates/html/index.en.html"

var (
	pricingCurrency = adminPattern(regexp.MustCompile(`^[A-Z]{3}$`))
	pricingDecimal  = adminPattern(regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]*[1-9])?$`))
	pricingVersion  = adminPattern(regexp.MustCompile(`^[0-9a-f]{12}$`))
	pricingAccount  = adminNullable(adminEnum("account_model", "account_default", "model_default", "catalog", "highest_known"))
	pricingStatus   = adminNullable(adminEnum("priced", "unpriced", "no_usage", "exempt"))
	pricingRate     = adminEnum("config", "live", "builtin")
	callMicros      = adminNullable(callInteger(0, 1<<53-1))

	pricingRateFields = adminFields{
		"currency": adminNullable(pricingCurrency), "display_currency": adminNullable(pricingCurrency),
		"display_rate": adminNullable(pricingDecimal), "display_rate_source": adminNullable(pricingRate),
		"display_rate_at": callTimeOrNull, "display_rate_stale": adminNullable(callFlag),
	}
	pricingListFields = adminFields{"list_cost_micros": callMicros, "list_unpriced": adminNullable(callFlag)}
	pricingCallFields = eventFields(pricingListFields, adminFields{
		"cost_micros": callMicros, "failed_cost_micros": callMicros, "blocked_cost_micros": callMicros, "pricing_status": pricingStatus,
	})

	pricingPrice  = adminNullable(eventFields(pricingAmounts, adminFields{"tiers": adminList(eventFields(pricingAmounts, adminFields{"above": callPositive}).check)}).check)
	pricingAmount = callInteger(0, 1e12)

	pricingAmounts = adminFields{
		"input": pricingAmount, "output": pricingAmount, "cache_read": pricingAmount, "cache_write": pricingAmount, "cache_write_1h": pricingAmount,
	}
	adminPricingFields = eventFields(pricingRateFields, adminFields{
		"snapshot_at": adminSnapshotAt, "currency": pricingCurrency,
		"price_version": pricingVersion, "catalog_version": pricingVersion, "catalog_source": adminEnum("live", "builtin"),
		"catalog_fetched_at": callRecordTime, "catalog_stale": callFlag, "catalog_last_error_at": callTimeOrNull, "fx_last_error_at": callTimeOrNull,
		"conversion_rates": adminList(adminFields{
			"currency": pricingCurrency, "rate": pricingDecimal, "rate_source": pricingRate, "rate_at": callTimeOrNull,
		}.check),
		"cost_log": adminFields{
			"storage": adminEnum("file", "memory"), "write_errors": callCount, "dropped": callCount, "last_error_at": callTimeOrNull,
		}.check,
		"models": adminList(adminFields{
			"upstream_model": teamText, "list_price": pricingPrice,
			"accounts": adminList(adminFields{
				"account": teamText, "price": pricingPrice, "price_source": pricingAccount, "discovered": callFlag,
			}.check),
		}.check),
		"unmatched_accounts": adminList(teamText),
	})
)

func writeRateAttribution(out io.Writer, data []byte) error {
	var answer struct {
		Source string `json:"display_rate_source"`
		Rates  []struct {
			Source string `json:"rate_source"`
		} `json:"conversion_rates"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return fmt.Errorf("decode exchange rate sources: %w", err)
	}
	sources := []string{answer.Source}
	for _, rate := range answer.Rates {
		sources = append(sources, rate.Source)
	}
	if !slices.Contains(sources, "live") && !slices.Contains(sources, "builtin") {
		return nil
	}
	if _, err := io.WriteString(out, rateAttribution+"\n"); err != nil {
		return fmt.Errorf("write exchange rate attribution: %w", err)
	}
	return nil
}
