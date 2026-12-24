package marketdb

import (
	"context"
	"regexp"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

var newView = regexp.MustCompile(`(?s)^CREATE MATERIALIZED VIEW mkt\.(\w+) (.*?) AS\s+(SELECT .*)$`)

func ApplyRetention(ctx context.Context, ch *clickhouse.Client) error {
	return applyRetention(ctx, ch, retention)
}

func applyRetention(ctx context.Context, ch *clickhouse.Client, script string) error {
	if strings.HasPrefix(ch.Database(), replayPrefix) {
		return fault.Value("A ClickHouse replay database keeps old rows: %s", ch.Database())
	}
	for _, statement := range statements(script) {
		if view := newView.FindStringSubmatch(statement); view != nil {
			kept, err := settleView(ctx, ch, view[1], view[2], view[3])
			if err != nil {
				return err
			}
			if kept {
				continue
			}
		}
		if err := ch.Exec(ctx, statement, nil); err != nil {
			return err
		}
	}
	return nil
}

func settleView(ctx context.Context, ch *clickhouse.Client, name, schedule, query string) (kept bool, err error) {
	found, err := ch.Rows(ctx, "SELECT as_select, formatQuerySingleLine($wanted$"+query+"$wanted$) AS wanted,"+
		" position(create_table_query, $wanted$ "+schedule+" $wanted$) > 0 AS scheduled"+
		" FROM system.tables WHERE database = {database:String} AND name = {name:String}",
		clickhouse.Params{"database": ch.Database(), "name": name})
	if err != nil || len(found) == 0 {
		return false, err
	}
	if scheduled, _ := record.Int(found[0], "scheduled"); scheduled == 1 && record.Str(found[0], "as_select") == record.Str(found[0], "wanted") {
		return true, nil
	}
	return false, ch.Exec(ctx, "DROP VIEW mkt."+name+" SYNC", nil)
}
