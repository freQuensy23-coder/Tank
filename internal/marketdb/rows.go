package marketdb

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
)

const lookupChunk = 1000

var (
	earliest = time.Date(1900, time.January, 1, 0, 0, 0, 0, time.UTC)
	latest   = time.Date(2299, time.December, 31, 0, 0, 0, 0, time.UTC)

	quoteText = strings.NewReplacer(`\`, `\\`, `'`, `\'`)

	keyColumns = map[string][]string{
		marketdata.KlinesTable:       {"instrument_id", "open_time"},
		marketdata.FlowBarsTable:     {"instrument_id", "minute_start"},
		marketdata.BooksTable:        {"instrument_id", "exchange_ts"},
		marketdata.ReadingsTable:     {"instrument_id", "ts", "metric", "source"},
		marketdata.LiquidationsTable: {"instrument_id", "ts", "event_hash"},
	}
)

type identity struct {
	instrument string
	at         time.Time
	rest       []string
	also       *time.Time
}

func identify(row marketdata.Row) (identity, error) {
	switch r := row.(type) {
	case marketdata.Kline:
		return identity{instrument: r.InstrumentID, at: r.OpenTime}, nil
	case marketdata.FlowBar:
		return identity{instrument: r.InstrumentID, at: r.MinuteStart}, nil
	case marketdata.Book:
		return identity{instrument: r.InstrumentID, at: r.ExchangeTS}, nil
	case marketdata.Reading:
		return identity{instrument: r.InstrumentID, at: r.TS, rest: []string{string(r.Metric), string(r.Source)}, also: r.FundingTime}, nil
	case marketdata.Liquidation:
		return identity{instrument: r.InstrumentID, at: r.TS, rest: []string{r.EventHash}}, nil
	}
	return identity{}, fault.Type("%T is not a stored market row", row)
}

func storable(at time.Time) bool { return !at.Before(earliest) && at.Before(latest) }

func target(database, table string) (string, error) {
	if !databaseName.MatchString(database) {
		return "", fault.Value("Invalid ClickHouse database name: %s", database)
	}
	if keyColumns[table] == nil {
		return "", fault.Value("Unknown ClickHouse market table: %s", table)
	}
	return database + "." + table, nil
}

func Insert(ctx context.Context, ch *clickhouse.Client, database, table string, rows []marketdata.Row, recordedAt time.Time, version uint64) error {
	name, err := target(database, table)
	if err != nil {
		return err
	}
	if !storable(recordedAt) {
		return fault.Value("ClickHouse cannot store the time %s", recordedAt)
	}
	lines := make([][]byte, len(rows))
	for i, row := range rows {
		id, err := identify(row)
		if err != nil {
			return err
		}
		if row.Table() != table {
			return fault.Value("A row of %s was sent to %s", row.Table(), table)
		}
		if !storable(id.at) || id.also != nil && !storable(*id.also) {
			return fault.Value("ClickHouse cannot store a time of the row %s", row.Key())
		}
		lines[i] = row.JSON(recordedAt, version)
	}
	return ch.WithDatabase(defaultDatabase).Insert(ctx, name, lines)
}

func Stored(ctx context.Context, ch *clickhouse.Client, database string, like []marketdata.Row) (map[string]marketdata.Row, error) {
	found := map[string]marketdata.Row{}
	byTable := map[string][]identity{}
	var tables []string
	for _, row := range like {
		id, err := identify(row)
		if err != nil {
			return nil, err
		}
		if byTable[row.Table()] == nil {
			tables = append(tables, row.Table())
		}
		byTable[row.Table()] = append(byTable[row.Table()], id)
	}
	client := ch.WithDatabase(defaultDatabase)
	for _, table := range tables {
		name, err := target(database, table)
		if err != nil {
			return nil, err
		}
		for ids := range slices.Chunk(byTable[table], lookupChunk) {
			for line, err := range client.Stream(ctx, lookup(name, keyColumns[table], ids), nil) {
				if err != nil {
					return nil, err
				}
				row, err := marketdata.Decode(table, line)
				if err != nil {
					return nil, err
				}
				found[row.Key()] = row
			}
		}
	}
	return found, nil
}

func lookup(table string, columns []string, ids []identity) string {
	low, high := ids[0].at, ids[0].at
	keys := make([]string, len(ids))
	for i, id := range ids {
		if id.at.Before(low) {
			low = id.at
		}
		if id.at.After(high) {
			high = id.at
		}
		parts := []string{textLiteral(id.instrument), timeLiteral(id.at)}
		for _, part := range id.rest {
			parts = append(parts, textLiteral(part))
		}
		keys[i] = "(" + strings.Join(parts, ",") + ")"
	}
	return "SELECT * FROM " + table + " FINAL WHERE " + columns[1] + " >= " + timeLiteral(low) + " AND " + columns[1] + " <= " + timeLiteral(high) +
		" AND (" + strings.Join(columns, ", ") + ") IN (" + strings.Join(keys, ",") + ")"
}

func textLiteral(text string) string { return "'" + quoteText.Replace(text) + "'" }

func timeLiteral(at time.Time) string { return "toDateTime64('" + clickhouse.Time(at) + "', 6, 'UTC')" }
