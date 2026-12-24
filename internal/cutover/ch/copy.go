package ch

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	day          = 24 * time.Hour
	dayText      = "20060102"
	monthText    = "2006-01"
	relativeGap  = 1e-9
	absoluteGap  = 1e-18
	shortestPart = time.Minute
)

type chunk struct {
	from, until time.Time
}

func (c chunk) month() string { return c.from.Format(monthText) }

type total struct {
	Series string    `json:"series"`
	Rows   uint64    `json:"rows"`
	Hash   uint64    `json:"hash"`
	Sums   []float64 `json:"sums"`
	Sizes  []float64 `json:"sizes"`
}

type converted struct {
	total
	Each      bool   `json:"each"`
	Old       uint64 `json:"old"`
	Converted uint64 `json:"converted"`
	Flaws     uint64 `json:"flaws"`
}

func add(totals []total, more total) []total {
	at := slices.IndexFunc(totals, func(t total) bool { return t.Series == more.Series })
	if at < 0 {
		return append(totals, more)
	}
	stored := &totals[at]
	stored.Rows += more.Rows
	stored.Hash += more.Hash
	for i := range stored.Sums {
		stored.Sums[i] += more.Sums[i]
		stored.Sizes[i] += more.Sizes[i]
	}
	return totals
}

func of(totals []total, series string) total {
	for _, t := range totals {
		if t.Series == series {
			return t
		}
	}
	return total{Series: series}
}

func rowsOf(totals []total) uint64 {
	var rows uint64
	for _, t := range totals {
		rows += t.Rows
	}
	return rows
}

func (t total) sum(i int) (sum, size float64) {
	if i >= len(t.Sums) {
		return 0, 0
	}
	return t.Sums[i], t.Sizes[i]
}

func compare(t target, part chunk, expected, stored []total) []string {
	var found []string
	for _, series := range seriesOf(expected, stored) {
		old, now := of(expected, series), of(stored, series)
		where := strings.TrimSuffix(t.name+" "+series, " ") + " from " + clickhouse.Time(part.from) + " until " + clickhouse.Time(part.until)
		if old.Rows != now.Rows {
			found = append(found, fmt.Sprintf("%s has %d rows and not %d", where, now.Rows, old.Rows))
			continue
		}
		if old.Hash != now.Hash {
			found = append(found, where+" has other values")
		}
		for i, column := range summed(t.columns) {
			before, size := old.sum(i)
			after, _ := now.sum(i)
			if math.Abs(before-after) > size*relativeGap+float64(old.Rows)*absoluteGap {
				found = append(found, fmt.Sprintf("%s has the sum %v of %s and not %v", where, after, column.name, before))
			}
		}
	}
	return found
}

func seriesOf(lists ...[]total) []string {
	var names []string
	for _, totals := range lists {
		for _, t := range totals {
			names = append(names, t.Series)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func (c *Cutover) eachChunk(ctx context.Context, do func(t target, part chunk) error) error {
	for _, t := range c.targets {
		parts, err := c.chunks(ctx, t)
		if err != nil {
			return err
		}
		for _, part := range parts {
			if err := do(t, part); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Cutover) chunks(ctx context.Context, t target) ([]chunk, error) {
	tables := []string{"(database = '" + c.client.Database() + "' AND table = '" + t.name + "')"}
	for _, from := range t.sources {
		tables = append(tables, "(database = '"+c.archive+"' AND table = '"+from.table+"')")
	}
	type partition struct {
		Day  string `json:"day"`
		Rows uint64 `json:"rows"`
	}
	found, err := read[partition](ctx, c.client, "SELECT partition AS day, sumIf(rows, database = '"+c.archive+"') AS rows FROM system.parts WHERE active AND ("+
		strings.Join(tables, " OR ")+") GROUP BY day ORDER BY toUInt32(day)", nil)
	if err != nil {
		return nil, err
	}
	var parts []chunk
	var held uint64
	for _, p := range found {
		from, err := time.Parse(dayText, p.Day)
		if err != nil {
			return nil, err
		}
		last := len(parts) - 1
		switch {
		case p.Rows > c.chunkRows:
			parts = append(parts, sliced(from, p.Rows, c.chunkRows)...)
			held = c.chunkRows
		case last >= 0 && held+p.Rows <= c.chunkRows && parts[last].month() == from.Format(monthText):
			parts[last].until = from.Add(day)
			held += p.Rows
		default:
			parts = append(parts, chunk{from, from.Add(day)})
			held = p.Rows
		}
	}
	return parts, nil
}

func sliced(from time.Time, rows, limit uint64) []chunk {
	pieces := min((rows+limit-1)/limit, uint64(day/shortestPart))
	step := (day / time.Duration(pieces)).Truncate(shortestPart)
	var parts []chunk
	for at := from; at.Before(from.Add(day)); at = at.Add(step) {
		until := at.Add(step)
		if until.After(from.Add(day)) {
			until = from.Add(day)
		}
		parts = append(parts, chunk{at, until})
	}
	return parts
}

func (c *Cutover) copyChunk(ctx context.Context, t target, part chunk, report *Report) error {
	expected, err := c.expected(ctx, t, part, report)
	if err != nil {
		return err
	}
	stored, err := c.stored(ctx, t, part)
	if err != nil {
		return err
	}
	if len(compare(t, part, expected, stored)) > 0 {
		for _, from := range t.sources {
			if err := c.client.Exec(ctx, from.insert(c.archive, c.client.Database(), part.from, part.until), nil); err != nil {
				return err
			}
		}
		if stored, err = c.stored(ctx, t, part); err != nil {
			return err
		}
	}
	c.record(t, part, expected, stored, report)
	if problems := compare(t, part, expected, stored); len(problems) > 0 {
		return fault.Runtime("The copy to ClickHouse is not equal to the old rows: %s", strings.Join(problems, "; "))
	}
	c.log.InfoContext(ctx, "cutover ch copied", "table", t.name, "from", clickhouse.Time(part.from), "until", clickhouse.Time(part.until), "rows", rowsOf(stored))
	return nil
}

func (c *Cutover) expected(ctx context.Context, t target, part chunk, report *Report) ([]total, error) {
	var all []total
	for _, from := range t.sources {
		rows, err := one[struct {
			Rows uint64 `json:"rows"`
		}](ctx, c, from.total(c.archive, part.from, part.until))
		if err != nil {
			return nil, err
		}
		if rows.Rows == 0 {
			continue
		}
		totals, err := read[converted](ctx, c.client, from.expected(t.series, c.archive, part.from, part.until), nil)
		if err != nil {
			return nil, err
		}
		var counts converted
		for _, found := range totals {
			if !found.Each {
				counts = found
			}
		}
		if counts.Old != rows.Rows {
			return nil, fault.Runtime("The conversion of %s from %s until %s reads %d rows and not %d",
				from.table, clickhouse.Time(part.from), clickhouse.Time(part.until), counts.Old, rows.Rows)
		}
		month := report.month(from.table, t.name, part.month())
		month.Old += counts.Old
		month.Converted += counts.Converted
		for _, found := range totals {
			if found.Each && found.Rows > 0 {
				month.New += found.Rows
				all = add(all, found.total)
			}
		}
		if counts.Flaws == 0 {
			continue
		}
		flaws, err := read[Flaw](ctx, c.client, from.flaws(c.archive, part.from, part.until), nil)
		if err != nil {
			return nil, err
		}
		for _, flaw := range flaws {
			flaw.Table = from.table
			report.flaw(flaw)
		}
	}
	return all, nil
}

func one[T any](ctx context.Context, c *Cutover, query string) (T, error) {
	found, err := read[T](ctx, c.client, query, nil)
	if err != nil || len(found) != 1 {
		var none T
		return none, err
	}
	return found[0], nil
}

func (c *Cutover) stored(ctx context.Context, t target, part chunk) ([]total, error) {
	return read[total](ctx, c.client, t.stored(c.client.Database(), part.from, part.until), nil)
}

func (c *Cutover) record(t target, part chunk, expected, stored []total, report *Report) {
	for _, series := range seriesOf(expected, stored) {
		for i, column := range summed(t.columns) {
			before, _ := of(expected, series).sum(i)
			after, _ := of(stored, series).sum(i)
			report.sum(Sum{Target: t.name, Month: part.month(), Series: series, Column: column.name, Old: before, New: after})
		}
	}
}
