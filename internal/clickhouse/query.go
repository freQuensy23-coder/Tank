package clickhouse

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Params map[string]string

type Query struct {
	clauses []string
	params  Params
	named   int
}

func (q *Query) Param(value any, kind string) string {
	if isList(value) {
		switch text, err := Literal(value, kind); {
		case err == nil && text == "[]":
			return "(NULL)"
		case err == nil:
			return "(" + text[1:len(text)-1] + ")"
		}
	}
	name := "p" + strconv.Itoa(q.named)
	q.named++
	if text, err := Literal(value, kind); err == nil {
		q.Params()[name] = text
	}
	return "{" + name + ":" + kind + "}"
}

func (q *Query) Where(clause string) { q.clauses = append(q.clauses, clause) }

func (q *Query) Predicate() string {
	if len(q.clauses) == 0 {
		return "1"
	}
	return strings.Join(q.clauses, " AND ")
}

func (q *Query) Params() Params {
	if q.params == nil {
		q.params = Params{}
	}
	return q.params
}

func Time(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05.000000") }

func Literal(value any, kind string) (string, error) {
	switch x := value.(type) {
	case bool:
		return strconv.FormatBool(x), nil
	case []byte:
		return "", unsupported(value, kind)
	}
	if !isList(value) {
		return scalar(value, kind)
	}
	items := reflect.ValueOf(value)
	quoted := make([]string, items.Len())
	for i := range quoted {
		text, err := scalar(items.Index(i).Interface(), kind)
		if err != nil {
			return "", err
		}
		quoted[i] = "'" + quote.Replace(text) + "'"
	}
	return "[" + strings.Join(quoted, ",") + "]", nil
}

var quote = strings.NewReplacer(`\`, `\\`, `'`, `\'`)

func scalar(value any, kind string) (string, error) {
	switch x := value.(type) {
	case string:
		return x, nil
	case time.Time:
		return Time(x), nil
	case *time.Time:
		if x != nil {
			return Time(*x), nil
		}
	case json.Number:
		return x.String(), nil
	case float64:
		return record.FloatRepr(x), nil
	case bool:
		return record.PyStr(x), nil
	case interface{ String() string }:
		return x.String(), nil
	}
	v := reflect.ValueOf(value)
	switch {
	case v.IsValid() && v.CanInt():
		return strconv.FormatInt(v.Int(), 10), nil
	case v.IsValid() && v.CanUint():
		return strconv.FormatUint(v.Uint(), 10), nil
	case v.IsValid() && v.Kind() == reflect.String:
		return v.String(), nil
	}
	return "", unsupported(value, kind)
}

func unsupported(value any, kind string) error {
	return fault.Type("ClickHouse %s parameter cannot hold %T", kind, value)
}

func isList(value any) bool {
	if _, raw := value.([]byte); raw || value == nil {
		return false
	}
	return reflect.TypeOf(value).Kind() == reflect.Slice
}

func rewrite(statement, database string) string {
	if database == marketDatabase {
		return statement
	}
	var out strings.Builder
	for start := 0; ; {
		i := strings.Index(statement[start:], marketDatabase)
		if i < 0 {
			out.WriteString(statement[start:])
			return out.String()
		}
		i += start
		end := i + len(marketDatabase)
		before, _ := utf8.DecodeLastRuneInString(statement[:i])
		after, _ := utf8.DecodeRuneInString(statement[end:])
		out.WriteString(statement[start:i])
		if isWord(before) || isWord(after) {
			out.WriteString(marketDatabase)
		} else {
			out.WriteString(database)
		}
		start = end
	}
}

func isWord(r rune) bool {
	return r != utf8.RuneError && (r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r))
}
