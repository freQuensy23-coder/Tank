package sources

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	probeSlots = 4
	probePause = 500 * time.Millisecond
)

func (s *Service) probe(ctx context.Context) []record.Record {
	feeds := s.feeds()
	results := make([]record.Record, len(feeds))
	slots := make(chan struct{}, probeSlots)
	hosts := map[string]*sync.Mutex{}
	for _, f := range feeds {
		hosts[hostOf(f.url)] = &sync.Mutex{}
	}
	for i, f := range feeds {
		results[i] = s.probed(f)
		if f.source.id == socialSource {
			results[i]["reason"] = "X runs through a paid Apify actor run; excluded from the HTTP smoke"
			timeprec.CollectionClock(s.Clock.Now()).Into(results[i], "finished_at")
		}
	}
	var group sync.WaitGroup
	for i, f := range feeds {
		if f.source.id == socialSource {
			continue
		}
		group.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			host := hosts[hostOf(f.url)]
			host.Lock()
			defer host.Unlock()
			if err := fault.Guard(func() error { return s.try(ctx, f, results[i]) }); err != nil {
				explain(results[i], err)
			}
			timeprec.CollectionClock(s.Clock.Now()).Into(results[i], "finished_at")
			_ = s.Clock.Sleep(ctx, probePause)
		})
	}
	group.Wait()
	return results
}

func (s *Service) probed(f *feed) record.Record {
	method := record.Str(f.config, "method")
	if method == "" {
		method = http.MethodGet
	}
	result := record.Record{
		"source_id": f.source.id, "feed_index": f.index, "url": f.url, "kind": f.config["kind"], "status": "UNAVAILABLE",
		"method": method, "item_count": nil, "config_version": s.Gen.ConfigVersion(), "code_version": s.Gen.CodeVersion(),
	}
	timeprec.CollectionClock(s.Clock.Now()).Into(result, "started_at")
	return result
}

func explain(result record.Record, err error) {
	var status *httpx.StatusError
	switch {
	case errors.As(err, &status):
		result["status"], result["reason"] = "HTTP_ERROR", "HTTP "+decimal(status.Status)
	case httpx.IsRequestError(err):
		result["status"], result["reason"] = "NETWORK_ERROR", fault.KindOf(err)+": "+err.Error()
	default:
		result["status"], result["reason"] = "PARSE_ERROR", fault.KindOf(err)+": "+err.Error()
	}
}

func (s *Service) try(ctx context.Context, f *feed, result record.Record) error {
	if err := s.limits.acquire(ctx, f.request); err != nil {
		return err
	}
	r := f.request
	r.headers = nil
	found, err := s.send(ctx, r, f.source.id)
	if found != nil {
		result["http_status"], result["response_content_type"] = found.status, nil
		if found.content != "" {
			result["response_content_type"] = found.content
		}
		result["payload_sha256"], result["response_bytes"] = found.sha, len(found.payload)
	}
	if err != nil {
		return err
	}
	if found.unchanged {
		result["status"], result["reason"] = "HTTP_ERROR", "HTTP "+decimal(found.status)
		return nil
	}
	count, broken, err := s.parsed(f, found.payload)
	if err != nil {
		return err
	}
	result["item_count"] = count
	if len(broken) > 0 {
		result["parser_entry_errors"] = shownErrors(broken)
		return fault.Value("Publisher entries contain parser errors; valid siblings retained")
	}
	result["status"] = "PASS"
	if count == 0 {
		result["status"] = "PASS_EMPTY"
	}
	result["validation"] = "Current configured endpoint and source-specific parser; no alternate discovery"
	return nil
}

func (s *Service) parsed(f *feed, payload []byte) (count int, broken []contracts.EntryError, err error) {
	switch f.kind {
	case "rss", "atom":
		parsed, err := s.SourceParser.Feeds(payload, f.source.id, f.config)
		return len(parsed.Rows), parsed.Errors, err
	case "html", "rendered_html", "rendered":
		links, err := s.SourceParser.ArticleLinks(payload, f.config)
		return len(links), nil, err
	case "instruments":
		listed, err := s.SourceParser.Instruments(payload, f.config)
		if err == nil && len(listed) == 0 {
			err = fault.Value("Empty instrument list: cannot validate listing coverage")
		}
		return len(listed), nil, err
	}
	parsed, err := s.SourceParser.JSONItems(payload, f.source.id)
	return len(parsed.Rows), parsed.Errors, err
}

func shownErrors(broken []contracts.EntryError) []any {
	shown := make([]any, len(broken))
	for i, one := range broken {
		row := record.Record{"reason": one.Reason}
		if one.EntryIndex != nil {
			row["entry_index"], row["entry_sha256"], row["entry"] = *one.EntryIndex, one.EntrySHA256, one.Entry
		}
		if one.Error != "" {
			row["error"] = one.Error
		}
		shown[i] = row
	}
	return shown
}
