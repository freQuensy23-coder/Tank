package entryerrors

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	RunFailure   = "APIFY_RUN_HTTP_ERROR"
	XListFailure = "X_LIST_RUN_ERROR"
	KeptDays     = 90

	runKeyPrefix  = "apify:"
	listKeyPrefix = "xlist:"
	noticePrefix  = "entry-errors:"
	keyTime       = "20060102T150405"
)

var digits = regexp.MustCompile(`\p{Nd}+`)

func Key(sourceID, feedURL string, e contracts.EntryError) (string, error) {
	if e.Reason == RunFailure {
		return runKeyPrefix + record.PyStr(record.Path(e.Extra, "response", "status")), nil
	}
	if e.Reason == XListFailure {
		return listKeyPrefix + digits.ReplaceAllString(e.Error, "#"), nil
	}
	fields := record.Record{
		"source_id": sourceID,
		"feed":      feedURL,
		"reason":    digits.ReplaceAllString(e.Reason, "#"),
	}
	account, ofAccount := e.Extra["account"]
	switch {
	case e.EntrySHA256 != "":
		fields["entry_sha256"] = e.EntrySHA256
	case e.ProposalID != "":
		fields["proposal_id"] = e.ProposalID
	case record.Truthy(e.Extra["referenced_post"]):
		fields["referenced_post"] = record.Path(e.Extra, "referenced_post", "id")
	case ofAccount:
		fields["account"] = pytext.Lower(shown(account))
	default:
		fields["error"] = digits.ReplaceAllString(e.Error, "#")
	}
	return record.SHA256(fields)
}

func NoticeKey(sourceID string, keys []string, at time.Time) (string, error) {
	listed := make([]any, len(keys))
	for i, key := range slices.Sorted(slices.Values(keys)) {
		listed[i] = key
	}
	digest, err := record.SHA256(listed)
	return noticePrefix + sourceID + ":" + digest + ":" + at.UTC().Format(keyTime), err
}

func Fresh(
	sourceID, feedURL string, errs []contracts.EntryError, reported map[string]string,
) (fresh []contracts.EntryError, freshKeys, seen []string, err error) {
	for _, e := range errs {
		key, err := Key(sourceID, feedURL, e)
		if err != nil {
			return nil, nil, nil, err
		}
		if slices.Contains(seen, key) {
			continue
		}
		seen = append(seen, key)
		if _, known := reported[key]; !known {
			fresh, freshKeys = append(fresh, e), append(freshKeys, key)
		}
	}
	return fresh, freshKeys, seen, nil
}

func Remember(
	reported map[string]string, seen []string, readOK bool, at time.Time,
) (next map[string]string, changed bool) {
	today := at.UTC().Format(time.DateOnly)
	oldest := at.UTC().AddDate(0, 0, -KeptDays).Format(time.DateOnly)
	next = maps.Clone(reported)
	if next == nil {
		next = map[string]string{}
	}
	for _, key := range seen {
		next[key] = today
	}
	maps.DeleteFunc(next, func(key, last string) bool {
		return last < oldest || readOK && (strings.HasPrefix(key, runKeyPrefix) || strings.HasPrefix(key, listKeyPrefix))
	})
	return next, !maps.Equal(next, reported)
}

func FromReport(report record.Record) contracts.EntryError {
	e := contracts.EntryError{
		Reason: shown(report["reason"]), Error: shown(report["error"]), Extra: record.Record{},
	}
	for key, value := range report {
		if key != "reason" && key != "error" {
			e.Extra[key] = value
		}
	}
	return e
}

func shown(v any) string {
	if !record.Truthy(v) {
		return ""
	}
	return record.PyStr(v)
}
