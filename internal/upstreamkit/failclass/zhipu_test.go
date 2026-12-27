package failclass

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestZonedResetWhitespaceKeepsExistingRules(t *testing.T) {
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	for _, code := range []string{"1308", "1310"} {
		for _, prefix := range []string{"Usage limit reached. Your limit will reset at ", "您的套餐额度已用尽。您的限额将在 "} {
			for _, space := range []string{" ", "\t", "\n", "\r", "\f", "\v", "\u00a0", "\u2003", "\u3000", " \u2003\t"} {
				for _, zone := range []string{"UTC+2,", "GMT+2,", "+02:00", "Z", "z", "重置"} {
					message := prefix + "2026-11-11 09:10:00" + space + zone
					body, err := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": message}})
					if err != nil {
						t.Fatal(err)
					}
					for _, encoded := range []bool{false, true} {
						t.Run(fmt.Sprintf("%s/%s/%q/%s/json=%t", code, prefix, space, zone, encoded), func(t *testing.T) {
							input := []byte(message)
							if encoded {
								input = body
							}

							want := 15 * time.Minute
							if zone == "重置" {
								want = 70 * time.Minute
							} else if (zone == "UTC+2," || zone == "GMT+2,") && (space == " " || !encoded && (space == "\t" || space == "\n" || space == "\r" || space == "\f")) {
								want = 430 * time.Minute
							}
							f := Classify(429, http.Header{}, input, "m", now)
							if f.Cooldown == nil || !f.Cooldown.Until.Equal(now.Add(want)) {
								t.Fatalf("cooldown %+v, want %v", f.Cooldown, now.Add(want))
							}
						})
					}
				}
			}
		}
	}
}

func TestZonedResetAnnotationsKeepExistingRules(t *testing.T) {
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	for _, code := range []string{"1308", "1310"} {
		for _, prefix := range []string{"Usage limit reached. Your limit will reset at ", "您的套餐额度已用尽。您的限额将在 "} {
			for _, stamp := range []string{"2026-11-11 09:10", "2026-11-11 09:10:00"} {
				for _, suffix := range []string{" (UTC+02:00)", " (GMT+2)", " (+02:00)", " [UTC+2]", " （UTC+2）", " EST", " CST", " PDT", " Asia/Shanghai", " 北京时间", ". (UTC+2)", " 重置 (UTC+2)"} {
					message := prefix + stamp + suffix
					body, err := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": message}})
					if err != nil {
						t.Fatal(err)
					}
					for _, encoded := range []bool{false, true} {
						for _, retry := range []bool{false, true} {
							t.Run(fmt.Sprintf("%s/%s/%s/%s/json=%t/retry=%t", code, prefix, stamp, suffix, encoded, retry), func(t *testing.T) {
								input := []byte(message)
								if encoded {
									input = body
								}
								header, want := http.Header{}, 15*time.Minute
								if retry {
									header.Set("Retry-After", "120")
									want = 2 * time.Minute
								}

								f := Classify(429, header, input, "m", now)
								if f.Cooldown == nil || !f.Cooldown.Until.Equal(now.Add(want)) {
									t.Fatalf("cooldown %+v, want %v", f.Cooldown, now.Add(want))
								}
							})
						}
					}
				}
			}
		}
	}
}

func TestBeijingResetPhrasesAndBounds(t *testing.T) {
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	for _, code := range []string{"1308", "1310"} {
		for _, tc := range []struct {
			words string
			wait  time.Duration
		}{
			{"Usage limit reached for 5 hour. Your limit will reset at 2026-11-11 09:10:00", 70 * time.Minute},
			{"Weekly Limit Exhausted. Your limit will reset at 2026-11-11 09:10", 70 * time.Minute},
			{"已达到 5 小时的使用上限。您的限额将在 2026-11-11 09:10:00 重置", 70 * time.Minute},
			{"您的套餐额度已用尽。您的限额将在 2026-11-11 09:10 重置", 70 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11 09:10:00 UTC+2,", 430 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-13-11 09:10:00", 15 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-10 09:10:00", 15 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-20 09:10:00", 15 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11 09:10:1", 15 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11 09:10Z", 15 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11T09:10:00.000Z", 15 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11 09:10:00.123+02:00", 15 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11 09:10:00.1 UTC+2,", 15 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11 09:10:00,123 GMT+2,", 15 * time.Minute},
			{"您的套餐额度已用尽。您的限额将在 2026-11-11 09:10:00.123+02:00 重置", 15 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11 09:10:00.", 70 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11 09:10:00!", 70 * time.Minute},
			{"您的套餐额度已用尽。您的限额将在 2026-11-11 09:10:00 重置。", 70 * time.Minute},
			{"Usage limit reached. Your limit will reset at 2026-11-11 09:10:00 tomorrow", 15 * time.Minute},
			{"Usage limit reached. Your usage will reset at 2026-11-11 09:10:00", 15 * time.Minute},
		} {
			for _, escaped := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/escaped=%t", code, tc.words, escaped), func(t *testing.T) {
					message := tc.words
					if escaped {
						message = ""
						for _, r := range tc.words {
							if r > 127 {
								message += fmt.Sprintf(`\u%04x`, r)
							} else {
								message += string(r)
							}
						}
					}
					b := []byte(`{"error":{"code":"` + code + `","message":"` + message + `"}}`)
					if !json.Valid(b) {
						t.Fatal("bad test JSON")
					}
					f := Classify(429, http.Header{}, b, "m", now)
					if f.Cooldown == nil || !f.Cooldown.Until.Equal(now.Add(tc.wait)) {
						t.Fatalf("cooldown %+v, want %v", f.Cooldown, now.Add(tc.wait))
					}
				})
			}
		}
	}
}
