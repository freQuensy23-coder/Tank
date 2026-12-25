package richmsg

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const TextLimit = 32768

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
