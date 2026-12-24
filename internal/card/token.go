package card

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/decision"
	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const shownFacts = 2

type section struct {
	token                    any
	truth, decision, outlook record.Record
}

func (c *composer) token(beneficiary record.Record) ([]string, error) {
	token := beneficiary["token_id"]
	s := section{token: token, decision: byToken(c.Decisions, token), truth: byToken(c.MarketTruths, token)}
	switch {
	case s.decision == nil:
		return nil, fault.Value("MISSING_DECISION: %s", record.PyStr(token))
	case ended(s.decision) && record.Truthy(s.decision["removed_from_analysis"]):
		return []string{c.name(token) + ": No longer following: token removed from current beneficiary map."}, nil
	case ended(s.decision):
		return []string{c.name(token) + ": No longer following: call expired."}, nil
	case s.truth == nil:
		return nil, fault.Value("MISSING_MARKET_TRUTH: %s", record.PyStr(token))
	case !record.Truthy(s.decision["action"]):
		return nil, fault.Value("MISSING_DECISION_ACTION: %s", record.PyStr(token))
	}
	s.outlook = record.Map(s.decision, "outlook")
	market, err := s.market()
	if err != nil {
		return nil, err
	}
	context, err := s.marketContext()
	if err != nil {
		return nil, err
	}
	title := c.name(token) + " (" + available(beneficiary["role"], "role unavailable")
	if edge := beneficiary["edge_id"]; record.Truthy(edge) &&
		record.Equal(edge, record.Path(c.Event, "beneficiary_map", "least_repriced_edge")) {
		title += " · least-repriced"
	}
	return []string{
		"",
		"── " + title + ") ──",
		"",
		market,
		"",
		s.outlookText(),
		"",
		context,
		s.actionText(),
		"WHAT CHANGES THE ACTION:\n" + s.conditions(),
		"",
		"CONFIDENCE: " + available(s.outlook["confidence"], "confidence unavailable") + " — main unknown: " + mainUnknown(s),
	}, nil
}

func (s section) actionText() string {
	action := record.PyStr(s.decision["action"])
	text := "WHAT TO DO: " + strings.ReplaceAll(strings.ReplaceAll(action, "DONT_CHASE", "DON'T CHASE"), "_", " ")
	if record.Truthy(s.decision["tactical"]) && decision.IsPositive(action) {
		text += " (tactical)"
	}
	return text + " — Thesis " + available(s.decision["thesis_grade"], "grade unavailable") +
		" · Trade " + available(s.decision["trade_grade"], "grade unavailable")
}

func (s section) conditions() string {
	shorter := strings.NewReplacer(
		"two consecutive hourly windows", "two hourly windows",
		"Spot BUY with most volume buying", "Majority-volume spot BUY",
		"Spot SELL with most volume selling", "Majority-volume spot SELL",
	)
	describe := func(role string) string {
		for _, condition := range doc.Records(s.decision, "conditions") {
			if condition["role"] != role {
				continue
			}
			if text, ok := condition["human_text"]; ok {
				return shorter.Replace(record.PyStr(text))
			}
			break
		}
		return "n/a (condition unavailable)"
	}
	return "↑ " + describe("UPGRADE") + "\n↓ " + describe("DOWNGRADE")
}

func (s section) outlookText() string {
	horizon := "n/a (horizon unavailable)"
	names := map[any]string{"H1": "1h", "H4": "4h", "H12": "12h", "H24": "24h", "D3": "3d", "D7": "7d"}
	if name, ok := names[either(s.outlook["best_horizon"], "")]; ok {
		horizon = name
	}
	text := "OUTLOOK: " + available(s.outlook["direction"], "bias unavailable") + " · " +
		available(s.outlook["potential"], "potential unavailable") + " · best " + horizon
	scenarios, reasons := record.Map(s.outlook, "scenarios"), record.Map(s.outlook, "scenario_reasons")
	for _, name := range [...]string{"base", "upside", "failure"} {
		reason, ok := reasons[name]
		if !ok {
			reason = "scenario unavailable"
		}
		text += "\n• " + pytext.Capitalize(name) + ": " + available(scenarios[name], reason)
	}
	return text
}

func (s section) market() (string, error) {
	facts, err := s.facts()
	if err != nil {
		return "", err
	}
	priced, err := s.priced()
	if err != nil {
		return "", err
	}
	breadth, err := s.breadth()
	if err != nil {
		return "", err
	}
	text := "MARKET TRUTH: " + s.moveLabel() + "\n" + facts + priced + breadth
	alternatives := append(doc.List(record.Map(s.truth, "divergence"), "unresolved"), doc.List(s.truth, "alternatives")...)
	if len(alternatives) > 0 {
		text += "\nUnresolved: " + joinValues(alternatives, ", ")
	}
	return text + s.excluded(), nil
}

func joinValues(values []any, separator string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, record.PyStr(value))
	}
	return strings.Join(parts, separator)
}

func (s section) moveLabel() string {
	move := either(s.truth["move_class"], "UNKNOWN")
	state := record.Path(s.truth, "divergence", "state")
	if move == "PASSIVE_SPOT_ABSORPTION" && state != "ABSORPTION_CONFIRMED" && state != "CONFIRMED" &&
		!doc.Is(s.truth["absorption_confirmed"], true) {
		return "Possible passive spot absorption — unconfirmed"
	}
	return strings.ReplaceAll(move, "_", " ")
}

func (s section) facts() (string, error) {
	facts := record.List(s.truth, "decisive_facts")
	var lines []string
	for _, fact := range facts[:min(shownFacts, len(facts))] {
		text := record.PyStr(fact)
		if row := doc.Map(fact); row != nil {
			var err error
			if text, err = s.fact(row); err != nil {
				return "", err
			}
		}
		lines = append(lines, "• "+text)
	}
	return joined(lines, "\n", "Market data incomplete."), nil
}

func (s section) fact(row record.Record) (string, error) {
	reason, ok := row["reason"]
	if !ok {
		reason = "NOT_AVAILABLE"
	}
	measured := available(row["value"], reason) + " "
	switch unit := row["unit"]; unit {
	case "DECIMAL_RETURN", "DECIMAL_FRACTION", "RATE":
		var err error
		if measured, err = percent(row["value"]); err != nil {
			return "", err
		}
	case "NATIVE_TOKEN":
		measured += tokenUnit(s.token)
	default:
		measured += available(unit, "NOT_AVAILABLE")
	}
	window := "n/a (window unavailable)"
	if record.Truthy(row["window"]) {
		window = windowName(row["window"])
	}
	metric := either(row["metric"], "")
	if metric == "spot.cvd" {
		metric = "spot net flow"
	}
	return window + ": " + strings.ReplaceAll(metric, "_", " ") + " " + measured, nil
}

func (s section) priced() (string, error) {
	relative := record.Map(s.truth, "relative")
	event := doc.MapAt(relative, "windows", "EVENT")
	if relative["repricing_band"] == nil && event["r_raw"] == nil && event["r_btc_adj"] == nil {
		return "", nil
	}
	raw, err := percent(event["r_raw"])
	if err != nil {
		return "", err
	}
	net := " (BTC is the benchmark)"
	if event["r_btc_adj_reason"] != "NOT_APPLICABLE_BENCHMARK" {
		adjusted, err := percent(event["r_btc_adj"])
		if err != nil {
			return "", err
		}
		net = "; " + adjusted + " net BTC"
	}
	return "\nPriced: " + available(relative["repricing_band"], "NOT_AVAILABLE") + " · EVENT " + raw + " raw" + net, nil
}

func (s section) excluded() string {
	spot := record.Map(record.Map(s.truth, "spot"), decision.PrimaryWindow(s.truth))
	var reasons []string
	venues := map[string][]string{}
	for _, entry := range doc.Records(record.Map(spot, "coverage"), "excluded") {
		reason := exclusionReason(entry)
		if venues[reason] == nil {
			reasons = append(reasons, reason)
		}
		venues[reason] = append(venues[reason], record.PyStr(entry["venue"]))
	}
	if reasons == nil {
		return ""
	}
	for i, reason := range reasons {
		reasons[i] = strings.Join(venues[reason], ", ") + " — " + reason
	}
	return "\nExcluded: " + strings.Join(reasons, "; ")
}

func exclusionReason(excluded record.Record) string {
	var parts []string
	add := func(value any) {
		if record.Truthy(value) {
			parts = append(parts, words(value))
		}
	}
	add(excluded["detail"])
	if reason, ok := excluded["source_reasons"].(string); ok {
		add(reason)
	}
	for _, reason := range record.List(excluded, "source_reasons") {
		add(reason)
	}
	if missing := record.List(excluded, "missing_metrics"); len(missing) > 0 {
		add("missing " + joinValues(missing, ", "))
	}
	if len(parts) > 0 {
		return strings.Join(parts, "; ")
	}
	if excluded["reason"] == "INCOMPLETE" {
		return "coverage incomplete; specific cause unavailable"
	}
	return either(excluded["reason"], "specific cause unavailable")
}
