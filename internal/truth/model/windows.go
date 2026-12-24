package model

import "time"

const (
	W15M     = "W15M"
	W1H      = "W1H"
	W4H      = "W4H"
	W24H     = "W24H"
	W12H     = "W12H"
	W3D      = "W3D"
	W7D      = "W7D"
	Event    = "EVENT"
	PreEvent = "PRE24H"

	Day             = 24 * time.Hour
	DefaultLookback = 4 * time.Hour
	NearSeries      = 900 * time.Second
)

type Window struct {
	Name   string
	Length time.Duration
}

type Horizon struct {
	Window
	End time.Time
}

func FixedWindows() []Window {
	return []Window{{W15M, 15 * time.Minute}, {W1H, time.Hour}, {W4H, 4 * time.Hour}, {W24H, Day}}
}

func AssessmentWindows(start, end time.Time) []Window {
	return append(FixedWindows(), Window{Event, end.Sub(start)})
}

func OutcomeWindows() []Window {
	return []Window{{W12H, 12 * time.Hour}, {W3D, 3 * Day}, {W7D, 7 * Day}}
}

func HorizonPlan(start, end time.Time, outcome bool) []Horizon {
	var plan []Horizon
	for _, w := range AssessmentWindows(start, end) {
		plan = append(plan, Horizon{w, end})
	}
	plan = append(plan, Horizon{Window{PreEvent, Day}, start})
	if outcome {
		for _, w := range OutcomeWindows() {
			plan = append(plan, Horizon{w, end})
		}
	}
	return plan
}

func WindowOf(windows []Window, name string) (Window, bool) {
	for _, w := range windows {
		if w.Name == name {
			return w, true
		}
	}
	return Window{}, false
}

func AsOfAll() time.Time { return time.Date(2299, time.December, 31, 0, 0, 0, 0, time.UTC) }

func Seconds(d time.Duration) float64 { return float64(d.Microseconds()) / 1e6 }

func Minute(t time.Time) time.Time { return t.UTC().Truncate(time.Minute) }

func RiskOrder() []string {
	return []string{
		"LIQUIDITY_VACUUM", "SHORT_SQUEEZE", "PERP_LED_CHASE", "DISTRIBUTION", "SELL_SIDE_ABSORPTION", "ORGANIC_MIXED",
		"SPOT_LED_ACCUMULATION", "REAL_MARKET_FRAGMENTATION", "PRICE_MARKUP_FAKE_OI",
	}
}

func (p Params) RecentHistoryStart(end time.Time, anchor *time.Time) time.Time {
	span := Day
	if anchor != nil {
		span = max(span, end.Sub(*anchor))
	}
	recent, oldest := end.Add(-2*span-time.Minute), end.Add(-p.Lookback())
	if oldest.After(recent) {
		return oldest
	}
	return recent
}
