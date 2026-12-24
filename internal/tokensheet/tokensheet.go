package tokensheet

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	importTries  = 3
	importReason = "operator-import"

	revisionTaken = "UniqueViolation"

	lockSheet = `SELECT token_id, status FROM tank.token_sheets WHERE sheet_id = @sheet FOR NO KEY UPDATE`
)

var tokenName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9:_-]{0,95}$`)

type Deps struct {
	Store   *store.Store
	Gen     *config.Generation
	Clock   clock.Clock
	Outbox  contracts.Outbox
	OpsChat int64
}

type Service struct {
	Deps
	tokens []string
}

var _ contracts.TokenSheets = (*Service)(nil)

func New(d Deps) (*Service, error) {
	registry, err := d.Gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	s := &Service{Deps: d}
	for _, value := range record.List(registry, "tokens") {
		token, _ := value.(record.Record)
		id := record.Str(token, "token_id")
		if !tokenName.MatchString(id) {
			return nil, fault.Value("Invalid registry token key for a context file")
		}
		s.tokens = append(s.tokens, id)
	}
	slices.Sort(s.tokens)
	return s, nil
}

func (s *Service) known(tokenID string) error {
	if !slices.Contains(s.tokens, tokenID) {
		return fault.Value("Unknown registry token")
	}
	return nil
}

func (s *Service) Current(ctx context.Context, q store.Querier, tokenID string) (*rows.Sheet, error) {
	if err := s.known(tokenID); err != nil {
		return nil, err
	}
	return telegramdb.CurrentSheet(ctx, q, tokenID)
}

func (s *Service) Revisions(ctx context.Context, q store.Querier) (map[string]int32, error) {
	revisions, err := telegramdb.CurrentRevisions(ctx, q)
	if err != nil {
		return nil, err
	}
	for token := range revisions {
		if s.known(token) != nil {
			delete(revisions, token)
		}
	}
	return revisions, nil
}

func (s *Service) Files(
	ctx context.Context, q store.Querier, revisions map[string]int32,
) (map[string]string, error) {
	files := make(map[string]string, len(s.tokens))
	for _, token := range s.tokens {
		files[token] = ""
		revision, kept := revisions[token]
		if !kept {
			continue
		}
		sheet, err := telegramdb.SheetAt(ctx, q, token, revision)
		if err != nil {
			return nil, err
		}
		if sheet == nil {
			return nil, fault.Runtime("Token sheet %s has no revision %d", token, revision)
		}
		files[token] = sheet.Markdown
	}
	return files, nil
}

func contentOf(sheet *rows.Sheet) (markdown string, revision int32) {
	if sheet == nil || sheet.Revision == nil {
		return "", 0
	}
	return sheet.Markdown, *sheet.Revision
}

func (s *Service) Import(ctx context.Context, tokenID, markdown string, now time.Time) (*rows.Sheet, error) {
	if err := checkMarkdown(markdown); err != nil {
		return nil, err
	}
	if err := s.known(tokenID); err != nil {
		return nil, err
	}
	for try := 1; ; try++ {
		sheet, err := s.replace(ctx, tokenID, markdown, now)
		if fault.KindOf(err) != revisionTaken || try == importTries {
			return sheet, err
		}
	}
}

func (s *Service) replace(
	ctx context.Context, tokenID, markdown string, now time.Time,
) (sheet *rows.Sheet, err error) {
	err = s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		sheet, err = telegramdb.CurrentSheet(ctx, tx, tokenID)
		if err != nil {
			return err
		}
		before, base := contentOf(sheet)
		if before == markdown {
			return nil
		}
		revision, reason := base+1, importReason
		sheet = &rows.Sheet{
			TokenID: tokenID, Revision: &revision, BaseRevision: base, Status: rows.SheetApproved, Markdown: markdown,
			Reason: &reason, FactIDs: []string{}, CreatedAt: now, DecidedAt: &now,
		}
		sheet.SheetID, err = telegramdb.AddSheet(ctx, tx, *sheet)
		return err
	})
	if err != nil {
		return nil, err
	}
	return sheet, nil
}

func (s *Service) Propose(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record,
) (record.Record, error) {
	if call.SessionID == "" {
		return nil, fault.Value("Only an analyst with an active event can propose a token edit")
	}
	if s.OpsChat == 0 || s.Gen.Settings().TelegramToken == "" {
		return nil, fault.Value("Token edits require a configured Tank Ops channel")
	}
	tokenID := record.Str(args, "token_id")
	if err := s.known(tokenID); err != nil {
		return nil, err
	}
	event, err := eventsdb.Get(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, fault.Value("Token-context changes must cite the current recorded event")
	}
	expansion := record.Truthy(args["user_requested_expansion"])
	if expansion && call.Trigger != contracts.UserQuestion {
		return nil, fault.Value("Extra sections or additions require an explicit user follow-up")
	}
	factIDs := record.Strings(args, "claim_ids")
	if !expansion {
		if err := checkGrounds(ctx, tx, *event, tokenID, factIDs); err != nil {
			return nil, err
		}
	}
	reason, err := reasonSentence(store.CleanText(record.Str(args, "reason")))
	if err != nil {
		return nil, err
	}
	current, err := telegramdb.CurrentSheet(ctx, tx, tokenID)
	if err != nil {
		return nil, err
	}
	before, base := contentOf(current)
	after := record.Str(args, "updated_markdown")
	if err := checkReplacement(tokenID, before, after, expansion); err != nil {
		return nil, err
	}
	now := s.Clock.Now()
	sheetID, err := telegramdb.AddSheet(ctx, tx, rows.Sheet{
		TokenID: tokenID, BaseRevision: base, Status: rows.SheetProposed, Markdown: after, Reason: &reason,
		EventID: &event.EventID, FactIDs: factIDs, CreatedAt: now,
	})
	if err != nil {
		return nil, err
	}
	if _, _, err := s.Outbox.Enqueue(ctx, tx, contracts.OutMessage{
		Kind: rows.TelegramSheetProposal, Key: rows.TelegramKeySheet(sheetID), ChatID: s.OpsChat,
		EventID: event.EventID, SessionID: call.SessionID, SheetID: sheetID,
		Content: rows.SheetProposalContent{Caption: reason},
	}); err != nil {
		return nil, err
	}
	return record.Record{"status": "PENDING_HUMAN_APPROVAL", "token_id": tokenID, "applied": false}, nil
}

func checkGrounds(
	ctx context.Context, q store.Querier, event rows.Event, tokenID string, factIDs []string,
) error {
	if !affects(event, tokenID) {
		return fault.Value("The current event must affect this token")
	}
	if len(factIDs) == 0 {
		return fault.Value("An automatic edit needs verified claims from the current event")
	}
	for _, id := range factIDs {
		eventID, fact, found, err := eventsdb.Fact(ctx, q, id)
		if err != nil {
			return err
		}
		if !found || eventID != event.EventID || !fact.Verified || eventdom.IsOutcome(fact) {
			return fault.Value("Every cited claim must be accepted and verified for this event")
		}
	}
	return nil
}

func affects(event rows.Event, tokenID string) bool {
	if slices.Contains(eventdom.Mentioned(event), tokenID) {
		return true
	}
	return event.Beneficiaries != nil && slices.ContainsFunc(event.Beneficiaries.Edges, func(edge record.Record) bool {
		return record.Str(edge, "token_id") == tokenID
	})
}

func checkReplacement(tokenID, before, after string, expansion bool) error {
	if err := checkMarkdown(after); err != nil {
		return err
	}
	if after == before {
		return fault.Value("The proposed Markdown is unchanged")
	}
	if !expansion {
		if pytext.Strip(before) == "" {
			return fault.Value("Adding initial research requires an explicit user follow-up")
		}
		if err := checkAutomaticEdit(before, after); err != nil {
			return err
		}
	}
	return checkDiffFits(tokenID, before, after)
}

func (s *Service) Decide(
	ctx context.Context, sheetID int64, chatID, messageID, userID int64,
) (text string, applied bool, err error) {
	err = s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		text, applied, err = s.decide(ctx, tx, sheetID, chatID, messageID, userID)
		return err
	})
	if err != nil {
		return "", false, err
	}
	return text, applied, nil
}

func (s *Service) decide(
	ctx context.Context, tx store.Tx, sheetID, chatID, messageID, userID int64,
) (text string, applied bool, err error) {
	type proposal struct {
		TokenID string
		Status  rows.SheetStatus
	}
	pending, found, err := store.One[proposal](ctx, tx, lockSheet, pgx.NamedArgs{"sheet": sheetID})
	switch {
	case err != nil:
		return "", false, err
	case !found:
		return "Token-context proposal not found", false, nil
	case pending.Status != rows.SheetProposed:
		return "This proposal has already been decided", false, nil
	}
	message, err := telegramdb.ByMessage(ctx, tx, chatID, messageID)
	if err != nil {
		return "", false, err
	}
	if message == nil || message.Kind != rows.TelegramSheetProposal || message.SheetID == nil ||
		*message.SheetID != sheetID {
		return "Approval must come from the proposal message in Tank Ops", false, nil
	}
	if err := s.known(pending.TokenID); err != nil {
		return err.Error(), false, nil
	}
	now := s.Clock.Now()
	_, err = telegramdb.DecideSheet(ctx, tx, sheetID, rows.SheetApproved, userID, now)
	if errors.Is(err, telegramdb.ErrStaleSheet) {
		_, err = telegramdb.DecideSheet(ctx, tx, sheetID, rows.SheetStale, userID, now)
		return telegramdb.ErrStaleSheet.Error(), false, err
	}
	return "Applied: " + pending.TokenID, err == nil, err
}
