package decision

import (
	"errors"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Deps struct {
	Generation *config.Generation
	IDs        clock.IDGen
}

type Engine struct{ deps Deps }

var _ contracts.DecisionEngine = (*Engine)(nil)

func New(d Deps) (*Engine, error) {
	if d.Generation == nil || d.IDs == nil {
		return nil, errors.New("decision: the configuration generation and the id generator are required")
	}
	return &Engine{deps: d}, nil
}

func IsPositive(action string) bool {
	return slices.Contains([]string{"START", "WATCH_TO_START", "ADD", "HOLD"}, action)
}

func (*Engine) IsPositive(action string) bool { return IsPositive(action) }

func enum(value any, fallback string) string {
	if !record.Truthy(value) {
		value = fallback
	}
	return strings.NewReplacer(" ", "_", "-", "_").Replace(pytext.Upper(record.PyStr(value)))
}

func (e *Engine) Evaluate(in contracts.DecisionInput) (record.Record, error) {
	r, err := read(in)
	if err != nil {
		return nil, err
	}
	thesis := r.thesisGrade()
	rawTrade := r.tradeGrade()
	trade := rawTrade
	if r.context == "HEADWIND" || r.context == "STRESS" {
		if !r.resilient {
			trade = map[string]string{"A": "B", "B": "C", "C": "D", "D": "D"}[rawTrade]
		}
	}
	bias, potential := r.bias(), r.potential()
	horizon, horizonReason := r.horizon()
	action, rule := r.action(thesis, trade, bias, potential)
	watches, err := e.conditions(r, action, rule)
	if err != nil {
		return nil, err
	}
	cutoff, err := timeprec.Propagate(in.MarketTruth, "cutoff",
		timeprec.PropagateOptions{MissingReason: "LEGACY_CUTOFF_PRECISION_UNAVAILABLE"})
	if err != nil {
		return nil, err
	}
	tokenID, ok := in.Beneficiary["token_id"]
	if !ok {
		tokenID = in.MarketTruth["token_id"]
	}
	reasons := []any{"TRADE_BASE_" + rawTrade}
	if trade != rawTrade {
		reasons = append(reasons, "CONTEXT_"+r.context)
	}
	confidence, limiting := r.confidence()
	scenarios, scenarioReasons := r.scenarios(bias)
	out := cutoff.Fields("cutoff")
	for key, value := range (record.Record{
		"dec_id":              e.deps.IDs.NewID("DEC"),
		"event_id":            in.Event["event_id"],
		"token_id":            tokenID,
		"thesis_grade":        thesis,
		"thesis_rule":         thesis,
		"trade_grade":         trade,
		"trade_rule":          rawTrade,
		"trade_reasons":       reasons,
		"action":              action,
		"action_rule":         rule,
		"tactical":            thesis == "C" && IsPositive(action),
		"investigate":         r.move == "UNKNOWN" || r.move == "REAL_MARKET_FRAGMENTATION",
		"confidence_limiting": limiting,
		"conditions":          watches,
		"outlook": record.Record{
			"direction":           bias,
			"direction_rule":      bias,
			"potential":           potential,
			"potential_rule":      potential,
			"best_horizon":        horizon,
			"horizon_reason":      horizonReason,
			"confidence":          confidence,
			"caps":                record.Record{"data": r.data, "event": r.certainty, "market_truth": r.classConfidence},
			"confidence_limiting": record.CloneRecord(limiting),
			"tactical":            thesis == "C" && bias == "BULLISH",
			"scenarios":           scenarios,
			"scenario_reasons":    scenarioReasons,
		},
		"thresholds_version": e.thresholdsVersion(),
		"config_version":     e.deps.Generation.ConfigVersion(),
		"code_version":       e.deps.Generation.CodeVersion(),
		"provenance":         record.Record{"ems_id": in.Assessment["ems_id"], "mta_id": in.MarketTruth["mta_id"]},
	}) {
		out[key] = value
	}
	return out, nil
}

func (e *Engine) thresholdsVersion() any {
	if version, ok := e.deps.Generation.Thresholds()["version"]; ok {
		return version
	}
	return "unversioned"
}
