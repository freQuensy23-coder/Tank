package contracts

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

type EntryError struct {
	EntryIndex                      *int
	Reason, Error                   string
	EntrySHA256, ProposalID, Digest string
	Entry, Extra                    record.Record
}

type Parsed struct {
	Rows      []record.Record
	Errors    []EntryError
	WireCount int
}

type InstrumentPage struct {
	URL     string
	Payload []byte
}

type SourceParser interface {
	Text(html []byte) string
	Published(value any) (string, bool)
	TimestampFields(value any, field string, dateOnly bool) record.Record
	Feeds(payload []byte, sourceID string, feed record.Record) (Parsed, error)
	ArticleLinks(payload []byte, feed record.Record) ([]record.Record, error)
	PublisherCMSEntries(payload []byte) ([]record.Record, error)
	Article(payload []byte, sourceID string) (record.Record, error)
	JSONItems(payload []byte, sourceID string) (Parsed, error)
	Instruments(payload []byte, feed record.Record) (record.Record, error)
	InstrumentChanges(snapshot, previous record.Record, feed record.Record, pages []InstrumentPage, foundOn map[string]int, completedAt string) (rows []record.Record, digest string, err error)
	BinanceBody(value any) string
	ContentHash(row record.Record) string
	SamePublication(a, b rows.Item) bool
}

type XScan struct {
	Rows     []record.Record
	Cursors  map[string]string
	Failures []record.Record
	Gaps     []string
	Reports  []record.Record
	Failed   bool
}

type XPosts interface {
	Posts(ctx context.Context, url string, accounts []string, cursors map[string]string) (XScan, error)
	Check(ctx context.Context, accounts bool) ([]record.Record, error)
}

type SourcePolicy interface {
	IsFiltered(sourceID, subtype, role string) bool
	Priority(sourceID, subtype, role string, class *rows.EventClass) int16
	AuthorOrganization(source, item record.Record) (string, error)
}

type Question struct {
	Name, Text string
}

type Usage struct {
	TokensIn, TokensOut int32
}

type Classifier interface {
	Score(ctx context.Context, question Question, state any) (float64, Usage, error)
	PromptVersion() string
}

type FeedHealth struct {
	SourceID  string
	Index     int
	Failed    int
	Reads     int
	LastOkAt  *time.Time
	LastError string
}
