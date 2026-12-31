package budgetsapi

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const moneyPlaces = 6

var plainNumber = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

func ParseCap(metric, text string) (int64, error) {
	places := 0
	if metric == MetricListCost {
		places = moneyPlaces
	}
	v, err := parseUnits(text, places, MaxCap)
	if err != nil {
		return 0, fmt.Errorf("cap %w", err)
	}
	return v, nil
}

func parseUnits(text string, places int, most int64) (int64, error) {
	if !plainNumber.MatchString(text) {
		return 0, errors.New("must be a plain decimal number without a sign or an exponent")
	}
	whole, fraction, _ := strings.Cut(text, ".")
	if len(fraction) > places {
		return 0, fmt.Errorf("must have at most %d decimal places", places)
	}
	v, err := strconv.ParseInt(whole+fraction+strings.Repeat("0", places-len(fraction)), 10, 64)
	if err != nil || v > most {
		return 0, fmt.Errorf("must be from 0 to %s", formatUnits(most, places))
	}
	return v, nil
}

func formatUnits(v int64, places int) string {
	digits := strconv.FormatInt(v, 10)
	if places == 0 {
		return digits
	}
	if missing := places + 1 - len(digits); missing > 0 {
		digits = strings.Repeat("0", missing) + digits
	}
	at := len(digits) - places
	return strings.TrimRight(strings.TrimRight(digits[:at]+"."+digits[at:], "0"), ".")
}
