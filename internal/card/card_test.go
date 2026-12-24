package card

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func sample() contracts.CardInput {
	return contracts.CardInput{
		Event:         record.Record{"statement": "S", "token_labels": record.Record{"world:WLD": "World (WLD)"}},
		Assessment:    record.Record{"class": "MAJOR"},
		Beneficiaries: []record.Record{{"token_id": "world:WLD", "role": "PRIMARY"}},
		Decisions:     []record.Record{{"token_id": "world:WLD", "action": "START"}},
		MarketTruths:  []record.Record{{"token_id": "world:WLD"}},
		Kind:          "FULL",
	}
}

func TestIncompleteCardsAreRefused(t *testing.T) {
	for want, change := range map[string]func(in *contracts.CardInput){
		"MISSING_DECISION: world:WLD":        func(in *contracts.CardInput) { in.Decisions = nil },
		"MISSING_MARKET_TRUTH: world:WLD":    func(in *contracts.CardInput) { in.MarketTruths = nil },
		"MISSING_DECISION_ACTION: world:WLD": func(in *contracts.CardInput) { delete(in.Decisions[0], "action") },
	} {
		in := sample()
		change(&in)
		if _, err := New().Compose(in); err == nil || err.Error() != want {
			t.Errorf("error %v, want %s", err, want)
		}
	}
}

func TestUnreadableValuesStopTheCard(t *testing.T) {
	bad := record.Record{"value": "x", "unit": "RATE"}
	for name, change := range map[string]func(in *contracts.CardInput, truth record.Record){
		"public time": func(in *contracts.CardInput, _ record.Record) { in.Event["public_at"] = "x" },
		"known time":  func(in *contracts.CardInput, _ record.Record) { in.Event["known_to_us_at"] = "x" },
		"fact":        func(_ *contracts.CardInput, truth record.Record) { truth["decisive_facts"] = []any{bad} },
		"return": func(_ *contracts.CardInput, truth record.Record) {
			truth["relative"] = record.Record{"windows": record.Record{"EVENT": record.Record{"r_raw": "x"}}}
		},
		"context": func(_ *contracts.CardInput, truth record.Record) {
			truth["relative"] = record.Record{"market_context": "STRESS", "context_inputs": record.Record{"btc_return_24h": "x"}}
		},
		"interest": func(_ *contracts.CardInput, truth record.Record) {
			truth["derivatives"] = record.Record{"window": "W4H", "synchronized": record.Record{"oi_native_chg_pct": "x"}}
		},
		"share": func(_ *contracts.CardInput, truth record.Record) {
			venue := record.Record{"venue": "a", "complete": true, "sign": json.Number("1"), "volume_share": "x"}
			truth["spot"] = record.Record{"W4H": record.Record{"venues": []any{venue}}}
		},
		"revenue": func(_ *contracts.CardInput, truth record.Record) {
			point := record.Record{"value": "1", "provider_timestamp": "x"}
			protocol := record.Record{"protocol": "p", "unit": "USD", "latest_chart_point": point}
			truth["supply"] = record.Record{"holders_revenue": record.Record{"protocols": []any{protocol}}}
		},
	} {
		in := sample()
		if _, err := New().Compose(in); err != nil {
			t.Fatal(err)
		}
		change(&in, in.MarketTruths[0])
		if text, err := New().Compose(in); err == nil {
			t.Errorf("%s was accepted: %s", name, text)
		}
	}
}

func TestUpdateIntervalNeedsReadableInputs(t *testing.T) {
	in := contracts.AlertGateInput{
		Event:      record.Record{"call_expired": true},
		Assessment: record.Record{"class": "MAJOR"},
		Previous:   record.Record{"published_at": "x"},
		Now:        testkit.Now(),
	}
	if _, err := New().AlertGate(in); err == nil {
		t.Error("an unreadable publication time was accepted")
	}
	in.Previous["published_at"] = in.Now.Add(-899 * time.Second)
	for limit, want := range map[any]string{nil: "UPDATE_RATE_LIMIT", json.Number("900"): "UPDATE_RATE_LIMIT", json.Number("899"): "UPDATE"} {
		in.Event["thresholds"] = record.Record{"update_rate_limit_s": limit}
		if got, err := New().AlertGate(in); err != nil || got.Reason != want {
			t.Errorf("limit %v: %+v %v", limit, got, err)
		}
	}
	in.Event["thresholds"] = record.Record{"update_rate_limit_s": "x"}
	if _, err := New().AlertGate(in); err == nil {
		t.Error("an unreadable interval was accepted")
	}
}

func TestPort_test_token_names(t *testing.T) {
	labels := record.Record{"lighter:LIT": "Lighter (LIT)"}
	for _, row := range []struct {
		token any
		want  string
	}{
		{nil, "n/a (token unavailable)"},
		{"lighter:LIT", "Lighter (LIT)"},
		{"litentry:LIT", "litentry (LIT)"},
		{"UNRESOLVED:LIT", "LIT (unresolved)"},
		{"LIT", "LIT"},
		{":LIT", ":LIT"},
	} {
		if got := tokenName(row.token, labels); got != row.want {
			t.Errorf("%v: %q, want %q", row.token, got, row.want)
		}
	}
}

func TestHostname(t *testing.T) {
	for url, want := range map[string]string{
		"https://User@Example.org:443/a": "example.org",
		"//cdn.x/y":                      "cdn.x",
		"http://[::1]:8/":                "::1",
		" \nhttps://a.b?c":               "a.b",
		"mailto:a@b.c":                   "",
		"x.y//z":                         "",
		"a/b://c":                        "",
		"":                               "",
	} {
		if got := hostname(url); got != want {
			t.Errorf("%q: %q, want %q", url, got, want)
		}
	}
}

func TestMissingRevenueReasons(t *testing.T) {
	for reason, want := range map[string]string{
		"NO_CAPTURED_FUNDAMENTALS":                       "not captured",
		"ONLY_FUTURE_FUNDAMENTALS":                       "not available by cutoff",
		"PROVIDER_METRIC_NOT_SUPPORTED":                  "provider metric unsupported",
		"NO_SUPPORTED_PUBLIC_FEES_ADAPTER":               "provider metric unsupported",
		"NO_PUBLIC_FEES_ADAPTER_MATCHING_TOKEN_IDENTITY": "no verified provider match",
		"OTHER": "incomplete provider data",
	} {
		truth := record.Record{"supply": record.Record{"holders_revenue": record.Record{"reason": reason}}}
		if got, err := holdersRevenue(truth); err != nil || got != "holders revenue: n/a ("+want+")" {
			t.Errorf("%s: %q %v", reason, got, err)
		}
	}
	if got, _ := holdersRevenue(nil); got != "holders revenue: n/a (not captured)" {
		t.Errorf("%q", got)
	}
}

func TestTextHelpersOfTheContract(t *testing.T) {
	cards := New()
	if got := cards.RichText([]any{"a", record.Record{"text": "b"}}); got != "ab" {
		t.Errorf("%q", got)
	}
	if got := cards.ScoreSummary(nil); !strings.HasPrefix(got, "Scores D n/a (estimate not supplied) · M n/a") {
		t.Errorf("%q", got)
	}
}
