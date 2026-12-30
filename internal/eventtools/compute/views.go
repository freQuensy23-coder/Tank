package compute

import (
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func TruthView(a rows.Analysis) record.Record {
	view := record.CloneRecord(a.Truth)
	if view == nil {
		view = record.Record{}
	}
	if view["cutoff"] == nil {
		view["cutoff"] = timeprec.ISO(a.Cutoff)
	}
	view["mta_id"], view["event_id"], view["token_id"] = a.AnalysisID, a.EventID, a.TokenID
	return view
}
