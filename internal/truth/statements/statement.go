package statements

import (
	"context"
	"embed"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

//go:embed sql/*.sql
var files embed.FS

var (
	marketParameter = regexp.MustCompile(`\{(\w+):((?:[^{}()]|\([^()]*\))+)\}`)
	supplyParameter = regexp.MustCompile(`@(\w+)`)
)

type values map[string]any

func load(name string) (string, error) {
	text, err := files.ReadFile("sql/" + name + ".sql")
	return string(text), err
}

func names(list []string) string {
	items := make([]any, len(list))
	for i, item := range list {
		items[i] = item
	}
	return pytext.Repr(items)
}

func (v values) checkedAgainst(statement string, taken map[string]string) error {
	given, wanted := slices.Sorted(maps.Keys(v)), slices.Sorted(maps.Keys(taken))
	if !slices.Equal(given, wanted) {
		return fault.Type("%s takes %s, not %s", statement, names(wanted), names(given))
	}
	return nil
}

func marketStatement(name string, given values) (string, clickhouse.Params, error) {
	text, err := load(name)
	if err != nil {
		return "", nil, err
	}
	kinds := map[string]string{}
	for _, found := range marketParameter.FindAllStringSubmatch(text, -1) {
		kinds[found[1]] = found[2]
	}
	if err := given.checkedAgainst(name, kinds); err != nil {
		return "", nil, err
	}
	params := clickhouse.Params{}
	for parameter, kind := range kinds {
		if params[parameter], err = clickhouse.Literal(given[parameter], kind); err != nil {
			return "", nil, err
		}
	}
	return text, params, nil
}

func market[T any](ctx context.Context, ch *clickhouse.Client, name string, given values) ([]T, error) {
	text, params, err := marketStatement(name, given)
	if err != nil {
		return nil, err
	}
	decode := newDecoder[T](name)
	var rows []T
	for line, err := range ch.Stream(ctx, text, params) {
		if err != nil {
			return nil, err
		}
		row, err := decode.row(line)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func supply[T any](ctx context.Context, q store.Querier, name string, given values) ([]T, error) {
	text, err := load(name)
	if err != nil {
		return nil, err
	}
	taken := map[string]string{}
	for _, found := range supplyParameter.FindAllStringSubmatch(text, -1) {
		taken[found[1]] = ""
	}
	if err := given.checkedAgainst(name, taken); err != nil {
		return nil, err
	}
	return store.Collect[T](ctx, q, strings.TrimSpace(text), pgx.NamedArgs(given))
}
