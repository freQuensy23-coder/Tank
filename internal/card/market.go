package card

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/decision"
	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func (s section) breadth() (string, error) {
	derivatives := record.Map(s.truth, "derivatives")
	window := ""
	if named := doc.FirstTruthy(derivatives, "window"); named != nil {
		window = windowName(named)
	} else if primary := s.truth["primary_window"]; record.Truthy(primary) {
		window = windowName(primary)
	}
	var out strings.Builder
	for _, line := range []func(string, record.Record) (string, error){s.interestByVenue, s.openPositions, s.spotVenues} {
		text, err := line(window, derivatives)
		if err != nil {
			return "", err
		}
		if text != "" {
			out.WriteString("\n• " + text)
		}
	}
	return out.String(), nil
}

func (s section) interestByVenue(window string, derivatives record.Record) (string, error) {
	var venues []string
	for _, row := range doc.Records(derivatives, "per_venue") {
		if !record.Truthy(row["oi_class"]) {
			continue
		}
		venue := record.Path(row, "coverage", "venue")
		if !record.Truthy(venue) {
			venue = row["venue"]
		}
		text := either(venue, "n/a (venue unknown)") + " " + record.PyStr(row["oi_class"])
		if change := row["oi_native_chg_pct"]; change != nil {
			shown, err := percentage(change, "+.2f")
			if err != nil {
				return "", err
			}
			text += " " + shown + " in " + tokenUnit(s.token)
		}
		parts := record.Map(row, "decomposition")
		if parts["markup"] != nil && parts["pos_share"] != nil {
			share, err := percentage(parts["pos_share"], ".1f")
			if err != nil {
				return "", err
			}
			text += " (position share " + share + " of the OI value change; price-markup component present)"
		}
		venues = append(venues, text)
	}
	covered := slices.ContainsFunc(record.List(s.truth, "decisive_facts"), func(fact any) bool {
		return strings.Contains(record.PyStr(fact), "by venue:")
	})
	if len(venues) == 0 || window == "" || covered {
		return "", nil
	}
	return window + ": open interest by venue: " + strings.Join(venues, "; "), nil
}

func (s section) openPositions(window string, derivatives record.Record) (string, error) {
	sync := record.Map(derivatives, "synchronized")
	if sync["oi_native_chg_pct"] == nil || window == "" {
		return "", nil
	}
	change, err := num.FromAny(sync["oi_native_chg_pct"])
	if err != nil || change.Sign() >= 0 {
		return "", err
	}
	shown, err := percentage(change, "+.2f")
	if err != nil {
		return "", err
	}
	during, err := priceMove(record.Path(s.truth, "relative", "windows", either(derivatives["window"], ""), "r_raw"))
	if err != nil {
		return "", err
	}
	verdict := "; normal range n/a (not available)"
	switch sync["native_oi_vs_normal"] {
	case "BELOW":
		verdict = ": positions closing"
	case "WITHIN":
		verdict = "; within its normal range"
	}
	return window + ": open positions (synchronized native OI) " + shown + " in " + tokenUnit(s.token) + during + verdict, nil
}

func priceMove(value any) (string, error) {
	if value == nil {
		return "; price move n/a (not available for this window)", nil
	}
	move, err := num.FromAny(value)
	if err != nil {
		return "", err
	}
	shown, err := percentage(move, "+.2f")
	if move.Sign() > 0 {
		return " while price rose " + shown, err
	}
	return "; price " + shown, err
}

type venueShare struct {
	venue string
	share num.Dec
}

func (s section) spotVenues(string, record.Record) (string, error) {
	spot := record.Map(record.Map(s.truth, "spot"), decision.PrimaryWindow(s.truth))
	rows := slices.DeleteFunc(doc.Records(spot, "venues"), func(row record.Record) bool {
		return !record.Truthy(row["complete"])
	})
	if len(rows) == 0 {
		return "", nil
	}
	buying, err := side(rows, "1")
	if err != nil {
		return "", err
	}
	selling, err := side(rows, "-1")
	if err != nil {
		return "", err
	}
	window := spot["window"]
	if !record.Truthy(window) {
		window = either(s.truth["primary_window"], "")
	}
	return windowName(window) + ": spot venues net buying: " + buying + "; net selling: " + selling +
		" (share of spot volume)", nil
}

func side(rows []record.Record, sign json.Number) (string, error) {
	var chosen []venueShare
	for _, row := range rows {
		if row["volume_share"] == nil || !record.Equal(row["sign"], sign) {
			continue
		}
		share, err := num.FromAny(row["volume_share"])
		if err != nil {
			return "", err
		}
		chosen = append(chosen, venueShare{record.PyStr(row["venue"]), share})
	}
	slices.SortStableFunc(chosen, func(a, b venueShare) int { return b.share.Cmp(a.share) })
	parts := make([]string, 0, len(chosen))
	for _, venue := range chosen {
		shown, err := percentage(venue.share, ".1f")
		if err != nil {
			return "", err
		}
		parts = append(parts, venue.venue+" "+shown)
	}
	return joined(parts, ", ", "none"), nil
}

func (s section) marketContext() (string, error) {
	relative := record.Map(s.truth, "relative")
	context := relative["market_context"]
	inputs := record.Map(relative, "context_inputs")
	normal := record.List(inputs, "return_normal_range")
	text := "Market context: " + record.PyStr(context)
	switch btc := inputs["btc_return_24h"]; {
	case context == nil && len(normal) == 0:
		text = "Market context: n/a (BTC normal range unavailable)"
	case context == nil:
		text = "Market context: n/a (not computed)"
	case btc != nil:
		shown, err := percentage(btc, "+.2f")
		if err != nil {
			return "", err
		}
		text += " — BTC 24h " + shown
		if len(normal) == 2 && normal[0] != nil && normal[1] != nil {
			low, err := percentage(normal[0], "+.2f")
			if err != nil {
				return "", err
			}
			high, err := percentage(normal[1], "+.2f")
			if err != nil {
				return "", err
			}
			text += " vs normal " + low + " to " + high
		}
	}
	raw, final := s.decision["trade_rule"], s.decision["trade_grade"]
	lowered := slices.ContainsFunc(record.List(s.decision, "trade_reasons"), func(reason any) bool {
		return strings.HasPrefix(record.PyStr(reason), "CONTEXT_")
	})
	if lowered && !record.Equal(raw, final) {
		return text + " · Trade " + record.PyStr(raw) + " → " + record.PyStr(final) +
			" for market context " + record.PyStr(context), nil
	}
	if (context == "HEADWIND" || context == "STRESS") && raw == "D" {
		text += " · Trade not lowered: already D"
	}
	return text, nil
}
