package clock

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	alphabet     = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	encodedChars = 26
	entropyBits  = 80
	timeBits     = 48
	errULIDRange = rangeError("ULID timestamp/entropy is outside its encoded range")
)

type rangeError string

func (e rangeError) Error() string     { return string(e) }
func (e rangeError) ErrorKind() string { return "ValueError" }

type SystemIDs struct{ Clock Clock }

func (g SystemIDs) NewID(prefix string) string {
	var entropy [10]byte
	_, _ = rand.Read(entropy[:])
	source := g.Clock
	if source == nil {
		source = System{}
	}
	id, err := NewIDAt(prefix, source.Now(), entropy)
	if err != nil {
		panic(err)
	}
	return id
}

func NewIDAt(prefix string, at time.Time, entropy [10]byte) (string, error) {
	milliseconds := epochMillis(at)
	if milliseconds < 0 || milliseconds >= 1<<timeBits {
		return "", errULIDRange
	}
	value := new(big.Int).Lsh(big.NewInt(milliseconds), entropyBits)
	value.Or(value, new(big.Int).SetBytes(entropy[:]))
	chars := make([]byte, encodedChars)
	digit, base := new(big.Int), big.NewInt(int64(len(alphabet)))
	for i := encodedChars - 1; i >= 0; i-- {
		value.QuoRem(value, base, digit)
		chars[i] = alphabet[digit.Int64()]
	}
	return canonicalPrefix(prefix) + "-" + string(chars), nil
}

func epochMillis(at time.Time) int64 {
	seconds, _ := big.NewRat(at.UnixMicro(), 1_000_000).Float64()
	return int64(seconds * 1000)
}

func canonicalPrefix(prefix string) string {
	prefix = strings.ToUpper(strings.TrimRight(prefix, "-"))
	switch prefix {
	case "ITEM":
		return "ITM"
	case "EVENT":
		return "EVT"
	case "OBSERVATION":
		return "OBS"
	case "CLAIM":
		return "CLM"
	case "EDGE":
		return "EDG"
	case "OUTLOOK":
		return "OUT"
	case "DECISION":
		return "DEC"
	case "COND", "CONDITION":
		return "CND"
	case "CALL":
		return "CAL"
	case "ALERT":
		return "ALR"
	case "PROPOSAL":
		return "PRP"
	case "FIXTURE":
		return "FIX"
	case "DELIVERY":
		return "DLV"
	case "REVIEW":
		return "REV"
	case "STATE":
		return "STC"
	case "TRUTH-REQUEST":
		return "REQ"
	}
	return prefix
}

func sequentialID(prefix string, n uint64) string {
	return fmt.Sprintf("%s-%0*d", canonicalPrefix(prefix), encodedChars, n)
}
