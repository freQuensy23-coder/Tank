package timeprec

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Anchor string

const (
	AnchorNone        Anchor = ""
	AnchorStart       Anchor = "START"
	AnchorEnd         Anchor = "END"
	AnchorUnspecified Anchor = "UNSPECIFIED"
)

const (
	Exact          = "EXACT"
	CollectionOnly = "COLLECTION_ONLY"
)

type Timestamp struct {
	Value     *time.Time
	Precision string
	Reason    string
	Anchor    Anchor
}

type PropagateOptions struct {
	PrecisionAliases []string
	BucketSize       string
	MissingReason    string
	Mapping          bool
}

func ParseTime(v any) (time.Time, error)
func ISO(t time.Time) string
func MinuteFloor(t time.Time) time.Time
func FromTimestamp(seconds float64) time.Time

func New(value *time.Time, precision, reason string, anchor Anchor) (Timestamp, error)
func ExactAt(t time.Time) Timestamp
func CollectionClock(t time.Time) Timestamp
func Missing(reason string) Timestamp
func ChosenBoundary(t time.Time, precision string) (Timestamp, error)
func Propagate(r record.Record, field string, o PropagateOptions) (Timestamp, error)
func NormalizePrecision(precision any, bucketSize any) (string, error)
func BucketDuration(precision string) (time.Duration, error)

func (t Timestamp) IsZero() bool
func (t Timestamp) Time() time.Time
func (t Timestamp) Offset(d time.Duration) Timestamp
func (t Timestamp) Bounds() (start, end time.Time, ok bool)
func (t Timestamp) Fields(field string) record.Record
func (t Timestamp) Into(r record.Record, field string)
