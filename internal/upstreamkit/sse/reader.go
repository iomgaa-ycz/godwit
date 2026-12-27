package sse

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/httpsend"
)

const maxLine = 32 << 20

type Reader struct {
	sc    *bufio.Scanner
	event string
	data  []string
	eof   bool

	bare bool

	err error

	cut bool
}

func NewReader(r io.Reader) *Reader {
	rd := &Reader{}
	rd.sc = bufio.NewScanner(r)
	rd.sc.Buffer(nil, maxLine)
	rd.sc.Split(rd.scanLines)
	return rd
}

func (s *Reader) scanLines(data []byte, atEOF bool) (int, []byte, error) {
	advance, token, err := bufio.ScanLines(data, atEOF)
	s.cut = advance > 0 && data[advance-1] != '\n'
	return advance, token, err //nolint:wrapcheck
}

func (s *Reader) Next() (string, string, error) {
	flush := func() (string, string, bool) {
		if len(s.data) == 0 {
			s.event = ""
			return "", "", false
		}
		ev, data := s.event, strings.Join(s.data, "\n")
		s.event, s.data = "", nil
		return ev, data, true
	}
	for !s.eof && s.sc.Scan() {
		if s.cut && s.sc.Err() != nil {
			break
		}
		line := s.sc.Text()
		switch {
		case line == "":
			if ev, data, ok := flush(); ok {
				return ev, data, nil
			}
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			s.event = strings.TrimSpace(line[6:])
		case strings.HasPrefix(line, "data:"):
			s.data = append(s.data, strings.TrimPrefix(line[5:], " "))
		case len(s.data) == 0 && (strings.HasPrefix(strings.TrimSpace(line), "{") || strings.HasPrefix(strings.TrimSpace(line), "[")):

			return s.rest(line)
		}
	}
	if !s.eof {
		s.eof = true

		if err := s.sc.Err(); err != nil {
			s.err = fmt.Errorf("read the upstream stream: %w", err)
		}
		if ev, data, ok := flush(); ok {
			return ev, data, nil
		}
	}
	if err := s.err; err != nil {
		s.err = nil
		return "", "", err
	}
	return "", "", io.EOF
}

func (s *Reader) rest(first string) (string, string, error) {
	s.eof, s.bare = true, true
	lines := []string{first}
	n := len(first)
	for n <= httpsend.ErrorBodyMost && s.sc.Scan() {
		lines = append(lines, s.sc.Text())
		n += len(s.sc.Text()) + 1
	}
	if err := s.sc.Err(); err != nil {
		return "", "", fmt.Errorf("read the upstream stream: %w", err)
	}
	return "", strings.Join(lines, "\n"), nil
}

func (s *Reader) Bare() bool { return s.bare }
