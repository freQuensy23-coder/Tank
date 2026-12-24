package card

import (
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/richmsg"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
)

type Cards struct{}

var _ contracts.Cards = (*Cards)(nil)

func New() *Cards { return &Cards{} }

func (*Cards) RichMessage(text string, assessment record.Record) (record.Object, error) {
	return richmsg.Card(text, assessment)
}

func (*Cards) LegacyHTML(text string) string { return tgformat.CardHTML(text) }

func (*Cards) RichText(value any) string { return richmsg.Text(value) }

func (*Cards) ScoreSummary(assessment record.Record) string { return richmsg.ScoreSummary(assessment) }
