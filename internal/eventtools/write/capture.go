package write

import (
	"encoding/json"
	"slices"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const unknownCapture = "UNKNOWN"

func capped(given record.Record, known map[string]rows.Fact) record.Record {
	chain := record.CloneRecord(given)
	mechanism := record.Map(chain, "token_mechanism")
	evidence := record.Strings(mechanism, "evidence")
	active := record.Truthy(mechanism["active"])
	cited, primary := false, false
	for _, id := range evidence {
		claim, found := known[id]
		cited = cited || found
		primary = primary || found && claim.Verified
	}
	score, applied := chain["capture_score"], []any{}
	limit := func(rule string, applies bool, most int) {
		if value, ok := number(score); applies && ok {
			if value > float64(most) {
				score = json.Number(strconv.Itoa(most))
			}
			applied = append(applied, rule)
		}
	}
	unmeasured := !slices.ContainsFunc([]string{"eligible_activity", "effective_fees", "protocol_capture"},
		func(step string) bool { return record.Map(chain, step)["value"] != nil })
	limit("C1", unmeasured && !cited, 3)
	limit("C2", !primary, 4)
	limit("C3", !active, 5)
	limit("C4", record.Map(chain, "effective_fees")["value"] == nil, 7)
	chain["capture_score"] = score
	chain["capture_class"] = captureClass(score, primary && active)
	chain["conditional"] = !active
	chain["caps_applied"] = applied
	return chain
}

func captureClass(score any, proven bool) string {
	value, scored := number(score)
	switch {
	case !scored:
		return unknownCapture
	case value >= 7 && proven:
		return "DIRECT"
	case value >= 4:
		return "INDIRECT"
	}
	return "NARRATIVE_ONLY"
}
