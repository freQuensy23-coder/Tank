package xsensor

import (
	"maps"
	"math/big"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const PayloadKey = "_payload"

const httpFailure = 400

var verbs = map[string]string{"quoted": "quoted", "replied_to": "replied to", "linked": "linked"}

func either(text *string, fallback string) string {
	if text == nil || *text == "" {
		return fallback
	}
	return *text
}

func (p referencedPost) context(monitored string) string {
	origin := "an unknown account"
	if author := either(p.author, ""); author != "" {
		origin = "@" + author
	}
	when := ""
	if p.published != nil {
		when = ", published " + *p.published
	}
	body := "[text unavailable: " + either(p.cause, "NOT_RETURNED") + "]"
	if p.text != nil {
		body = either(p.text, "[the post has no text]")
	}
	return "@" + monitored + " " + verbs[p.relation] + " a post by " + origin + " (" + p.url + when + "):\n" + body
}

func (p post) row(raw []byte) (record.Record, error) {
	at, err := timeprec.ParseTime(p.published)
	if err != nil {
		return nil, err
	}
	row := record.Record{
		"external_id":            p.id,
		"author":                 p.author,
		"monitored_author":       p.author,
		"title":                  "",
		"text":                   p.text,
		"url":                    p.url,
		"published_at":           timeprec.ISO(at),
		"published_at_precision": "EXACT",
		PayloadKey:               raw,
	}
	if len(p.referenced) > 0 {
		parts := make([]string, len(p.referenced))
		for i, reference := range p.referenced {
			parts[i] = reference.context(p.author)
		}
		row["quoted"] = strings.Join(parts, "\n\n")
	}
	return row, nil
}

func number(text string) (*big.Int, error) {
	digits := pyrepr.ASCIIDigits(pytext.Strip(text))
	if !strings.Contains("_"+digits+"_", "__") {
		if value, ok := new(big.Int).SetString(strings.ReplaceAll(digits, "_", ""), 10); ok {
			return value, nil
		}
	}
	return nil, fault.Value("invalid literal for int() with base 10: %s", pyrepr.String(text))
}

func above(id, cursor string) (bool, error) {
	seen, err := number(id)
	if err != nil {
		return false, err
	}
	last, err := number(cursor)
	return err == nil && seen.Cmp(last) > 0, err
}

type failure struct {
	account *string
	reason  string
}

func (f failure) record() record.Record {
	fields := record.Record{"account": nil, "reason": f.reason}
	if f.account != nil {
		fields["account"] = *f.account
	}
	return fields
}

func (run actorRun) explained() bool {
	for _, account := range run.accounts {
		if account.failed && len(account.diagnostics) > 0 {
			return true
		}
	}
	return false
}

func (run actorRun) failures(accounts []string) []failure {
	var failures []failure
	reported := map[string]accountRun{}
	for _, account := range run.accounts {
		reported[pytext.Lower(account.handle)] = account
		if account.failed {
			failures = append(failures, failure{&account.handle, either(account.cause, "FAILED")})
		}
	}
	for _, handle := range accounts {
		account, ok := reported[pytext.Lower(handle)]
		if !ok {
			failures = append(failures, failure{&handle, "MISSING_FROM_RUN"})
			continue
		}
		if _, moved := run.nextCursors[pytext.Lower(handle)]; !account.failed && account.posts && !moved {
			failures = append(failures, failure{&handle, "NO_CURSOR"})
		}
	}
	return failures
}

func (run actorRun) newPosts(cursors map[string]string) ([]post, error) {
	var found []post
	for _, p := range run.posts {
		cursor, known := cursors[pytext.Lower(p.author)]
		if !known {
			continue
		}
		fresh, err := above(p.id, cursor)
		if err != nil {
			return nil, err
		}
		if fresh {
			found = append(found, p)
		}
	}
	return found, nil
}

func scan(run actorRun, accounts []string, cursors map[string]string, raw []byte) (contracts.XScan, error) {
	failed := run.health == "failed"
	if failed && !run.explained() {
		return contracts.XScan{}, fault.Runtime("Apify X run failed: %s", either(run.cause, noText(run.cause)))
	}
	posts, err := run.newPosts(cursors)
	if err != nil {
		return contracts.XScan{}, err
	}
	failures := run.failures(accounts)
	result := contracts.XScan{Cursors: maps.Clone(cursors), Failed: failed}
	for _, account := range run.accounts {
		if account.historyGap {
			result.Gaps = append(result.Gaps, account.handle)
		}
	}
	if run.health == "degraded" && len(failures) == 0 && len(result.Gaps) == 0 {
		failures = append(failures, failure{nil, either(run.cause, "RUN_DEGRADED")})
	}
	lost := map[string]bool{}
	for _, f := range failures {
		if f.account != nil && *f.account != "" {
			lost[pytext.Lower(*f.account)] = true
		}
		result.Failures = append(result.Failures, f.record())
	}
	result.Reports = run.reports(failures)
	if failed {
		return result, nil
	}
	if result.Cursors == nil {
		result.Cursors = map[string]string{}
	}
	for handle, cursor := range run.nextCursors {
		if !lost[pytext.Lower(handle)] {
			result.Cursors[handle] = cursor
		}
	}
	for _, p := range posts {
		if lost[pytext.Lower(p.author)] {
			continue
		}
		row, err := p.row(raw)
		if err != nil {
			return contracts.XScan{}, err
		}
		result.Rows = append(result.Rows, row)
		result.Reports = append(result.Reports, p.reports()...)
	}
	return result, nil
}

func noText(text *string) string {
	if text == nil {
		return "None"
	}
	return ""
}

func (run actorRun) reports(failures []failure) []record.Record {
	evidence := map[string]record.Record{}
	for _, account := range run.accounts {
		if account.failed && len(account.diagnostics) > 0 {
			evidence[account.handle] = account.diagnostics
		}
	}
	reports := make([]record.Record, len(failures))
	for i, f := range failures {
		reports[i] = f.record()
		if f.account == nil {
			continue
		}
		if diagnostics, ok := evidence[*f.account]; ok {
			reports[i]["diagnostics"] = diagnostics
		}
	}
	return reports
}

func refused(diagnostics record.Record) bool {
	for _, value := range record.List(diagnostics, "attempts") {
		attempt, _ := value.(record.Record)
		if status, ok := record.Float(attempt, "status"); ok && status >= httpFailure {
			return true
		}
	}
	return false
}

func (p post) reports() []record.Record {
	var reports []record.Record
	for _, reference := range p.referenced {
		if !refused(reference.diagnostics) {
			continue
		}
		reports = append(reports, record.Record{
			"account": p.author,
			"reason":  either(reference.cause, "FAILED"),
			"referenced_post": record.Record{
				"relation": reference.relation, "id": reference.id, "url": reference.url, "in": p.url,
			},
			"diagnostics": reference.diagnostics,
		})
	}
	return reports
}
