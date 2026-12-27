package contract

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	HeaderDeadline = "X-Godwit-Deadline"

	HeaderPolicy = "X-Godwit-Policy"

	HeaderCacheNamespace = "X-Godwit-Cache-Namespace"

	HeaderCacheBypass = "X-Godwit-Cache-Bypass" //nolint:gosec
)

const (
	HeaderKey = "X-Godwit-Key"

	HeaderDirectKey = "X-Godwit-Direct-Key"

	HeaderProject = "X-Godwit-Project"
)

type Controls struct {
	Policy string

	Deadline time.Duration

	CacheNamespace string

	CacheBypass bool
}

func ParseControls(h http.Header) (Controls, error) {
	var c Controls
	v, ok, err := single(h, HeaderDeadline)
	if err != nil {
		return Controls{}, err
	}
	if ok {
		if c.Deadline, err = parseDeadline(v); err != nil {
			return Controls{}, err
		}
	}
	v, ok, err = single(h, HeaderPolicy)
	if err != nil {
		return Controls{}, err
	}
	if ok {
		if v == "" {
			return Controls{}, fmt.Errorf("%s is empty", HeaderPolicy)
		}
		c.Policy = v
	}
	v, ok, err = single(h, HeaderCacheNamespace)
	if err != nil {
		return Controls{}, err
	}
	if ok {
		if v == "" {
			return Controls{}, fmt.Errorf("%s is empty", HeaderCacheNamespace)
		}
		c.CacheNamespace = v
	}
	v, ok, err = single(h, HeaderCacheBypass)
	if err != nil {
		return Controls{}, err
	}
	if ok {
		switch {
		case strings.EqualFold(v, "true"):
			c.CacheBypass = true
		case strings.EqualFold(v, "false"):
		default:
			return Controls{}, fmt.Errorf("%s is %q, not true or false", HeaderCacheBypass, v)
		}
	}
	return c, nil
}

func single(h http.Header, name string) (string, bool, error) {
	vs := h.Values(name)
	switch len(vs) {
	case 0:
		return "", false, nil
	case 1:
		return strings.TrimSpace(vs[0]), true, nil
	}
	return "", false, fmt.Errorf("%s is given %d times", name, len(vs))
}

var errDeadlineForm = errors.New("not a positive finite decimal number of seconds")

func parseDeadline(v string) (time.Duration, error) {
	bad := func() (time.Duration, error) {
		return 0, fmt.Errorf("%s is %q: %w", HeaderDeadline, v, errDeadlineForm)
	}
	if v == "" || strings.Trim(v, "0123456789.eE+-") != "" {
		return bad()
	}
	secs, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsInf(secs, 0) || math.IsNaN(secs) || secs <= 0 {
		return bad()
	}

	ns := secs * float64(time.Second)
	if ns >= float64(math.MaxInt64) {
		return bad()
	}
	d := time.Duration(ns)
	if d <= 0 {
		return bad()
	}
	return d, nil
}
