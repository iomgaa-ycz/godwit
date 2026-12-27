package main

import (
	"bytes"
	"encoding/json"
	"regexp"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

var (
	eventIDShape     = regexp.MustCompile(`^ev-[a-z_]+-[0-9]{13}-[0-9a-f]{32}$`)
	eventPolicyShape = regexp.MustCompile(`(?s)^.+$`)

	eventImpacts = []string{
		ledgerapi.ImpactAbsorbed, ledgerapi.ImpactWaited, ledgerapi.ImpactUnsaved,
		ledgerapi.ImpactOther, ledgerapi.ImpactMoved, ledgerapi.ImpactStillWaiting,
	}
	eventKind    = adminEnum(ledgerapi.PoolEventKinds()...)
	eventImpact  = adminEnum(eventImpacts...)
	eventChannel = adminEnum(ledgerapi.ChannelCooldown, ledgerapi.ChannelBreaker, ledgerapi.ChannelCredential)
	eventRecover = adminEnum(ledgerapi.RecoveryOver, ledgerapi.RecoveryOpen, ledgerapi.RecoveryPerson)
	eventHeader  = adminFields{
		"snapshot_at": adminSnapshotAt, "window": adminCallsFields["window"], "partial": callFlag, "events_config": adminConfigFields["events"],
	}
	adminEventFields = adminFields{
		"id": callMatch(eventIDShape, false), "kind": eventKind, "started_at": callRecordTime, "ended_at": callTimeOrNull,
		"accounts": adminStringList, "models": adminStringList,
		"account_spans": adminList(adminFields{
			"account": adminScalar[string], "channel": eventChannel, "started_at": callRecordTime, "ended_at": callTimeOrNull,
		}.check),
		"policies": adminStringList, "projects": adminStringList, "affected_calls": callCount, "recovery": eventRecover, "recovers_at": callTimeOrNull,
	}
	adminEventsFields = eventFields(eventHeader, adminFields{
		"total": callCount, "offset": callCount, "limit": callLimit, "events": adminList(adminEventFields.check),
	})
	adminEventDetailFields = eventFields(eventHeader, adminFields{
		"event":   adminEventFields.check,
		"impacts": adminList(adminEventImpact),
		"totals": adminFields{
			"absorbed": callCount, "waited": callCount, "unsaved": callCount, "other": callCount, "moved": callCount,
			"still_waiting": callCount, "affected_calls": callCount,
		}.check,
	})
)

func eventFields(parts ...adminFields) adminFields {
	out := adminFields{}
	for _, part := range parts {
		for name, check := range part {
			out[name] = check
		}
	}
	return out
}

func adminEventImpact(data json.RawMessage) bool {
	return adminFields{
		"project": adminScalar[string], "impact": eventImpact, "code": callText, "policy": callMatch(eventPolicyShape, false),
		"calls": callPositive, "filter": adminEventFilter,
	}.check(data)
}

func adminEventFilter(data json.RawMessage) bool {
	var value map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimSpace(data), &value) != nil || value == nil {
		return false
	}
	required := adminFields{"event": adminScalar[string], "event_impact": eventImpact, "project": adminScalar[string], "policy": adminScalar[string]}
	optional := adminFields{"code": adminScalar[string], "code_missing": adminEnum("true"), "period": adminEnum("all"), "segment": adminEnum("running")}
	for name, check := range required {
		if !check(value[name]) {
			return false
		}
	}
	for name, raw := range value {
		if _, ok := required[name]; ok {
			continue
		}
		if check, ok := optional[name]; !ok || !check(raw) {
			return false
		}
	}
	return true
}
