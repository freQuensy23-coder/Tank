package store

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const marketSchema = "mkt."

type table struct {
	spec   model.TableSpec
	sql    string
	types  map[string]model.ColumnType
	market bool
}

func open(c model.Collection) (*table, error) {
	spec, err := model.Spec(c)
	if err != nil {
		return nil, err
	}
	if spec.ClickHouse {
		return nil, fault.Runtime("%s is stored in ClickHouse only; TANK_CLICKHOUSE_URL is not set", string(c))
	}
	t := &table{
		spec:   spec,
		sql:    pgx.Identifier(strings.Split(string(c), ".")).Sanitize(),
		types:  make(map[string]model.ColumnType, len(spec.Columns)),
		market: strings.HasPrefix(string(c), marketSchema),
	}
	for _, column := range spec.Columns {
		t.types[column.Name] = column.Type
	}
	return t, nil
}

func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

func (t *table) timed(fields ...string) error {
	for _, field := range fields {
		if kind, ok := t.types[field]; !ok || kind != model.Timestamptz {
			return fault.Value("%s.%s is not a typed timestamp column", string(t.spec.Name), field)
		}
	}
	return nil
}

func (t *table) documentColumn(names func(string) bool) string {
	if t.spec.LeanKey != "" && !names(t.spec.LeanKey) {
		return quote("metadata")
	}
	return quote("document")
}

type statement struct {
	args    []any
	clauses []string
}

func (s *statement) arg(value any) string {
	s.args = append(s.args, value)
	return "$" + strconv.Itoa(len(s.args))
}

func (s *statement) where(clause string) { s.clauses = append(s.clauses, clause) }

func (s *statement) predicate() string {
	if len(s.clauses) == 0 {
		return "TRUE"
	}
	return strings.Join(s.clauses, " AND ")
}

func (s *statement) bind(value any, kind model.ColumnType) (string, error) {
	switch v := value.(type) {
	case nil, string, time.Time, []string:
		return s.arg(v), nil
	case bool:
		return s.arg(v) + "::boolean", nil
	case float64:
		return s.arg(v) + "::float8", nil
	case json.Number:
		return s.integer(v.String(), kind), nil
	case int:
		return s.integer(strconv.Itoa(v), kind), nil
	case int64:
		return s.integer(strconv.FormatInt(v, 10), kind), nil
	}
	return "", fault.Wrap(programmingError, nil, "cannot adapt type '%s' using placeholder '%%s' (format: AUTO)", pythonType(value))
}

func (s *statement) integer(text string, kind model.ColumnType) string {
	switch kind {
	case model.Int, model.BigInt, model.SmallInt, model.Numeric, model.Real:
		return s.arg(text)
	}
	return s.arg(text) + integerCast(text)
}

func integerCast(text string) string {
	if _, err := strconv.ParseInt(text, 10, 64); err != nil {
		return "::numeric"
	}
	return "::bigint"
}

func pythonType(value any) string {
	switch value.(type) {
	case record.Record:
		return "dict"
	case []any:
		return "list"
	}
	return "object"
}

func encode(value any) (string, error) {
	plain, err := record.Jsonable(value)
	if err != nil {
		return "", err
	}
	text, err := record.Dumps(plain, record.CanonicalStyle)
	return string(text), err
}

func normalize(r record.Record) (record.Record, string, error) {
	if r == nil {
		r = record.Record{}
	}
	text, err := encode(r)
	if err != nil {
		return nil, "", err
	}
	doc, err := record.DecodeRecord([]byte(text))
	return doc, text, err
}

type item struct {
	key string
	doc record.Record
	at  *time.Time
}

func (t *table) selection(timeField string) string {
	columns := []string{"storage_key"}
	if t.market {
		columns = append(columns, t.marketSelection()...)
	} else {
		columns = append(columns, quote("document"))
	}
	if timeField != "" {
		columns = append(columns, quote(timeField)+" AS _page_time")
	}
	return strings.Join(columns, ",")
}

func (t *table) fetch(ctx context.Context, db DB, sql string, args []any, timed bool) ([]item, error) {
	found, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer found.Close()
	var items []item
	for found.Next() {
		row, err := t.scan(found, timed)
		if err != nil {
			return nil, translate(ctx, err)
		}
		items = append(items, row)
	}
	return items, found.Err()
}

func (t *table) scan(found pgx.Rows, timed bool) (item, error) {
	if t.market {
		return t.scanMarket(found, timed)
	}
	var row item
	var document []byte
	into := []any{&row.key, &document}
	if timed {
		into = append(into, &row.at)
	}
	if err := found.Scan(into...); err != nil {
		return row, err
	}
	row.at = inUTC(row.at)
	var err error
	row.doc, err = record.DecodeRecord(document)
	return row, err
}

func inUTC(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func parsedTime(value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	return timeprec.ParseTime(value)
}
