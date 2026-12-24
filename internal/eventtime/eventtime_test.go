package eventtime

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func arguments(t *testing.T, c golden.Case) (record.Record, *time.Time) {
	t.Helper()
	decoded, err := record.Decode(c.Args)
	if err != nil {
		t.Fatal(err)
	}
	args := decoded.([]any)
	if len(args) < 2 || args[1] == nil {
		return args[0].(record.Record), nil
	}
	at, err := timeprec.ParseTime(args[1])
	if err != nil {
		t.Fatal(err)
	}
	return args[0].(record.Record), &at
}

func TestParity_eventtime(t *testing.T) {
	golden.Run(t, "testdata/golden/eventtime.jsonl.gz", map[string]func(golden.Case) (any, error){
		"anchor": func(c golden.Case) (any, error) {
			event, at := arguments(t, c)
			anchor, err := EventAnchor(event, at)
			if err != nil {
				return nil, err
			}
			return anchor.Record(), nil
		},
		"t0_pending": func(c golden.Case) (any, error) {
			event, at := arguments(t, c)
			return T0Pending(event, *at)
		},
		"known": func(c golden.Case) (any, error) {
			row, _ := arguments(t, c)
			at, ok := KnownAt(row)
			if !ok {
				return nil, nil
			}
			return timeprec.ISO(at), nil
		},
	}, golden.CompareOptions{})
}

func TestPort_test_scheduled_event_anchors_on_t0_only_once_t0_precedes_the_given_time(t *testing.T) {
	event := record.Record{
		"event_time": "2026-10-30T06:00:00Z", "event_time_prec": "EXACT", "state_verified": true,
		"public_at": "2026-10-27T13:00:00Z", "public_at_prec": "EXACT",
	}
	due := time.Date(2026, 10, 30, 6, 0, 0, 0, time.UTC)
	later := due.Add(time.Minute)
	for _, c := range []struct {
		at   *time.Time
		want string
	}{{nil, "T0"}, {&due, "T1"}, {&later, "T0"}} {
		anchor, err := EventAnchor(event, c.at)
		if err != nil || anchor.Type != c.want {
			t.Errorf("at %v: %+v %v", c.at, anchor, err)
		}
	}
}

func TestKnownAtOfAnUnreadableTimeIsUnknown(t *testing.T) {
	if at, ok := KnownAt(record.Record{"observed_at": "yesterday"}); ok {
		t.Fatalf("known at %v", at)
	}
}
