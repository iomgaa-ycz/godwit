package main

import (
	"html"
	"regexp"
	"slices"
	"strings"
)

var (
	htmlDoctype     = regexp.MustCompile(`(?i)^<!doctype[ \t\r\n\f]+html[ \t\r\n\f]*>`)
	htmlTagName     = regexp.MustCompile(`^</?([A-Za-z][^ \t\r\n\f/>]*)`)
	htmlSeparator   = regexp.MustCompile(`^[ \t\r\n\f/]*`)
	htmlName        = regexp.MustCompile(`^=?[^ \t\r\n\f/>=]*`)
	htmlValue       = regexp.MustCompile(`^[ \t\r\n\f]*=[ \t\r\n\f]*(?:"([^"]*)"|'([^']*)'|([^"' \t\r\n\f>][^ \t\r\n\f>]*)?)`)
	htmlCommentEnd  = regexp.MustCompile(`^<!--(?:-?>|(?s:.*?)--!?>)`)
	htmlHandler     = regexp.MustCompile(`^on[a-z]+$`)
	htmlLink        = regexp.MustCompile(`(?i)^[\x00-\x20]*j[\t\r\n]*a[\t\r\n]*v[\t\r\n]*a[\t\r\n]*s[\t\r\n]*c[\t\r\n]*r[\t\r\n]*i[\t\r\n]*p[\t\r\n]*t[\t\r\n]*:`)
	htmlScripts     = []string{"", "module", "text/javascript", "application/javascript"}
	htmlDataTypes   = []string{"application/json", "application/ld+json", "importmap", "speculationrules"}
	htmlRaw         = []string{"script", "style", "textarea", "title", "xmp", "iframe", "noembed", "noframes", "noscript"}
	htmlForeign     = []string{"svg", "math"}
	htmlTextOnly    = []string{"title", "desc", "style", "script", "mi", "mo", "mn", "ms", "mtext"}
	htmlNotForeign  = []string{"textarea", "xmp", "iframe", "noembed", "noframes", "noscript", "select", "foreignobject", "annotation-xml"}
	htmlChoices     = []string{"option", "optgroup", "hr"}
	htmlUnsupported = []string{"plaintext", "frameset"}
)

type htmlAttribute struct {
	name   string
	value  string
	offset int
}

type htmlTag struct {
	name       string
	closing    bool
	empty      bool
	attributes []htmlAttribute
	length     int
}

type htmlScanner struct {
	scan     *scan
	source   string
	lines    lineIndex
	pos      int
	foreign  []string
	choosing bool
}

func scanHTML(s *scan, source string) {
	h := &htmlScanner{scan: s, source: source, lines: lineIndex{source}}
	for {
		offset := strings.IndexByte(source[h.pos:], '<')
		if offset < 0 {
			break
		}
		h.pos += offset
		if problem := h.markup(source[h.pos:]); problem != "" {
			s.unparsable(h.lines.at(h.pos), &sourceError{h.pos, problem})
			return
		}
	}
	if len(h.foreign) > 0 {
		s.unparsable(h.lines.at(len(source)), &sourceError{len(source), "unterminated " + h.foreign[0] + " element"})
	}
}

func (h *htmlScanner) markup(rest string) string {
	line := h.lines.at(h.pos)
	switch {
	case strings.HasPrefix(rest, "<!--"):
		text := htmlCommentEnd.FindString(rest)
		if text == "" {
			return "unterminated comment"
		}
		h.scan.comment(line, text, "<!--", "-->")
		h.pos += len(text)
	case htmlDoctype.MatchString(rest):
		h.pos += len(htmlDoctype.FindString(rest))
	case htmlTagName.MatchString(rest):
		tag := parseHTMLTag(rest)
		if tag == nil {
			return "unterminated tag"
		}
		return h.element(tag, line)
	case strings.HasPrefix(rest, "<!") || strings.HasPrefix(rest, "<?") || strings.HasPrefix(rest, "</"):
		h.scan.prohibit(line, "")
		h.pos += 2
	default:
		h.pos++
	}
	return ""
}

func parseHTMLTag(text string) *htmlTag {
	name := htmlTagName.FindStringSubmatch(text)
	tag := &htmlTag{name: strings.ToLower(name[1]), closing: text[1] == '/'}
	for pos := len(name[0]); ; {
		separator := htmlSeparator.FindString(text[pos:])
		pos += len(separator)
		if pos == len(text) {
			return nil
		}
		if text[pos] == '>' {
			tag.empty, tag.length = strings.HasSuffix(separator, "/"), pos+1
			return tag
		}
		attribute := htmlAttribute{name: strings.ToLower(htmlName.FindString(text[pos:]))}
		pos += len(attribute.name)
		if match := htmlValue.FindStringSubmatch(text[pos:]); match != nil {
			pos += len(match[0])
			attribute.value = match[1] + match[2] + match[3]
			attribute.offset = pos - len(match[0]) + strings.LastIndex(match[0], attribute.value)
			if attribute.value == "" && strings.IndexAny(text[pos:], `"'`) == 0 {
				return nil
			}
		}
		tag.attributes = append(tag.attributes, attribute)
	}
}

func (h *htmlScanner) element(tag *htmlTag, line int) string {
	for _, attribute := range tag.attributes {
		h.attribute(attribute, h.lines.at(h.pos+attribute.offset))
	}
	if tag.closing {
		return h.closing(tag, line)
	}
	if problem := h.nesting(tag); problem != "" {
		return problem
	}
	h.pos += tag.length
	if tag.empty && len(h.foreign) > 0 {
		return ""
	}
	if slices.Contains(htmlRaw, tag.name) {
		return h.raw(tag)
	}
	return ""
}

func (h *htmlScanner) closing(tag *htmlTag, line int) string {
	if len(tag.attributes) > 0 {
		h.scan.prohibit(line, "")
	}
	h.pos += tag.length
	if last := len(h.foreign) - 1; last >= 0 {
		if h.foreign[last] != tag.name {
			return "unbalanced tags inside " + h.foreign[0]
		}
		h.foreign = h.foreign[:last]
	}
	h.choosing = h.choosing && tag.name != "select"
	return ""
}

func (h *htmlScanner) nesting(tag *htmlTag) string {
	unsupported := "<" + tag.name + "> is not supported here"
	switch depth := len(h.foreign); {
	case slices.Contains(htmlUnsupported, tag.name), h.choosing && !slices.Contains(htmlChoices, tag.name):
		return unsupported
	case depth > 0 && (slices.Contains(htmlNotForeign, tag.name) || slices.Contains(htmlTextOnly, h.foreign[depth-1])):
		return unsupported
	case (depth > 0 || slices.Contains(htmlForeign, tag.name)) && !tag.empty:
		h.foreign = append(h.foreign, tag.name)
	}
	h.choosing = h.choosing || tag.name == "select"
	return ""
}

func (h *htmlScanner) raw(tag *htmlTag) string {
	rest := h.source[h.pos:]
	end := regexp.MustCompile(`(?i)</` + tag.name + `[ \t\r\n\f/>]`).FindStringIndex(rest)
	if end == nil {
		return "unterminated " + tag.name + " element"
	}
	content, line := rest[:end[0]], h.lines.at(h.pos)
	if len(h.foreign) > 0 {
		content = html.UnescapeString(content)
	} else {
		h.pos += end[0]
	}
	switch tag.name {
	case "script":
		return h.script(tag, content, line)
	case "style":
		h.scan.embedded(languageCSS, content, line)
	case "noscript":
		h.scan.embedded(languageHTML, content, line)
	}
	return ""
}

func (h *htmlScanner) script(tag *htmlTag, content string, line int) string {
	kind := ""
	for _, attribute := range slices.Backward(tag.attributes) {
		if attribute.name == "type" {
			kind = strings.ToLower(strings.TrimSpace(html.UnescapeString(attribute.value)))
		}
	}
	data := slices.Contains(htmlDataTypes, kind)
	switch {
	case strings.Contains(content, "<!--"):
		return "HTML-style comment in script code"
	case !data && !slices.Contains(htmlScripts, kind):
		return "unknown script type"
	case !data:
		h.scan.embedded(languageTS, content, line)
	}
	return ""
}

func (h *htmlScanner) attribute(attribute htmlAttribute, line int) {
	value := html.UnescapeString(attribute.value)
	switch {
	case attribute.name == "style":
		h.scan.embedded(languageCSS, value, line)
	case attribute.name == "srcdoc":
		h.scan.embedded(languageHTML, value, line)
	case htmlHandler.MatchString(attribute.name):
		h.scan.embedded(languageTS, value, line)
	case htmlLink.MatchString(value):
		h.scan.reject(line, ruleUnparsable, "move the code of a javascript: link into a script")
	}
}

func (s *scan) embedded(language, content string, line int) {
	inner := &scan{path: s.path, language: language}
	switch language {
	case languageTS:
		lexed := lexTS(content, false)
		lines := lineIndex{content}
		for _, comment := range lexed.comments {
			inner.prohibit(lines.at(comment.start), comment.text)
		}
		for _, offset := range lexed.standingTexts(false) {
			inner.reject(lines.at(offset), ruleDocstring, messageDocstring)
		}
		if lexed.problem != nil {
			inner.unparsable(lines.at(lexed.problem.offset), lexed.problem)
		}
	case languageCSS:
		scanCSS(inner, content)
	case languageHTML:
		scanHTML(inner, content)
	}
	for _, external := range inner.externals {
		inner.reject(external.line, ruleExternal, "move the EXTERNAL comment to an HTML comment or a file of its own")
	}
	for _, item := range inner.findings {
		s.reject(line+item.line-1, item.rule, item.message)
	}
}
