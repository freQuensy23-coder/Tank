package dryrun

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const quoted = "quoted"

type Item struct {
	Case        string        `json:"case,omitempty"`
	SourceID    string        `json:"source_id"`
	ExternalID  string        `json:"external_id"`
	URL         string        `json:"url"`
	Title       string        `json:"title"`
	Body        string        `json:"body"`
	Meta        record.Record `json:"meta,omitempty"`
	PublishedAt *time.Time    `json:"published_at"`
	ObservedAt  time.Time     `json:"observed_at"`
	CardBefore  bool          `json:"card_before"`
	Relevance   *float64      `json:"relevance,omitempty"`
}

func Read(r io.Reader) ([]Item, error) {
	lines := json.NewDecoder(r)
	var found []Item
	for {
		var line json.RawMessage
		err := lines.Decode(&line)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fault.Value("Article %d is not a JSON object", len(found)+1)
		}
		item, err := readItem(line)
		if err != nil {
			text, _ := fault.SafeText(err)
			return nil, fault.Value("Article %d: %s", len(found)+1, text)
		}
		found = append(found, item)
	}
	if len(found) == 0 {
		return nil, fault.Value("The file holds no article")
	}
	return found, nil
}

func readItem(line []byte) (Item, error) {
	row, err := record.DecodeRecord(line)
	if err != nil {
		return Item{}, err
	}
	before, _ := record.Bool(row, "card_before")
	item := Item{
		Case: record.Str(row, "case"), SourceID: record.Str(row, "source_id"), ExternalID: record.Str(row, "external_id"),
		URL: record.Str(row, "url"), Title: record.Str(row, "title"), Body: record.Str(row, "body"),
		Meta: record.Map(row, "meta"), CardBefore: before,
	}
	if score, known := record.Float(row, "relevance"); known {
		item.Relevance = &score
	}
	if item.SourceID == "" || item.ExternalID == "" {
		return Item{}, fault.Value("source_id and external_id are needed")
	}
	if strings.TrimSpace(item.Title+item.Body) == "" {
		return Item{}, fault.Value("a title or a body is needed")
	}
	if item.ObservedAt, err = timeprec.ParseTime(row["observed_at"]); err != nil {
		return Item{}, fault.Value("observed_at is not a time")
	}
	if row["published_at"] == nil {
		return item, nil
	}
	published, err := timeprec.ParseTime(row["published_at"])
	if err != nil {
		return Item{}, fault.Value("published_at is not a time")
	}
	item.PublishedAt = &published
	return item, nil
}

func (i Item) row() (rows.Item, error) {
	external := items.ExternalID(i.ExternalID)
	document := record.Record{"source_id": i.SourceID, "external_id": external, "title": i.Title, "text": i.Body}
	for _, name := range []string{quoted, items.MetaMedia} {
		if value, known := i.Meta[name]; known {
			document[name] = value
		}
	}
	hash, err := items.ContentHash(document)
	if err != nil {
		return rows.Item{}, err
	}
	row := rows.Item{
		ItemID: items.ID(i.SourceID, external), SourceID: i.SourceID, ExternalID: external, Title: &i.Title, Body: &i.Body,
		ContentHash: &hash, Meta: i.Meta, PublishedAt: i.PublishedAt, ObservedAt: i.ObservedAt, Status: rows.ItemNew,
		NextAttemptAt: i.ObservedAt, Relevance: i.Relevance,
	}
	if i.URL != "" {
		row.URL = &i.URL
	}
	if i.PublishedAt != nil {
		exact := rows.PrecisionExact
		row.PublishedPrecision = &exact
	}
	return row, nil
}

func byTime(a, b Item) int { return a.ObservedAt.Compare(b.ObservedAt) }

func inOrder(list []Item) []Item {
	sorted := slices.Clone(list)
	slices.SortStableFunc(sorted, byTime)
	return sorted
}
