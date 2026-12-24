package render

import (
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/condition"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

func counted(n int64, noun string) string {
	text := strconv.FormatInt(n, 10) + " " + noun
	if n != 1 {
		text += "s"
	}
	return text
}

func CanonicalText(f Fact) (string, error) {
	label, err := coverageText(f.Coverage)
	if err != nil {
		return "", err
	}
	return f.Text + " [" + f.Window + "; " + f.Unit + "; " + label + "]", nil
}

func coverageText(v any) (string, error) {
	document, err := Plain(v)
	if err != nil {
		return "", err
	}
	coverage, _ := document.(record.Record)
	has := func(name string) bool {
		_, present := coverage[name]
		return present
	}
	whole := func(name string) int64 {
		n, _ := record.Int(coverage, name)
		return n
	}
	switch {
	case has("n_complete"):
		label := counted(whole("n_complete"), "complete spot venue")
		if share, known := record.Float(coverage, "covered_share_est"); known {
			label += ", " + ratioText(share, ".1%") + " estimated volume coverage"
		}
		return label, nil
	case has("venues"):
		return counted(int64(len(record.List(coverage, "venues"))), "covered venue"), nil
	case has("hit_side"):
		side := record.Str(coverage, "hit_side")
		if side == "" {
			side = "unknown side"
		}
		if coverage["depth_usd"] == nil {
			return side + " depth unknown", nil
		}
		usd, err := num.FromAny(coverage["depth_usd"])
		return side + " depth " + ratioText(num.Float(usd), ",.0f") + " USD", err
	case has("complete_balances"):
		return counted(whole("complete_balances"), "complete balance") + ", " +
			strconv.FormatInt(whole("comparable_balances"), 10) + " comparable", nil
	case coverage["validated"] == true:
		return "independent public REST confirmation", nil
	}
	if complete, listed := completeReferences(coverage); listed {
		return counted(complete, "complete trailing-24h reference venue"), nil
	}
	if has("classified_flows") {
		return counted(whole("classified_flows"), "classified flow"), nil
	}
	return "coverage unavailable", nil
}

func completeReferences(coverage record.Record) (complete int64, listed bool) {
	for _, value := range coverage {
		reference, _ := value.(record.Record)
		state, known := reference["complete"]
		if !known {
			return 0, false
		}
		if state == true {
			complete++
		}
	}
	return complete, len(coverage) > 0
}

func Plain(v any) (any, error) {
	document, err := model.Document(v)
	if err != nil {
		return nil, err
	}
	if document, err = record.Jsonable(document); err != nil {
		return nil, err
	}
	return condition.Records(document), nil
}
