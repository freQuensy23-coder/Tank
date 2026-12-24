package redact

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
)

const LoggerKey = "logger"

type handler struct {
	mu     *sync.Mutex
	w      io.Writer
	set    *Set
	level  slog.Level
	name   string
	groups string
	attrs  string
}

func NewHandler(w io.Writer, s *Set, level slog.Level) slog.Handler {
	return &handler{mu: &sync.Mutex{}, w: w, set: s, level: level, name: "tank"}
}

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	minimum := h.level
	if isHTTPClient(h.name) {
		minimum = max(minimum, slog.LevelWarn)
	}
	return level >= minimum
}

func isHTTPClient(name string) bool {
	root, _, _ := strings.Cut(name, ".")
	return root == "httpx" || root == "httpcore"
}

func levelName(level slog.Level) string {
	switch {
	case level < slog.LevelInfo:
		return "DEBUG"
	case level < slog.LevelWarn:
		return "INFO"
	case level < slog.LevelError:
		return "WARNING"
	case level < slog.LevelError+4:
		return "ERROR"
	}
	return "CRITICAL"
}

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	line := *h
	r.Attrs(func(a slog.Attr) bool {
		line.add(line.groups, a)
		return true
	})
	if !line.Enabled(ctx, r.Level) {
		return nil
	}
	var b strings.Builder
	if !r.Time.IsZero() {
		b.WriteString(r.Time.Local().Format("2006-01-02 15:04:05,000 "))
	}
	b.WriteString(levelName(r.Level) + " " + line.name + " ")
	b.WriteString(h.set.Text(r.Message))
	b.WriteString(line.attrs)
	text := h.set.Text(b.String()) + "\n"
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.w, text)
	return err
}

func (h *handler) add(prefix string, a slog.Attr) {
	value := a.Value.Resolve()
	if a.Key == "" && value.Kind() != slog.KindGroup {
		return
	}
	if value.Kind() == slog.KindGroup {
		if a.Key != "" {
			prefix += a.Key + "."
		}
		for _, member := range value.Group() {
			h.add(prefix, member)
		}
		return
	}
	text := h.set.Text(value.String())
	if prefix == "" && a.Key == LoggerKey {
		h.name = text
		return
	}
	if text == "" || strings.ContainsAny(text, " \t\r\n\"=") {
		text = strconv.Quote(text)
	}
	h.attrs += " " + prefix + a.Key + "=" + text
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := *h
	for _, a := range attrs {
		next.add(next.groups, a)
	}
	return &next
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	next := *h
	next.groups += name + "."
	return &next
}
