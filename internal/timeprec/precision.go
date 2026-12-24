package timeprec

import (
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	Exact          = "EXACT"
	CollectionOnly = "COLLECTION_ONLY"

	unknown    = "UNKNOWN"
	bareBucket = "BUCKET"
)

var (
	bucketPattern = regexp.MustCompile(`^BUCKET\(([^()]+)\)$`)
	sizePattern   = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)(us|ms|s|m|h|d|w)$`)
	microsPerUnit = pydec.FromInt(1_000_000)
)

func legacySize(precision string) string {
	switch precision {
	case "HOUR", "BUCKET_1H":
		return "1h"
	case "DAY", "BUCKET_1D":
		return "1d"
	case "BUCKET_1M":
		return "1m"
	}
	return ""
}

func unitSeconds(unit string) pydec.Dec {
	switch unit {
	case "us":
		return pydec.MustParse("0.000001")
	case "ms":
		return pydec.MustParse("0.001")
	case "m":
		return pydec.FromInt(60)
	case "h":
		return pydec.FromInt(3600)
	case "d":
		return pydec.FromInt(86400)
	case "w":
		return pydec.FromInt(604800)
	}
	return pydec.FromInt(1)
}

func bucketSizeOf(precision string) (size string, ok bool) {
	match := bucketPattern.FindStringSubmatch(precision)
	if match == nil {
		return "", false
	}
	return match[1], true
}

func checkedSize(value any) (string, error) {
	text := ""
	switch x := value.(type) {
	case string:
		text = x
	case time.Duration:
		text = pydec.MustDiv(pydec.FromInt(x.Microseconds()), microsPerUnit, pydec.DefaultPrec).String() + "s"
	case [2]any:
		text = record.PyStr(x[0]) + record.PyStr(x[1])
	default:
		return "", fault.Type("Bucket size requires an explicit unit, e.g. '300s' or (300,'s')")
	}
	text = pytext.Strip(text)
	match := sizePattern.FindStringSubmatch(text)
	if match == nil || pydec.MustParse(match[1]).IsZero() {
		return "", fault.Value("Bucket size must be a positive duration with an explicit unit")
	}
	return text, nil
}

func sizeSeconds(size string) pydec.Dec {
	match := sizePattern.FindStringSubmatch(size)
	if match == nil {
		return pydec.FromInt(0)
	}
	return pydec.Mul(pydec.MustParse(match[1]), unitSeconds(match[2]), pydec.DefaultPrec)
}

func NormalizePrecision(precision any, bucketSize any) (string, error) {
	if precision == nil {
		return "", nil
	}
	name, ok := precision.(string)
	if !ok {
		return "", fault.Type("expected string or bytes-like object, got '%s'", typeName(precision))
	}
	switch name {
	case unknown:
		return "", nil
	case Exact, CollectionOnly:
		if bucketSize != nil {
			return "", fault.Value("Non-bucket precision cannot carry a bucket size")
		}
		return name, nil
	}
	embedded := legacySize(name)
	if size, found := bucketSizeOf(name); found {
		checked, err := checkedSize(size)
		if err != nil {
			return "", err
		}
		embedded = checked
	}
	if name == bareBucket && bucketSize == nil {
		return "", nil
	}
	supplied := ""
	if bucketSize != nil {
		checked, err := checkedSize(bucketSize)
		if err != nil {
			return "", err
		}
		supplied = checked
	}
	if embedded == "" && name != bareBucket {
		return "", fault.Value("Unsupported timestamp precision: %s", name)
	}
	if embedded == "" {
		return "BUCKET(" + supplied + ")", nil
	}
	if supplied != "" && !sizeSeconds(embedded).Equal(sizeSeconds(supplied)) {
		return "", fault.Value("Conflicting bucket duration declarations")
	}
	return "BUCKET(" + embedded + ")", nil
}

func typeName(v any) string {
	v, err := record.Jsonable(v)
	if err != nil {
		return "object"
	}
	switch v.(type) {
	case bool:
		return "bool"
	case float64:
		return "float"
	case []any:
		return "list"
	case record.Record, record.Object:
		return "dict"
	}
	return "int"
}

func equivalent(left, right string) bool {
	if left == right {
		return true
	}
	leftSize, okLeft := bucketSizeOf(left)
	rightSize, okRight := bucketSizeOf(right)
	return okLeft && okRight && sizeSeconds(leftSize).Equal(sizeSeconds(rightSize))
}

func nullable(precision string) any {
	if precision == "" {
		return nil
	}
	return precision
}

func BucketDuration(precision string) (time.Duration, error) {
	canonical, err := NormalizePrecision(nullable(precision), nil)
	if err != nil {
		return 0, err
	}
	size, ok := bucketSizeOf(canonical)
	if !ok {
		return 0, fault.Value("A known BUCKET(size) precision is required")
	}
	total := pydec.Mul(sizeSeconds(size), microsPerUnit, pydec.DefaultPrec)
	if !total.IsInteger() {
		return 0, fault.Value("Bucket duration is finer than supported microsecond resolution")
	}
	count, ok := total.Int64()
	if !ok {
		return 0, overflow("Python int too large to convert to C int")
	}
	if count > math.MaxInt64/int64(time.Microsecond) {
		return 0, overflow("Bucket duration exceeds the supported range")
	}
	return time.Duration(count) * time.Microsecond, nil
}

func wholeText(d pydec.Dec) string {
	whole, _, _ := strings.Cut(d.FormatF(), ".")
	return whole
}
