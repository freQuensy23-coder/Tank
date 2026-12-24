package sources

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	articleSlots    = 4
	defaultFastRead = 15
	recordTimeout   = 10 * time.Second
)

type Deps struct {
	Store        *store.Store
	Gen          *config.Generation
	Clock        clock.Clock
	Log          *slog.Logger
	Budgets      *ratebudget.Budgets
	Transport    http.RoundTripper
	Lost         <-chan struct{}
	Capture      contracts.Capture
	SourceParser contracts.SourceParser
	SourcePolicy contracts.SourcePolicy
	XPosts       contracts.XPosts
	OpsCards     contracts.OpsCards
	Notices      contracts.Notices
	Wake         func()
}

type Service struct {
	Deps
	sources  []*source
	accounts map[string]record.Record
	handles  []string
	limits   *limits
	filings  *sourceparse.FilingMatcher
	http     *http.Client
	fast     time.Duration
	articles *workloop.Loop[string, rows.Item]
	signal   chan struct{}

	mu      sync.Mutex
	running map[*feed]bool
	tried   map[*feed]time.Time
}

var _ contracts.Sources = (*Service)(nil)

func New(d Deps) (*Service, error) {
	if d.Store == nil || d.Gen == nil || d.Clock == nil || d.Budgets == nil || d.SourceParser == nil {
		return nil, fault.Config("The sources need a store, a configuration, a clock, request budgets and a parser")
	}
	registry, err := d.Gen.YAML("registry")
	if err != nil {
		return nil, err
	}
	if d.SourcePolicy == nil {
		if d.SourcePolicy, err = NewPolicy(d.Gen); err != nil {
			return nil, err
		}
	}
	found, err := configured(d.Gen)
	if err != nil {
		return nil, err
	}
	budgets, err := newLimits(d.Gen, d.Budgets, found)
	if err != nil {
		return nil, err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	d.Log = d.Log.With(redact.LoggerKey, "tank.sources")
	return &Service{
		Deps: d, sources: found, accounts: accountsOf(registry), handles: handlesOf(registry), limits: budgets,
		filings: sourceparse.NewFilingMatcher(registry),
		http: httpx.NewClient(httpx.Options{
			Connect: requestTimeout, ResponseHeader: requestTimeout, Read: requestTimeout, MaxRedirects: mostRedirects,
			Jar: jar, HTTP1Only: true, UseProxyEnv: true, UserAgent: d.Gen.Settings().UserAgent, Transport: d.Transport,
		}),
		fast: seconds(d.Gen.ThresholdFloat("escalated_interval_s", defaultFastRead)),
		articles: &workloop.Loop[string, rows.Item]{
			Name: "sources.articles", Slots: articleSlots, Clock: d.Clock, Log: d.Log, Lost: d.Lost,
		},
		signal: make(chan struct{}, 1), running: map[*feed]bool{}, tried: map[*feed]time.Time{},
	}, nil
}

func handlesOf(registry record.Record) []string {
	var names, found []string
	for _, account := range records(registry, "x_accounts") {
		name := record.Str(account, "handle")
		known := false
		for i := range names {
			if names[i] == handle(name) {
				known, found[i] = true, strings.TrimLeft(name, "@")
			}
		}
		if !known {
			names, found = append(names, handle(name)), append(found, strings.TrimLeft(name, "@"))
		}
	}
	return found
}

func (s *Service) Run(ctx context.Context) error {
	if s.Capture == nil || s.XPosts == nil || s.OpsCards == nil || s.Notices == nil {
		return fault.Config("Reading sources needs tank-capture, the X sensor, Ops cards and notices")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var reading error
	var group sync.WaitGroup
	group.Go(func() {
		if reading = s.articles.Run(ctx, articles{s}); reading != nil {
			stop()
		}
	})
	scheduling := s.schedule(ctx)
	stop()
	group.Wait()
	return errors.Join(scheduling, reading)
}

func (s *Service) settled(parent context.Context, write func(ctx context.Context) error) error {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	var helper sync.WaitGroup
	defer helper.Wait()
	defer cancel()
	helper.Go(func() {
		defer cancel()
		select {
		case <-ctx.Done():
			return
		case <-s.Lost:
			return
		case <-parent.Done():
		}
		grace, stop := context.WithTimeout(ctx, recordTimeout)
		defer stop()
		select {
		case <-grace.Done():
		case <-s.Lost:
		}
	})
	return write(ctx)
}
