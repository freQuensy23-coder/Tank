package market

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type oneAddress struct{}

func (oneAddress) LookupHost(context.Context, string) ([]string, error) {
	return []string{"127.0.0.1"}, nil
}

type captureServer struct {
	streams  []captureapi.StreamState
	gone     bool
	refusal  string
	repaired []captureapi.RepairRequest
	asked    int
}

func (c *captureServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.asked++
	switch {
	case c.gone:
		w.WriteHeader(http.StatusServiceUnavailable)
	case c.refusal != "":
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(captureapi.Failure{Reason: c.refusal})
	case r.URL.Path == "/streams":
		_ = json.NewEncoder(w).Encode(captureapi.StreamsResponse{Now: testkit.Now(), Streams: c.streams})
	default:
		var asked captureapi.RepairRequest
		_ = json.NewDecoder(r.Body).Decode(&asked)
		c.repaired = append(c.repaired, asked)
		_ = json.NewEncoder(w).Encode(captureapi.RepairResponse{})
	}
}

type harness struct {
	*Service
	clock  *clock.Fake
	server *captureServer
	logs   bytes.Buffer
}

func generationOf(t *testing.T, settings config.Settings, documents record.Record) *config.Generation {
	t.Helper()
	files := map[string][]byte{}
	for name, document := range documents {
		text, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		files[name+".yaml"] = text
	}
	gen, err := config.NewTestGeneration(settings, files, "config", "code")
	if err != nil {
		t.Fatal(err)
	}
	return gen
}

func newHarness(t *testing.T, s *store.Store, series *clickhouse.Client, gen *config.Generation) *harness {
	t.Helper()
	h := &harness{clock: testkit.Clock(), server: &captureServer{}}
	client, err := captureclient.New(captureclient.Deps{Resolver: oneAddress{}, Transport: testkit.Transport(t, h.server)})
	if err != nil {
		t.Fatal(err)
	}
	h.Service, err = New(Deps{
		Store: s, ClickHouse: series, Gen: gen, Clock: h.clock, Capture: client,
		Log: slog.New(redact.NewHandler(&h.logs, redact.NewSet(), slog.LevelInfo)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func smallDocuments() record.Record {
	listed := func(venue, market, kind, base, token string) record.Record {
		return record.Record{"instrument_id": venue + ":" + kind + ":" + base, "token_id": token, "venue": venue, "market_type": market, "metadata_status": liveVerified}
	}
	return record.Record{
		"registry": record.Record{
			"tokens": []any{
				record.Record{"token_id": "bitcoin:BTC", "symbol": "BTC", "sector": "BENCHMARK"},
				record.Record{"token_id": "uniswap:UNI", "symbol": "UNI", "sector": "DEX_EXECUTION"},
				record.Record{"token_id": "curve:CRV", "symbol": "CRV", "sector": "DEX_EXECUTION"},
			},
			"instruments": []any{
				listed("binance", "SPOT", "spot", "BTC", "bitcoin:BTC"), listed("binance", "SPOT", "spot", "UNI", "uniswap:UNI"),
				listed("binance", "PERP_LINEAR", "perp", "UNI", "uniswap:UNI"), listed("okx", "PERP_LINEAR", "perp", "UNI", "uniswap:UNI"),
				record.Record{"instrument_id": "kraken:spot:CRV", "token_id": "curve:CRV", "venue": "kraken", "market_type": "SPOT"},
			},
			"sector_baskets": []any{},
		},
		"semantics": record.Record{"metrics": []any{}},
	}
}

func offlineStore() *store.Store { return &store.Store{} }

func offlineSeries(t *testing.T) *clickhouse.Client {
	t.Helper()
	client, err := clickhouse.New("http://127.0.0.1:1", nil, nil, "mkt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func settings(replay bool) config.Settings { return config.Settings{Replay: replay} }
