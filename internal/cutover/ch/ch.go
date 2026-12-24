package ch

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
)

const defaultChunkRows = 500_000

type Deps struct {
	ClickHouse *clickhouse.Client
	Clock      clock.Clock
	Log        *slog.Logger
	Retention  func(ctx context.Context, client *clickhouse.Client) error
	ChunkRows  uint64
}

type Cutover struct {
	client    *clickhouse.Client
	clock     clock.Clock
	log       *slog.Logger
	retention func(ctx context.Context, client *clickhouse.Client) error
	chunkRows uint64
	archive   string
	targets   []target
}

type Reverted struct {
	Database string   `json:"database"`
	Restored []string `json:"restored"`
	SetAside string   `json:"set_aside"`
	Moved    []string `json:"moved"`
}

func New(d Deps) (*Cutover, error) {
	if d.ClickHouse == nil || d.Clock == nil {
		return nil, fault.Value("The ClickHouse cutover needs a client and a clock")
	}
	c := &Cutover{
		client: d.ClickHouse, clock: d.Clock, log: d.Log, retention: d.Retention, chunkRows: d.ChunkRows,
		archive: d.ClickHouse.Database() + archiveSuffix, targets: targets(),
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	if c.retention == nil {
		c.retention = marketdb.ApplyRetention
	}
	if c.chunkRows == 0 {
		c.chunkRows = defaultChunkRows
	}
	return c, nil
}

func (c *Cutover) Convert(ctx context.Context) (Report, error) {
	started := c.clock.Mono()
	s, err := c.state(ctx)
	if err != nil {
		return Report{}, err
	}
	names, problems := s.remaining()
	if len(problems) > 0 {
		return Report{}, refuse(problems)
	}
	if err := c.probe(ctx, s); err != nil {
		return Report{}, err
	}
	if err := c.archiveTables(ctx, names); err != nil {
		return Report{}, err
	}
	if err := c.createTables(ctx); err != nil {
		return Report{}, err
	}
	if err := c.retention(ctx, c.client); err != nil {
		return Report{}, err
	}
	report := c.report()
	report.Renamed = append(report.Renamed, names...)
	err = c.eachChunk(ctx, func(t target, part chunk) error { return c.copyChunk(ctx, t, part, &report) })
	report.arrange()
	report.Seconds = (c.clock.Mono() - started).Seconds()
	return report, err
}

func (c *Cutover) Verify(ctx context.Context) (Report, error) {
	started := c.clock.Mono()
	s, err := c.state(ctx)
	if err != nil {
		return Report{}, err
	}
	names, problems := s.remaining()
	for _, name := range names {
		problems = append(problems, name+" is not converted")
	}
	if len(problems) > 0 {
		return Report{}, refuse(problems)
	}
	if err := marketdb.Check(ctx, c.client, c.client.Database()); err != nil {
		return Report{}, err
	}
	report := c.report()
	var differences []string
	err = c.eachChunk(ctx, func(t target, part chunk) error {
		expected, err := c.expected(ctx, t, part, &report)
		if err != nil {
			return err
		}
		stored, err := c.stored(ctx, t, part)
		if err != nil {
			return err
		}
		c.record(t, part, expected, stored, &report)
		differences = append(differences, compare(t, part, expected, stored)...)
		return nil
	})
	report.arrange()
	report.Seconds = (c.clock.Mono() - started).Seconds()
	if err == nil && len(differences) > 0 {
		err = fault.Runtime("The converted ClickHouse tables differ from the old ones: %s", strings.Join(differences, "; "))
	}
	return report, err
}

func (c *Cutover) Revert(ctx context.Context) (Reverted, error) {
	result := Reverted{Database: c.client.Database(), Restored: []string{}, Moved: []string{}}
	s, err := c.state(ctx)
	if err != nil {
		return result, err
	}
	names, problems := s.remaining()
	if len(problems) > 0 {
		return result, refuse(problems)
	}
	moves := make([]string, 0, len(oldTables)+len(newTables))
	for _, name := range newTables {
		if stored, ok := s.find(s.database, name); ok && !stored.Old {
			result.Moved = append(result.Moved, name)
		}
	}
	for _, name := range oldTables {
		if !slices.Contains(names, name) {
			result.Restored = append(result.Restored, name)
		}
	}
	if len(result.Moved) > 0 {
		if result.SetAside, err = c.freeName(ctx); err != nil {
			return result, err
		}
		if err := c.client.Exec(ctx, "CREATE DATABASE "+result.SetAside, nil); err != nil {
			return result, err
		}
		for _, name := range result.Moved {
			moves = append(moves, s.database+"."+name+" TO "+result.SetAside+"."+name)
		}
	}
	for _, name := range result.Restored {
		moves = append(moves, s.archive+"."+name+" TO "+s.database+"."+name)
	}
	if len(moves) > 0 {
		if err := c.client.Exec(ctx, "DROP VIEW IF EXISTS "+s.database+"."+refreshView+" SYNC", nil); err != nil {
			return result, err
		}
		if err := c.client.Exec(ctx, "RENAME TABLE "+strings.Join(moves, ", "), nil); err != nil {
			return result, err
		}
	}
	c.log.InfoContext(ctx, "cutover ch reverted", "restored", len(result.Restored), "set_aside", result.SetAside)
	return result, nil
}

func (c *Cutover) report() Report {
	return Report{
		Database: c.client.Database(), Archive: c.archive,
		Renamed: []string{}, Months: []Month{}, Sums: []Sum{}, NotConverted: []Flaw{},
	}
}

func (c *Cutover) probe(ctx context.Context, s state) error {
	at := time.Unix(0, 0)
	for _, t := range c.targets {
		for _, from := range t.sources {
			database := s.archive
			if _, archived := s.find(s.archive, from.table); !archived {
				database = s.database
			}
			if err := c.client.Exec(ctx, "SELECT * FROM ("+from.rows(database, at, at)+") LIMIT 0 FORMAT Null", nil); err != nil {
				return fault.Wrap(fault.RuntimeError, err, "The ClickHouse table %s cannot be converted: %s", from.table, err.Error())
			}
		}
	}
	return nil
}

func (c *Cutover) archiveTables(ctx context.Context, names []string) error {
	if len(names) > 0 {
		moves := make([]string, len(names))
		for i, name := range names {
			moves[i] = c.client.Database() + "." + name + " TO " + c.archive + "." + name
		}
		if err := c.client.Exec(ctx, "CREATE DATABASE IF NOT EXISTS "+c.archive, nil); err != nil {
			return err
		}
		if err := c.client.Exec(ctx, "RENAME TABLE "+strings.Join(moves, ", "), nil); err != nil {
			return err
		}
	}
	s, err := c.state(ctx)
	if err != nil {
		return err
	}
	for _, name := range oldTables {
		if kept, _ := s.find(c.archive, name); kept.Expires && name != books {
			if err := c.client.Exec(ctx, "ALTER TABLE "+c.archive+"."+name+" REMOVE TTL", nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Cutover) createTables(ctx context.Context) error {
	s, err := c.state(ctx)
	if err != nil {
		return err
	}
	present, missing := s.created()
	if len(present) > 0 && len(missing) > 0 {
		for _, name := range present {
			found, err := read[struct {
				Rows uint64 `json:"rows"`
			}](ctx, c.client, "SELECT count() AS rows FROM "+s.database+"."+name, nil)
			if err != nil {
				return err
			}
			if found[0].Rows > 0 {
				return refuse([]string{s.database + "." + name + " already holds rows, but " + strings.Join(missing, ", ") + " is missing"})
			}
			if err := c.client.Exec(ctx, "DROP TABLE "+s.database+"."+name+" SYNC", nil); err != nil {
				return err
			}
		}
	}
	return marketdb.Create(ctx, c.client, s.database)
}
