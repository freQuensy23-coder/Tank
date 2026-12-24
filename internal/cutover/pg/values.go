package pg

import (
	"crypto/sha256"
	"encoding/base32"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	unknown       = "unknown"
	derivedLength = 26
)

var idAlphabet = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

var provenance = []string{
	"storage_key", "immutable", "config_version", "code_version", "session_id", "session_code_version",
	"session_config_version", "model_id", "model_id_basis", "model_id_reason", "prompt_label", "prompt_binding",
	"prompt_version", "prompt_version_basis", "prompt_version_reason", "agent_version", "agent_version_basis",
	"agent_version_reason",
}

func derivedID(prefix string, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return prefix + idAlphabet.EncodeToString(sum[:])[:derivedLength]
}

func ptr[T any](value T) *T { return &value }

func moment(r record.Record, key string) *time.Time {
	if !record.Truthy(r[key]) {
		return nil
	}
	at, err := timeprec.ParseTime(r[key])
	if err != nil {
		return nil
	}
	return &at
}

func firstMoment(r record.Record, keys ...string) *time.Time {
	for _, key := range keys {
		if at := moment(r, key); at != nil {
			return at
		}
	}
	return nil
}

func text(r record.Record, key string) *string {
	if value := record.Str(r, key); value != "" {
		return &value
	}
	return nil
}

func textOr(r record.Record, key, fallback string) string {
	if value := record.Str(r, key); value != "" {
		return value
	}
	return fallback
}

func scalar(r record.Record, key string) string {
	if r[key] == nil {
		return ""
	}
	return record.PyStr(r[key])
}

func number(r record.Record, key string) int64 {
	if value, ok := record.Int(r, key); ok {
		return value
	}
	value, err := strconv.ParseInt(record.Str(r, key), 10, 64)
	if err != nil {
		return 0
	}
	return value
}

func precision(name string) *rows.Precision {
	switch name {
	case "EXACT", "SECOND":
		return ptr(rows.PrecisionExact)
	case "DAY":
		return ptr(rows.PrecisionDay)
	case "HOUR":
		return ptr(rows.PrecisionHour)
	}
	if width, err := timeprec.BucketDuration(name); err == nil && width > 0 {
		if width <= time.Hour {
			return ptr(rows.PrecisionHour)
		}
		return ptr(rows.PrecisionDay)
	}
	return ptr(rows.PrecisionUnknown)
}

func without(r record.Record, keys ...string) record.Record {
	kept := make(record.Record, len(r))
	for key, value := range r {
		if !slices.Contains(keys, key) && !slices.Contains(provenance, key) {
			kept[key] = value
		}
	}
	return kept
}

func list(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func cutRunes(value string, most int) string { return pytext.Slice(value, 0, most) }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
