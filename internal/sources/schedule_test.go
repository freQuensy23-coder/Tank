package sources

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestWhenAFeedIsDue(t *testing.T) {
	now := testkit.Now()
	at := func(seconds int) *time.Time {
		moment := now.Add(time.Duration(seconds) * time.Second)
		return &moment
	}
	for name, c := range map[string]struct {
		row   control
		tried time.Time
		want  time.Time
	}{
		"never read":                       {control{}, time.Time{}, time.Time{}},
		"after the interval":               {control{LastPollAt: at(-10)}, time.Time{}, *at(50)},
		"a pause of the publisher":         {control{LastPollAt: at(-10), NotBefore: at(600)}, time.Time{}, *at(600)},
		"an old pause":                     {control{LastPollAt: at(-10), NotBefore: at(5)}, time.Time{}, *at(50)},
		"a pause before the first read":    {control{NotBefore: at(5)}, time.Time{}, *at(5)},
		"a read that could not be written": {control{LastPollAt: at(-600)}, now, *at(60)},
	} {
		if got := due(c.row, c.tried, time.Minute); !got.Equal(c.want) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestAResultIsWrittenAlthoughTheReaderStops(t *testing.T) {
	lost := make(chan struct{})
	s := &Service{Deps: Deps{Lost: lost}}
	parent, stop := context.WithCancel(t.Context())
	if err := s.settled(parent, func(ctx context.Context) error {
		stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
			return nil
		}
	}); err != nil {
		t.Error(err)
	}
	if err := s.settled(parent, func(ctx context.Context) error {
		close(lost)
		<-ctx.Done()
		return ctx.Err()
	}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if err := s.settled(t.Context(), func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestAPanicOfAPollIsAnError(t *testing.T) {
	var none map[string]int
	err := fault.Guard(func() error {
		none["x"] = 1
		return nil
	})
	if err == nil || fault.Site(err) == "" {
		t.Error(err)
	}
}
