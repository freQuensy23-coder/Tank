package compare

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/result"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func (p *player) collect(ctx context.Context) error {
	w := p.engines.world
	found, err := result.Collect(ctx, w.Store)
	if err != nil {
		return err
	}
	for _, step := range []func(*result.Document) error{p.analyses, p.cards, p.watches, p.calledCards} {
		if err := step(found); err != nil {
			return err
		}
	}
	if err := p.add(Telegram, p.messenger.sent); err != nil {
		return err
	}
	return p.opsCards(ctx, w.Store, found)
}

func (p *player) analyses(found *result.Document) error {
	for _, row := range found.Analyses {
		if row["truth"] != nil {
			plain := without(row, "action", "decision")
			plain["truth"] = unversioned(row["truth"])
			if err := p.document.Add(Truths, plain); err != nil {
				return err
			}
		}
		if row["decision"] == nil {
			continue
		}
		decided := without(row, "truth")
		decided["feed"], decided["decision"] = feedOwn, without(unversioned(row["decision"]), "provenance")
		if err := p.document.Add(Decisions, decided); err != nil {
			return err
		}
	}
	return nil
}

func unversioned(value any) record.Record {
	row, _ := value.(record.Record)
	return without(row, "code_version", "config_version")
}

func without(row record.Record, keys ...string) record.Record {
	out := record.CloneRecord(row)
	for _, key := range keys {
		delete(out, key)
	}
	return out
}

func (p *player) add(name string, rows []record.Record) error {
	for _, row := range rows {
		if err := p.document.Add(name, row); err != nil {
			return err
		}
	}
	return nil
}

func (p *player) cards(found *result.Document) error { return p.add(Cards, found.Cards) }

func (p *player) watches(found *result.Document) error {
	for _, row := range found.Watches {
		if err := p.document.Add(Watches, without(row, "needs_clear", "consumed_at")); err != nil {
			return err
		}
	}
	return nil
}

func (p *player) calledCards(found *result.Document) error { return p.add(Calls, found.Calls) }

func (p *player) opsCards(ctx context.Context, q store.Querier, found *result.Document) error {
	for _, item := range found.Items {
		if item["source_id"] == "WEB" {
			continue
		}
		html, err := p.engines.cards.Render(ctx, q, record.Str(item, "ref"), p.engines.world.Clock.Now())
		if err != nil {
			return err
		}
		if err := p.document.Add(OpsCards, record.Record{
			"source_id": item["source_id"], "external_id": item["external_id"], "html": html,
		}); err != nil {
			return err
		}
	}
	return nil
}
