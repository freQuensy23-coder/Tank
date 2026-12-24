package sourceparse

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const publishedField = "published_at"

var (
	epochText = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)
	dayText   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	zoneText  = regexp.MustCompile(`\d(?:Z|[+-]\d{2}(?::?\d{2}(?::?\d{2}(?:[.,]\d+)?)?)?)$`)
	mastDate  = regexp.MustCompile(`(?i)^(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)\s+` +
		`(3[0-1]|[1-2]\d|0[1-9]|[1-9]| [1-9]),\s+(\d{4})$`)
	yearFirst = regexp.MustCompile(`^\d`)
)

func (*Parser) Published(value any) (string, bool) {
	return published(value)
}

func published(value any) (string, bool) {
	switch value.(type) {
	case nil, bool:
		return "", false
	}
	text, isText := value.(string)
	if !isText || epochText.MatchString(text) || dayText.MatchString(text) {
		if !isText && (typeName(value) == "dict" || typeName(value) == "list") {
			return "", false
		}
		return formatted(timeprec.ParseTime(value))
	}
	if onlyDigits(text) {
		return "", false
	}
	if instant, err := timeprec.ParseTime(text); err == nil {
		zone := zoneText.FindStringIndex(text)
		if zone == nil || zone[0]+1 <= len("2026-10-18") {
			return "", false
		}
		return formatted(instant, nil)
	}
	return mailDate(text)
}

func onlyDigits(text string) bool {
	return text == "" || strings.IndexFunc(text, func(r rune) bool { return r != '.' && !unicode.IsDigit(r) }) < 0
}

func formatted(instant time.Time, err error) (string, bool) {
	if err != nil {
		return "", false
	}
	return timeprec.ISO(instant), true
}

var (
	monthNames = strings.Fields("jan feb mar apr may jun jul aug sep oct nov dec january february march april " +
		"may june july august september october november december")
	dayNames  = strings.Fields("mon tue wed thu fri sat sun")
	zoneHours = map[string]int{
		"UT": 0, "UTC": 0, "GMT": 0, "Z": 0, "AST": -400, "ADT": -300, "EST": -500, "EDT": -400,
		"CST": -600, "CDT": -500, "MST": -700, "MDT": -600, "PST": -800, "PDT": -700,
	}
)

func position(list []string, name string) int {
	for i, item := range list {
		if item == name {
			return i
		}
	}
	return -1
}

func mailFields(text string) []string {
	fields := pytext.Fields(text)
	if len(fields) == 0 {
		return nil
	}
	if strings.HasSuffix(fields[0], ",") || position(dayNames, pytext.Lower(fields[0])) >= 0 {
		fields = fields[1:]
	} else {
		fields[0] = fields[0][strings.LastIndexByte(fields[0], ',')+1:]
	}
	if len(fields) == 3 {
		if parts := strings.Split(fields[0], "-"); len(parts) == 3 {
			fields = append(parts, fields[1:]...)
		}
	}
	if len(fields) == 4 {
		at := strings.IndexByte(fields[3], '+')
		if at < 0 {
			at = strings.IndexByte(fields[3], '-')
		}
		zone := ""
		if at > 0 {
			fields[3], zone = fields[3][:at], fields[3][at:]
		}
		fields = append(fields, zone)
	}
	if len(fields) < 5 {
		return nil
	}
	return fields[:5]
}

func mailClock(text string) []string {
	text = strings.TrimSuffix(text, ",")
	parts := strings.Split(text, ":")
	if len(parts) == 1 && strings.Contains(text, ".") {
		parts = strings.Split(text, ".")
	}
	switch len(parts) {
	case 2:
		return append(parts, "0")
	case 3:
		return parts
	}
	return nil
}

func pythonInt(text string) (int, bool) {
	text = pyrepr.ASCIIDigits(pytext.Strip(text))
	digits := strings.ReplaceAll(text, "_", "")
	if strings.HasPrefix(text, "_") || strings.HasSuffix(text, "_") || strings.Contains(text, "__") {
		return 0, false
	}
	number, err := strconv.Atoi(digits)
	return number, err == nil
}

func mailDate(text string) (string, bool) {
	fields := mailFields(text)
	if fields == nil || fields[0] == "" || fields[1] == "" || fields[2] == "" {
		return "", false
	}
	day, month, year, clock, zone := fields[0], pytext.Lower(fields[1]), fields[2], fields[3], fields[4]
	index := position(monthNames, month)
	if index < 0 {
		index = position(monthNames, pytext.Lower(day))
		day = month
	}
	if index < 0 {
		return "", false
	}
	if strings.IndexByte(year, ':') > 0 {
		year, clock = clock, year
	}
	if year = strings.TrimSuffix(year, ","); year == "" || clock == "" {
		return "", false
	}
	if !yearFirst.MatchString(pyrepr.ASCIIDigits(year)) {
		year, zone = zone, year
	}
	parts := mailClock(clock)
	if parts == nil {
		return "", false
	}
	var numbers [5]int
	for i, field := range []string{year, strings.TrimSuffix(day, ","), parts[0], parts[1], parts[2]} {
		number, ok := pythonInt(field)
		if !ok {
			return "", false
		}
		numbers[i] = number
	}
	offset, known := mailZone(zone)
	if !known {
		return "", false
	}
	if numbers[0] < 100 {
		if numbers[0] > 68 {
			numbers[0] += 1900
		} else {
			numbers[0] += 2000
		}
	}
	return calendar(numbers, index%12+1, offset)
}

func mailZone(zone string) (offset time.Duration, known bool) {
	zone = pytext.Upper(zone)
	hours, ok := zoneHours[zone]
	if !ok {
		hours, ok = pythonInt(zone)
		if !ok || hours == 0 && strings.HasPrefix(zone, "-") {
			return 0, false
		}
	}
	sign := 1
	if hours < 0 {
		sign, hours = -1, -hours
	}
	return time.Duration(sign*(hours/100*3600+hours%100*60)) * time.Second, true
}

func calendar(numbers [5]int, month int, offset time.Duration) (string, bool) {
	year, day, hour, minute, second := numbers[0], numbers[1], numbers[2], numbers[3], numbers[4]
	instant := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC)
	valid := year >= 1 && year <= 9999 && instant.Day() == day && instant.Month() == time.Month(month) &&
		instant.Hour() == hour && instant.Minute() == minute && instant.Second() == second
	if !valid || offset <= -24*time.Hour || offset >= 24*time.Hour {
		return "", false
	}
	if instant = instant.Add(-offset); instant.Year() < 1 || instant.Year() > 9999 {
		return "", false
	}
	return timeprec.ISO(instant), true
}

func (*Parser) TimestampFields(value any, field string, dateOnly bool) record.Record {
	return timestampFields(value, field, dateOnly)
}

func timestampFields(value any, field string, dateOnly bool) record.Record {
	text, ok := published(value)
	day := dateOnly || record.Truthy(value) && dayText.MatchString(record.PyStr(value))
	var stamp timeprec.Timestamp
	var precision any
	switch {
	case ok:
		instant, _ := timeprec.ParseTime(text)
		name := timeprec.Exact
		if day {
			name = "BUCKET(1d)"
		}
		stamp = timeprec.Timestamp{Value: &instant, Precision: name}
		precision = name
	default:
		stamp.Reason = "UNVERIFIED_SEMANTICS"
		if value == nil {
			stamp.Reason = "INCOMPLETE"
		}
		if field == publishedField {
			stamp.Precision = timeprec.CollectionOnly
			precision = timeprec.CollectionOnly
		}
	}
	fields := stamp.Fields(field)
	fields[field+"_precision"] = precision
	return fields
}

func mastheadDate(text string) (string, bool) {
	match := mastDate.FindStringSubmatch(text)
	if match == nil {
		return "", false
	}
	day, _ := strconv.Atoi(strings.TrimSpace(match[2]))
	year, _ := strconv.Atoi(match[3])
	month := position(monthNames, strings.ToLower(match[1])) + 1
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if date.Day() != day || year < 1 {
		return "", false
	}
	return date.Format(time.DateOnly), true
}
