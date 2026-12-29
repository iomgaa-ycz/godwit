package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const routePrefix = "/admin/v1/"

type queryKind string

const (
	queryString  queryKind = "string"
	queryBool    queryKind = "bool"
	queryInteger queryKind = "integer"
	queryEnum    queryKind = "enum"
)

type queryParam struct {
	Name string
	Kind queryKind
	Min  *int64
	Max  *int64
	Enum []string
}

type routeArgs struct {
	path       map[string]string
	query      queryValues
	access     access
	who        principal
	permission string
}

func (a routeArgs) Path(name string) string { return a.path[name] }

type queryValues map[string]string

func (q queryValues) String(name string) (string, bool) {
	v, ok := q[name]
	return v, ok
}

func (q queryValues) Bool(name string) (value, ok bool) {
	v, ok := q[name]
	return v == "true", ok
}

func (q queryValues) Integer(name string) (value int64, ok bool) {
	v, ok := q[name]
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil
}

type routeHandler func(*Handler, http.ResponseWriter, *http.Request, routeArgs)

type route struct {
	Method  string
	Pattern string
	Query   []queryParam
	Handle  routeHandler

	Permission  string
	Open        bool
	BrowserOnly bool
	SlashValues bool

	segments []segment
}

type segment struct {
	text  string
	param bool
}

type routeTable struct {
	routes []route
}

var errRoutePattern = errors.New("invalid route pattern")

func parsePattern(pattern string) ([]segment, error) {
	rest, ok := strings.CutPrefix(pattern, routePrefix)
	if !ok || rest == "" {
		return nil, fmt.Errorf("%w: %q", errRoutePattern, pattern)
	}
	var out []segment
	names := map[string]bool{}
	for part := range strings.SplitSeq(rest, "/") {
		switch {
		case part == "":
			return nil, fmt.Errorf("%w: empty segment in %q", errRoutePattern, pattern)
		case strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}"):
			name := part[1 : len(part)-1]
			if name == "" || strings.ContainsAny(name, "{}") || names[name] {
				return nil, fmt.Errorf("%w: parameter in %q", errRoutePattern, pattern)
			}
			names[name] = true
			out = append(out, segment{text: name, param: true})
		case strings.ContainsAny(part, "{}"):
			return nil, fmt.Errorf("%w: braces in %q", errRoutePattern, pattern)
		default:
			out = append(out, segment{text: part})
		}
	}
	return out, nil
}

func newRouteTable(routes []route) (*routeTable, error) {
	table := &routeTable{routes: make([]route, 0, len(routes))}
	seen := map[string]bool{}
	for _, r := range routes {
		segs, err := parsePattern(r.Pattern)
		if err != nil {
			return nil, err
		}
		if r.Handle == nil || r.Method == "" || seen[r.Method+" "+r.Pattern] {
			return nil, fmt.Errorf("%w: %s %s", errRoutePattern, r.Method, r.Pattern)
		}
		seen[r.Method+" "+r.Pattern] = true
		r.segments = segs
		table.routes = append(table.routes, r)
	}
	slices.SortStableFunc(table.routes, compareRoutes)
	return table, nil
}

func compareRoutes(a, b route) int {
	if n := len(a.segments) - len(b.segments); n != 0 {
		return n
	}
	for i := range a.segments {
		switch {
		case a.segments[i].param == b.segments[i].param:
		case a.segments[i].param:
			return 1
		default:
			return -1
		}
	}
	return 0
}

func (r *route) accepts(i int, part string) bool {
	s := r.segments[i]
	if s.param {
		return part != "" && (r.SlashValues || !strings.Contains(part, "/"))
	}
	return s.text == part
}

func pathSegments(escaped string) ([]string, bool) {
	rest := ""
	if escaped != strings.TrimSuffix(routePrefix, "/") {
		rest = strings.TrimPrefix(escaped, routePrefix)
	}
	parts := strings.Split(rest, "/")
	for i, part := range parts {
		text, err := url.PathUnescape(part)
		if err != nil {
			return nil, false
		}
		parts[i] = text
	}
	return parts, true
}

func (t *routeTable) match(method, escapedPath string) (rt *route, args map[string]string, status int) {
	status = http.StatusNotFound
	parts, ok := pathSegments(escapedPath)
	if !ok {
		return nil, nil, status
	}
	for i := range t.routes {
		candidate := &t.routes[i]
		if len(candidate.segments) != len(parts) {
			continue
		}
		matched := true
		for j := range candidate.segments {
			if !candidate.accepts(j, parts[j]) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		if candidate.Method != method {
			status = http.StatusMethodNotAllowed
			continue
		}
		args = map[string]string{}
		for j, s := range candidate.segments {
			if s.param {
				args[s.text] = parts[j]
			}
		}
		return candidate, args, http.StatusOK
	}
	return nil, nil, status
}

func (q queryParam) accept(value string) bool {
	switch q.Kind {
	case queryString:
		return true
	case queryBool:
		return value == "true" || value == "false"
	case queryEnum:
		return slices.Contains(q.Enum, value)
	case queryInteger:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || strings.HasPrefix(value, "+") || (q.Min != nil && n < *q.Min) || (q.Max != nil && n > *q.Max) {
			return false
		}
		return true
	}
	return false
}

func readQuery(r *http.Request, spec []queryParam) (queryValues, bool) {
	if r.URL.RawQuery != "" && !utf8.ValidString(r.URL.RawQuery) {
		return nil, false
	}
	raw, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, false
	}
	out := queryValues{}
	for name, values := range raw {
		index := slices.IndexFunc(spec, func(p queryParam) bool { return p.Name == name })
		if index < 0 || len(values) != 1 || values[0] == "" || !utf8.ValidString(name) || !utf8.ValidString(values[0]) || !spec[index].accept(values[0]) {
			return nil, false
		}
		out[name] = values[0]
	}
	return out, true
}
