package write

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const datedDecision = 7 * 24 * time.Hour

func checkHorizon(horizon record.Record, stage string, known map[string]rows.Fact, now time.Time) error {
	soon := false
	for _, proof := range records(horizon, "timing_evidence") {
		if !verifiedAs(known, record.Str(proof, "claim_id"), "TIMESTAMP", "MILESTONE") {
			return fault.Value("Timing evidence requires an accepted verified dated milestone")
		}
		due, err := timeprec.ParseTime(proof["due_at"])
		if err != nil {
			return err
		}
		soon = soon || !due.Before(now) && due.Before(now.Add(datedDecision))
	}
	start := record.Str(horizon, "impact_start")
	if stage == "PROPOSED" && (start == "NOW" || start == "DAYS") {
		if start == "DAYS" && soon {
			horizon["ramp_shape"] = "CONDITIONAL"
			if len(record.List(horizon, "dependencies")) == 0 {
				return fault.Value("Proposed dated decision requires an explicit dependency")
			}
		} else {
			start = "WEEKS"
			horizon["impact_start"] = start
			horizon["timing_cap_reason"] = "PROPOSED_WITHOUT_DATED_DECISION_WITHIN_DAYS"
		}
	}
	if start == "NOW" && stageRank(stage) < stageRank("LIVE") {
		if err := checkAccess(record.Map(horizon, "immediate_market_access"), known, now); err != nil {
			return err
		}
	}
	if record.Str(horizon, "ramp_shape") == "CONDITIONAL" && len(record.List(horizon, "dependencies")) == 0 {
		return fault.Value("Conditional ramp requires dependencies")
	}
	return nil
}

func checkAccess(access record.Record, known map[string]rows.Fact, now time.Time) error {
	effective := false
	if at := access["effective_at"]; record.Truthy(at) {
		since, err := timeprec.ParseTime(at)
		if err != nil {
			return err
		}
		effective = !since.After(now)
	}
	if !effective || !verifiedAs(known, record.Str(access, "claim_id"), "STATE", "FACT") {
		return fault.Value("NOW requires LIVE or evidenced immediately effective market access")
	}
	return nil
}

func verifiedAs(known map[string]rows.Fact, id string, types ...string) bool {
	claim, found := known[id]
	return found && claim.Verified && slices.Contains(types, claim.Type)
}
