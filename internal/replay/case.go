package replay

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	caseVersion = 1
	tradeSeries = "TRADE"

	questionRelevant  = "relevant"
	questionSameEvent = "same_event"
)

type Case struct {
	raw       []byte
	sha256    string
	id        string
	cutoff    time.Time
	assembled *time.Time
	story     story
	madeFrom  record.Record
	registry  record.Record
	config    map[string]record.Record
	sheets    map[string]string
	items     []Item
	market    []MarketRow
	supply    []SupplyRow
	scores    []score
	messages  []message
	calls     []call
	web       []capture
	receipts  []receipt
	trades    int
	fixture   *fixture
}

type story struct {
	eventID string
	knownAt *time.Time
}

type Item struct {
	Ref     string
	KnownAt time.Time
	Row     rows.Item

	at int
}

type MarketRow struct {
	KnownAt, End time.Time
	Row          marketdata.Row

	bar bool
	at  int
}

type SupplyRow struct {
	KnownAt, End time.Time
	Row          rows.SupplyObs

	late bool
	at   int
}

type score struct {
	item, question, candidate string
	value                     float64
}

type message struct {
	at   time.Time
	kind contracts.InputKind
	item string
	date string
}

type call struct {
	n         int
	at        time.Time
	tool      string
	arguments record.Record
	result    any
	status    rows.ToolStatus
}

type capture struct {
	tool       string
	arguments  record.Record
	status     rows.ToolStatus
	result     any
	knownAt    time.Time
	validUntil *time.Time
}

type receipt struct {
	alert     int
	messageID int64
	at        time.Time
}

func (c *Case) ID() string { return c.id }

func (c *Case) SHA256() string { return c.sha256 }

func (c *Case) Cutoff() time.Time { return c.cutoff }

func (c *Case) Raw() []byte { return slices.Clone(c.raw) }

func (c *Case) Fixture() bool { return c.fixture != nil }

func Load(raw []byte) (*Case, error) {
	manifest, err := Manifest()
	if err != nil {
		return nil, err
	}
	return load(raw, manifest)
}

func load(raw []byte, manifest []Verified) (*Case, error) {
	given, err := record.DecodeRecord(raw)
	if err != nil {
		return nil, err
	}
	if err := contaminated(given); err != nil {
		return nil, err
	}
	if version, _ := record.Int(given, "version"); version != caseVersion {
		return nil, refuse("Unknown replay case version: %s", record.PyStr(given["version"]))
	}
	for _, name := range []string{"case_id", "registry", "config", "items", "cutoff"} {
		if given[name] == nil {
			return nil, refuse("missing replay input %s", name)
		}
	}
	c := &Case{
		raw: slices.Clone(raw), sha256: record.SHA256Bytes(raw), id: record.Str(given, "case_id"),
		madeFrom: record.Map(given, "made_from"), registry: record.Map(given, "registry"),
		config: map[string]record.Record{}, sheets: map[string]string{},
	}
	if c.cutoff, err = timeprec.ParseTime(given["cutoff"]); err != nil {
		return nil, err
	}
	if c.assembled, err = optionalTime(given, "assembled_at"); err != nil {
		return nil, err
	}
	if len(c.registry) == 0 {
		return nil, refuse("missing replay input registry")
	}
	if err := c.readFixture(given, manifest); err != nil {
		return nil, err
	}
	for _, read := range []func(record.Record) error{
		c.readConfig, c.readStory, c.readItems, c.readMarket, c.readSupply, c.readScores, c.readMessages, c.readCalls,
		c.readWeb, c.readReceipts,
	} {
		if err := read(given); err != nil {
			return nil, err
		}
	}
	return c, c.sealFixture()
}

func optionalTime(row record.Record, key string) (*time.Time, error) {
	if row[key] == nil {
		return nil, nil
	}
	at, err := timeprec.ParseTime(row[key])
	if err != nil {
		return nil, err
	}
	return &at, nil
}

func requiredTime(row record.Record, list, key string) (time.Time, error) {
	if row[key] == nil {
		return time.Time{}, refuse("An entry of %s has no %s", list, key)
	}
	return timeprec.ParseTime(row[key])
}

func entries(given record.Record, list string) ([]record.Record, error) {
	if given[list] == nil {
		return nil, nil
	}
	values, ok := given[list].([]any)
	if !ok {
		return nil, refuse("The replay input %s is not a list", list)
	}
	found := make([]record.Record, len(values))
	for i, value := range values {
		if found[i], ok = value.(record.Record); !ok {
			return nil, refuse("An entry of %s is not an object", list)
		}
	}
	return found, nil
}
