package plan

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/num"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	maxRules      = 10
	defaultHours  = 48
	defaultWindow = "W1H"
	directed      = "price.repricing_band"

	asStored = `SELECT @expr::jsonb::text`
)

func (s *Set) setWatchCondition(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	snapshot, err := eventsdb.Load(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	now := s.Clock.Now()
	if record.Str(args, "action") == "DISARM" {
		return disarm(ctx, tx, snapshot, record.Str(args, "cond_id"), now)
	}
	if err := s.delivered(ctx, tx, call.EventID); err != nil {
		return nil, err
	}
	asked, err := s.rule(snapshot.Event, args, now)
	if err != nil {
		return nil, err
	}
	expression, err := storedExpression(ctx, tx, asked.Expr)
	if err != nil {
		return nil, err
	}
	active := 0
	for _, watch := range snapshot.Watches {
		if !isRule(watch) || watch.Origin != eventdom.OriginAnalyst || watch.Status != rows.WatchArmed {
			continue
		}
		same, err := sameRule(watch, asked, expression)
		if err != nil {
			return nil, err
		}
		if same {
			return record.Record{"accepted": true, "condition": eventdom.WatchView(watch), "existing": true}, nil
		}
		active++
	}
	if active >= maxRules {
		return nil, fault.Value("At most %d agent rules may be ARMED per event; DISARM one first", maxRules)
	}
	asked.WatchID = s.IDs.NewID(rows.PrefixWatch)
	if err := eventsdb.AddWatch(ctx, tx, asked); err != nil {
		return nil, err
	}
	return record.Record{"accepted": true, "condition": eventdom.WatchView(asked)}, nil
}

func disarm(
	ctx context.Context, tx store.Tx, snapshot eventsdb.Snapshot, watchID string, now time.Time,
) (any, error) {
	i := slices.IndexFunc(snapshot.Watches, func(w rows.Watch) bool {
		return w.WatchID == watchID && isRule(w)
	})
	if i < 0 {
		return nil, fault.Value("cond_id does not name a watch condition of this event")
	}
	watch := snapshot.Watches[i]
	if watch.Status != rows.WatchArmed {
		return record.Record{"accepted": false, "reason": "NOT_ARMED", "status": string(watch.Status)}, nil
	}
	_, err := eventsdb.SetWatch(ctx, tx, watchID, []rows.WatchStatus{rows.WatchArmed}, rows.WatchCancelled, now)
	if err != nil {
		return nil, err
	}
	return record.Record{"accepted": true, "cond_id": watchID, "status": string(rows.WatchCancelled)}, nil
}

func isRule(w rows.Watch) bool { return w.Kind == rows.WatchMetric || w.Kind == rows.WatchReview }

func armed(event rows.Event, args record.Record, now time.Time) rows.Watch {
	hours := int64(defaultHours)
	if given, ok := record.Int(args, "expires_in_hours"); ok {
		hours = given
	}
	return rows.Watch{
		EventID: event.EventID, Origin: eventdom.OriginAnalyst, Status: rows.WatchArmed, CreatedAt: now,
		ExpiresAt: now.Add(time.Duration(hours) * time.Hour),
	}
}

func (s *Set) rule(event rows.Event, args record.Record, now time.Time) (rows.Watch, error) {
	watch := armed(event, args, now)
	_, timed := args["review_at"]
	_, asked := args["review_question"]
	if timed || asked {
		return timedReview(event, args, watch)
	}
	return s.metricRule(args, watch)
}

func timedReview(event rows.Event, args record.Record, watch rows.Watch) (rows.Watch, error) {
	switch event.Lifecycle {
	case rows.LifecycleClosed, rows.LifecycleMerged, rows.LifecycleInvalidated:
		return watch, fault.Value("Cannot schedule review for a terminal event")
	}
	if record.Truthy(args["conditions"]) || record.Truthy(args["token_id"]) {
		return watch, fault.Value("Timed reviews cannot include token_id or metric conditions")
	}
	question := pytext.Strip(record.Str(args, "review_question"))
	if question == "" || !record.Truthy(args["review_at"]) {
		return watch, fault.Value("Timed reviews require review_at and review_question")
	}
	due, err := timeprec.ParseTime(args["review_at"])
	if err != nil {
		return watch, err
	}
	if !due.After(watch.CreatedAt) || !due.Before(watch.ExpiresAt) {
		return watch, fault.Value("review_at must be in the future and before the condition expiry")
	}
	watch.Kind, watch.Text, watch.DueAt = rows.WatchReview, store.CleanText(question), &due
	return watch, nil
}

func (s *Set) metricRule(args record.Record, watch rows.Watch) (rows.Watch, error) {
	token, ok := args["token_id"].(string)
	if !ok {
		return watch, fault.Value("ARM requires token_id, a registry token key")
	}
	if !s.tokens[token] {
		return watch, fault.Value("ARM token_id is not a registry token key")
	}
	expression, err := expressionOf(record.List(args, "conditions"))
	if err != nil {
		return watch, err
	}
	watch.Kind, watch.TokenID, watch.Expr = rows.WatchMetric, &token, expression
	watch.Text = store.CleanText(record.Str(args, "text"))
	return watch, nil
}

func expressionOf(conditions []any) (record.Record, error) {
	leaves, window := make([]any, 0, len(conditions)), ""
	mixed := false
	for _, value := range conditions {
		given, _ := value.(record.Record)
		leaf, err := leafOf(given)
		if err != nil {
			return nil, err
		}
		leaves = append(leaves, leaf)
		if readsEvent(record.Str(leaf, "metric")) {
			continue
		}
		own := record.Str(leaf, "window")
		mixed = mixed || window != "" && window != own
		window = own
	}
	switch {
	case len(leaves) == 0:
		return nil, fault.Value("ARM requires at least one condition")
	case mixed:
		return nil, fault.Value("All market conditions of one rule must use the same window")
	case len(leaves) == 1:
		return leaves[0].(record.Record), nil
	}
	return record.Record{"all": leaves}, nil
}

func watchable() []string {
	return slices.DeleteFunc(condexpr.SupportedMetrics(), func(metric string) bool { return metric == directed })
}

func leafOf(given record.Record) (record.Record, error) {
	metric, op, value := record.Str(given, "metric"), record.Str(given, "op"), given["value"]
	if supported := watchable(); !slices.Contains(supported, metric) {
		return nil, fault.Value(
			"metric is not evaluated by the watch scheduler; use one of %s", strings.Join(supported, ", "))
	}
	count := int64(1)
	if persist, ok := record.Int(given, "persist_count"); ok {
		count = persist
	}
	if readsEvent(metric) && count > 1 {
		return nil, fault.Value("event.* and milestone.* conditions fire on the first match; omit persist_count")
	}
	if _, isList := value.([]any); op == "in" && !isList {
		return nil, fault.Value("op in requires a list value")
	}
	if slices.Contains([]string{">", ">=", "<", "<="}, op) {
		if condexpr.Categorical(metric) {
			return nil, fault.Value("%s is categorical; use ==, != or in", metric)
		}
		_, isBool := value.(bool)
		if _, err := num.FromAny(value); isBool || err != nil {
			return nil, fault.Value("op %s requires a numeric value", op)
		}
	}
	window := defaultWindow
	if own, ok := given["window"].(string); ok {
		window = own
	}
	return record.Record{
		"metric": metric, "window": window, "op": op, "value": value,
		"persist": record.Record{"count": count, "unit": "consecutive_windows"},
	}, nil
}

func readsEvent(metric string) bool {
	return strings.HasPrefix(metric, "event.") || strings.HasPrefix(metric, "milestone.")
}

func storedExpression(ctx context.Context, tx store.Tx, expression record.Record) (string, error) {
	if expression == nil {
		return "", nil
	}
	raw, err := record.Canonical(expression)
	if err != nil {
		return "", err
	}
	text, _, err := store.One[string](ctx, tx, asStored, pgx.NamedArgs{"expr": string(store.CleanJSON([]byte(raw)))})
	if err != nil {
		return "", err
	}
	kept, err := record.DecodeRecord([]byte(text))
	if err != nil {
		return "", err
	}
	return record.Canonical(kept)
}

func sameRule(known, asked rows.Watch, expression string) (bool, error) {
	if known.Kind != asked.Kind {
		return false, nil
	}
	if known.Kind == rows.WatchReview {
		return known.Text == asked.Text && known.DueAt.Equal(*asked.DueAt), nil
	}
	if known.TokenID == nil || *known.TokenID != *asked.TokenID {
		return false, nil
	}
	stored, err := record.Canonical(known.Expr)
	return stored == expression, err
}
