//go:build integration

package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

func TestParity_escalate(t *testing.T) {
	golden.Run(t, "../store/capturedb/testdata/golden/hot_set.jsonl.gz", map[string]func(golden.Case) (any, error){
		"hot_set": func(c golden.Case) (any, error) { return escalated(t, c.Args) },
	}, golden.CompareOptions{})
}

func escalated(t *testing.T, raw []byte) (any, error) {
	var args struct {
		Events []event `json:"events"`
		Orders []struct {
			EventID string    `json:"event_id"`
			Anchor  time.Time `json:"anchor"`
			Tokens  []string  `json:"tokens"`
		} `json:"orders"`
		Calls      []protection `json:"calls"`
		Watches    []protection `json:"watches"`
		Cap        int          `json:"cap"`
		LaterCalls []protection `json:"later_calls"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	tokens := []any{}
	for _, o := range args.Orders {
		for _, token := range o.Tokens {
			tokens = append(tokens, record.Record{"token_id": token})
		}
	}
	h := offlineCapture(t, record.Record{
		"registry": record.Record{"tokens": tokens}, "semantics": record.Record{}, "thresholds": record.Record{"hot_token_cap": args.Cap},
	})
	defer h.store.Close()
	addEvents(t, h.store, args.Events...)
	setCalls(t, h.store, args.Calls)
	addWatches(t, h.store, args.Watches)
	ctx, now := testkit.Context(t), testkit.Now()
	for _, o := range args.Orders {
		if err := h.Escalate(ctx, o.EventID, ordered(o.Tokens...), contracts.Anchor{At: o.Anchor}, now); err != nil {
			return nil, err
		}
	}
	kept := h.active(t)
	setCalls(t, h.store, args.LaterCalls)
	h.minute(t)
	return record.Record{"kept": kept, "refreshed": h.active(t)}, nil
}

func offlineCapture(t *testing.T, documents record.Record) *harness {
	t.Helper()
	return newHarness(t, testkit.Postgres(t), offlineSeries(t), generationOf(t, settings(false), documents))
}

func (h *harness) minute(t *testing.T) {
	t.Helper()
	steps := h.Steps()
	if len(steps) != 1 || steps[0].Every != time.Minute {
		t.Fatalf("%+v", steps)
	}
	if err := steps[0].Run(testkit.Context(t), h.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) active(t *testing.T) []any {
	t.Helper()
	found, err := capturedb.Active(testkit.Context(t), h.store, h.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(found, func(a, b rows.Target) int {
		return cmp.Or(cmp.Compare(a.TokenID, b.TokenID), cmp.Compare(a.EventID, b.EventID))
	})
	listed := []any{}
	for _, order := range found {
		var expires any
		if order.ExpiresAt != nil {
			expires = timeprec.ISO(*order.ExpiresAt)
		}
		listed = append(listed, record.Record{
			"token_id": order.TokenID, "event_id": order.EventID, "priority": int64(order.Priority),
			"since": timeprec.ISO(order.Anchor), "expires_at": expires,
		})
	}
	return listed
}

func (h *harness) escalate(t *testing.T, eventID string, anchor time.Time, tokens ...string) {
	t.Helper()
	if err := h.Escalate(testkit.Context(t), eventID, ordered(tokens...), contracts.Anchor{At: anchor}, h.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestPort_escalation_before_a_scheduled_t0_requests_no_future_capture(t *testing.T) {
	h := offlineCapture(t, smallDocuments())
	public, scheduled := moment(-1), moment(48)
	addEvents(t, h.store, event{ID: "E", KnownAt: public, PublicAt: &public, EventTime: &scheduled, Verified: true})
	h.escalate(t, "E", public, uni)
	order := target(t, h.store, "E", uni)
	if !order.Anchor.Equal(public) || order.ExpiresAt == nil || !order.ExpiresAt.Equal(scheduled.Add(72*time.Hour)) {
		t.Fatalf("%+v", order)
	}
	if order.BackfillStatus != rows.BackfillPending {
		t.Fatal(order.BackfillStatus)
	}
}

func TestPort_external_escalation_writes_the_obligation_and_starts_nothing(t *testing.T) {
	h := offlineCapture(t, smallDocuments())
	anchor := moment(-2)
	addEvents(t, h.store, event{ID: "E", KnownAt: anchor})
	h.escalate(t, "E", anchor, uni)
	order := target(t, h.store, "E", uni)
	if order.BackfillStatus != rows.BackfillPending || order.BackfillReason != nil || !order.ActiveFrom.Equal(testkit.Now()) {
		t.Fatalf("%+v", order)
	}
	setBackfill(t, h.store, "E", uni, rows.BackfillRunning, nil, nil)
	h.escalate(t, "E", anchor, uni)
	if status := target(t, h.store, "E", uni).BackfillStatus; status != rows.BackfillRunning {
		t.Fatal(status)
	}
	setBackfill(t, h.store, "E", uni, rows.BackfillFailed, pointer("venue down"), pointer(testkit.Now()))
	h.minute(t)
	if status := target(t, h.store, "E", uni).BackfillStatus; status != rows.BackfillFailed {
		t.Fatal(status)
	}
	h.escalate(t, "E", anchor, uni)
	if order = target(t, h.store, "E", uni); order.BackfillStatus != rows.BackfillPending || order.BackfillReason != nil {
		t.Fatalf("%+v", order)
	}
	if h.server.asked != 0 {
		t.Fatalf("the capture service was asked %d times", h.server.asked)
	}
}

func TestPort_hot_expiry_protection_is_scoped_to_event_and_token(t *testing.T) {
	h := offlineCapture(t, smallDocuments())
	anchor := moment(-1)
	addEvents(t, h.store, event{ID: "E", KnownAt: anchor}, event{ID: "OTHER", KnownAt: anchor})
	protects := func(want bool) {
		t.Helper()
		expires := target(t, h.store, "E", uni).ExpiresAt
		if want != (expires == nil) || expires != nil && !expires.Equal(anchor.Add(72*time.Hour)) {
			t.Fatalf("protected: %v, expires %v", want, expires)
		}
	}
	setCalls(t, h.store, []protection{{EventID: "OTHER", TokenID: uni, Status: "OPEN"}, {EventID: "E", TokenID: btc, Status: "OPEN"}})
	h.escalate(t, "E", anchor, uni)
	protects(false)
	setCalls(t, h.store, []protection{{EventID: "E", TokenID: uni, Status: "OPEN"}})
	h.minute(t)
	protects(true)
	setCalls(t, h.store, nil)
	addWatches(t, h.store, []protection{{EventID: "E", TokenID: uni, Status: "ARMED", ExpiresAt: moment(1)}})
	h.minute(t)
	protects(true)
	h.clock.Set(moment(2))
	h.minute(t)
	protects(false)
}

func TestPort_hot_escalation_priority_age_repeat(t *testing.T) {
	documents := smallDocuments()
	documents["thresholds"] = record.Record{"hot_token_cap": 1}
	h := offlineCapture(t, documents)
	addEvents(t, h.store, event{ID: "old", KnownAt: moment(-2), Class: pointer("MAJOR")},
		event{ID: "new", KnownAt: moment(-1), Class: pointer("STRUCTURAL_SHOCK")}, event{ID: "plain", KnownAt: moment(-1)})
	h.escalate(t, "old", moment(-2), uni)
	first := target(t, h.store, "old", uni)
	h.clock.Advance(time.Minute)
	h.escalate(t, "old", moment(-2), uni)
	if again := target(t, h.store, "old", uni); !again.ActiveFrom.Equal(first.ActiveFrom) || again.Priority != 3 {
		t.Fatalf("%+v", again)
	}
	h.escalate(t, "plain", moment(-1), crv)
	if left := target(t, h.store, "plain", crv); left.Priority != 1 || left.ExpiresAt == nil || !left.ExpiresAt.Equal(h.clock.Now()) {
		t.Fatalf("%+v", left)
	}
	h.escalate(t, "new", moment(-1), btc)
	if tokens, err := h.Hot(testkit.Context(t)); err != nil || tokens != 1 {
		t.Fatal(tokens, err)
	}
	if order := target(t, h.store, "new", btc); order.Priority != 4 || !order.ExpiresAt.After(h.clock.Now()) {
		t.Fatalf("%+v", order)
	}
	err := h.Escalate(testkit.Context(t), "plain", []contracts.TokenPriority{{TokenID: uni, Priority: 4}}, contracts.Anchor{At: moment(0)}, h.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if order := target(t, h.store, "plain", uni); order.Priority != 4 || !order.ExpiresAt.After(h.clock.Now()) {
		t.Fatalf("%+v", order)
	}
}

func TestARefusedEscalationChangesNothing(t *testing.T) {
	h := offlineCapture(t, smallDocuments())
	addEvents(t, h.store, event{ID: "E", KnownAt: moment(-1)})
	ctx, anchor := testkit.Context(t), contracts.Anchor{At: moment(-1)}
	for _, refused := range []struct {
		event, text string
		tokens      []contracts.TokenPriority
	}{
		{"E", "ESCALATE_TOKENS requires tokens", nil},
		{"E", "unknown token nobody:X", ordered(uni, "nobody:X")},
	} {
		if err := h.Escalate(ctx, refused.event, refused.tokens, anchor, testkit.Now()); err == nil || err.Error() != refused.text {
			t.Fatal(err)
		}
	}
	if err := h.Escalate(ctx, "gone", ordered(uni), anchor, testkit.Now()); !errors.Is(err, eventsdb.ErrNotFound) {
		t.Fatal(err)
	}
	if left := h.active(t); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestAMergeEndsTheOldOrdersAtTheNextMinute(t *testing.T) {
	h := offlineCapture(t, smallDocuments())
	old := moment(-100)
	addEvents(t, h.store, event{ID: "KEPT", KnownAt: moment(-1)}, event{ID: "ABSORBED", KnownAt: old, PublicAt: &old})
	addWatches(t, h.store, []protection{{EventID: "ABSORBED", TokenID: uni, Status: "ARMED", ExpiresAt: moment(200)}})
	h.escalate(t, "ABSORBED", moment(-1), uni)
	if order := target(t, h.store, "ABSORBED", uni); order.ExpiresAt != nil {
		t.Fatalf("%+v", order)
	}
	inTx(t, h.store, func(ctx context.Context, tx store.Tx) error {
		_, err := eventsdb.Merge(ctx, tx, "KEPT", "ABSORBED")
		return err
	})
	if order := target(t, h.store, "ABSORBED", uni); order.ExpiresAt != nil {
		t.Fatalf("the merge itself ended the order: %+v", order)
	}
	h.clock.Advance(time.Minute)
	h.minute(t)
	if order := target(t, h.store, "ABSORBED", uni); order.ExpiresAt == nil || !order.ExpiresAt.Equal(h.clock.Now()) {
		t.Fatalf("%+v", order)
	}
}

func TestManyEscalationsLeaveFifteenTokens(t *testing.T) {
	const writers = 20
	tokens := []any{}
	for n := range 40 {
		tokens = append(tokens, record.Record{"token_id": fmt.Sprintf("token-%02d", n)})
	}
	h := offlineCapture(t, record.Record{"registry": record.Record{"tokens": tokens}, "semantics": record.Record{}})
	for n := range writers {
		addEvents(t, h.store, event{ID: fmt.Sprint("E", n), KnownAt: moment(-1)})
	}
	failures := make([]error, writers)
	var group sync.WaitGroup
	for n := range writers {
		group.Go(func() {
			listed := ordered(fmt.Sprintf("token-%02d", n), fmt.Sprintf("token-%02d", n+20), fmt.Sprintf("token-%02d", (n+1)%writers))
			failures[n] = h.Escalate(testkit.Context(t), fmt.Sprint("E", n), listed, contracts.Anchor{At: moment(-1)}, testkit.Now())
		})
	}
	group.Wait()
	if err := errors.Join(failures...); err != nil {
		t.Fatal(err)
	}
	if watched, err := h.Hot(testkit.Context(t)); err != nil || watched != defaultHotCap {
		t.Fatal(watched, err)
	}
}
