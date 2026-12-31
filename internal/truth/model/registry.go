package model

import (
	"cmp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type Peer struct{ TokenID, InstrumentID string }

type Registry struct {
	TokenID     string
	Symbol      string
	Sector      string
	Candidates  []string
	BTC, ETH    string
	SectorPeers []Peer
	DefiPeers   []Peer
	Benchmark   bool
}

func DefiSectors() []string {
	return []string{"DEX_EXECUTION", "LENDING_CREDIT", "PERP_DEX", "RWA", "INTEROPERABILITY", "SYNTHETIC_DOLLAR"}
}

func lastPart(tokenID string) string {
	return pytext.Upper(tokenID[strings.LastIndex(tokenID, ":")+1:])
}

func NewRegistry(s Snapshot) Registry {
	symbols, owners, spot := map[string]string{}, map[string]string{}, map[string]bool{}
	for _, t := range s.Tokens {
		if t.TokenID != "" && t.Symbol != "" {
			symbols[t.TokenID] = pytext.Upper(t.Symbol)
		}
	}
	for _, i := range s.Instruments {
		if i.TokenID == "" {
			continue
		}
		owners[i.InstrumentID] = i.TokenID
		if i.IsSpot() {
			spot[i.InstrumentID] = true
		}
	}
	name := func(tokenID, symbol string) {
		if _, known := symbols[tokenID]; !known {
			symbols[tokenID] = symbol
		}
	}
	for _, i := range s.Instruments {
		if i.TokenID != "" && i.BaseSymbol != "" {
			name(i.TokenID, i.BaseSymbol)
		}
	}
	name(s.TokenID, lastPart(s.TokenID))
	for _, tokenID := range owners {
		name(tokenID, lastPart(tokenID))
	}
	chosen := func(belongs func(tokenID string) bool) string {
		var ids []string
		for id := range spot {
			if belongs(owners[id]) {
				ids = append(ids, id)
			}
		}
		return s.longest(ids)
	}
	ofSymbol := func(symbol string) string {
		return chosen(func(tokenID string) bool { return symbols[tokenID] == symbol })
	}
	benchSym := pytext.Upper(strings.TrimSpace(s.BenchmarkSymbol))
	if benchSym == "" {
		benchSym = "BTC"
	}
	isRawBench := benchSym == "RAW"
	benchInstr := ""
	if !isRawBench {
		benchInstr = ofSymbol(benchSym)
	}
	r := Registry{
		TokenID: s.TokenID, Symbol: symbols[s.TokenID], BTC: benchInstr, ETH: ofSymbol("ETH"),
		Benchmark: isRawBench || symbols[s.TokenID] == benchSym,
	}
	for id := range spot {
		if owners[id] == s.TokenID {
			r.Candidates = append(r.Candidates, id)
		}
	}
	if len(r.Candidates) == 0 {
		// Support futures-only instruments (e.g. commodity contracts like ice:BRENT with Market="FUTURES")
		// without changing crypto behavior for PERP_LINEAR-only snapshots.
		for _, i := range s.Instruments {
			if i.TokenID == s.TokenID && i.InstrumentID != "" && i.Market == "FUTURES" {
				r.Candidates = append(r.Candidates, i.InstrumentID)
			}
		}
	}
	slices.Sort(r.Candidates)
	members, sectors := s.sectors()
	peers := func(sector string) []Peer {
		var found []Peer
		for _, tokenID := range members[sector] {
			if tokenID != s.TokenID {
				found = append(found, Peer{tokenID, chosen(func(owner string) bool { return owner == tokenID })})
			}
		}
		return found
	}
	r.Sector = sectors[s.TokenID]
	if r.Sector != "" {
		r.SectorPeers = peers(r.Sector)
	}
	for _, sector := range DefiSectors() {
		r.DefiPeers = append(r.DefiPeers, peers(sector)...)
	}
	return r
}

func (s Snapshot) longest(ids []string) string {
	slices.Sort(ids)
	if len(ids) == 0 {
		return ""
	}
	if s.SeriesCounts == nil {
		return ids[0]
	}
	best := slices.MaxFunc(ids, func(a, b string) int { return cmp.Compare(s.SeriesCounts[a], s.SeriesCounts[b]) })
	if s.SeriesCounts[best] <= 0 {
		return ""
	}
	return best
}

func (s Snapshot) sectors() (members map[string][]string, sectors map[string]string) {
	members, sectors = map[string][]string{}, map[string]string{}
	for _, t := range s.Tokens {
		if t.TokenID != "" && t.Sector != "" {
			sectors[t.TokenID] = t.Sector
			members[t.Sector] = append(members[t.Sector], t.TokenID)
		}
	}
	for _, basket := range s.SectorBaskets {
		if basket.Sector == "" || basket.Weighting != "EQUAL" {
			continue
		}
		members[basket.Sector] = basket.Constituents
		for _, tokenID := range basket.Constituents {
			sectors[tokenID] = basket.Sector
		}
	}
	return members, sectors
}

func (r Registry) PeerInstruments() []string {
	ids := map[string]bool{}
	add := func(peers []Peer) {
		for _, peer := range peers {
			if peer.InstrumentID != "" {
				ids[peer.InstrumentID] = true
			}
		}
	}
	add(r.SectorPeers)
	if len(ids) < 2 {
		add(r.DefiPeers)
	}
	found := make([]string, 0, len(ids))
	for id := range ids {
		found = append(found, id)
	}
	slices.Sort(found)
	return found
}

func ReferenceChoice(references []ReferencePrice, candidates []string) string {
	best, most := "", 0.0
	for _, r := range references {
		if r.LastClose == nil || r.FlowVolumeNative == nil || !slices.Contains(candidates, r.InstrumentID) {
			continue
		}
		if best == "" || *r.FlowVolumeNative > most {
			best, most = r.InstrumentID, *r.FlowVolumeNative
		}
	}
	return best
}

type Trade struct {
	Price *Dec
	Raw   record.Record
}

func ParseTrade(raw *string, instrumentID string) (*Trade, error) {
	if raw == nil || *raw == "" {
		return nil, nil
	}
	row, err := record.DecodeRecord([]byte(*raw))
	if err != nil {
		return nil, err
	}
	row["instrument_id"] = instrumentID
	trade := &Trade{Raw: row}
	if row["price"] != nil {
		price, err := num.FromAny(row["price"])
		if err != nil {
			return nil, err
		}
		trade.Price = &price
	}
	return trade, nil
}

func EventRawReturn(reference *ReferencePrice) (*float64, error) {
	if reference == nil {
		return nil, nil
	}
	anchor, err := ParseTrade(reference.AnchorTrade, reference.InstrumentID)
	if err != nil {
		return nil, err
	}
	entry, err := ParseTrade(reference.EntryTrade, reference.InstrumentID)
	if err != nil {
		return nil, err
	}
	price := reference.LastClose
	if entry != nil {
		price = entry.Price
	}
	if anchor == nil || anchor.Price == nil || anchor.Price.IsZero() || price == nil || price.IsZero() {
		return nil, nil
	}
	quotient, err := num.Div(*price, *anchor.Price)
	if err != nil {
		return nil, err
	}
	return Ptr(num.Float(num.Sub(quotient, pydec.FromInt(1)))), nil
}

func OICandidates(instruments []Instrument, semantics []Semantic) []bool {
	flags, classes := make([]bool, len(instruments)), map[string]bool{}
	for n, i := range instruments {
		if i.Venue != "binance" && i.Venue != "okx" && i.Venue != "bybit" {
			continue
		}
		class, single := "", 0
		all := true
		for _, sem := range semantics {
			if sem.MetricFamily != "oi" || sem.InstrumentID != i.InstrumentID && (sem.InstrumentID != "" || sem.Venue != i.Venue) {
				continue
			}
			if single == 0 {
				class = sem.AggregationClass
			}
			single++
			all = all && sem.Sidedness == "SINGLE_SIDED"
		}
		if single > 0 && all {
			flags[n] = true
			classes[class] = true
		}
	}
	if len(classes) != 1 || classes[""] {
		clear(flags)
	}
	return flags
}
