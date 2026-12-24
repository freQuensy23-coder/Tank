package marketdb

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

var (
	tableHead   = regexp.MustCompile(`^CREATE TABLE (?:IF NOT EXISTS )?mkt\.(\w+)\s*\(`)
	columnHead  = regexp.MustCompile("^`?(\\w+)`?\\s+(\\w+)")
	partitionBy = regexp.MustCompile(`PARTITION BY (\S+)`)
	orderBy     = regexp.MustCompile(`ORDER BY \(([^)]*)\)`)
	engineName  = regexp.MustCompile(`ENGINE = (\S+)`)
)

type column struct{ name, kind string }

type table struct {
	name, engine, partition, order string
	columns                        []column
}

func Check(ctx context.Context, ch *clickhouse.Client, database string) error {
	if !databaseName.MatchString(database) {
		return fault.Value("Invalid ClickHouse database name: %s", database)
	}
	client, params := ch.WithDatabase(defaultDatabase), clickhouse.Params{"database": database}
	tables, err := client.Rows(ctx, "SELECT name, engine_full, partition_key, sorting_key FROM system.tables WHERE database = {database:String}", params)
	if err != nil {
		return err
	}
	columns, err := client.Rows(ctx, "SELECT table, name, type FROM system.columns WHERE database = {database:String} ORDER BY table, position", params)
	if err != nil {
		return err
	}
	stored := map[string]*table{}
	for _, row := range tables {
		engine, _, _ := strings.Cut(record.Str(row, "engine_full"), " ")
		stored[record.Str(row, "name")] = &table{
			engine: engine, partition: record.Str(row, "partition_key"), order: record.Str(row, "sorting_key"),
		}
	}
	for _, row := range columns {
		if t := stored[record.Str(row, "table")]; t != nil {
			t.columns = append(t.columns, column{record.Str(row, "name"), record.Str(row, "type")})
		}
	}
	var problems []string
	for _, wanted := range baselineTables() {
		problems = append(problems, wanted.differences(stored[wanted.name])...)
	}
	if len(problems) > 0 {
		return fault.Runtime("The ClickHouse database %s does not have the expected tables: %s", database, strings.Join(problems, "; "))
	}
	return nil
}

func (t table) differences(stored *table) []string {
	if stored == nil {
		return []string{t.name + " is missing"}
	}
	var found []string
	for _, wanted := range t.columns {
		at := slices.IndexFunc(stored.columns, func(c column) bool { return c.name == wanted.name })
		switch {
		case at < 0:
			found = append(found, fmt.Sprintf("%s.%s is missing", t.name, wanted.name))
		case stored.columns[at].kind != wanted.kind:
			found = append(found, fmt.Sprintf("%s.%s is %s and not %s", t.name, wanted.name, stored.columns[at].kind, wanted.kind))
		}
	}
	for _, extra := range stored.columns {
		if !slices.ContainsFunc(t.columns, func(c column) bool { return c.name == extra.name }) {
			found = append(found, fmt.Sprintf("%s.%s is unknown", t.name, extra.name))
		}
	}
	for _, part := range [][3]string{
		{"engine", stored.engine, t.engine}, {"partition key", stored.partition, t.partition}, {"sorting key", stored.order, t.order},
	} {
		if part[1] != part[2] {
			found = append(found, fmt.Sprintf("the %s of %s is %s and not %s", part[0], t.name, part[1], part[2]))
		}
	}
	return found
}

func baselineTables() []table {
	var found []table
	for _, statement := range statements(baseline) {
		head := tableHead.FindStringSubmatchIndex(statement)
		if head == nil {
			continue
		}
		body := statement[head[1]:]
		end := closing(body)
		t := table{name: statement[head[2]:head[3]]}
		for _, definition := range split(body[:end]) {
			if name, kind, ok := parseColumn(definition); ok {
				t.columns = append(t.columns, column{name, kind})
			}
		}
		tail := body[end+1:]
		t.engine, t.partition, t.order = first(engineName, tail), first(partitionBy, tail), first(orderBy, tail)
		found = append(found, t)
	}
	return found
}

func first(pattern *regexp.Regexp, text string) string {
	if match := pattern.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}

func parseColumn(definition string) (name, kind string, ok bool) {
	head := columnHead.FindStringSubmatchIndex(definition)
	if head == nil || strings.HasPrefix(definition, "CONSTRAINT ") {
		return "", "", false
	}
	name, end := definition[head[2]:head[3]], head[5]
	if strings.HasPrefix(definition[end:], "(") {
		end += 1 + closing(definition[end+1:]) + 1
	}
	return name, definition[head[4]:end], true
}

func closing(text string) int {
	at := len(text)
	walk(text, func(i, depth int) bool {
		if text[i] == ')' && depth < 0 {
			at = i
			return false
		}
		return true
	})
	return at
}

func split(text string) []string {
	var parts []string
	start := 0
	walk(text, func(i, depth int) bool {
		if text[i] == ',' && depth == 0 {
			parts, start = append(parts, strings.TrimSpace(text[start:i])), i+1
		}
		return true
	})
	return append(parts, strings.TrimSpace(text[start:]))
}

func walk(text string, visit func(at, depth int) bool) {
	depth := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\'':
			i += lengthUntil(text[i+1:], "'")
			continue
		case '(':
			depth++
		case ')':
			depth--
		}
		if !visit(i, depth) {
			return
		}
	}
}
