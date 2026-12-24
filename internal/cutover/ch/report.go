package ch

import (
	"cmp"
	"slices"
)

type Report struct {
	Database     string   `json:"database"`
	Archive      string   `json:"archive"`
	Renamed      []string `json:"renamed"`
	Months       []Month  `json:"months"`
	Sums         []Sum    `json:"sums"`
	NotConverted []Flaw   `json:"not_converted"`
	Seconds      float64  `json:"seconds"`
}

type Month struct {
	Table     string `json:"table"`
	Target    string `json:"target"`
	Month     string `json:"month"`
	Old       uint64 `json:"old_rows"`
	Converted uint64 `json:"converted_rows"`
	New       uint64 `json:"new_rows"`
}

type Sum struct {
	Target string  `json:"target"`
	Month  string  `json:"month"`
	Series string  `json:"series"`
	Column string  `json:"column"`
	Old    float64 `json:"old"`
	New    float64 `json:"new"`
}

type Flaw struct {
	Table      string `json:"table"`
	Column     string `json:"column"`
	Reason     string `json:"reason"`
	Effect     string `json:"effect"`
	Instrument string `json:"instrument_id"`
	Rows       uint64 `json:"rows"`
	First      string `json:"first"`
	Last       string `json:"last"`
	Example    string `json:"example"`
}

func (r *Report) month(table, target, month string) *Month {
	at := slices.IndexFunc(r.Months, func(m Month) bool { return m.Table == table && m.Month == month })
	if at < 0 {
		at = len(r.Months)
		r.Months = append(r.Months, Month{Table: table, Target: target, Month: month})
	}
	return &r.Months[at]
}

func (r *Report) sum(add Sum) {
	at := slices.IndexFunc(r.Sums, func(s Sum) bool {
		return s.Target == add.Target && s.Month == add.Month && s.Series == add.Series && s.Column == add.Column
	})
	if at < 0 {
		r.Sums = append(r.Sums, add)
		return
	}
	r.Sums[at].Old += add.Old
	r.Sums[at].New += add.New
}

func (r *Report) flaw(add Flaw) {
	at := slices.IndexFunc(r.NotConverted, func(f Flaw) bool {
		return f.Table == add.Table && f.Column == add.Column && f.Reason == add.Reason && f.Effect == add.Effect && f.Instrument == add.Instrument
	})
	if at < 0 {
		r.NotConverted = append(r.NotConverted, add)
		return
	}
	stored := &r.NotConverted[at]
	stored.Rows += add.Rows
	if add.First < stored.First {
		stored.First, stored.Example = add.First, add.Example
	}
	stored.Last = max(stored.Last, add.Last)
}

func (r *Report) arrange() {
	slices.SortStableFunc(r.NotConverted, func(a, b Flaw) int {
		return cmp.Or(cmp.Compare(a.Table, b.Table), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Reason, b.Reason),
			cmp.Compare(a.Effect, b.Effect), cmp.Compare(a.Instrument, b.Instrument))
	})
}
