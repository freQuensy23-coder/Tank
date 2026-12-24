package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"gopkg.in/yaml.v3"
)

func TestTheHealthcheckAsksTheConfiguredPort(t *testing.T) {
	web := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	target, err := url.Parse(web.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TANK_CAPTURE_HEALTH_ADDR", ":"+target.Port())
	if healthcheck("/healthz") != 0 || healthcheck("/readyz") != 1 {
		t.Fatal("wrong exit code")
	}
	web.Close()
	if healthcheck("/healthz") != 1 {
		t.Fatal("nobody answers")
	}
}

func TestTheMarketClientNeedsItsAddress(t *testing.T) {
	if _, err := marketClient("postgresql://tank:p@db/tank", ""); err == nil || err.Error() != "TANK_CLICKHOUSE_URL is not set" {
		t.Fatal(err)
	}
	if _, err := marketClient("postgresql://tank:%zz@db/tank", "http://tank@ch:8123"); err == nil || strings.Contains(err.Error(), "zz") {
		t.Fatal(err)
	}
	if client, err := marketClient("postgresql://tank:p@db/tank", "http://tank@ch:8123"); err != nil || client.Database() != "mkt" {
		t.Fatal(err)
	}
}

func TestOnlyAFailedStartIsExplained(t *testing.T) {
	t.Setenv("TANK_DATABASE_URL", "")
	t.Setenv("TANK_DB_PASSWORD", "hunter22secret")
	var out bytes.Buffer
	explain(&out, errors.New("a row"))
	explain(&out, setupError{errors.New("no tables for hunter22secret")})
	if text := out.String(); !strings.HasPrefix(text, "Error: no tables for ") || strings.Contains(text, "hunter22secret") || strings.Contains(text, "a row") {
		t.Fatal(text)
	}
}

func TestARefusedHandshakeNamesTheEndpointWithoutItsQuery(t *testing.T) {
	web := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	endpoint := "ws" + strings.TrimPrefix(web.URL, "http") + "/ws"
	if _, err := dial("test")(t.Context(), endpoint+"?token=x"); err == nil || err.Error() != endpoint+": handshake HTTP 403" {
		t.Fatal(err)
	}
}

func TestProfilesStayInsideTheContainer(t *testing.T) {
	host, _, err := net.SplitHostPort(profileAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal(profileAddr)
	}
	if response, err := http.Get(testkit.Server(t, profiler()).URL + "/debug/pprof/"); err != nil || response.StatusCode != http.StatusOK || response.Body.Close() != nil {
		t.Fatal(err)
	}
}

func TestAShutdownThatHangsIsAborted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		aborted := 0
		r := &running{process: process{clock: clock.System{}, log: slog.New(slog.NewJSONHandler(&log, nil)), abort: func() { aborted++ }}}
		r.ctx, r.cancel = context.WithCancelCause(t.Context())
		finished, finish := context.WithCancel(t.Context())
		finish()
		r.limitShutdown(finished)
		r.cancel(nil)
		finished, finish = context.WithTimeout(t.Context(), shutdownLimit-time.Second)
		defer finish()
		r.limitShutdown(finished)
		if aborted != 0 {
			t.Fatal("aborted a shutdown that ended in time")
		}
		r.limitShutdown(t.Context())
		if aborted != 1 || !strings.Contains(log.String(), "shutdown exceeded its limit") || !strings.Contains(log.String(), "goroutine ") {
			t.Fatal(aborted, log.String())
		}
	})
}

func TestAHungShutdownIsReportedBeforeDockerKillsTheProcess(t *testing.T) {
	text, err := os.ReadFile("../../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var compose struct {
		Services map[string]struct {
			Grace string `yaml:"stop_grace_period"`
		}
	}
	if err := yaml.Unmarshal(text, &compose); err != nil {
		t.Fatal(err)
	}
	grace, err := time.ParseDuration(compose.Services["tank-capture"].Grace)
	if err != nil || shutdownLimit >= grace {
		t.Fatalf("limit %s, grace period %s, %v", shutdownLimit, grace, err)
	}
}
