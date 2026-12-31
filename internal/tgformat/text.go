package tgformat

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	MessageLimit = 4000
	EmptyText    = "Агент завершил ход без текстового ответа."
)

type Entity = contracts.MessageEntity

type Chunk struct {
	Text     string
	Entities []Entity
}

func UTF16Len(text string) int                  { return pytext.UTF16Len(text) }
func UTF16Prefix(text string, limit int) string { return pytext.UTF16Prefix(text, limit) }
func EscapeHTML(text string) string             { return pytext.EscapeHTML(text) }

func Visible(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool {
		switch {
		case pytext.IsSpace(r), r >= '\u200b' && r <= '\u200f', r >= '\u202a' && r <= '\u202e', r >= '\u2060' && r <= '\u2064':
			return false
		}
		return r != '\u180e' && r != '\u2800' && r != '\ufeff' && r != '\ufffc'
	})
}

func PlainChunks(text string, limit int) []Chunk {
	var parts []Chunk
	add := func(part string) { parts = append(parts, Chunk{Text: part, Entities: []Entity{}}) }
	rest := pytext.Strip(text)
	for UTF16Len(rest) > limit {
		prefix := UTF16Prefix(rest, limit)
		if prefix == "" {
			prefix = pytext.Slice(rest, 0, 1)
		}
		cut := len(prefix)
		line := strings.LastIndexByte(prefix, '\n')
		if line >= 0 && pytext.Len(prefix[:line]) >= pytext.Len(prefix)/2 {
			cut = line
		}
		add(pytext.RStrip(rest[:cut]))
		rest = pytext.LStrip(rest[cut:])
	}
	if rest != "" {
		add(rest)
	}
	if parts == nil {
		add(EmptyText)
	}
	return parts
}

func AlertHTML(text, url string) string {
	html := EscapeHTML(text)
	if url == "" {
		return html
	}
	return html + "\n\n" + `<a href="` + EscapeHTML(url) + `">Source</a>`
}
