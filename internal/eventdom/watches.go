package eventdom

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func SameCondition(w rows.Watch, c Condition) bool {
	return w.Kind == rows.WatchMetric && text(w.TokenID) == c.TokenID && text(w.Role) == c.Role &&
		record.Equal(w.Expr, c.Expr)
}

func Reconcile(asked []Condition, existing []rows.Watch, now time.Time) WatchPlan {
	var plan WatchPlan
	for i, condition := range asked {
		if slices.ContainsFunc(asked[:i], func(earlier Condition) bool { return equalConditions(earlier, condition) }) {
			continue
		}
		var kept *rows.Watch
		fired := false
		for j := range existing {
			watch := &existing[j]
			if watch.Origin != OriginDecision || !SameCondition(*watch, condition) {
				continue
			}
			switch watch.Status {
			case rows.WatchFired:
				fired = true
			case rows.WatchArmed:
				if watch.ExpiresAt.After(now) && (kept == nil || watch.CreatedAt.After(kept.CreatedAt)) {
					kept = watch
				}
			}
		}
		if kept != nil {
			plan.Keep = append(plan.Keep, kept.WatchID)
			continue
		}
		plan.Add = append(plan.Add, rows.Watch{
			TokenID:    &condition.TokenID,
			Kind:       rows.WatchMetric,
			Origin:     OriginDecision,
			Role:       &condition.Role,
			Text:       condition.Text,
			Expr:       record.CloneRecord(condition.Expr),
			ExpiresAt:  condition.ExpiresAt,
			Status:     rows.WatchArmed,
			NeedsClear: fired,
			CreatedAt:  now,
		})
	}
	for _, watch := range existing {
		if watch.Kind == rows.WatchMetric && watch.Origin == OriginDecision && watch.Status == rows.WatchArmed &&
			!slices.Contains(plan.Keep, watch.WatchID) {
			plan.Cancel = append(plan.Cancel, watch.WatchID)
		}
	}
	return plan
}

func equalConditions(a, b Condition) bool {
	return a.TokenID == b.TokenID && a.Role == b.Role && record.Equal(a.Expr, b.Expr)
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
