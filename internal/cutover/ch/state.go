package ch

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	archiveSuffix = "_old"
	setAside      = "_new_"
	refreshView   = "preserved_days_refresh"
	readings      = "readings"
	books         = "book_summaries"
)

var (
	oldTables = []string{"klines_1m", "flow_bars_1m", books, "oi_obs", "funding_obs", "liq_obs", "tickers_24h"}
	newTables = []string{"klines_1m", "flow_bars_1m", books, readings, "liq_obs"}
)

type tableState struct {
	Database string `json:"database"`
	Name     string `json:"name"`
	Old      bool   `json:"old"`
	Expires  bool   `json:"expires"`
}

type state struct {
	database, archive string
	tables            []tableState
}

func (c *Cutover) state(ctx context.Context) (state, error) {
	s := state{database: c.client.Database(), archive: c.archive}
	query := "SELECT database, name, CAST((database, name) IN (SELECT database, table FROM system.columns WHERE name = 'storage_key'), 'Bool') AS old," +
		" CAST(position(engine_full, ' TTL ') > 0, 'Bool') AS expires" +
		" FROM system.tables WHERE database IN ({database:String}, {archive:String}) ORDER BY database, name"
	found, err := read[tableState](ctx, c.client, query, clickhouse.Params{"database": s.database, "archive": s.archive})
	s.tables = found
	return s, err
}

func (s state) find(database, name string) (tableState, bool) {
	at := slices.IndexFunc(s.tables, func(t tableState) bool { return t.Database == database && t.Name == name })
	if at < 0 {
		return tableState{}, false
	}
	return s.tables[at], true
}

func (s state) remaining() (names []string, problems []string) {
	for _, name := range oldTables {
		current, present := s.find(s.database, name)
		kept, archived := s.find(s.archive, name)
		switch {
		case archived && !kept.Old:
			problems = append(problems, s.archive+"."+name+" is not a table of the old service")
		case archived && present && current.Old:
			problems = append(problems, name+" of the old service is in both "+s.database+" and "+s.archive)
		case archived:
		case present && current.Old:
			names = append(names, name)
		case present:
			problems = append(problems, s.database+"."+name+" is not a table of the old service")
		default:
			problems = append(problems, name+" is missing")
		}
	}
	return names, problems
}

func (s state) created() (present, missing []string) {
	for _, name := range newTables {
		if stored, ok := s.find(s.database, name); ok && !stored.Old {
			present = append(present, name)
		} else {
			missing = append(missing, name)
		}
	}
	return present, missing
}

func refuse(problems []string) error {
	return fault.Runtime("The ClickHouse tables cannot be converted: %s", strings.Join(problems, "; "))
}

func (c *Cutover) freeName(ctx context.Context) (string, error) {
	type database struct {
		Name string `json:"name"`
	}
	found, err := read[database](ctx, c.client, "SELECT name FROM system.databases ORDER BY name", nil)
	if err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		name := c.client.Database() + setAside + strconv.Itoa(n)
		if !slices.Contains(found, database{name}) {
			return name, nil
		}
	}
}

func read[T any](ctx context.Context, client *clickhouse.Client, query string, params clickhouse.Params) ([]T, error) {
	var found []T
	for line, err := range client.Stream(ctx, query, params) {
		if err != nil {
			return nil, err
		}
		var row T
		if err := json.Unmarshal(line, &row); err != nil {
			return nil, err
		}
		found = append(found, row)
	}
	return found, nil
}
