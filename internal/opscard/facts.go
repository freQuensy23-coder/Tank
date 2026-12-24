package opscard

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Facts struct {
	ItemID, SourceID, SourceName string
	Title, Body, URL             string
	Quoted                       any
	Status                       rows.ItemStatus
	Outcome                      string
	Fetched                      bool
	Relevance                    *float64
	Bypassed                     bool
	ObservedAt                   time.Time
	Reading                      *Reading
	Session                      *Session
	Event                        *Event
	Card                         *Card
	LastSent                     *MessageRef
	Refusal                      *Refusal
}

type Reading struct {
	At           time.Time
	Corroborates bool
}

type Session struct {
	Reason             string
	Reminders          int
	Working            bool
	Accepted           bool
	ResultReminder     int
	AssessmentReminder int
}

type Event struct {
	EventID, Statement string
	Class              string
	AssessedAt         time.Time
	ClassReasons       []string
	Mapped             bool
	MappedAt           time.Time
	AnalysisSet        []string
	TruthTokens        []string
	DecidedTokens      []string
	AnalysedAt         time.Time
}

type Card struct {
	Version  int32
	At       time.Time
	Status   rows.TelegramStatus
	Attempts int
	Due      time.Time
	Error    string
	Sent     MessageRef
}

type MessageRef struct {
	ChatID, MessageID int64
}

type Refusal struct {
	Reason string
	At     time.Time
}

const (
	itemPrefix        = "item:"
	reminderPrefix    = "reminder:"
	missingAssessment = "ASSESSMENT"

	factsSQL = `WITH RECURSIVE item AS (
	SELECT i.item_id, i.source_id, i.title, i.body, i.url, i.meta, i.status, i.outcome, i.content_hash, i.relevance,
		i.scored_at, i.observed_at, i.session_id, r.reading_id, r.created_at AS read_at,
		coalesce(r.event_id, s.event_id, i.route->>'event_id') AS event_id,
		EXISTS (SELECT 1 FROM tank.event_items x WHERE x.item_id = i.item_id AND x.link = 'CORROBORATION') AS corroborates,
		s.status_reason, coalesce(s.reminders_sent, 0) AS reminders_sent,
		coalesce(s.turn_started_at, s.next_turn_at) IS NOT NULL AS turn_active
	FROM tank.items i
	LEFT JOIN tank.agent_sessions s ON s.session_id = i.session_id
	LEFT JOIN LATERAL (
		SELECT reading_id, event_id, created_at FROM tank.event_items WHERE item_id = i.item_id
		ORDER BY created_at DESC, reading_id COLLATE "C" DESC LIMIT 1) r ON true
	WHERE i.item_id = @item),
chain AS (
	SELECT e.event_id, e.merged_into FROM tank.events e JOIN item ON e.event_id = item.event_id
	UNION
	SELECT e.event_id, e.merged_into FROM tank.events e JOIN chain ON e.event_id = chain.merged_into)
SELECT item.source_id, item.title, item.body, item.url, item.meta, item.status, item.outcome,
	item.content_hash IS NOT NULL AS fetched, item.relevance, item.scored_at, item.observed_at, item.read_at,
	item.corroborates, item.session_id, item.status_reason, item.reminders_sent, item.turn_active,
	inputs.keys AS input_keys, inputs.taken AS input_taken, inputs.contents AS input_contents,
	e.event_id, e.statement, e.class, e.assessment, e.beneficiaries,
	a.truth_tokens, a.decided_tokens, a.analysed_at,
	c.version AS card_version, c.created_at AS card_at, c.status AS card_status, c.attempts AS card_attempts,
	c.next_attempt_at AS card_due, c.error AS card_error, c.chat_id AS card_chat, c.message_id AS card_message,
	p.chat_id AS sent_chat, p.message_id AS sent_message,
	b.contents AS publications, b.times AS publication_times
FROM item
LEFT JOIN LATERAL (
	SELECT array_agg(m.dedup_key ORDER BY m.id) AS keys, array_agg(m.seq IS NOT NULL ORDER BY m.id) AS taken,
		array_agg(m.content::text ORDER BY m.id) AS contents
	FROM tank.agent_messages m
	WHERE m.session_id = item.session_id AND m.kind = 'INPUT'
		AND (m.dedup_key = 'item:' || item.item_id OR starts_with(m.dedup_key, 'item:' || item.item_id || ':')
			OR starts_with(m.dedup_key, 'reminder:'))) inputs ON true
LEFT JOIN tank.events e ON e.event_id = (SELECT event_id FROM chain WHERE merged_into IS NULL)
LEFT JOIN LATERAL (
	SELECT array_agg(DISTINCT token_id) AS truth_tokens,
		array_agg(DISTINCT token_id) FILTER (WHERE decided_at IS NOT NULL) AS decided_tokens,
		greatest(max(created_at), max(decided_at)) AS analysed_at
	FROM tank.token_analyses WHERE event_id = e.event_id) a ON true
LEFT JOIN LATERAL (
	SELECT k.version, k.created_at, m.status, m.attempts, m.next_attempt_at, m.error, m.chat_id, m.message_id
	FROM tank.cards k
	LEFT JOIN tank.telegram_messages m ON m.dedup_key = 'card:' || k.event_id || ':' || k.version
	WHERE k.event_id = e.event_id ORDER BY k.version DESC LIMIT 1) c ON true
LEFT JOIN LATERAL (
	SELECT m.chat_id, m.message_id FROM tank.cards k
	JOIN tank.telegram_messages m ON m.dedup_key = 'card:' || k.event_id || ':' || k.version
	WHERE k.event_id = e.event_id AND m.status = 'SENT' ORDER BY m.sent_at DESC, m.id DESC LIMIT 1) p ON true
LEFT JOIN LATERAL (
	SELECT array_agg(m.content::text ORDER BY m.created_at DESC, m.id DESC) AS contents,
		array_agg(m.created_at ORDER BY m.created_at DESC, m.id DESC) AS times
	FROM tank.agent_sessions x JOIN tank.agent_messages m USING (session_id)
	WHERE x.event_id = e.event_id AND m.kind = 'TOOL_RESULT' AND m.tool = 'publish_card'
		AND m.tool_status <> 'ERROR') b ON true`
)

type factRow struct {
	SourceID         string
	Title, Body, URL *string
	Meta             record.Record
	Status           string
	Outcome          *string
	Fetched          bool
	Relevance        *float64
	ScoredAt         *time.Time
	ObservedAt       time.Time
	ReadAt           *time.Time
	Corroborates     bool
	SessionID        *string
	StatusReason     *string
	RemindersSent    int
	TurnActive       bool
	InputKeys        []string
	InputTaken       []bool
	InputContents    []string
	EventID          *string
	Statement        *string
	Class            *string
	Assessment       *rows.Assessment
	Beneficiaries    *rows.Beneficiaries
	TruthTokens      []string
	DecidedTokens    []string
	AnalysedAt       *time.Time
	CardVersion      *int32
	CardAt           *time.Time
	CardStatus       *string
	CardAttempts     *int
	CardDue          *time.Time
	CardError        *string
	CardChat         *int64
	CardMessage      *int64
	SentChat         *int64
	SentMessage      *int64
	Publications     []string
	PublicationTimes []time.Time
}

func Load(ctx context.Context, q store.Querier, policy PolicyPort, itemID string) (Facts, error) {
	row, found, err := store.One[factRow](ctx, q, factsSQL, pgx.NamedArgs{"item": itemID})
	if err != nil {
		return Facts{}, err
	}
	if !found {
		return Facts{}, fault.Runtime("Item %s does not exist", itemID)
	}
	f := Facts{
		ItemID: itemID, SourceID: row.SourceID, SourceName: record.Str(row.Meta, "source_name"),
		Title: value(row.Title), Body: value(row.Body), URL: value(row.URL), Quoted: row.Meta["quoted"],
		Status: rows.ItemStatus(row.Status), Outcome: value(row.Outcome), Fetched: row.Fetched,
		Relevance: row.Relevance, Bypassed: row.bypassed(policy), ObservedAt: row.ObservedAt,
	}
	if row.ReadAt != nil {
		f.Reading = &Reading{At: *row.ReadAt, Corroborates: row.Corroborates}
	}
	if row.SessionID != nil {
		f.Session = row.session(itemID)
	}
	if row.EventID != nil {
		if f.Event, err = row.event(); err != nil {
			return Facts{}, err
		}
	}
	if row.CardVersion != nil {
		f.Card = &Card{
			Version: *row.CardVersion, At: value(row.CardAt), Status: rows.TelegramStatus(value(row.CardStatus)),
			Attempts: value(row.CardAttempts), Due: value(row.CardDue), Error: value(row.CardError),
			Sent: MessageRef{ChatID: value(row.CardChat), MessageID: value(row.CardMessage)},
		}
	}
	if row.SentMessage != nil {
		f.LastSent = &MessageRef{ChatID: value(row.SentChat), MessageID: *row.SentMessage}
	}
	f.Refusal = refusal(row.Publications, row.PublicationTimes)
	return f, nil
}

func (r factRow) bypassed(policy PolicyPort) bool {
	filtered := policy.IsFiltered(r.SourceID, record.Str(r.Meta, "subtype"), record.Str(r.Meta, "author_role"))
	return r.Relevance != nil && (r.ScoredAt == nil || !filtered)
}

func (r factRow) session(itemID string) *Session {
	s := &Session{Reason: value(r.StatusReason), Reminders: r.RemindersSent}
	first := 0
	for i, key := range r.InputKeys {
		if strings.HasPrefix(key, itemPrefix) {
			first = i
		}
	}
	about, taken, waiting := 0, false, false
	for i := first; i < len(r.InputKeys); i++ {
		if number, isReminder := strings.CutPrefix(r.InputKeys[i], reminderPrefix); isReminder {
			sent := reminderOf(r.InputContents[i])
			if sent.ItemID != "" && sent.ItemID != itemID {
				continue
			}
			n, _ := strconv.Atoi(number)
			if sent.Missing == missingAssessment {
				s.AssessmentReminder = max(s.AssessmentReminder, n)
			} else {
				s.ResultReminder = max(s.ResultReminder, n)
			}
		}
		about++
		taken = taken || r.InputTaken[i]
		waiting = waiting || !r.InputTaken[i]
	}
	s.Accepted = about == 0 || taken
	s.Working = r.TurnActive || waiting
	return s
}

func reminderOf(content string) (sent rows.ReminderPayload) {
	var input rows.InputContent
	if json.Unmarshal([]byte(content), &input) == nil {
		_ = json.Unmarshal(input.Payload, &sent)
	}
	return sent
}

func (r factRow) event() (*Event, error) {
	e := &Event{
		EventID: *r.EventID, Statement: value(r.Statement), Class: value(r.Class),
		TruthTokens: r.TruthTokens, DecidedTokens: r.DecidedTokens, AnalysedAt: value(r.AnalysedAt),
	}
	var err error
	if e.Class != "" && r.Assessment != nil {
		e.ClassReasons = r.Assessment.ClassReasons
		if e.AssessedAt, err = moment(r.Assessment.AssessedAt); err != nil {
			return nil, err
		}
	}
	if r.Beneficiaries != nil {
		e.Mapped, e.AnalysisSet = true, r.Beneficiaries.AnalysisSet
		if e.MappedAt, err = moment(r.Beneficiaries.MappedAt); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func refusal(contents []string, times []time.Time) *Refusal {
	for i, content := range contents {
		var stored rows.ToolResultContent
		if json.Unmarshal([]byte(content), &stored) != nil {
			continue
		}
		shown, err := record.DecodeRecord([]byte(stored.Text))
		if err != nil {
			continue
		}
		published, known := record.Bool(shown, "published")
		if !known {
			continue
		}
		if published {
			return nil
		}
		return &Refusal{Reason: record.Str(shown, "reason"), At: times[i]}
	}
	return nil
}

func moment(text string) (time.Time, error) {
	if text == "" {
		return time.Time{}, nil
	}
	return timeprec.ParseTime(text)
}

func value[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}
