package result

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	kindEvent     = "event"
	kindItem      = "item"
	kindAnalysis  = "analysis"
	kindDecision  = "decision"
	kindMilestone = "milestone"
	kindCall      = "call"
	kindSession   = "session"

	webID = "web-"
	blank = "@"
)

var (
	idText = regexp.MustCompile(`\b(?:[A-Z]{3}-[0-9A-HJKMNP-TV-Z]{26}|web-[0-9a-f]{32})\b`)

	kindOfPrefix = map[string]string{
		rows.PrefixEvent: kindEvent, rows.PrefixItem: kindItem, webID: kindItem, rows.PrefixAnalysis: kindAnalysis,
		rows.PrefixDecision: kindDecision, rows.PrefixMilestone: kindMilestone, rows.PrefixSession: kindSession,
	}
)

func kindOfKey(key string) string {
	switch key {
	case "event_id", "merged_into":
		return kindEvent
	case "item_id":
		return kindItem
	case "analysis_id", "mta_id":
		return kindAnalysis
	case "decision_id":
		return kindDecision
	case "milestone_id":
		return kindMilestone
	case "call_id":
		return kindCall
	case "session_id":
		return kindSession
	}
	return ""
}

func kindOfRowKey(key string) string {
	switch key {
	case "event":
		return kindEvent
	case "ref", "duplicate_of":
		return kindItem
	}
	return kindOfKey(key)
}

func kindOfID(id string) string {
	return kindOfPrefix[id[:strings.IndexByte(id, '-')+1]]
}

func IsGeneratedID(key, value string) bool {
	if single, many := strings.CutSuffix(key, "_ids"); many {
		key = single + "_id"
	}
	return value != "" && (kindOfKey(key) != "" || idText.FindString(value) == value)
}

type renamer struct {
	names map[string]string
	count map[string]int
}

func newRenamer() *renamer { return &renamer{names: map[string]string{}, count: map[string]int{}} }

func (r *renamer) name(kind, id string) string {
	if known, ok := r.names[id]; ok {
		return known
	}
	r.count[kind]++
	name := "@" + kind + ":" + strconv.Itoa(r.count[kind])
	r.names[id] = name
	return name
}

func (r *renamer) text(s string) string {
	return idText.ReplaceAllStringFunc(s, func(id string) string {
		if known, ok := r.names[id]; ok {
			return known
		}
		if kind := kindOfID(id); kind != "" {
			return r.name(kind, id)
		}
		return id
	})
}

func (r *renamer) value(kind string, v any) any {
	switch x := v.(type) {
	case string:
		if known, ok := r.names[x]; ok {
			return known
		}
		if kind != "" && x != "" && !strings.HasPrefix(x, blank) {
			return r.name(kind, x)
		}
		return r.text(x)
	case []any:
		out := make([]any, len(x))
		for i, entry := range x {
			out[i] = r.value(kind, entry)
		}
		return out
	case record.Record:
		return r.fields(x, kindOfKey)
	}
	return v
}

func (r *renamer) fields(row record.Record, kindOf func(string) string) record.Record {
	out := make(record.Record, len(row))
	for _, key := range orderedKeys(row) {
		kind := kindOf(key)
		if single, many := strings.CutSuffix(key, "_ids"); many {
			kind = kindOf(single + "_id")
		}
		if _, object := row[key].(record.Record); object {
			kind = ""
		}
		changed := r.value(kind, row[key])
		out[r.text(key)] = changed
	}
	return out
}

func orderedKeys(row record.Record) []string {
	keys := make([]string, 0, len(row))
	shown := make(map[string]string, len(row))
	for key, value := range row {
		keys = append(keys, key)
		if idText.MatchString(key) {
			shown[key] = "\U0010ffff" + withoutIDs(value)
		} else {
			shown[key] = key
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(strings.Compare(shown[a], shown[b]), strings.Compare(a, b))
	})
	return keys
}

func withoutIDs(v any) string {
	text, err := record.Canonical(blanked("", v))
	if err != nil {
		return ""
	}
	return text
}

func blanked(kind string, v any) any {
	switch x := v.(type) {
	case string:
		if kind != "" {
			return blank
		}
		return idText.ReplaceAllString(x, blank)
	case []any:
		out := make([]any, len(x))
		for i, entry := range x {
			out[i] = blanked(kind, entry)
		}
		return out
	case record.Record:
		out := make(record.Record, len(x))
		for key, entry := range x {
			inner := kindOfRowKey(key)
			if single, many := strings.CutSuffix(key, "_ids"); many {
				inner = kindOfKey(single + "_id")
			}
			if _, object := entry.(record.Record); object {
				inner = ""
			}
			out[idText.ReplaceAllString(key, blank)] = blanked(inner, entry)
		}
		return out
	}
	return v
}
