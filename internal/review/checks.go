package review

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

var (
	verdicts    = []string{"state_overstated", "usd_oi_new_positions", "accumulation_without_checks", "reproducible_verdict"}
	secondaries = []string{"secondary_exists", "secondary_accepted"}
	identities  = []string{"event_id", "version", "reviewer", "reason"}
)

type cardKey struct {
	eventID string
	version int64
}

type Checks struct {
	cards  map[cardKey]record.Record
	events map[string]record.Record
}

func ParseChecks(data []byte) (Checks, error) {
	decoded, err := record.Decode(data)
	if err != nil {
		return Checks{}, fault.Value("Invalid review checks JSON: %s", fault.KindOf(err))
	}
	return checksOf(decoded)
}

func checksOf(decoded any) (Checks, error) {
	checks := Checks{cards: map[cardKey]record.Record{}, events: map[string]record.Record{}}
	if decoded == nil {
		return checks, nil
	}
	list, ok := decoded.([]any)
	if !ok {
		return checks, fault.Value("checks must be a list")
	}
	for _, value := range list {
		row, ok := value.(record.Record)
		if !ok {
			return checks, fault.Value("each check must be an object")
		}
		if err := checks.add(row); err != nil {
			return checks, err
		}
	}
	return checks, nil
}

func (c Checks) add(row record.Record) error {
	eventID, named := row["event_id"].(string)
	_, versioned := row["version"]
	version, whole := record.Int(row, "version")
	_, fractional := row["version"].(float64)
	if !named || versioned && (!whole || fractional) {
		return fault.Value("each check requires event_id and, for a card, an integer version")
	}
	key := cardKey{eventID, version}
	var duplicate bool
	if versioned {
		_, duplicate = c.cards[key]
	} else {
		for _, verdict := range verdicts {
			if _, present := row[verdict]; present {
				return fault.Value("event checks support secondary audit fields only")
			}
		}
		_, duplicate = c.events[eventID]
	}
	if duplicate {
		return fault.Value("duplicate alert version checks")
	}
	if err := checkFields(row); err != nil {
		return err
	}
	if versioned {
		c.cards[key] = row
	} else {
		c.events[eventID] = row
	}
	return nil
}

func checkFields(row record.Record) error {
	for key, value := range row {
		_, boolean := value.(bool)
		audit := slices.Contains(verdicts, key) || slices.Contains(secondaries, key)
		if audit && !boolean || !audit && !slices.Contains(identities, key) {
			return fault.Value("unknown check or non-boolean value")
		}
	}
	if !record.Truthy(row["reviewer"]) || !record.Truthy(row["reason"]) {
		return fault.Value("structured checks require reviewer and reason")
	}
	return nil
}
