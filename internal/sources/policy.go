package sources

import (
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/pyurl"
)

const (
	secSource              = "S01"
	filingSource           = "S02"
	registerSource         = "S03"
	binanceSource          = "S09"
	robinhoodSource        = "S13"
	instrumentSource       = "S14"
	proposalSource         = "S24"
	repositorySource       = "S25"
	socialSource           = "S29"
	commits                = "commits"
	organization           = "ORGANIZATION"
	otherRole              = "OTHER"
	ordinary         int16 = 1
	deferred         int16 = 2
)

type Policy struct {
	accounts map[string]record.Record
}

var _ contracts.SourcePolicy = (*Policy)(nil)

func NewPolicy(gen *config.Generation) (*Policy, error) {
	registry, err := gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	return &Policy{accounts: accountsOf(registry)}, nil
}

func accountsOf(registry record.Record) map[string]record.Record {
	accounts := map[string]record.Record{}
	for _, account := range records(registry, "x_accounts") {
		accounts[handle(record.Str(account, "handle"))] = account
	}
	return accounts
}

func handle(name string) string { return strings.TrimLeft(pytext.Lower(name), "@") }

func media(sourceID string) bool {
	switch sourceID {
	case "S30", "S31", "S32", "S33", "S34":
		return true
	}
	return false
}

func (*Policy) IsFiltered(sourceID, subtype, role string) bool {
	return media(sourceID) || sourceID == repositorySource && subtype == commits ||
		sourceID == socialSource && role != organization
}

func (*Policy) Priority(sourceID, subtype, role string, class *rows.EventClass) int16 {
	late := media(sourceID) || sourceID == repositorySource && subtype == commits ||
		sourceID == socialSource && role == otherRole
	if late && (class == nil || *class != rows.ClassMajor && *class != rows.ClassShock) {
		return deferred
	}
	return ordinary
}

func (p *Policy) AuthorOrganization(source, item record.Record) (string, error) {
	if own := item["author_organization"]; record.Truthy(own) {
		return record.PyStr(own), nil
	}
	var feeds []record.Record
	for _, feed := range records(source, "feeds") {
		if record.Equal(feed["url"], item["feed"]) {
			feeds = append(feeds, feed)
		}
	}
	if len(feeds) > 1 {
		return "", fault.Value("Ambiguous configured publisher feed")
	}
	if len(feeds) == 1 && record.Truthy(feeds[0]["author_organization"]) {
		return record.PyStr(feeds[0]["author_organization"]), nil
	}
	if configured := source["author_organization"]; record.Truthy(configured) {
		return record.PyStr(configured), nil
	}
	if len(feeds) == 1 {
		publisher, err := retainedPublisher(record.Str(source, "source_id"), item, feeds[0])
		if publisher != "" || err != nil {
			return publisher, err
		}
	}
	if record.Str(source, "source_id") == socialSource {
		return record.Str(p.accounts[monitored(item)], "entity_id"), nil
	}
	return "", nil
}

func writer(item record.Record) string {
	for _, name := range []string{"monitored_author", "reposted_by", "author"} {
		if text := record.Str(item, name); text != "" {
			return text
		}
	}
	return ""
}

func monitored(item record.Record) string { return handle(writer(item)) }

func address(row record.Record) (pyurl.Parts, error) {
	text := ""
	if value := row["url"]; record.Truthy(value) {
		text = record.PyStr(value)
	}
	parts, err := pyurl.Split(text)
	last := strings.LastIndexByte(parts.Path, '/') + 1
	name, _, _ := strings.Cut(parts.Path[last:], ";")
	parts.Path = parts.Path[:last] + name
	return parts, err
}

func retainedPublisher(sourceID string, item, feed record.Record) (string, error) {
	endpoint, err := address(feed)
	if err != nil {
		return "", err
	}
	page, err := address(item)
	if err != nil {
		return "", err
	}
	switch sourceID {
	case registerSource:
		return agencies(item, feed, endpoint, page), nil
	case repositorySource:
		return repositoryOwner(feed, endpoint, page), nil
	}
	return "", nil
}

func agencies(item, feed record.Record, endpoint, page pyurl.Parts) string {
	official := []string{"www.federalregister.gov", "federalregister.gov"}
	if record.Str(feed, "kind") != "json" || endpoint.Scheme != "https" || !slices.Contains(official, endpoint.Netloc) ||
		endpoint.Path != "/api/v1/documents.json" || page.Scheme != "https" || !slices.Contains(official, page.Netloc) {
		return ""
	}
	listed, ok := item["agencies"].([]any)
	if !ok {
		return ""
	}
	var names, folded []string
	for _, value := range listed {
		agency, ok := value.(record.Record)
		if !ok {
			return ""
		}
		named := agency["name"]
		if !record.Truthy(named) {
			named = agency["raw_name"]
		}
		text, ok := named.(string)
		name := pytext.Strip(text)
		if !ok || name == "" {
			return ""
		}
		if fold := pytext.CaseFold(name); !slices.Contains(folded, fold) {
			names, folded = append(names, name), append(folded, fold)
		}
	}
	return strings.Join(names, "; ")
}

func repositoryOwner(feed record.Record, endpoint, page pyurl.Parts) string {
	parts := strings.Split(strings.Trim(endpoint.Path, "/"), "/")
	target := strings.Split(strings.Trim(page.Path, "/"), "/")
	subtype := record.Str(feed, "subtype")
	const shortest = 3
	if record.Str(feed, "kind") != "atom" || subtype != "releases" && subtype != commits ||
		endpoint.Scheme != "https" || endpoint.Netloc != "github.com" || endpoint.Query != "" || endpoint.Fragment != "" ||
		page.Scheme != "https" || page.Netloc != "github.com" || len(parts) < shortest || len(target) < shortest ||
		pytext.CaseFold(parts[0]) != pytext.CaseFold(target[0]) || pytext.CaseFold(parts[1]) != pytext.CaseFold(target[1]) ||
		parts[2] != "releases.atom" && parts[2] != commits || parts[1] == "" {
		return ""
	}
	return parts[0]
}

func records(r record.Record, name string) []record.Record {
	var found []record.Record
	for _, value := range record.List(r, name) {
		if row, ok := value.(record.Record); ok {
			found = append(found, row)
		}
	}
	return found
}
