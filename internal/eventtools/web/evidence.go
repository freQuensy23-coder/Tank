package web

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	webSource    = "WEB"
	evidenceKind = "evidence_kind"
	fetchedPage  = "FETCHED_PAGE"
	searchResult = "SEARCH_RESULT"
	idPrefix     = "web-"
	idDigits     = 32
)

type evidence struct {
	kind, feed, url, title, text string
	requested                    string
	original                     []byte
	mediaType                    string
	observedAt                   time.Time
}

func (e evidence) redirected() bool { return e.requested != "" && e.requested != e.url }

func (e evidence) id(sessionID string) (string, error) {
	known := record.Record{
		"url": e.url, "raw_sha256": record.SHA256Bytes(e.original), "media_type": e.mediaType,
		evidenceKind: e.kind, "session": sessionID,
	}
	if e.redirected() {
		known[items.MetaRequestedURL] = e.requested
	}
	digest, err := record.SHA256(known)
	if err != nil {
		return "", err
	}
	return idPrefix + digest[:idDigits], nil
}

func (e evidence) item(sessionID string) (rows.Item, error) {
	id, err := e.id(sessionID)
	if err != nil {
		return rows.Item{}, err
	}
	hash, err := items.ContentHash(record.Record{"text": e.text, "source_id": webSource, "external_id": id})
	if err != nil {
		return rows.Item{}, err
	}
	meta := record.Record{
		evidenceKind: e.kind, "raw_media_type": e.mediaType, "raw_size_bytes": len(e.original),
	}
	if e.redirected() {
		meta[items.MetaRequestedURL] = e.requested
	}
	return rows.Item{
		ItemID: id, SourceID: webSource, ExternalID: id, Feed: &e.feed, URL: &e.url, Title: &e.title, Body: &e.text,
		ContentHash: &hash, ObservedAt: e.observedAt, NextAttemptAt: e.observedAt,
		Meta: meta, Status: rows.ItemEvidence, SessionID: &sessionID,
	}, nil
}

func (e evidence) store(ctx context.Context, tx store.Tx, sessionID string) (record.Record, error) {
	item, err := e.item(sessionID)
	if err != nil {
		return nil, err
	}
	if _, err := newsdb.Insert(ctx, tx, item); err != nil {
		return nil, err
	}
	stored, err := newsdb.Get(ctx, tx, item.ItemID)
	if err != nil {
		return nil, err
	}
	if stored == nil {
		return nil, fault.Runtime("Web evidence %s was not stored", item.ItemID)
	}
	view := items.View(*stored)
	if checked := e.observedAt.Truncate(time.Microsecond); stored.ObservedAt.Before(checked) {
		view["checked_at"], view["unchanged_since"] = timeprec.ISO(checked), view["observed_at"]
	}
	return view, nil
}
