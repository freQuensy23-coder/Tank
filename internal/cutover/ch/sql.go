package ch

import (
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
)

func targets() []target {
	found := []target{
		{name: "klines_1m", time: "open_time", series: "''", sources: []source{klines()}},
		{name: "flow_bars_1m", time: "minute_start", series: "''", sources: []source{flowBars()}},
		{name: "liq_obs", time: "ts", series: "''", sources: []source{liquidations()}},
		{name: "readings", time: "ts", series: "metric", sources: []source{openInterest(), funding(), tickers()}},
	}
	for i := range found {
		found[i].columns = found[i].sources[0].columns
	}
	return found
}

func moment(at time.Time) string {
	return "toDateTime64('" + clickhouse.Time(at) + "', 6, 'UTC')"
}

func during(column string, from, until time.Time) string {
	return column + " >= " + moment(from) + " AND " + column + " < " + moment(until)
}

func (s source) rows(database string, from, until time.Time) string {
	names := make([]string, len(s.raw))
	for i, name := range s.raw {
		names[i] = "`" + name + "` AS r_" + name
	}
	identity := make([]string, len(s.identity))
	for i, name := range s.identity {
		identity[i] = "`" + name + "`"
	}
	query := "SELECT `" + s.time + "` AS k_time, sipHash128(" + strings.Join(identity, ", ") + ") AS k_row, " + strings.Join(names, ", ") +
		" FROM " + database + "." + s.table + " FINAL WHERE " + during("`"+s.time+"`", from, until)
	for _, layer := range append(slices.Clone(s.layers), s.numbers()) {
		query = "SELECT *, " + layer + " FROM (" + query + ")"
	}
	values := make([]string, len(s.columns))
	for i, column := range s.columns {
		values[i] = "CAST(" + column.value + ", 'Nullable(" + strings.ReplaceAll(column.kind, "'", `\'`) + ")') AS " + column.name
	}
	var dropped, flawed []string
	for _, p := range s.problems {
		flawed = append(flawed, "("+p.when+")")
		if p.effect == effectDropped {
			dropped = append(dropped, "("+p.when+")")
		}
	}
	return "SELECT *, NOT (" + strings.Join(dropped, " OR ") + ") AS kept, " + strings.Join(flawed, " OR ") + " AS flawed FROM (SELECT *, " +
		strings.Join(values, ", ") + " FROM (" + query + "))"
}

func (s source) numbers() string {
	convert := func(raw []string, scale int, name string) string {
		if len(raw) == 0 {
			return "[] AS " + name
		}
		return "arrayMap(x -> " + decimal("x", scale) + ", [" + strings.Join(raw, ", ") + "]) AS " + name
	}
	return convert(s.prices, priceScale, "n_prices") + ", " + convert(s.squares, squareScale, "n_squares")
}

func columnNames(columns []column) string {
	names := make([]string, len(columns))
	for i, column := range columns {
		names[i] = column.name
	}
	return strings.Join(names, ", ")
}

func (s source) insert(archive, database string, from, until time.Time) string {
	names := columnNames(s.columns)
	return "INSERT INTO " + database + "." + s.target + " (" + names + ") SELECT " + names +
		" FROM (" + s.rows(archive, from, until) + ") WHERE kept SETTINGS insert_null_as_default = 0"
}

func fingerprint(columns []column) string {
	values := make([]string, len(columns))
	for i, column := range columns {
		values[i] = "CAST(" + column.name + ", 'Nullable(" + strings.ReplaceAll(column.kind, "'", `\'`) + ")')"
	}
	return "cityHash64(tuple(" + strings.Join(values, ", ") + "))"
}

func summed(columns []column) []column {
	return slices.DeleteFunc(slices.Clone(columns), func(c column) bool { return c.sum == "" })
}

func totals(columns []column, value func(column) string) string {
	var sums, sizes []string
	for _, column := range summed(columns) {
		number := "if(isNull(" + column.name + "), 0, ifNull(" + value(column) + ", 0))"
		sums = append(sums, "sumKahan("+number+")")
		sizes = append(sizes, "sum(abs("+number+"))")
	}
	return "[" + strings.Join(sums, ", ") + "] AS sums, [" + strings.Join(sizes, ", ") + "] AS sizes"
}

func (s source) expected(series, archive string, from, until time.Time) string {
	return "SELECT toString(ifNull(k_series, '')) AS series, CAST(grouping(k_series) = 0, 'Bool') AS each, " +
		"countIf(kept) AS rows, sumIf(" + fingerprint(s.columns) + ", kept) AS hash, " +
		totals(s.columns, func(c column) string { return "if(kept, toFloat64OrNull(" + c.sum + "), 0)" }) +
		", uniqExact(k_row) AS old, uniqExactIf(k_row, kept) AS converted, countIf(flawed) AS flaws" +
		" FROM (SELECT *, " + series + " AS k_series FROM (" + s.rows(archive, from, until) + "))" +
		" GROUP BY GROUPING SETS ((k_series), ()) ORDER BY each, series"
}

func (s source) flaws(archive string, from, until time.Time) string {
	entries := make([]string, len(s.problems))
	for i, p := range s.problems {
		entries[i] = p.entry()
	}
	return "SELECT p.1 AS column, p.2 AS reason, p.4 AS effect, ifNull(r_instrument_id, '') AS instrument_id, count() AS rows, " +
		"formatDateTime(min(k_time), '%Y-%m-%dT%H:%i:%S.%fZ') AS first, formatDateTime(max(k_time), '%Y-%m-%dT%H:%i:%S.%fZ') AS last, " +
		"argMin(p.3, (k_time, p.3)) AS example FROM (SELECT r_instrument_id, k_time, arrayJoin(arrayFilter(p -> p.1 != '', [" +
		strings.Join(entries, ", ") + "])) AS p FROM (" + s.rows(archive, from, until) + ") WHERE flawed) GROUP BY column, reason, effect, instrument_id ORDER BY column, reason, effect, instrument_id"
}

func (t target) stored(database string, from, until time.Time) string {
	return "SELECT toString(" + t.series + ") AS series, count() AS rows, sum(" + fingerprint(t.columns) + ") AS hash, " +
		totals(t.columns, func(c column) string { return "toFloat64(" + c.name + ")" }) +
		" FROM " + database + "." + t.name + " FINAL WHERE " + during(t.time, from, until) + " GROUP BY series ORDER BY series"
}

func (s source) total(archive string, from, until time.Time) string {
	return "SELECT count() AS rows FROM " + archive + "." + s.table + " FINAL WHERE " + during("`"+s.time+"`", from, until)
}
