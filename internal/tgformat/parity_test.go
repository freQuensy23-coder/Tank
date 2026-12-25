package tgformat

import (
	"strconv"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func pairs(parts []Chunk) []any {
	out := make([]any, 0, len(parts))
	for _, part := range parts {
		entities := make([]any, 0, len(part.Entities))
		for _, entity := range part.Entities {
			row := record.Record{"type": entity.Type, "offset": entity.Offset, "length": entity.Length}
			if entity.URL != nil {
				row["url"] = *entity.URL
			}
			if entity.Language != nil {
				row["language"] = *entity.Language
			}
			entities = append(entities, row)
		}
		out = append(out, []any{part.Text, entities})
	}
	return out
}

func texts(parts []Chunk) []string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		out = append(out, part.Text)
	}
	return out
}

func handlers() map[string]func(golden.Case) (any, error) {
	return map[string]func(golden.Case) (any, error){
		"formatted_chunks": func(c golden.Case) (any, error) {
			markdown, limit, err := input(c)
			return pairs(markdownChunks(markdown, limit, convert, plainPoint)), err
		},
		"chunks": func(c golden.Case) (any, error) {
			markdown, limit, err := input(c)
			return texts(PlainChunks(markdown, limit)), err
		},
		"telegram_card_html": func(c golden.Case) (any, error) {
			text, _, err := input(c)
			return CardHTML(text), err
		},
	}
}

func input(c golden.Case) (text string, limit int, err error) {
	args, err := golden.Args(c)
	if err != nil {
		return "", 0, err
	}
	text, _ = args[0].(string)
	limit = MessageLimit
	if len(args) > 1 {
		limit, err = strconv.Atoi(record.PyStr(args[1]))
	}
	return text, limit, err
}

func TestParity_formatted_chunks(t *testing.T) {
	golden.Run(t, "testdata/golden/markdown.jsonl.gz", handlers(), golden.CompareOptions{})
}

func TestParity_chunks_and_telegram_card_html(t *testing.T) {
	golden.Run(t, "testdata/golden/text.jsonl.gz", handlers(), golden.CompareOptions{})
}
