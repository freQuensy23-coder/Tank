package replay

import (
	"cmp"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	webSource   = "WEB"
	scheduleKey = "schedule_as_of"

	unavailableReason = "UNAVAILABLE"
)

func configFiles() []string { return []string{"thresholds", "semantics", "dependency_map", "sources"} }

type series struct {
	table, time string
	bar         bool
}

func seriesOf(name string) (series, bool) {
	switch name {
	case "KLINE":
		return series{marketdata.KlinesTable, "open_time", true}, true
	case "FLOW_BAR":
		return series{marketdata.FlowBarsTable, "minute_start", true}, true
	case "BOOK":
		return series{marketdata.BooksTable, "exchange_ts", false}, true
	case "READING":
		return series{marketdata.ReadingsTable, "ts", false}, true
	case "LIQUIDATION":
		return series{marketdata.LiquidationsTable, "ts", false}, true
	}
	return series{}, false
}

func (c *Case) readConfig(given record.Record) error {
	config, ok := given["config"].(record.Record)
	if !ok {
		return refuse("missing replay input config")
	}
	for _, name := range configFiles() {
		if config[name] == nil {
			continue
		}
		document, ok := config[name].(record.Record)
		if !ok {
			return refuse("The replay configuration %s is not an object", name)
		}
		c.config[name] = document
	}
	for token, value := range record.Map(given, "sheets") {
		text, ok := value.(string)
		if !ok {
			return refuse("The fact sheet of %s is not text", token)
		}
		c.sheets[token] = text
	}
	return nil
}

func (c *Case) readStory(given record.Record) error {
	row := record.Map(given, "story")
	c.story.eventID = record.Str(row, "event_id")
	if row["known_at"] == nil {
		return nil
	}
	known, err := c.moment(row, "story", "known_at")
	c.story.knownAt = &known
	return err
}

func (c *Case) readItems(given record.Record) error {
	list, err := entries(given, "items")
	if err != nil {
		return err
	}
	for i, row := range list {
		item, err := c.item(row)
		if err != nil {
			return err
		}
		item.at = i
		c.items = append(c.items, item)
	}
	return nil
}

func (c *Case) item(row record.Record) (Item, error) {
	item := Item{Ref: record.Str(row, "ref")}
	source, external := record.Str(row, "source_id"), record.Str(row, "external_id")
	if item.Ref == "" || source == "" || external == "" {
		return item, refuse("A replay item needs ref, source_id and external_id")
	}
	known, err := requiredTime(row, "items", "known_at")
	if err != nil {
		return item, err
	}
	if known.After(c.cutoff) && c.fixture == nil {
		return item, refuse("packet contains post-cutoff observation")
	}
	if err := c.observations(row); err != nil {
		return item, err
	}
	observed, err := optionalTime(row, "observed_at")
	if err != nil {
		return item, err
	}
	if observed == nil || c.fixture == nil && observed.After(known) {
		observed = &known
	}
	item.KnownAt = known
	external = items.ExternalID(external)
	item.Row = rows.Item{
		ItemID: items.ID(source, external), SourceID: source, ExternalID: external,
		Feed: record.StrPtr(row, "feed"), URL: record.StrPtr(row, "url"), Title: record.StrPtr(row, "title"),
		Body: record.StrPtr(row, "body"), Meta: record.Map(row, "meta"), ObservedAt: *observed,
	}
	if item.Row.PublishedAt, err = optionalTime(row, "published_at"); err != nil {
		return item, err
	}
	if precision := record.Str(row, "published_precision"); precision != "" {
		value := rows.Precision(precision)
		item.Row.PublishedPrecision = &value
	}
	if item.Row.Body != nil {
		hash, err := contentHash(item.Row)
		if err != nil {
			return item, err
		}
		item.Row.ContentHash = &hash
	}
	return item, nil
}

func contentHash(item rows.Item) (string, error) {
	document := record.Record{"source_id": item.SourceID, "external_id": item.ExternalID, "text": *item.Body}
	if item.Title != nil {
		document["title"] = *item.Title
	}
	for _, name := range []string{"quoted", items.MetaMedia} {
		if value, ok := item.Meta[name]; ok {
			document[name] = value
		}
	}
	return items.ContentHash(document)
}

func (c *Case) readMarket(given record.Record) error {
	list, err := entries(given, "market")
	if err != nil {
		return err
	}
	for i, entry := range list {
		name := record.Str(entry, "series")
		if name == tradeSeries {
			c.trades++
			continue
		}
		kind, ok := seriesOf(name)
		if !ok {
			return refuse("Unknown market series: %s", name)
		}
		row := record.Map(entry, "row")
		if row[kind.time] == nil {
			return refuse("market record lacks semantic observation time")
		}
		known, err := requiredTime(entry, "market", "known_at")
		if err != nil {
			return err
		}
		end, err := timeprec.ParseTime(row[kind.time])
		if err != nil {
			return err
		}
		if kind.bar {
			end = end.Add(barLength)
		}
		if err := c.admissible(known, end); err != nil {
			return err
		}
		text, err := record.Dumps(row, record.CanonicalStyle)
		if err != nil {
			return err
		}
		decoded, err := marketdata.Decode(kind.table, text)
		if err != nil {
			return refuse("A row of the series %s cannot be read: %s", name, err.Error())
		}
		c.market = append(c.market, MarketRow{KnownAt: known, End: end, Row: decoded, bar: kind.bar, at: i})
	}
	return nil
}

func (c *Case) readSupply(given record.Record) error {
	list, err := entries(given, "supply")
	if err != nil {
		return err
	}
	for i, entry := range list {
		known, err := requiredTime(entry, "supply", "known_at")
		if err != nil {
			return err
		}
		row := record.Map(entry, "row")
		if row["ts"] == nil {
			return refuse("market record lacks semantic observation time")
		}
		at, err := timeprec.ParseTime(row["ts"])
		if err != nil {
			return err
		}
		read := SupplyRow{KnownAt: known, End: at, at: i, Row: rows.SupplyObs{
			TokenID: record.Str(row, "token_id"), Kind: rows.SupplyKind(record.Str(row, "kind")),
			Chain: record.Str(row, "chain"), TS: at, Payload: record.Map(row, "payload"),
		}}
		if available, given := record.Bool(row, "available"); given && !available {
			reason := cmp.Or(record.Str(row, "reason"), record.Str(read.Row.Payload, "reason"), unavailableReason)
			read.Row.Reason = &reason
		}
		if read.Row.Kind == rows.SupplyUnlocks {
			if err := c.unlocks(&read); err != nil {
				return err
			}
		}
		if err := c.admissible(known, read.End); err != nil {
			return err
		}
		c.supply = append(c.supply, read)
	}
	return nil
}

func (c *Case) unlocks(read *SupplyRow) error {
	if read.late = read.KnownAt.After(c.cutoff); !read.late {
		if read.Row.TS.After(c.cutoff) {
			return refuse("post-cutoff observation field: ts")
		}
		read.End = read.KnownAt
		return nil
	}
	end, err := scheduleKnown(read.Row.Payload)
	if err != nil {
		return err
	}
	read.End, read.Row.TS = end, end
	return nil
}

func (c *Case) readScores(given record.Record) error {
	list, err := entries(given, "scores")
	if err != nil {
		return err
	}
	for _, row := range list {
		value, ok := record.Float(row, "value")
		read := score{
			item: record.Str(row, "item"), question: record.Str(row, "question"),
			candidate: record.Str(row, "candidate"), value: value,
		}
		known := read.question == questionRelevant || read.question == questionSameEvent && read.candidate != ""
		if !ok || read.item == "" || !known {
			return refuse("A replay score needs item, question, value and, for same_event, candidate")
		}
		if slices.ContainsFunc(c.scores, func(other score) bool {
			return other.item == read.item && other.question == read.question && other.candidate == read.candidate &&
				other.value != read.value
		}) {
			return refuse("conflicting scores of %s for %s", read.item, read.question)
		}
		c.scores = append(c.scores, read)
	}
	return nil
}

func (c *Case) readMessages(given record.Record) error {
	list, err := entries(given, "messages")
	if err != nil {
		return err
	}
	for _, row := range list {
		at, err := c.moment(row, "messages", "at")
		if err != nil {
			return err
		}
		kind := contracts.InputKind(record.Str(row, "kind"))
		read := message{at: at, kind: kind, item: record.Str(row, "item"), date: record.Str(row, "milestone")}
		switch kind {
		case contracts.NewItem, contracts.ItemAdded:
			if read.item == "" || row["session_id"] != nil {
				return refuse("Replay messages must preserve original item messages without remote session IDs")
			}
			if !slices.ContainsFunc(c.items, func(item Item) bool { return item.Ref == read.item }) {
				return refuse("insufficient_fixture: the source item %s of a message is absent", read.item)
			}
		case contracts.Milestone:
		default:
			return refuse("Invalid subsequent replay message")
		}
		if n := len(c.messages); n > 0 && at.Before(c.messages[n-1].at) {
			return refuse("Original replay messages are not chronological")
		}
		c.messages = append(c.messages, read)
	}
	return nil
}
