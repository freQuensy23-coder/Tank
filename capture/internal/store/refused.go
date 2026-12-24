package store

import (
	"errors"
	"regexp"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

var (
	serverCode = regexp.MustCompile(`\bCode: (\d+)\.`)

	dataCodes = map[int]string{
		6:   "CANNOT_PARSE_TEXT",
		25:  "CANNOT_PARSE_ESCAPE_SEQUENCE",
		26:  "CANNOT_PARSE_QUOTED_STRING",
		27:  "CANNOT_PARSE_INPUT_ASSERTION_FAILED",
		32:  "ATTEMPT_TO_READ_AFTER_EOF",
		38:  "CANNOT_PARSE_DATE",
		41:  "CANNOT_PARSE_DATETIME",
		53:  "TYPE_MISMATCH",
		69:  "ARGUMENT_OUT_OF_BOUND",
		70:  "CANNOT_CONVERT_TYPE",
		72:  "CANNOT_PARSE_NUMBER",
		117: "INCORRECT_DATA",
		131: "TOO_LARGE_STRING_SIZE",
		321: "VALUE_IS_OUT_OF_RANGE_OF_DATA_TYPE",
		349: "CANNOT_INSERT_NULL_IN_ORDINARY_COLUMN",
		407: "DECIMAL_OVERFLOW",
		467: "CANNOT_PARSE_BOOL",
		469: "VIOLATED_CONSTRAINT",
	}
)

func Refused(err error) (class string, refused bool) {
	var status *clickhouse.StatusError
	if errors.As(err, &status) {
		found := serverCode.FindStringSubmatch(status.Body)
		if found == nil {
			return "", false
		}
		code, _ := strconv.Atoi(found[1])
		class, refused = dataCodes[code]
		return class, refused
	}
	var local *fault.Error
	if errors.As(err, &local) && local.Kind == fault.ValueError {
		return string(local.Kind), true
	}
	return "", false
}
