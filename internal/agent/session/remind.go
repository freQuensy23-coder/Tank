package session

import (
	"slices"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	missingAssessment = "ASSESSMENT"
	reminderPrefix    = "reminder:"
)

type review struct {
	session    rows.Session
	inputs     []input
	unfinished []string
	unassessed bool
	turnSeq    int32
	limit      int
}

type verdict struct {
	reminders    []rows.ReminderPayload
	exhausted    []string
	unassessable string
}

func (r review) decide() (v verdict) {
	latest := map[string]payload{}
	var order []string
	var source payload
	sent := int(r.session.RemindersSent)
	for _, in := range r.inputs {
		if in.row.DedupKey != nil {
			if n, err := strconv.Atoi(strings.TrimPrefix(*in.row.DedupKey, reminderPrefix)); err == nil {
				sent = max(sent, n)
			}
		}
		if !in.fromSource() {
			continue
		}
		source = in.payload
		for _, item := range in.items() {
			if _, seen := latest[item]; !seen {
				order = append(order, item)
			}
			latest[item] = in.payload
		}
	}
	for _, item := range r.unfinished {
		if _, seen := latest[item]; !seen {
			order = append(order, item)
			latest[item] = payload{Kind: contracts.NewItem}
		}
	}
	for _, item := range order {
		if !slices.Contains(r.unfinished, item) {
			continue
		}
		if sent >= r.limit {
			v.exhausted = append(v.exhausted, item)
			continue
		}
		sent++
		v.reminders = append(v.reminders, r.reminder(item, "", latest[item].trigger(), sent))
	}
	if len(r.unfinished) > 0 || !r.unassessed || len(source.items()) == 0 {
		return v
	}
	if sent >= r.limit {
		v.unassessable = source.lastItem()
		return v
	}
	v.reminders = append(v.reminders, r.reminder(source.lastItem(), missingAssessment, source.trigger(), sent+1))
	return v
}

func (r review) reminder(item, missing string, reminded contracts.InputKind, number int) rows.ReminderPayload {
	reminder := rows.ReminderPayload{
		Kind: string(contracts.CompletionReminder), SessionID: r.session.SessionID, ItemID: item,
		RemindedKind: string(reminded), Missing: missing, Attempt: 1,
		Reminder: number, ReminderLimit: r.limit, TurnSeq: r.turnSeq,
	}
	if missing != "" {
		reminder.EventID = about(r.session)
	}
	for _, in := range r.inputs {
		if in.Kind == contracts.CompletionReminder && in.Missing == missing && (missing != "" || in.ItemID == item) {
			reminder.Attempt++
		}
	}
	return reminder
}
