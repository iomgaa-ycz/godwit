package godwit

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const deadlineHeader = "X-Godwit-Deadline"

type controls struct {
	project  string
	policy   string
	deadline time.Duration
}

// Seconds converts a number of seconds, such as a value from a configuration
// file, to a deadline. It rejects numbers that are not finite, that are shorter
// than one nanosecond, and that do not fit a [time.Duration].
func Seconds(seconds float64) (time.Duration, error) {
	nanoseconds := seconds * float64(time.Second)
	if !(nanoseconds >= 1 && nanoseconds < math.MaxInt64) {
		return 0, errors.New("godwit: seconds must be a positive finite number that fits a time.Duration")
	}
	return time.Duration(math.Round(nanoseconds)), nil
}

func (c controls) override(project, policy *string, deadline *time.Duration) (controls, error) {
	var err error
	if project != nil {
		if c.project, err = headerValue("Project", *project); err != nil {
			return controls{}, err
		}
	}
	if policy != nil {
		if c.policy, err = headerValue("Policy", *policy); err != nil {
			return controls{}, err
		}
	}
	if deadline != nil {
		if _, err = Seconds(deadline.Seconds()); err != nil {
			return controls{}, errors.New("godwit: Deadline must be positive and below 2^63 nanoseconds")
		}
		c.deadline = *deadline
	}
	return c, nil
}

func (c controls) headers() http.Header {
	headers := http.Header{}
	if c.project != "" {
		headers.Set("X-Godwit-Project", c.project)
	}
	if c.policy != "" {
		headers.Set("X-Godwit-Policy", c.policy)
	}
	return headers
}

func headerValue(name, value string) (string, error) {
	if !utf8.ValidString(value) {
		return "", fmt.Errorf("godwit: %s must be valid UTF-8", name)
	}
	value = strings.TrimSpace(value)
	control := func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }
	if value == "" || strings.ContainsFunc(value, control) {
		return "", fmt.Errorf("godwit: %s must not be empty or hold control characters", name)
	}
	return value, nil
}

func formatDeadline(deadline time.Duration) string {
	return strconv.FormatFloat(deadline.Seconds(), 'f', -1, 64)
}
