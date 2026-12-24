package compare

import (
	"context"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	repositoryHost = "https://github.com/"
	repositoryPart = 2
)

func (i *intake) place(ctx context.Context) error {
	for _, given := range i.given.Items {
		item, err := i.placed(given)
		if err != nil {
			return err
		}
		if err := i.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return i.keep(ctx, tx, item) }); err != nil {
			return err
		}
	}
	return nil
}

func (i *intake) placed(given record.Record) (rows.Item, error) {
	source, external := record.Str(given, "source_id"), items.ExternalID(record.Str(given, "external_id"))
	observed, err := timeprec.ParseTime(given["observed_at"])
	if err != nil {
		return rows.Item{}, err
	}
	item := rows.Item{
		ItemID: items.ID(source, external), SourceID: source, ExternalID: external, Feed: record.StrPtr(given, "feed"),
		URL: record.StrPtr(given, "url"), Title: record.StrPtr(given, "title"), Body: record.StrPtr(given, "text"),
		Meta: record.Record{}, ObservedAt: observed, NextAttemptAt: i.clock.at, Status: rows.ItemNew,
	}
	for _, name := range []string{"author", "subtype"} {
		if value := record.Str(given, name); value != "" {
			item.Meta[name] = value
		}
	}
	publisher, err := i.policy.AuthorOrganization(i.configured[source], given)
	if err != nil {
		return rows.Item{}, err
	}
	if publisher != "" {
		item.Meta["author_organization"] = publisher
	}
	if path, ok := strings.CutPrefix(record.Str(given, "feed"), repositoryHost); ok {
		item.Meta[items.MetaRepository] = strings.ToLower(strings.Join(strings.Split(path, "/")[:repositoryPart], "/"))
	}
	hash, err := items.ContentHash(record.Record{
		"source_id": source, "external_id": external, "title": given["title"], "text": given["text"],
	})
	item.ContentHash = &hash
	return item, err
}

func (i *intake) keep(ctx context.Context, tx store.Tx, item rows.Item) error {
	original, found, err := items.FindOriginal(ctx, tx, item, i.parser.SamePublication)
	if err != nil {
		return err
	}
	item.Priority = i.policy.Priority(item.SourceID, record.Str(item.Meta, "subtype"), "", nil)
	if found {
		item.Status, item.DuplicateOf = rows.ItemDuplicate, &original
	} else if !i.policy.IsFiltered(item.SourceID, record.Str(item.Meta, "subtype"), "") {
		certain := always
		item.Relevance = &certain
	}
	_, err = newsdb.Insert(ctx, tx, item)
	return err
}
