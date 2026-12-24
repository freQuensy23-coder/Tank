package pg

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const reminderCountSQL = `UPDATE tank.agent_sessions SET reminders_sent = greatest(reminders_sent, @sent) WHERE session_id = @id`

func (c *Converter) Resume(ctx context.Context) (items []string, err error) {
	items = []string{}
	err = c.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		items = items[:0]
		imported, err := c.imported(ctx, tx)
		if err != nil {
			return err
		}
		withImport := *c
		withImport.Imported = imported
		p, err := withImport.plan(ctx, tx)
		if err != nil {
			return err
		}
		reminders := map[string]plannedInput{}
		for _, input := range p.inputs {
			if reminder, ok := input.payload.(rows.ReminderPayload); ok {
				reminders[reminder.ItemID] = input
			}
		}
		for _, item := range p.items {
			input, reminded := reminders[item.row.ItemID]
			if item.row.Status != rows.ItemWithAgent || !reminded || item.row.SessionID == nil {
				continue
			}
			route := rows.Route{}
			if item.row.Route != nil {
				route = *item.row.Route
			}
			given, err := newsdb.GiveToAgent(ctx, tx, item.row.ItemID, *item.row.SessionID, route)
			if err != nil {
				return err
			}
			if !given {
				continue
			}
			full, err := c.fullInputs(ctx, tx, []plannedInput{input})
			if err != nil {
				return err
			}
			if _, err := agentdb.AddInput(ctx, tx, full[0]); err != nil {
				return err
			}
			sent := input.payload.(rows.ReminderPayload).Reminder
			if _, err := tx.Exec(ctx, reminderCountSQL, pgx.NamedArgs{"id": *item.row.SessionID, "sent": sent}); err != nil {
				return err
			}
			items = append(items, item.row.ItemID)
		}
		return nil
	})
	return items, err
}
