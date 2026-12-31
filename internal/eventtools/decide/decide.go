package decide

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const send = "SEND"

type IDs interface {
	NewID(prefix string) string
}

type Deps struct {
	Store     *store.Store
	Clock     clock.Clock
	IDs       IDs
	Outbox    contracts.Outbox
	Sessions  contracts.Sessions
	OpsCards  contracts.OpsCards
	Notices   contracts.Notices
	AlertChat int64
	Build     string
}

type Set struct {
	Deps
}

var _ contracts.ToolSet = (*Set)(nil)

func New(d Deps) (*Set, error) {
	if d.Clock == nil || d.IDs == nil || d.Outbox == nil || d.Sessions == nil || d.OpsCards == nil || d.Notices == nil {
		return nil, errors.New("decide: every dependency is required")
	}
	return &Set{Deps: d}, nil
}

func (s *Set) Tools() []contracts.Tool {
	return []contracts.Tool{{Name: "decide", Lock: contracts.LockPair, Handle: s.decide}}
}

func (s *Set) decide(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	known, err := eventsdb.DecisionOn(ctx, tx, call.SessionID, call.NewsKey)
	if err != nil {
		return nil, err
	}
	if known != nil {
		return notAgain(call, "A decision about this news is already recorded")
	}
	if err := check(call, args); err != nil {
		return nil, err
	}
	if call.ItemID != "" {
		item, err := newsdb.Get(ctx, tx, call.ItemID)
		if err != nil {
			return nil, err
		}
		if item == nil {
			return nil, fault.Key(call.ItemID)
		}
		if item.EventID == nil || *item.EventID != call.EventID {
			return notAgain(call, "This article was already handed to another story")
		}
		if target := record.Str(args, "same_story_as"); target != "" {
			return s.handOver(ctx, tx, *item, target)
		}
	}
	return s.record(ctx, tx, call, args)
}

func notAgain(call contracts.ToolCall, text string) (any, error) {
	if !contracts.News(call.Trigger) {
		return nil, &contracts.Refusal{Reason: text}
	}
	return contracts.Ended{Value: record.Record{"recorded": false, "error": text}}, nil
}

func check(call contracts.ToolCall, args record.Record) error {
	text, address := record.Str(args, "text"), record.Str(args, "source_url")
	sent, target := record.Str(args, "decision") == send, record.Str(args, "same_story_as")
	refused := ""
	switch {
	case target != "" && sent:
		refused = "same_story_as goes only with DO_NOT_SEND"
	case target != "" && (call.ItemID == "" || !contracts.News(call.Trigger)):
		refused = "Only an article can be handed to another story"
	case !sent && !contracts.News(call.Trigger):
		refused = "This turn answers a reader. Use decide here only to send a message"
	case !sent && (text != "" || address != ""):
		refused = "DO_NOT_SEND takes no text and no source_url; put what the operators should know into reason"
	case !sent:
	case text == "" || address == "":
		refused = "SEND needs text and source_url"
	case strings.TrimSpace(store.CleanText(text)) == "":
		refused = "text is empty"
	case !complete(address):
		refused = "source_url must be a complete web address"
	}
	if refused == "" {
		return nil
	}
	return &contracts.Refusal{Reason: refused}
}

func complete(address string) bool {
	target, err := url.Parse(address)
	return err == nil && (target.Scheme == "http" || target.Scheme == "https") && target.Hostname() != ""
}

func (s *Set) record(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record,
) (any, error) {
	session, err := agentdb.Session(ctx, tx, call.SessionID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, fault.Key(call.SessionID)
	}
	decision := rows.Decision{
		DecisionID: s.IDs.NewID(rows.PrefixDecision), EventID: call.EventID, SessionID: call.SessionID,
		NewsKey: call.NewsKey, ItemID: optional(call.ItemID), MilestoneID: optional(call.MilestoneID),
		Send: record.Str(args, "decision") == send, Text: optional(record.Str(args, "text")),
		SourceURL: optional(record.Str(args, "source_url")), Reason: record.Str(args, "reason"),
		Model: session.Model, PromptVersion: session.PromptVersion, Build: s.Build, CreatedAt: s.Clock.Now(),
	}
	if err := eventsdb.AddDecision(ctx, tx, decision); err != nil {
		return nil, err
	}
	statement := record.Str(args, "statement")
	var tokens []string
	if args["token_ids"] != nil {
		tokens = append([]string{}, record.Strings(args, "token_ids")...)
	}
	if err := eventsdb.Describe(ctx, tx, call.EventID, statement, tokens); err != nil {
		return nil, err
	}
	alert := "NONE"
	if decision.Send {
		alert = "QUEUED"
		if err := s.alert(ctx, tx, decision); err != nil {
			return nil, err
		}
	}
	value := record.Record{"recorded": true, "alert": alert}
	if !contracts.News(call.Trigger) {
		return value, nil
	}
	return contracts.Ended{Value: value}, s.finish(ctx, tx, decision, statement)
}

func (s *Set) alert(ctx context.Context, tx store.Tx, decision rows.Decision) error {
	_, _, err := s.Outbox.Enqueue(ctx, tx, contracts.OutMessage{
		Kind: rows.TelegramAlert, Key: rows.TelegramKeyAlert(decision.DecisionID), ChatID: s.AlertChat,
		EventID: decision.EventID, SessionID: decision.SessionID, DecisionID: decision.DecisionID,
	})
	if err == nil {
		tx.AfterCommit(func(context.Context) { s.Outbox.Wake() })
	}
	return err
}

func (s *Set) finish(ctx context.Context, tx store.Tx, decision rows.Decision, statement string) error {
	if decision.ItemID != nil {
		if _, err := newsdb.Finish(ctx, tx, *decision.ItemID, rows.ItemDone, ""); err != nil {
			return err
		}
		return s.OpsCards.Items(ctx, tx, *decision.ItemID)
	}
	if decision.MilestoneID == nil {
		return nil
	}
	name, err := milestoneName(ctx, tx, decision.EventID, *decision.MilestoneID)
	if err != nil {
		return err
	}
	return s.Notices.DateDecided(ctx, tx, decision, statement, name)
}

func milestoneName(ctx context.Context, q store.Querier, eventID, milestoneID string) (string, error) {
	story, err := eventsdb.Load(ctx, q, eventID)
	if err != nil {
		return "", err
	}
	for _, milestone := range story.Milestones {
		if milestone.MilestoneID == milestoneID {
			return milestone.Text, nil
		}
	}
	return "", fault.Key(milestoneID)
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
