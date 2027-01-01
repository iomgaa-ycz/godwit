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
	pricingOrigin   = adminEnum("config", "store")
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
	pricingOverride = adminNullable(eventFields(pricingAmounts, adminFields{
		"currency": pricingCurrency,
		"tiers":    adminListUpTo(16, eventFields(pricingAmounts, adminFields{"above": callPositive}).check),
	}).check)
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
			"list_price_source": adminNullable(adminEnum("model_default", "catalog")), "list_price_origin": adminNullable(pricingOrigin),
			"accounts": adminList(adminFields{
				"account": teamText, "price": pricingPrice, "price_source": pricingAccount,
				"price_origin": adminNullable(pricingOrigin), "discovered": callFlag,
			}.check),
		}.check),
		"unmatched_accounts": adminList(teamText),
		"overrides": adminNullable(adminList(adminFields{
			"account": adminNullable(adminScalar[string]), "upstream_model": adminNullable(adminScalar[string]),
			"price": pricingOverride, "price_rate": adminNullable(pricingDecimal),
			"revision": callInteger(1, 1<<53-1), "updated_at": callRecordTime, "problem": adminNullable(adminEnum("not_convertible")),
		}.check)),
		"account_rates": adminList(adminFields{
			"account": teamText, "price_rate": pricingDecimal, "origin": pricingOrigin,
		}.check),
	})

	pricingTable = adminTableShape{
		list: "models", expand: pricingRows,
		tail: []string{
			"account_rates", "catalog_fetched_at", "catalog_last_error_at", "catalog_source", "catalog_stale", "catalog_version",
			"conversion_rates", "cost_log", "currency", "display_currency", "display_rate", "display_rate_at", "display_rate_source",
			"display_rate_stale", "fx_last_error_at", "overrides", "price_version", "snapshot_at", "unmatched_accounts",
		},
		columns: []adminColumn{
			{header: "UPSTREAM MODEL", field: "upstream_model"},
			{header: "ACCOUNT", field: "account"},
			{header: "INPUT", field: "price.input"},
			{header: "OUTPUT", field: "price.output"},
			{header: "CACHE READ", field: "price.cache_read"},
			{header: "CACHE WRITE", field: "price.cache_write"},
			{header: "CACHE WRITE 1H", field: "price.cache_write_1h"},
			{header: "TIERS", field: "price.tiers"},
			{header: "DISCOVERED", field: "discovered"},
			{header: "SOURCE", cell: priceSourceCell},
		},
	}
)

func adminListUpTo(most int, check adminCheck) adminCheck {
	return func(data json.RawMessage) bool {
		var entries []json.RawMessage
		return json.Unmarshal(data, &entries) == nil && len(entries) <= most && adminList(check)(data)
	}
}

func pricingRows(models []any) []any {
	var rows []any
	for _, value := range models {
		model, _ := value.(map[string]any)
		rows = append(rows, map[string]any{
			"upstream_model": model["upstream_model"], "account": "(list price)", "discovered": emptyCell{},
			"price": model["list_price"], "price_source": model["list_price_source"], "price_origin": model["list_price_origin"],
		})
		accounts, _ := model["accounts"].([]any)
		for _, item := range accounts {
			if row, ok := item.(map[string]any); ok {
				row["upstream_model"] = model["upstream_model"]
				rows = append(rows, row)
			}
		}
	}
	return rows
}

func priceSourceCell(row map[string]any) any {
	source, _ := row["price_source"].(string)
	if origin, ok := row["price_origin"].(string); ok {
		return source + " (" + origin + ")"
	}
	return row["price_source"]
}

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
