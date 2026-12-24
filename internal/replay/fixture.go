package replay

import (
	_ "embed"
	"regexp"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

//go:embed fixture/verified.json
var verified []byte

var (
	fixtureName = regexp.MustCompile(`^F-[0-9]{2}$`)
	bundleName  = regexp.MustCompile(`^[a-f0-9]{64}$`)
	commitName  = regexp.MustCompile(`^[a-f0-9]{40}$`)
)

func Manifest() ([]Verified, error) { return ParseManifest(verified) }

const notVerified = "insufficient_fixture: packet is not in the manifest of packets verified by Python"

type Verified struct {
	BundleID, FixtureID, PythonCommit string
	VerifiedAt                        time.Time
}

func ParseManifest(raw []byte) ([]Verified, error) {
	given, err := record.DecodeRecord(raw)
	if err != nil {
		return nil, err
	}
	if version, _ := record.Int(given, "version"); version != 1 {
		return nil, fault.Value("Unknown version of the manifest of verified packets")
	}
	list, ok := given["packets"].([]any)
	if !ok {
		return nil, fault.Value("The manifest of verified packets has no packets")
	}
	var found []Verified
	for _, value := range list {
		row, _ := value.(record.Record)
		packet := Verified{
			BundleID: record.Str(row, "bundle_id"), FixtureID: record.Str(row, "fixture_id"),
			PythonCommit: record.Str(row, "python_commit"),
		}
		if !bundleName.MatchString(packet.BundleID) || !fixtureName.MatchString(packet.FixtureID) ||
			!commitName.MatchString(packet.PythonCommit) {
			return nil, fault.Value("Invalid packet in the manifest of verified packets")
		}
		if packet.VerifiedAt, err = timeprec.ParseTime(row["verified_at"]); err != nil {
			return nil, err
		}
		if n := len(found); n > 0 && found[n-1].BundleID >= packet.BundleID {
			return nil, fault.Value("The manifest of verified packets is not sorted by bundle_id")
		}
		found = append(found, packet)
	}
	return found, nil
}

type fixture struct {
	id, bundle   string
	cutoffPolicy string
	known        map[string]time.Time
	phased       bool
	clock        *TrustedClock
}

func (c *Case) readFixture(given record.Record, manifest []Verified) error {
	if given["fixture"] == nil {
		return nil
	}
	row := record.Map(given, "fixture")
	read := &fixture{
		id: record.Str(row, "fixture_id"), bundle: record.Str(row, "bundle_id"),
		cutoffPolicy: record.Str(row, "cutoff_policy"), known: map[string]time.Time{},
		phased: len(record.List(row, "phases")) > 0,
	}
	if !fixtureName.MatchString(read.id) {
		return refuse("invalid fixture identifier")
	}
	if !slices.ContainsFunc(manifest, func(packet Verified) bool {
		return packet.BundleID == read.bundle && packet.FixtureID == read.id
	}) {
		return refuse(notVerified)
	}
	for ref, value := range record.Map(row, "known_at") {
		at, err := timeprec.ParseTime(value)
		if err != nil {
			return err
		}
		if at.After(c.cutoff) {
			return refuse("packet contains post-cutoff observation")
		}
		read.known[ref] = at
	}
	c.fixture = read
	return nil
}

func (c *Case) sealFixture() error {
	if c.fixture == nil {
		return nil
	}
	clock, err := newTrustedClock(c)
	c.fixture.clock = clock
	return err
}

func (c *Case) available(item Item) time.Time {
	if c.fixture == nil {
		return item.KnownAt
	}
	at, err := c.fixture.clock.KnownAt(item)
	if err != nil {
		return c.cutoff.Add(time.Nanosecond)
	}
	return at
}

type binding struct {
	known    time.Time
	identity string
}

type TrustedClock struct{ sealed map[string]binding }

func newTrustedClock(c *Case) (*TrustedClock, error) {
	t := &TrustedClock{sealed: map[string]binding{}}
	for _, item := range c.items {
		known, ok := c.fixture.known[item.Ref]
		if !ok {
			return nil, refuse("insufficient_fixture: the item %s has no simulated availability", item.Ref)
		}
		if _, twice := t.sealed[item.Ref]; twice {
			return nil, refuse("insufficient_fixture: Source item has no unique sealed fixture clock binding")
		}
		identity, err := identityOf(item)
		if err != nil {
			return nil, err
		}
		t.sealed[item.Ref] = binding{known: known, identity: identity}
	}
	return t, nil
}

func identityOf(item Item) (string, error) {
	row := item.Row
	text := func(value *string) any {
		if value == nil {
			return nil
		}
		return *value
	}
	var published any
	if row.PublishedAt != nil {
		published = timeprec.ISO(*row.PublishedAt)
	}
	return record.SHA256(record.Record{
		"source_id": row.SourceID, "external_id": row.ExternalID, "title": text(row.Title), "body": text(row.Body),
		"url": text(row.URL), "observed_at": timeprec.ISO(row.ObservedAt), "published_at": published,
	})
}

func (t *TrustedClock) KnownAt(item Item) (time.Time, error) {
	sealed, ok := t.sealed[item.Ref]
	if !ok {
		return time.Time{}, fault.Value("Source item has no unique sealed fixture clock binding")
	}
	identity, err := identityOf(item)
	if err != nil {
		return time.Time{}, err
	}
	if identity != sealed.identity {
		return time.Time{}, fault.Value("Source item body/raw/clock identity differs from sealed fixture clock binding")
	}
	return sealed.known, nil
}
