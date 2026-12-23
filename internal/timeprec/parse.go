package timeprec

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/pytime"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	firstSecond   = -62135596800
	yearTenK      = 253402300800
	lastYearRange = 67768036191676799
)

func ISO(t time.Time) string {
	return pytime.ISO(t)
}

func MinuteFloor(t time.Time) time.Time {
	return pytime.MinuteFloor(t)
}

func FromTimestamp(seconds float64) time.Time {
	return pytime.FromTimestamp(seconds)
}

func ParseTime(v any) (time.Time, error) {
	switch x := v.(type) {
	case time.Time:
		return micros(x), nil
	case *time.Time:
		if x != nil {
			return micros(*x), nil
		}
		return parseISO("None")
	case bool:
		if x {
			return fromNumber(1)
		}
		return fromNumber(0)
	case int:
		return fromNumber(float64(x))
	case int64:
		return fromNumber(float64(x))
	case float64:
		return fromNumber(x)
	case json.Number:
		f, _ := x.Float64()
		if math.IsInf(f, 0) && !strings.ContainsAny(string(x), ".eE") {
			return time.Time{}, overflow("int too large to convert to float")
		}
		return fromNumber(f)
	case pydec.Dec:
		f, _ := strconv.ParseFloat(x.String(), 64)
		return fromNumber(f)
	case string:
		if isEpochText(x) {
			f, err := strconv.ParseFloat(pyrepr.ASCIIDigits(x), 64)
			if err != nil && !math.IsInf(f, 0) {
				return time.Time{}, fault.Value("could not convert string to float: %s", pyrepr.String(x))
			}
			return fromNumber(f)
		}
		return parseISO(strings.ReplaceAll(x, "Z", "+00:00"))
	}
	return parseISO(strings.ReplaceAll(record.PyStr(v), "Z", "+00:00"))
}

func micros(t time.Time) time.Time {
	return t.UTC().Truncate(time.Microsecond)
}

func overflow(text string) error {
	return fault.Wrap(fault.OverflowError, nil, "%s", text)
}

func isEpochText(s string) bool {
	s = strings.Replace(s, ".", "", 1)
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) && !isDigitSymbol(r) {
			return false
		}
	}
	return true
}

func isDigitSymbol(r rune) bool {
	if r < 0xb2 {
		return false
	}
	for _, span := range [...][2]rune{
		{0xb2, 0xb3}, {0xb9, 0xb9}, {0x1369, 0x1371}, {0x19da, 0x19da}, {0x2070, 0x2070}, {0x2074, 0x2079},
		{0x2080, 0x2089}, {0x2460, 0x2468}, {0x2474, 0x247c}, {0x2488, 0x2490}, {0x24ea, 0x24ea},
		{0x24f5, 0x24fd}, {0x24ff, 0x24ff}, {0x2776, 0x277e}, {0x2780, 0x2788}, {0x278a, 0x2792},
		{0x10a40, 0x10a43}, {0x10e60, 0x10e68}, {0x11052, 0x1105a}, {0x1f100, 0x1f10a},
	} {
		if r >= span[0] && r <= span[1] {
			return true
		}
	}
	return false
}

func fromNumber(number float64) (time.Time, error) {
	if math.Abs(number) > 1e14 {
		number /= 1e6
	} else if math.Abs(number) > 1e11 {
		number /= 1e3
	}
	switch {
	case math.IsNaN(number):
		return time.Time{}, fault.Value("Invalid value NaN (not a number)")
	case number >= 1<<63 || number < -1<<63:
		return time.Time{}, overflow("timestamp out of range for platform time_t")
	case math.Abs(number) > lastYearRange:
		return time.Time{}, fault.Wrap(fault.OSError, nil, "[Errno 75] Value too large for defined data type")
	}
	t := pytime.FromTimestamp(number)
	if t.Unix() < firstSecond || t.Unix() >= yearTenK {
		return time.Time{}, yearRange(t.Year())
	}
	return t, nil
}

func yearRange(year int) error {
	return fault.Value("year %d is out of range", year)
}

type clockParts struct{ hour, minute, second, micro int }

type isoReader struct{ text string }

func (r isoReader) at(i int) byte {
	if i < len(r.text) {
		return r.text[i]
	}
	return 0
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func (r isoReader) digits(at, count int) (value int, ok bool) {
	for i := at; i < at+count; i++ {
		if !isDigit(r.at(i)) {
			return 0, false
		}
		value = value*10 + int(r.at(i)-'0')
	}
	return value, true
}

func (r isoReader) separator() (at int, ok bool) {
	if len(r.text) == 7 {
		return 7, true
	}
	if r.at(4) == '-' {
		if r.at(5) != 'W' {
			return 10, true
		}
		if r.at(8) != '-' {
			return 8, true
		}
		if len(r.text) == 9 {
			return 0, false
		}
		if len(r.text) > 10 && isDigit(r.at(10)) {
			return 8, true
		}
		return 10, true
	}
	if r.at(4) != 'W' {
		return 8, true
	}
	end := 7
	for isDigit(r.at(end)) {
		end++
	}
	if end < 9 {
		return end, true
	}
	return 7 + end%2, true
}

func (r isoReader) date(end int) (year, month, day int, ok bool) {
	year, ok = r.digits(0, 4)
	if !ok {
		return 0, 0, 0, false
	}
	pos, dashes := 4, 0
	if r.at(pos) == '-' {
		dashes = 1
	}
	pos += dashes
	if r.at(pos) == 'W' {
		return r.weekDate(year, pos+1, dashes, end)
	}
	month, okMonth := r.digits(pos, 2)
	pos += 2
	if dashes == 1 && r.at(pos) != '-' {
		return 0, 0, 0, false
	}
	pos += dashes
	day, okDay := r.digits(pos, 2)
	return year, month, day, okMonth && okDay && pos+2 == end
}

func (r isoReader) weekDate(year, pos, dashes, end int) (y, month, day int, ok bool) {
	week, ok := r.digits(pos, 2)
	pos += 2
	weekday := 1
	if ok && pos < end {
		if dashes == 1 && r.at(pos) != '-' {
			return 0, 0, 0, false
		}
		weekday, ok = r.digits(pos+dashes, 1)
	}
	if !ok || year < 1 || week < 1 || weekday < 1 || weekday > 7 {
		return 0, 0, 0, false
	}
	fourth := time.Date(year, time.January, 4, 0, 0, 0, 0, time.UTC)
	monday := fourth.AddDate(0, 0, -(int(fourth.Weekday())+6)%7)
	if actual, _ := monday.AddDate(0, 0, (week-1)*7).ISOWeek(); actual != year {
		return 0, 0, 0, false
	}
	date := monday.AddDate(0, 0, (week-1)*7+weekday-1)
	return date.Year(), int(date.Month()), date.Day(), true
}

func (r isoReader) clock(pos, end int) (parts clockParts, complete, ok bool) {
	fields := [...]*int{&parts.hour, &parts.minute, &parts.second}
	separated := true
	for i, field := range fields {
		if *field, ok = r.digits(pos, 2); !ok {
			return parts, false, false
		}
		c := r.at(pos + 2)
		pos += 3
		if i == 0 {
			separated = c == ':'
		}
		if pos >= end {
			return parts, c == 0, true
		}
		if separated && c == ':' {
			continue
		}
		if c == '.' || c == ',' {
			break
		}
		if separated {
			return parts, false, false
		}
		pos--
	}
	count := min(end-pos, 6)
	if parts.micro, ok = r.digits(pos, count); !ok {
		return parts, false, false
	}
	pos += count
	for ; count < 6; count++ {
		parts.micro *= 10
	}
	for isDigit(r.at(pos)) {
		pos++
	}
	return parts, r.at(pos) == 0, true
}

func (r isoReader) time(pos int) (parts clockParts, offset time.Duration, ok bool) {
	zone := pos
	for zone < len(r.text) && !strings.ContainsRune("+-Z", rune(r.text[zone])) {
		zone++
	}
	parts, complete, ok := r.clock(pos, zone)
	if !ok || zone == len(r.text) {
		return parts, 0, ok && complete
	}
	shift, complete, ok := r.clock(zone+1, len(r.text))
	seconds := shift.hour*3600 + shift.minute*60 + shift.second
	offset = time.Duration(seconds) * time.Second
	if seconds != 0 {
		offset += time.Duration(shift.micro) * time.Microsecond
	}
	if r.at(zone) == '-' {
		offset = -offset
	}
	return parts, offset, ok && complete
}

func parseISO(text string) (time.Time, error) {
	invalid := fault.Value("Invalid isoformat string: %s", pyrepr.String(text))
	if len(text) < 7 {
		return time.Time{}, invalid
	}
	r := isoReader{text}
	separator, ok := r.separator()
	if !ok {
		return time.Time{}, invalid
	}
	year, month, day, ok := r.date(separator)
	if !ok {
		return time.Time{}, invalid
	}
	var parts clockParts
	var offset time.Duration
	if len(text) > separator {
		_, size := utf8.DecodeRuneInString(text[separator:])
		if parts, offset, ok = r.time(separator + size); !ok {
			return time.Time{}, invalid
		}
	}
	return assemble(year, month, day, parts, offset)
}

func assemble(year, month, day int, parts clockParts, offset time.Duration) (time.Time, error) {
	if offset <= -24*time.Hour || offset >= 24*time.Hour {
		return time.Time{}, fault.Value("offset must be a timedelta strictly between -timedelta(hours=24) and "+
			"timedelta(hours=24), not %s.", reprDelta(offset))
	}
	switch {
	case year < 1 || year > 9999:
		return time.Time{}, yearRange(year)
	case month < 1 || month > 12:
		return time.Time{}, fault.Value("month must be in 1..12")
	case day < 1 || day > time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day():
		return time.Time{}, fault.Value("day is out of range for month")
	case parts.hour > 23:
		return time.Time{}, fault.Value("hour must be in 0..23")
	case parts.minute > 59:
		return time.Time{}, fault.Value("minute must be in 0..59")
	case parts.second > 59:
		return time.Time{}, fault.Value("second must be in 0..59")
	}
	t := time.Date(year, time.Month(month), day, parts.hour, parts.minute, parts.second, parts.micro*1000, time.UTC)
	t = t.Add(-offset)
	if t.Unix() < firstSecond || t.Unix() >= yearTenK {
		return time.Time{}, overflow("date value out of range")
	}
	return t, nil
}

func reprDelta(d time.Duration) string {
	const day = 24 * time.Hour
	days := d / day
	if d%day < 0 {
		days--
	}
	rest := d - days*day
	var fields []string
	for _, field := range []struct {
		name  string
		value time.Duration
	}{{"days", days}, {"seconds", rest / time.Second}, {"microseconds", rest % time.Second / time.Microsecond}} {
		if field.value != 0 {
			fields = append(fields, field.name+"="+strconv.FormatInt(int64(field.value), 10))
		}
	}
	return "datetime.timedelta(" + strings.Join(fields, ", ") + ")"
}
