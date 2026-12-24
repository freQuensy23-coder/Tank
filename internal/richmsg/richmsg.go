package richmsg

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	TextLimit  = 32768
	blockLimit = 500
)

type dimension struct{ code, label, key string }

func dimensions() [7]dimension {
	return [...]dimension{
		{"D", "Economic directness", "economic_directness"},
		{"M", "Magnitude", "magnitude"},
		{"P", "Permanence", "permanence"},
		{"X", "Distribution expansion", "distribution_expansion"},
		{"F", "Mechanical flows", "mechanical_flows"},
		{"S", "Surprise", "surprise"},
		{"I", "Implementation", "implementation"},
	}
}

func Emphasis(index int, line string) (bold bool, label string) {
	if index == 0 || strings.HasPrefix(line, "── ") || line == "WHY IT MATTERS" {
		return true, ""
	}
	for _, name := range [...]string{
		"WHAT", "VERIFIED", "NOT VERIFIED", "WHO", "MARKET TRUTH", "OUTLOOK", "WHAT TO DO", "WHAT CHANGES THE ACTION", "CONFIDENCE",
	} {
		if strings.HasPrefix(line, name+":") {
			return false, name
		}
	}
	return false, ""
}

func get(value any, key string) (found any, ok bool) {
	switch x := value.(type) {
	case record.Record:
		found, ok = x[key]
	case record.Object:
		found, ok = x.Get(key)
	}
	return found, ok
}

func field(value any, key string) any {
	found, _ := get(value, key)
	return found
}

func Text(value any) string {
	switch x := value.(type) {
	case string:
		return x
	case []any:
		var b strings.Builder
		for _, part := range x {
			b.WriteString(Text(part))
		}
		return b.String()
	}
	for _, key := range [...]string{"text", "alternative_text", "expression"} {
		if found, ok := get(value, key); ok {
			return Text(found)
		}
	}
	return ""
}

func list(value any, key string) []any {
	found, _ := field(value, key).([]any)
	return found
}

func Flatten(message any) string {
	var lines []string
	add := func(line string) {
		if line != "" {
			lines = append(lines, line)
		}
	}
	for _, block := range list(message, "blocks") {
		kind, _ := field(block, "type").(string)
		switch {
		case kind == "table":
			for _, row := range list(block, "cells") {
				add(tableRow(row))
			}
		case kind == "list":
			for _, item := range list(block, "items") {
				label, _ := field(item, "label").(string)
				add(pytext.Strip(label + " " + Flatten(item)))
			}
		case field(block, "blocks") != nil:
			add(Text(field(block, "summary")))
			add(Flatten(block))
		default:
			text := field(block, "text")
			if !record.Truthy(text) {
				text = field(block, "expression")
			}
			add(Text(text))
		}
		add(Text(field(block, "caption")))
	}
	return strings.Join(lines, "\n")
}

func tableRow(row any) string {
	cells, _ := row.([]any)
	texts := make([]string, 0, len(cells))
	for _, cell := range cells {
		texts = append(texts, Text(field(cell, "text")))
	}
	return strings.Join(texts, " | ")
}

func MessageText(message record.Record) string {
	if text := Flatten(message["rich_message"]); text != "" {
		return text
	}
	for _, key := range [...]string{"text", "caption"} {
		if text, _ := message[key].(string); text != "" {
			return text
		}
	}
	return ""
}

func reason(scored any, missing string) any {
	if rationale := field(scored, "rationale"); record.Truthy(rationale) {
		return rationale
	}
	text := field(scored, "reason")
	if !record.Truthy(text) {
		text = missing
	}
	return pytext.Lower(strings.ReplaceAll(record.PyStr(text), "_", " "))
}

func ScoreSummary(assessment record.Record) string {
	var parts []string
	for _, d := range dimensions() {
		scored := field(assessment["dims"], d.key)
		if value := field(scored, "value"); value != nil {
			parts = append(parts, d.code+record.PyStr(value))
			continue
		}
		parts = append(parts, d.code+" n/a ("+record.PyStr(reason(scored, "estimate not supplied"))+")")
	}
	return "Scores " + strings.Join(parts, " · ")
}

func object(pairs ...any) record.Object {
	out := make(record.Object, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		key, _ := pairs[i].(string)
		out = append(out, record.Field{Key: key, Value: pairs[i+1]})
	}
	return out
}

func ScoreTable(assessment record.Record) record.Object {
	header := make([]any, 0, 3)
	for _, label := range [...]string{"Dimension", "Score / 10", "Reason"} {
		header = append(header, object("text", label, "is_header", true, "align", "left", "valign", "top"))
	}
	rows := []any{header}
	for _, d := range dimensions() {
		scored := field(assessment["dims"], d.key)
		score := "Not assessed"
		if value := field(scored, "value"); value != nil {
			score = record.PyStr(value)
		}
		rows = append(rows, []any{
			object("text", d.label, "align", "left", "valign", "top"),
			object("text", score, "align", "center", "valign", "top"),
			object("text", reason(scored, "Explanation not supplied"), "align", "left", "valign", "top"),
		})
	}
	return object("type", "table", "is_bordered", true, "is_striped", true, "is_compact", true, "cells", rows)
}

func Card(text string, assessment record.Record) (record.Object, error) {
	before, after, found := strings.Cut(text, "\n"+ScoreSummary(assessment))
	if !found || after != "" && !strings.HasPrefix(after, "\n") {
		return nil, fault.Value("CARD_LAYOUT: canonical score summary is missing")
	}
	table := ScoreTable(assessment)
	blocks := append(paragraphs(before, 0), table)
	blocks = append(blocks, paragraphs(after, 1)...)
	message := object("blocks", blocks)
	length, count := pytext.Len(Flatten(message)), len(blocks)+len(list(table, "cells"))
	if length > TextLimit || count > blockLimit {
		return nil, fault.Value(
			"CARD_LENGTH: rich message has %d characters and %d blocks; Telegram maximum %d characters and %d blocks",
			length, count, TextLimit, blockLimit,
		)
	}
	return message, nil
}

func paragraphs(text string, first int) []any {
	var blocks []any
	for index, line := range pytext.SplitLines(text) {
		if line == "" {
			continue
		}
		var content any = line
		if bold, label := Emphasis(first+index, line); bold {
			content = object("type", "bold", "text", line)
		} else if label != "" {
			content = []any{object("type", "bold", "text", label+":"), line[len(label)+1:]}
		}
		blocks = append(blocks, object("type", "paragraph", "text", content))
	}
	return blocks
}
