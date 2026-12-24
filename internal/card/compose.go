package card

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/decision/doc"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/richmsg"
)

const (
	preliminary = "PRELIMINARY"
	partial     = "PARTIAL"
	shownTokens = 3
)

type composer struct {
	contracts.CardInput
	labels record.Record
	claims []record.Record
}

func (*Cards) Compose(in contracts.CardInput) (string, error) {
	claims := doc.Records(in.Event, "claims")
	if _, ok := in.Event["claims"]; !ok {
		claims = doc.Records(in.Assessment, "claims")
	}
	c := &composer{CardInput: in, labels: record.Map(in.Event, "token_labels"), claims: claims}
	lines, err := c.header()
	if err != nil {
		return "", err
	}
	if in.Kind == partial || in.Kind == preliminary {
		lines = append(lines, "Market analysis pending — token actions and outlook unavailable.")
		return strings.Join(lines, "\n"), nil
	}
	lines = append(lines, c.who()...)
	for _, beneficiary := range c.shown() {
		block, err := c.token(beneficiary)
		if err != nil {
			return "", err
		}
		lines = append(lines, block...)
	}
	return strings.Join(lines, "\n"), nil
}

func (c *composer) name(token any) string { return tokenName(token, c.labels) }

func (c *composer) shown() []record.Record {
	return c.Beneficiaries[:min(shownTokens, len(c.Beneficiaries))]
}

func (c *composer) dataClass() string {
	rank := map[any]int{"MEDIUM": 1, "HIGH": 2}
	var lowest any
	for _, truth := range c.MarketTruths {
		level := record.Path(truth, "data_confidence", "class")
		if !record.Truthy(level) {
			lowest = nil
			break
		}
		if lowest == nil || rank[level] < rank[lowest] {
			lowest = level
		}
	}
	if lowest == nil {
		return "n/a (market data unavailable)"
	}
	return record.PyStr(lowest)
}

func (c *composer) header() ([]string, error) {
	event, assessment := c.Event, c.Assessment
	verified, unverified := c.claimTexts()
	public, err := clockText(event, "public_at", true)
	if err != nil {
		return nil, err
	}
	known, err := clockText(event, "known_to_us_at", false)
	if err != nil {
		return nil, err
	}
	verdict := any(c.Verdict)
	if c.Verdict == "" {
		verdict = event["statement"]
	}
	certainty, ok := assessment["certainty"]
	if !ok {
		certainty = event["certainty"]
	}
	stage := available(doc.First(event, "event_state", "state"), "NOT_AVAILABLE")
	if !doc.Is(doc.First(event, "state_verified", "verified"), true) {
		stage = "unverified " + stage
	}
	title := strings.ReplaceAll(available(class(assessment), "class unavailable"), "STRUCTURAL_SHOCK", "STRUCTURAL SHOCK") +
		" — " + available(verdict, "neutral event statement unavailable")
	if c.Kind == preliminary {
		prefix := "PRELIMINARY · "
		if event["lifecycle"] == "INVALIDATED" {
			prefix += "DENIED · "
		}
		title = prefix + title
	}
	lines := []string{title}
	if c.What != "" {
		lines = append(lines, "WHAT: "+c.What)
	}
	why, err := c.why()
	if err != nil {
		return nil, err
	}
	lines = append(
		lines,
		richmsg.ScoreSummary(assessment),
		"Stage: "+stage+" · Certainty: "+available(certainty, "NOT_AVAILABLE")+" · Data "+c.dataClass(),
		"Fresh: "+available(event["freshness"], "NOT_AVAILABLE")+" · public "+public+" · known "+known,
		"",
		"VERIFIED: "+joined(verified, "; ", "n/a (no verified claims)"),
		"NOT VERIFIED: "+joined(unverified, "; ", "none recorded"),
		"",
		"WHY IT MATTERS",
	)
	return append(lines, why...), nil
}

func joined(parts []string, separator, empty string) string {
	if len(parts) == 0 {
		return empty
	}
	return strings.Join(parts, separator)
}

func (c *composer) claimTexts() (verified, unverified []string) {
	for _, claim := range currentClaims(c.claims) {
		var words []string
		for _, key := range [...]string{"subject", "predicate", "object"} {
			word := ""
			if value, ok := claim[key]; ok {
				word = record.PyStr(value)
			}
			words = append(words, word)
		}
		statement := either(strip(strings.Join(words, " ")), "n/a (claim statement unavailable)")
		if record.Truthy(claim["verified"]) {
			verified = append(verified, statement+" ["+joined(c.sources(claim), ", ", "source in evidence bundle")+"]")
		} else {
			unverified = append(unverified,
				statement+" — "+either(claim["verification_missing"], "n/a (verification gap not supplied)"))
		}
	}
	if c.Kind == preliminary && c.Unconfirmed != "" {
		unverified = append(unverified, c.Unconfirmed)
	}
	return verified, unverified
}

func (c *composer) sources(claim record.Record) []string {
	labels := record.Map(c.Event, "evidence_labels")
	var sources []string
	for _, entry := range doc.Records(claim, "evidence") {
		label := hostname(record.Str(entry, "url"))
		if label == "" {
			label = record.Str(labels, record.Str(entry, "item_id"))
		}
		if label != "" && !slices.Contains(sources, label) {
			sources = append(sources, label)
		}
	}
	return sources
}

func (c *composer) why() ([]string, error) {
	reason := func(index int, label, missing string) string {
		if index >= len(c.Why) {
			return missing
		}
		return whyContent(c.Why[index], label)
	}
	var captures []string
	for _, beneficiary := range c.shown() {
		capture, err := c.captureText(beneficiary)
		if err != nil {
			return nil, err
		}
		captures = append(captures, capture)
	}
	capture := joined(captures, "; ", "UNKNOWN — n/a (token mechanism unavailable)")
	if len(c.Why) > 2 {
		capture += " — " + whyContent(c.Why[2], "Token capture")
	}
	if record.Truthy(c.Event["call_expired"]) {
		capture += " · No longer following: call expired."
	}
	return []string{
		"• What changed: " + reason(0, "What changed", "n/a (change description unavailable)"),
		"• Economic effect: " + reason(1, "Economic effect", "not estimable"),
		"• Token capture: " + capture,
	}, nil
}

func (c *composer) captureText(beneficiary record.Record) (string, error) {
	capture, mechanism := "UNKNOWN", "mechanism unknown"
	if hasAny(beneficiary, "capture_class", "capture") {
		capture = record.PyStr(doc.First(beneficiary, "capture_class", "capture"))
	}
	if chain, ok := beneficiary["causal_chain"]; ok {
		mechanism = record.PyStr(chain)
	}
	token := beneficiary["token_id"]
	text := c.name(token) + " " + strings.ReplaceAll(capture, "_", "-") + " — " + mechanism
	truth := byToken(c.MarketTruths, token)
	if !hasRevenue(truth) {
		return text, nil
	}
	revenue, err := holdersRevenue(truth)
	return text + " · " + revenue, err
}
