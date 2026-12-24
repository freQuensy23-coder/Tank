package pipeline

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	releaseSource    = "S25"
	instrumentSource = "S14"
)

func Repository(feed string) string {
	feed = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(
		strings.TrimLeftFunc(feed, func(r rune) bool { return r <= ' ' }))
	scheme, address, ok := strings.Cut(feed, "://")
	if !ok || !strings.EqualFold(scheme, "https") {
		return ""
	}
	if end := strings.IndexAny(address, "?#"); end >= 0 {
		address = address[:end]
	}
	host, path, _ := strings.Cut(address, "/")
	last := strings.LastIndexByte(path, '/') + 1
	name, _, _ := strings.Cut(path[last:], ";")
	parts := strings.Split(strings.Trim(path[:last]+name, "/"), "/")
	if host != "github.com" || len(parts) < 3 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return pytext.CaseFold(parts[0] + "/" + parts[1])
}

func InstrumentAssets(sourceID, text string) []string {
	if sourceID != instrumentSource {
		return nil
	}
	decoded, err := record.Decode([]byte(text))
	if err != nil {
		return nil
	}
	body, ok := decoded.(record.Record)
	if !ok {
		return nil
	}
	changes := []any{body}
	if grouped, ok := body["changes"].([]any); ok {
		changes = grouped
	}
	var assets []string
	for _, value := range changes {
		change, _ := value.(record.Record)
		for _, name := range []string{"before", "after"} {
			side, _ := change[name].(record.Record)
			if !record.Truthy(side["venue"]) {
				continue
			}
			venue := pytext.CaseFold(record.PyStr(side["venue"])) + "|"
			switch {
			case record.Truthy(side["base"]):
				assets = append(assets, venue+pytext.CaseFold(record.PyStr(side["base"])))
			case record.Truthy(side["symbol"]):
				assets = append(assets, venue+"symbol:"+pytext.CaseFold(record.PyStr(side["symbol"])))
			}
		}
	}
	slices.Sort(assets)
	return slices.Compact(assets)
}

type relation struct {
	repository string
	assets     []string
}

func relationOf(item rows.Item) relation {
	var found relation
	if item.Meta != nil {
		found.repository = record.Str(item.Meta, items.MetaRepository)
		found.assets = record.Strings(item.Meta, items.MetaAssets)
	}
	if found.repository == "" && item.SourceID == releaseSource && item.Feed != nil {
		found.repository = Repository(*item.Feed)
	}
	if len(found.assets) == 0 && item.Body != nil {
		found.assets = InstrumentAssets(item.SourceID, *item.Body)
	}
	return found
}

func (r relation) empty() bool { return r.repository == "" && len(r.assets) == 0 }
