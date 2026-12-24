package sources

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const defaultInterval = 60

type source struct {
	id, name string
	config   record.Record
	feeds    []*feed
}

type feed struct {
	source         *source
	index          int
	key, url, kind string
	interval       time.Duration
	config         record.Record
	request        request
	page           bool
}

type request struct {
	method, url string
	headers     map[string]string
	body        record.Object
	form        string
	limits      []float64
	weight      float64
}

func (f *feed) label() string { return f.source.id + ":" + decimal(f.index) }

func (r request) posts() bool { return strings.EqualFold(r.method, http.MethodPost) }

func (r request) json() (json.RawMessage, error) {
	if r.body == nil || !r.posts() {
		return nil, nil
	}
	return record.Dumps(r.body, record.Style{Compact: true})
}

func pageKind(kind string) bool {
	switch kind {
	case "html", "rendered", "rendered_html", "html_diff":
		return true
	}
	return false
}

func needsPage(sourceID, kind string) bool {
	return pageKind(kind) || sourceID == secSource || sourceID == binanceSource
}

func kindOf(source, feed record.Record) string {
	for _, value := range []any{feed["kind"], feed["format"], source["mode"]} {
		if value != nil {
			return pytext.Lower(record.PyStr(value))
		}
	}
	return "rss"
}

func configured(gen *config.Generation) ([]*source, error) {
	plain, err := gen.YAML("sources")
	if err != nil {
		return nil, err
	}
	written, err := gen.YAMLOrdered("sources")
	if err != nil {
		return nil, err
	}
	ordered := objects(written, "sources")
	var found []*source
	for i, entry := range records(plain, "sources") {
		s := &source{id: record.Str(entry, "source_id"), config: entry}
		if s.name = record.Str(entry, "name"); s.name == "" {
			s.name = s.id
		}
		if s.id == "" || slices.ContainsFunc(found, func(other *source) bool { return other.id == s.id }) {
			return nil, fault.Config("Every source in sources.yaml needs its own source_id")
		}
		written := objects(ordered[i], "feeds")
		for j, config := range records(entry, "feeds") {
			f, err := newFeed(s, j, config, written[j])
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(s.feeds, func(other *feed) bool { return other.key == f.key }) {
				return nil, fault.Config("Two feeds of %s have the same url or key", s.id)
			}
			s.feeds = append(s.feeds, f)
		}
		found = append(found, s)
	}
	return found, nil
}

func newFeed(s *source, index int, config record.Record, ordered record.Object) (*feed, error) {
	key, err := newsdb.FeedKey(config)
	if err != nil {
		return nil, err
	}
	f := &feed{
		source: s, index: index, key: key, url: record.Str(config, "url"), kind: kindOf(s.config, config), config: config,
	}
	if f.url == "" {
		return nil, fault.Config("A feed of %s has no url", s.id)
	}
	f.page = needsPage(s.id, f.kind)
	interval, ok := record.Float(config, "interval_s")
	if !ok {
		if interval, ok = record.Float(s.config, "interval_s"); !ok {
			interval = defaultInterval
		}
	}
	f.interval = seconds(interval)
	f.request = request{method: http.MethodGet, url: f.url, headers: map[string]string{}, limits: s.limits()}
	if method := record.Str(config, "method"); method != "" {
		f.request.method = strings.ToUpper(method)
	}
	for name, value := range record.Map(config, "headers") {
		f.request.headers[name] = record.PyStr(value)
	}
	if limit, ok := record.Float(config, "requests_per_minute"); ok {
		f.request.limits = append(f.request.limits, limit)
	}
	f.request.weight, _ = record.Float(config, "request_weight")
	body, _ := ordered.Get("body")
	f.request.body, _ = body.(record.Object)
	form, _ := ordered.Get("form")
	fields, _ := form.(record.Object)
	f.request.form = formBody(fields)
	return f, nil
}

func (s *source) limits() []float64 {
	if limit, ok := record.Float(record.Map(s.config, "limits"), "rate_per_min"); ok {
		return []float64{limit}
	}
	return nil
}

func objects(value any, name string) []record.Object {
	object, _ := value.(record.Object)
	listed, _ := object.Get(name)
	values, _ := listed.([]any)
	var found []record.Object
	for _, entry := range values {
		if row, ok := entry.(record.Object); ok {
			found = append(found, row)
		}
	}
	return found
}

func formBody(fields record.Object) string {
	var pairs []string
	add := func(name string, value any) {
		text := ""
		switch v := value.(type) {
		case nil:
		case bool:
			text = "false"
			if v {
				text = "true"
			}
		default:
			text = record.PyStr(v)
		}
		pairs = append(pairs, url.QueryEscape(name)+"="+url.QueryEscape(text))
	}
	for name, value := range fields.Items() {
		if list, ok := value.([]any); ok {
			for _, one := range list {
				add(name, one)
			}
			continue
		}
		add(name, value)
	}
	return strings.Join(pairs, "&")
}

func seconds(n float64) time.Duration { return time.Duration(n * float64(time.Second)) }

func (s *Service) find(sourceID string, named *string) (*source, *feed) {
	at := slices.IndexFunc(s.sources, func(one *source) bool { return one.id == sourceID })
	if at < 0 {
		return nil, nil
	}
	found := s.sources[at]
	for _, f := range found.feeds {
		if named != nil && (f.url == *named || f.key == *named) {
			return found, f
		}
	}
	return found, nil
}
