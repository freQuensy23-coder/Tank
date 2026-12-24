package sources

import (
	"context"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/pyurl"
)

const (
	secProvider  = "sec.gov"
	minuteWindow = 60
)

type limits struct {
	budgets *ratebudget.Budgets
	rules   []record.Record
	hosts   map[string]float64
}

func newLimits(gen *config.Generation, budgets *ratebudget.Budgets, sources []*source) (*limits, error) {
	l := &limits{budgets: budgets, hosts: map[string]float64{}}
	if gen.Has("api_limits.yaml") {
		configured, err := gen.YAML("api_limits")
		if err != nil {
			return nil, err
		}
		l.rules = records(configured, "limits")
	}
	for _, s := range sources {
		for _, limit := range s.limits() {
			for _, f := range s.feeds {
				for _, address := range []string{f.url, record.Str(f.config, "official_index_url")} {
					host := hostOf(address)
					if known, ok := l.hosts[host]; host != "" && (!ok || limit < known) {
						l.hosts[host] = limit
					}
				}
			}
		}
	}
	return l, nil
}

func hostOf(address string) string {
	parts, err := pyurl.Split(address)
	if err != nil {
		return ""
	}
	return parts.Hostname()
}

func (l *limits) acquire(ctx context.Context, r request) error {
	host := hostOf(r.url)
	provider := host
	if strings.HasSuffix("."+host, "."+secProvider) {
		provider = secProvider
	}
	for _, rule := range l.rules {
		if record.Str(rule, "provider") != provider || httpx.IsExchangeHost(host) {
			continue
		}
		if most, ok := record.Float(rule, "tank_max_requests_per_s"); ok {
			if err := l.wait(ctx, provider, most, 1, 1, host); err != nil {
				return err
			}
		}
		if most, ok := record.Float(rule, "tank_max_weight_per_min"); ok {
			if err := l.wait(ctx, provider, most, minuteWindow, r.weight, host); err != nil {
				return err
			}
		}
	}
	most := slices.Clone(r.limits)
	if limit, ok := l.hosts[host]; ok {
		most = append(most, limit)
	}
	if len(most) == 0 {
		return nil
	}
	return l.wait(ctx, host, slices.Min(most), minuteWindow, 1, host)
}

func (l *limits) wait(ctx context.Context, key string, most, window, weight float64, host string) error {
	return l.budgets.Acquire(ctx, ratebudget.Bucket{Key: key, Capacity: most, Window: window},
		ratebudget.Options{Weight: weight, Host: host})
}
