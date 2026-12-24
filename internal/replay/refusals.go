package replay

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func contaminated(given record.Record) error {
	if record.Str(given, "fixture_status") == "INSUFFICIENT_FIXTURE" {
		return incomplete(given)
	}
	for _, name := range []string{"outcomes", "sealed_outcomes", "expected_outputs"} {
		if _, sealed := given[name]; sealed {
			return refuse("sealed evaluator data must be stored outside the input packet")
		}
	}
	if privateMap(given) {
		return refuse("private name masking maps must remain outside pipeline inputs")
	}
	return nil
}

func incomplete(given record.Record) error {
	list, ok := given["missing"].([]any)
	reasons := make([]string, len(list))
	for i, value := range list {
		reason, text := value.(string)
		reasons[i], ok = reason, ok && text
	}
	if !ok {
		return refuse("insufficient_fixture: invalid missing-evidence catalog entry")
	}
	id := "unknown"
	if named, ok := given["fixture_id"]; ok {
		id = record.PyStr(named)
	}
	return refuse("insufficient_fixture: %s: %s", id, strings.Join(reasons, "; "))
}

func privateMap(value any) bool {
	switch x := value.(type) {
	case []any:
		return slices.ContainsFunc(x, privateMap)
	case record.Record:
		_, replacements := x["replacements"]
		_, source := x["source_sha256"]
		_, original := x["original_packet_path"]
		if replacements && (source || original) {
			return true
		}
		for key, entry := range x {
			if privateKey(key) || privateMap(entry) {
				return true
			}
		}
	}
	return false
}

func privateKey(key string) bool {
	switch key {
	case "name_map", "masking_map", "unmask_map", "private_map", "original_packet_path", "original_registry_path",
		"original_raw_paths", "source_token_identity":
		return true
	}
	return false
}

func observationKey(key string) bool {
	switch key {
	case "observed_at", "known_to_us_at", "fetched_at", "created_at", "updated_at", "received_ts", "published_at",
		"public_at", "available_at", "received_at", "collected_at", "exchange_ts", "minute_start", "open_time", "ts",
		"as_of", "funding_time", "cutoff":
		return true
	}
	return false
}

func receiptKey(key string) bool {
	switch key {
	case "observed_at", "acquired_at", "fetched_at", "received_ts", "received_at", "collected_at", "available_at":
		return true
	}
	return false
}

func (c *Case) observations(value any) error {
	return lateObservation(value, c.cutoff, c.fixture != nil)
}

func lateObservation(value any, cutoff time.Time, reconstructed bool) error {
	switch x := value.(type) {
	case []any:
		for _, entry := range x {
			if err := lateObservation(entry, cutoff, reconstructed); err != nil {
				return err
			}
		}
	case record.Record:
		for _, key := range slices.Sorted(maps.Keys(x)) {
			entry := x[key]
			switch entry.(type) {
			case nil:
				continue
			case []any, record.Record:
				if err := lateObservation(entry, cutoff, reconstructed); err != nil {
					return err
				}
				continue
			}
			if !observationKey(key) || reconstructed && receiptKey(key) {
				continue
			}
			at, err := timeprec.ParseTime(entry)
			if err != nil {
				return err
			}
			if at.After(cutoff) {
				return refuse("post-cutoff observation field: %s", key)
			}
		}
	}
	return nil
}
