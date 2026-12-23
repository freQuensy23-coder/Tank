package store

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/model"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const fingerprintColumn = "semantic_fingerprint"

var clockKeyPrefixes = []string{"received_ts", "recorded_at", "updated_at", "observed_at"}

func marketIdentity(c model.Collection) []string {
	switch c {
	case model.HotTokens:
		return []string{"token_id", "event_id"}
	case model.BackfillRuns:
		return []string{"backfill_id"}
	case model.CaptureRequests:
		return []string{"request_id"}
	case model.CaptureGaps:
		return []string{"gap_id"}
	case model.CaptureStreams:
		return []string{"instrument_id", "stream"}
	}
	return []string{"storage_key"}
}

func (t *table) encodeMarket(doc record.Record) (record.Record, error) {
	c := string(t.spec.Name)
	result := record.Record{}
	for _, key := range slices.Sorted(maps.Keys(doc)) {
		if t.precisionName(key) || t.precisionName(strings.TrimSuffix(key, "_reason")) {
			continue
		}
		kind, known := t.types[key]
		if !known {
			return nil, fault.Value("Unknown typed market field %s.%s", c, key)
		}
		value := doc[key]
		if kind == model.Timestamptz {
			if nested, ok := value.(record.Record); ok {
				value = nestedInstant(nested)
			}
			at, err := parsedTime(value)
			if err != nil {
				return nil, err
			}
			value = at
		}
		result[key] = value
	}
	for _, field := range slices.Sorted(maps.Keys(t.spec.Precision)) {
		_, present := doc[field]
		if !present && doc[field+"_prec"] == nil && doc[field+"_precision"] == nil {
			continue
		}
		stamp, err := timeprec.Propagate(doc, field, timeprec.PropagateOptions{})
		if err != nil {
			return nil, err
		}
		maps.Copy(result, stamp.Fields(field))
	}
	for _, name := range slices.Sorted(maps.Keys(result)) {
		value, err := t.marketValue(name, result[name])
		if err != nil {
			return nil, err
		}
		result[name] = value
	}
	return result, nil
}

func (t *table) precisionName(key string) bool {
	field, ok := strings.CutSuffix(key, "_precision")
	return ok && t.types[field] == model.Timestamptz
}

func (t *table) marketValue(name string, value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	kind, known := t.types[name]
	if !known {
		return nil, fault.Key(name)
	}
	switch kind {
	case model.Timestamptz:
		return parsedTime(value)
	case model.Numeric:
		number, err := pydec.Parse(record.PyStr(value))
		if err != nil {
			return nil, fault.Wrap("InvalidOperation", err, "[<class 'decimal.ConversionSyntax'>]")
		}
		return number.String(), nil
	case model.Text:
		if _, ok := value.(string); !ok {
			return nil, fault.Value("%s.%s requires text", string(t.spec.Name), name)
		}
	}
	return value, nil
}

func fingerprint(row record.Record) (string, error) {
	plain, err := record.Jsonable(row)
	if err != nil {
		return "", err
	}
	text, err := record.Dumps(semantic(plain), record.FingerprintStyle)
	if err != nil {
		return "", err
	}
	return record.SHA256Bytes(text), nil
}

func semantic(value any) any {
	switch v := value.(type) {
	case record.Record:
		kept := record.Record{}
		for key, inner := range v {
			if inner != nil && !volatileKey(key) {
				kept[key] = semantic(inner)
			}
		}
		return kept
	case []any:
		kept := make([]any, len(v))
		for i, inner := range v {
			kept[i] = semantic(inner)
		}
		return kept
	}
	return value
}

func volatileKey(key string) bool {
	if key == "code_version" || key == "config_version" || key == fingerprintColumn {
		return true
	}
	return slices.ContainsFunc(clockKeyPrefixes, func(prefix string) bool { return strings.HasPrefix(key, prefix) })
}

func (t *table) requireIdentity(key string, row record.Record) error {
	names := marketIdentity(t.spec.Name)
	for _, name := range names {
		value := row[name]
		if name == "storage_key" {
			value = key
		}
		if value == nil || value == "" {
			return fault.Value("Missing typed market identity %s: %s", string(t.spec.Name), pythonTuple(names))
		}
	}
	return nil
}

func pythonTuple(names []string) string {
	if len(names) == 1 {
		return "('" + names[0] + "',)"
	}
	return "('" + strings.Join(names, "', '") + "')"
}

func (t *table) putMarket(ctx context.Context, db DB, key string, r record.Record) (record.Record, error) {
	doc, _, err := normalize(r)
	if err != nil {
		return nil, err
	}
	row, err := t.encodeMarket(doc)
	if err != nil {
		return nil, err
	}
	if err := t.requireIdentity(key, row); err != nil {
		return nil, err
	}
	if row[fingerprintColumn], err = fingerprint(row); err != nil {
		return nil, err
	}
	sql, args, err := t.marketUpsert(key, row)
	if err != nil {
		return nil, err
	}
	changed, err := t.fetch(ctx, db, sql, args, false)
	if err != nil {
		return nil, err
	}
	if len(changed) > 0 {
		return changed[0].doc, nil
	}
	stored, _, err := find(ctx, db, t.spec.Name, key)
	return stored, err
}

func (t *table) marketUpsert(key string, row record.Record) (string, []any, error) {
	s := &statement{}
	names, values := []string{"storage_key"}, []string{s.arg(key)}
	for _, column := range t.spec.Columns {
		expression, err := marketExpression(s, row[column.Name], column.Type)
		if err != nil {
			return "", nil, err
		}
		names = append(names, column.Name)
		values = append(values, expression)
	}
	identity := marketIdentity(t.spec.Name)
	quoted := make([]string, len(names))
	var assignments []string
	for i, name := range names {
		quoted[i] = quote(name)
		if !slices.Contains(identity, name) {
			assignments = append(assignments, quote(name)+"=EXCLUDED."+quote(name))
		}
	}
	conflict := make([]string, len(identity))
	for i, name := range identity {
		conflict[i] = quote(name)
	}
	return "INSERT INTO " + t.sql + " AS current (" + strings.Join(quoted, ",") + ") VALUES (" + strings.Join(values, ",") +
		") ON CONFLICT (" + strings.Join(conflict, ",") + ") DO UPDATE SET " + strings.Join(assignments, ",") +
		" WHERE current.semantic_fingerprint IS DISTINCT FROM EXCLUDED.semantic_fingerprint RETURNING " +
		t.returning(), s.args, nil
}

func (t *table) returning() string {
	return "current.storage_key," + strings.Join(t.marketSelection(), ",")
}

func marketExpression(s *statement, value any, kind model.ColumnType) (string, error) {
	switch {
	case value == nil:
		return s.arg(nil), nil
	case kind == model.JSONB:
		text, err := encode(value)
		return s.arg(text), err
	case kind == model.TextArray:
		text, err := encode(value)
		return "ARRAY(SELECT jsonb_array_elements_text(" + s.arg(text) + "::jsonb))", err
	}
	return s.bind(value, kind)
}

func (t *table) marketSelection() []string {
	columns := make([]string, len(t.spec.Columns))
	for i, column := range t.spec.Columns {
		columns[i] = quote(column.Name)
		switch column.Type {
		case model.Bool, model.Timestamptz, model.TextArray:
		default:
			columns[i] += "::text"
		}
	}
	return columns
}

func (t *table) scanMarket(found pgx.Rows, timed bool) (item, error) {
	row := item{doc: make(record.Record, len(t.spec.Columns))}
	into := []any{&row.key}
	for _, column := range t.spec.Columns {
		switch column.Type {
		case model.Bool:
			into = append(into, new(*bool))
		case model.Timestamptz:
			into = append(into, new(*time.Time))
		case model.TextArray:
			into = append(into, new([]*string))
		default:
			into = append(into, new(*string))
		}
	}
	if timed {
		into = append(into, &row.at)
	}
	if err := found.Scan(into...); err != nil {
		return row, err
	}
	row.at = inUTC(row.at)
	for i, column := range t.spec.Columns {
		value, err := marketField(into[i+1], column.Type)
		if err != nil {
			return row, err
		}
		row.doc[column.Name] = value
	}
	return row, nil
}

func marketField(scanned any, kind model.ColumnType) (any, error) {
	switch v := scanned.(type) {
	case **bool:
		if *v != nil {
			return **v, nil
		}
	case **time.Time:
		if *v != nil {
			return timeprec.ISO(**v), nil
		}
	case *[]*string:
		if *v == nil {
			return nil, nil
		}
		texts := make([]any, len(*v))
		for i, text := range *v {
			if text != nil {
				texts[i] = *text
			}
		}
		return texts, nil
	case **string:
		if *v != nil {
			return marketText(**v, kind)
		}
	}
	return nil, nil
}

func marketText(text string, kind model.ColumnType) (any, error) {
	switch kind {
	case model.JSONB:
		return record.Decode([]byte(text))
	case model.Int, model.BigInt, model.SmallInt:
		return json.Number(text), nil
	case model.Numeric:
		if number, err := pydec.Parse(text); err == nil {
			return number.String(), nil
		}
	}
	return text, nil
}

func (t *table) marketFilter(s *statement, f Filter) error {
	for _, key := range slices.Sorted(maps.Keys(f)) {
		kind, known := t.types[key]
		if !known {
			return fault.Value("Unknown typed market filter %s.%s", string(t.spec.Name), key)
		}
		text, err := encode(f[key])
		if err != nil {
			return err
		}
		value, err := record.Decode([]byte(text))
		if err != nil {
			return err
		}
		if value == nil {
			s.where(quote(key) + " IS NULL")
			continue
		}
		if kind == model.JSONB {
			s.where(quote(key) + " = " + s.arg(text))
			continue
		}
		switch kind {
		case model.Timestamptz:
			value, err = parsedTime(value)
		case model.TextArray:
			value, err = t.textArray(key, value)
		}
		if err != nil {
			return err
		}
		expression, err := s.bind(value, kind)
		if err != nil {
			return err
		}
		s.where(quote(key) + " = " + expression)
	}
	return nil
}
