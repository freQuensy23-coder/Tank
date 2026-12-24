package entryerrors

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

func member(v any, key string) any {
	switch fields := v.(type) {
	case record.Record:
		return fields[key]
	case record.Object:
		value, _ := fields.Get(key)
		return value
	}
	return nil
}

func printed(v any, key string) string {
	return record.PyStr(member(v, key))
}

func either(first, second any) string {
	if record.Truthy(first) {
		return record.PyStr(first)
	}
	return record.PyStr(second)
}

func headerLines(headers any) []string {
	var lines []string
	add := func(name string, value any) { lines = append(lines, name+": "+record.PyStr(value)) }
	switch list := headers.(type) {
	case record.Object:
		for name, value := range list.Items() {
			add(name, value)
		}
	case record.Record:
		for _, name := range slices.Sorted(maps.Keys(list)) {
			add(name, list[name])
		}
	case []any:
		for _, pair := range list {
			if named, ok := pair.([]any); ok && len(named) == 2 {
				add(record.PyStr(named[0]), named[1])
			}
		}
	}
	return lines
}

func responseLines(status string, headers, body any, size string) []string {
	lines := []string{"Ответ: HTTP " + status}
	if listed := headerLines(headers); len(listed) > 0 {
		lines = append(append(lines, "Заголовки:"), listed...)
	}
	if !record.Truthy(body) {
		return append(lines, "Тело ответа ("+size+"): пусто")
	}
	return append(lines, "Тело ответа ("+size+"):", record.PyStr(body))
}

func runResponseLines(response any, full bool) []string {
	status := strings.TrimRight(printed(response, "status")+" "+shown(member(response, "reason_phrase")), " ")
	if !full {
		return []string{"Ответ: HTTP " + status}
	}
	size := printed(response, "body_bytes") + " байт"
	return responseLines(status, member(response, "headers"), member(response, "body"), size)
}

func diagnosticsLines(diagnostics any, full bool) []string {
	request := member(diagnostics, "request")
	attempts, _ := member(diagnostics, "attempts").([]any)
	lines := []string{
		"Запрос к X: " + printed(request, "method") + " " + printed(request, "url"),
		"Попыток: " + strconv.Itoa(len(attempts)) + "; итог: " + printed(diagnostics, "outcome"),
	}
	if !full {
		answers := make([]string, len(attempts))
		for i, attempt := range attempts {
			answers[i] = either(member(attempt, "status"), member(attempt, "error"))
		}
		return append(lines, "Ответы: "+strings.Join(answers, ", "))
	}
	for _, attempt := range attempts {
		lines = append(lines, "Попытка "+printed(attempt, "attempt")+" · "+printed(attempt, "at")+" · "+
			printed(attempt, "error"))
		response := member(attempt, "response")
		if record.Truthy(response) {
			lines = append(lines, responseLines(printed(response, "status"), member(response, "headers"),
				member(response, "body"), attemptSize(response))...)
		}
	}
	return lines
}

func attemptSize(response any) string {
	size := printed(response, "bodyBytes") + " байт"
	if member(response, "bodyEncoding") == "base64" {
		size += ", base64"
	}
	if record.Truthy(member(response, "decodeError")) {
		size += ", gzip не распакован"
	}
	if record.Truthy(member(response, "bodyTruncated")) {
		size += ", получено не полностью"
	}
	if missing := member(response, "omittedWireBytes"); record.Truthy(missing) {
		size += ", не хватает " + record.PyStr(missing) + " байт"
	}
	if problem := member(response, "readError"); record.Truthy(problem) {
		size += ", " + record.PyStr(problem)
	}
	if record.Truthy(member(response, "redacted")) {
		size += ", учётные данные скрыты"
	}
	return size
}
