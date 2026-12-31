//go:build integration

package market

import (
	"cmp"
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
		Cap int `json:"cap"`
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
	for i := range args.Events {
		args.Events[i].KnownAt = testkit.Now()
	}
	addEvents(t, h.store, args.Events...)
	for _, o := range args.Orders {
		if err := h.Escalate(testkit.Context(t), o.EventID, o.Tokens, contracts.Anchor{At: o.Anchor}, testkit.Now()); err != nil {
			return nil, err
		}
	}
	return h.active(t), nil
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
		listed = append(listed, record.Record{
			"token_id": order.TokenID, "event_id": order.EventID,
			"anchor": timeprec.ISO(order.Anchor), "expires_at": timeprec.ISO(*order.ExpiresAt),
		})
	}
	return listed
}

func (h *harness) escalate(t *testing.T, eventID string, anchor time.Time, tokens ...string) {
	t.Helper()
	if err := h.Escalate(testkit.Context(t), eventID, tokens, contracts.Anchor{At: anchor}, h.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestAnOrderLastsThreeDaysFromItsAnchor(t *testing.T) {
	h := offlineCapture(t, smallDocuments())
	first, later := moment(-2), moment(-1)
	addEvents(t, h.store, event{ID: "E", KnownAt: first})
	for _, anchor := range []time.Time{first, later} {
		h.escalate(t, "E", anchor, uni)
		order := target(t, h.store, "E", uni)
		if !order.Anchor.Equal(anchor) || order.ExpiresAt == nil || !order.ExpiresAt.Equal(anchor.Add(orderTime)) || order.BackfillStatus != rows.BackfillPending {
			t.Fatalf("%+v", order)
		}
	}
	h.clock.Set(later.Add(orderTime))
	if tokens, err := h.Hot(testkit.Context(t)); err != nil || tokens != 0 {
		t.Fatal(tokens, err)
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

func TestAStoryWithASentAlertKeepsItsOrderBeforeANewerStory(t *testing.T) {
	documents := smallDocuments()
	documents["thresholds"] = record.Record{"hot_token_cap": 1}
	h := offlineCapture(t, documents)
	addEvents(t, h.store, event{ID: "sent", KnownAt: moment(-3), Sent: true}, event{ID: "quiet", KnownAt: moment(-1)},
		event{ID: "newest", KnownAt: moment(-0.5), Sent: true})
	hot := func(eventID, tokenID string, want bool) {
		t.Helper()
		if order := target(t, h.store, eventID, tokenID); want != order.ExpiresAt.After(h.clock.Now()) {
			t.Fatalf("%+v", order)
		}
	}
	h.escalate(t, "sent", moment(-3), uni)
	first := target(t, h.store, "sent", uni)
	h.clock.Advance(time.Minute)
	h.escalate(t, "sent", moment(-3), uni)
	if again := target(t, h.store, "sent", uni); !again.ActiveFrom.Equal(first.ActiveFrom) {
		t.Fatalf("%+v", again)
	}
	h.escalate(t, "quiet", moment(-1), crv)
	hot("sent", uni, true)
	hot("quiet", crv, false)
	h.escalate(t, "newest", moment(-0.5), btc)
	hot("sent", uni, false)
	hot("newest", btc, true)
}

func TestARefusedEscalationChangesNothing(t *testing.T) {
	h := offlineCapture(t, smallDocuments())
	addEvents(t, h.store, event{ID: "E", KnownAt: moment(-1)})
	ctx, anchor := testkit.Context(t), contracts.Anchor{At: moment(-1)}
	for _, refused := range []struct {
		event, text string
		tokens      []string
	}{
		{"E", "A capture order requires tokens", nil},
		{"E", "unknown token nobody:X", []string{uni, "nobody:X"}},
	} {
		if err := h.Escalate(ctx, refused.event, refused.tokens, anchor, testkit.Now()); err == nil || err.Error() != refused.text {
			t.Fatal(err)
		}
	}
	if err := h.Escalate(ctx, "gone", []string{uni}, anchor, testkit.Now()); !errors.Is(err, eventsdb.ErrNotFound) {
		t.Fatal(err)
	}
	if left := h.active(t); len(left) != 0 {
		t.Fatal(left)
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
			listed := []string{fmt.Sprintf("token-%02d", n), fmt.Sprintf("token-%02d", n+20), fmt.Sprintf("token-%02d", (n+1)%writers)}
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
