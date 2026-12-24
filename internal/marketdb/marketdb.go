package marketdb

import (
	"context"
	_ "embed"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const defaultDatabase = "mkt"

//go:embed clickhouse.sql
var baseline string

//go:embed clickhouse_retention.sql
var retention string

var (
	databaseWord = regexp.MustCompile(`\bmkt\b`)
	databaseName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	newTable     = regexp.MustCompile(`(?m)^CREATE TABLE mkt\.(\w+)`)
)

func Schema(database string) (string, error) {
	if !databaseName.MatchString(database) {
		return "", fault.Value("Invalid ClickHouse database name: %s", database)
	}
	if database == defaultDatabase {
		return baseline, nil
	}
	return databaseWord.ReplaceAllLiteralString(baseline, database), nil
}

func Retention() string { return retention }

func Create(ctx context.Context, ch *clickhouse.Client, database string) error {
	script, err := Schema(database)
	if err != nil {
		return err
	}
	client := ch.WithDatabase(defaultDatabase)
	present, err := client.Rows(ctx, "SELECT name FROM system.tables WHERE database = {database:String}", clickhouse.Params{"database": database})
	if err != nil {
		return err
	}
	var missing, existing []string
	for _, match := range newTable.FindAllStringSubmatch(baseline, -1) {
		if slices.ContainsFunc(present, func(row record.Record) bool { return row["name"] == match[1] }) {
			existing = append(existing, match[1])
		} else {
			missing = append(missing, match[1])
		}
	}
	switch {
	case len(missing) == 0:
		return nil
	case len(existing) > 0:
		return fault.Runtime("The ClickHouse database %s has the tables [%s] but not [%s]",
			database, strings.Join(existing, " "), strings.Join(missing, " "))
	}
	for _, statement := range statements(script) {
		if err := client.Exec(ctx, statement, nil); err != nil {
			return err
		}
	}
	return nil
}

func statements(script string) []string {
	var found []string
	var current strings.Builder
	flush := func() {
		if text := strings.TrimSpace(current.String()); text != "" {
			found = append(found, text)
		}
		current.Reset()
	}
	for i := 0; i < len(script); {
		switch {
		case strings.HasPrefix(script[i:], "--"):
			i += lengthUntil(script[i:], "\n")
			current.WriteByte('\n')
		case script[i] == '\'' || script[i] == '`':
			end := i + 1 + lengthUntil(script[i+1:], script[i:i+1])
			current.WriteString(script[i:end])
			i = end
		case script[i] == ';':
			flush()
			i++
		default:
			current.WriteByte(script[i])
			i++
		}
	}
	flush()
	return found
}

func lengthUntil(text, end string) int {
	if at := strings.Index(text, end); at >= 0 {
		return at + len(end)
	}
	return len(text)
}

func ApplyRetention(ctx context.Context, ch *clickhouse.Client) error { panic("not implemented") }
func Check(ctx context.Context, ch *clickhouse.Client, database string) error {
	panic("not implemented")
}
func DropReplay(ctx context.Context, ch *clickhouse.Client, database string) error {
	panic("not implemented")
}
func Insert(ctx context.Context, ch *clickhouse.Client, database, table string, rows []marketdata.Row, recordedAt time.Time, version uint64) error {
	panic("not implemented")
}
func Stored(ctx context.Context, ch *clickhouse.Client, database string, like []marketdata.Row) (map[string]marketdata.Row, error) {
	panic("not implemented")
}
