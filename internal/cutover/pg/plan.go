package pg

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Finding struct {
	Table  string `json:"table"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type Chats struct {
	Alerts string
	Ops    string
	Names  map[string]int64
}

type Deps struct {
	Store    *store.Store
	Sources  record.Record
	Chats    Chats
	Imported map[string]bool
	Now      time.Time
	Build    string
	Log      *slog.Logger
}

type Converter struct {
	Deps
	after func(step string) error
}

func New(d Deps) (*Converter, error) {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &Converter{Deps: d}, nil
}

type plannedItem struct {
	row     rows.Item
	content record.Record
	fetched bool
}

type plannedAnalysis struct {
	row      rows.Analysis
	decision string
}

type plannedCard struct {
	row      rows.Card
	key      string
	alertID  string
	resolved string
}

type plannedSheet struct {
	row        rows.Sheet
	proposalID string
	caption    string
}

type plannedInput struct {
	row      rows.Message
	question string
	payload  any
}

type plannedMessage struct {
	row   rows.TelegramMessage
	key   string
	owner string
	part  *answerPart
}

type plan struct {
	Deps
	old *archive

	events    []rows.Event
	sessions  []rows.Session
	items     []plannedItem
	readings  []rows.Reading
	analyses  []plannedAnalysis
	cards     []plannedCard
	calls     []rows.Call
	watches   []rows.Watch
	sheets    []plannedSheet
	messages  []plannedMessage
	inputs    []plannedInput
	targets   []rows.Target
	supply    []rows.SupplyObs
	feeds     []rows.Feed
	refused   []Finding
	left      []Finding
	leftCount map[Finding]int

	eventAt    map[string]int
	sessionAt  map[string]int
	itemAt     map[string]int
	readingAt  map[string]int
	cardAt     map[string]int
	openFor    map[string]string
	replaced   map[string]string
	claimOf    map[string]string
	told       map[string]bool
	readers    map[string]lastRead
	said       map[string]bool
	places     map[string]string
	redraws    map[string]bool
	askedChats map[string]bool
	toAgent    []record.Record
	alertsChat int64
	opsChat    int64
}

func (p *plan) refuse(table, id, reason string) {
	p.refused = append(p.refused, Finding{Table: table, ID: id, Reason: reason})
}

func (p *plan) leave(table, id, reason string) {
	p.left = append(p.left, Finding{Table: table, ID: id, Reason: reason})
}

func (p *plan) leaveMany(table, reason string) {
	p.leftCount[Finding{Table: table, Reason: reason}]++
}

func (c *Converter) plan(ctx context.Context, q store.Querier) (*plan, error) {
	old, err := readArchive(ctx, q, c.Now)
	if err != nil {
		return nil, err
	}
	return newPlan(c.Deps, old)
}

func newPlan(d Deps, old *archive) (*plan, error) {
	p := &plan{
		Deps: d, old: old, leftCount: map[Finding]int{}, eventAt: map[string]int{}, sessionAt: map[string]int{},
		itemAt: map[string]int{}, readingAt: map[string]int{}, cardAt: map[string]int{}, openFor: map[string]string{},
		replaced: map[string]string{}, claimOf: map[string]string{}, told: map[string]bool{}, said: map[string]bool{},
		places: map[string]string{}, redraws: map[string]bool{}, askedChats: map[string]bool{},
	}
	p.planChats()
	steps := []func() error{
		p.planItems, p.planPendingEntries, p.planReadings, p.planEvents, p.planWatches, p.planCards, p.planCalls,
		p.planBeneficiaries, p.planAnalyses, p.planSessions, p.planMilestones, p.planReviews, p.planInputs, p.settleItems,
		p.planSheets, p.planTelegram, p.planCapture, p.planSupply, p.planFeeds,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, err
		}
	}
	p.finish()
	return p, nil
}

func (p *plan) event(id string) *rows.Event {
	at, ok := p.eventAt[id]
	if !ok {
		return nil
	}
	return &p.events[at]
}

func (p *plan) session(id string) *rows.Session {
	at, ok := p.sessionAt[id]
	if !ok {
		return nil
	}
	return &p.sessions[at]
}

func (p *plan) item(id string) *plannedItem {
	at, ok := p.itemAt[id]
	if !ok {
		return nil
	}
	return &p.items[at]
}

func (p *plan) survivor(id string) *rows.Event {
	seen := map[string]bool{}
	for event := p.event(id); event != nil; event = p.event(*event.MergedInto) {
		if event.MergedInto == nil {
			return event
		}
		if seen[event.EventID] {
			return nil
		}
		seen[event.EventID] = true
	}
	return nil
}

func (p *plan) finish() {
	for finding, count := range p.leftCount {
		p.left = append(p.left, Finding{Table: finding.Table, ID: strconv.Itoa(count) + " rows", Reason: finding.Reason})
	}
	depths := make(map[string]int, len(p.events))
	for _, event := range p.events {
		depths[event.EventID] = p.mergeDepth(event)
	}
	slices.SortStableFunc(p.events, func(a, b rows.Event) int { return depths[a.EventID] - depths[b.EventID] })
	for i, event := range p.events {
		p.eventAt[event.EventID] = i
	}
	slices.SortStableFunc(p.inputs, func(a, b plannedInput) int {
		return cmp.Or(a.row.CreatedAt.Compare(b.row.CreatedAt), strings.Compare(a.row.SessionID, b.row.SessionID),
			strings.Compare(*a.row.DedupKey, *b.row.DedupKey))
	})
	compare := func(a, b Finding) int {
		return cmp.Or(strings.Compare(a.Table, b.Table), strings.Compare(a.ID, b.ID), strings.Compare(a.Reason, b.Reason))
	}
	slices.SortFunc(p.refused, compare)
	slices.SortFunc(p.left, compare)
}

func (p *plan) mergeDepth(event rows.Event) int {
	depth := 0
	for next := &event; next.MergedInto != nil && depth <= len(p.events); depth++ {
		if next = p.event(*next.MergedInto); next == nil {
			return depth
		}
	}
	return depth
}

func boolRank(value bool) int {
	if value {
		return 1
	}
	return 0
}
