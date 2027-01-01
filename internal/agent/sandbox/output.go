package sandbox

import (
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	keepOutput     = 16 << 20
	maxResultUnits = 50000
	emptyResult    = "(completed with no output)"
)

type sink struct {
	limit int
	data  []byte
	extra int
}

func (s *sink) Write(p []byte) (int, error) {
	n := len(p)
	room := min(s.limit-len(s.data), len(p))
	s.data = append(s.data, p[:room]...)
	s.extra += countUnits(p[room:])
	return n, nil
}

func (s *sink) text() string {
	return validText(s.data)
}

func validText(data []byte) string {
	return strings.ToValidUTF8(string(data), "\uFFFD")
}

func countUnits(p []byte) int {
	n := 0
	for _, b := range p {
		if b&0xC0 != 0x80 {
			n++
		}
		if b >= 0xF0 {
			n++
		}
	}
	return n
}

func trimEnd(s string) string {
	return strings.TrimRightFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' })
}

func truncateResult(text string, extra int) string {
	total := pytext.UTF16Len(text) + extra
	if total <= maxResultUnits {
		return text
	}
	return pytext.UTF16Prefix(text, maxResultUnits) + "\n...(truncated, total " + itoa(total) + " chars)"
}

type lineWriter struct {
	line  func(number int, text []byte)
	rest  []byte
	count int
	limit int
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for {
		at := indexNewline(p)
		if at < 0 {
			w.keep(p)
			return n, nil
		}
		w.keep(p[:at])
		w.end()
		p = p[at+1:]
	}
}

func (w *lineWriter) keep(p []byte) {
	if room := w.limit - len(w.rest); room > 0 {
		w.rest = append(w.rest, p[:min(room, len(p))]...)
	}
}

func (w *lineWriter) end() {
	w.count++
	w.line(w.count, w.rest)
	w.rest = w.rest[:0]
}

type firstLine struct {
	found   func(line string)
	next    io.Writer
	line    []byte
	done    bool
	refused bool
}

func (w *firstLine) Write(p []byte) (int, error) {
	n := len(p)
	if !w.done {
		at := indexNewline(p)
		if at < 0 {
			w.line = append(w.line, p...)
			return n, nil
		}
		w.done = true
		line := string(append(w.line, p[:at]...))
		if _, err := strconv.ParseUint(line, 10, 32); err == nil {
			w.found(line)
			p = p[at+1:]
		} else {
			w.refused = stoppedContainer(line)
			p = append([]byte(line), p[at:]...)
		}
	}
	if len(p) > 0 && !w.refused {
		if _, err := w.next.Write(p); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func (w *firstLine) flush() error {
	if w.done || len(w.line) == 0 {
		return nil
	}
	if w.refused = stoppedContainer(string(w.line)); w.refused {
		return nil
	}
	_, err := w.next.Write(w.line)
	return err
}

func stoppedContainer(answer string) bool {
	for _, sign := range [...]string{"is not running", "exec in a stopped", "exec in a deleted", "no running task"} {
		if strings.Contains(answer, sign) {
			return true
		}
	}
	return false
}
