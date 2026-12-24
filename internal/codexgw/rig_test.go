package codexgw

import (
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const testKey = "FAKE-internal"

type logLines struct {
	mu   sync.Mutex
	kept []any
	text strings.Builder
}

var latency = regexp.MustCompile(`latency_ms=\d+`)

func (l *logLines) Enabled(context.Context, slog.Level) bool { return true }
func (l *logLines) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *logLines) WithGroup(string) slog.Handler            { return l }

func (l *logLines) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	level := map[slog.Level]string{slog.LevelInfo: "INFO", slog.LevelWarn: "WARNING", slog.LevelError: "ERROR"}[r.Level]
	l.kept = append(l.kept, []any{level, latency.ReplaceAllString(r.Message, "latency_ms=N")})
	l.text.WriteString(r.Message + "\n")
	r.Attrs(func(a slog.Attr) bool {
		l.text.WriteString(a.String() + "\n")
		return true
	})
	return nil
}

func (l *logLines) lines() []any {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]any{}, l.kept...)
}

func (l *logLines) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

type rig struct {
	t       *testing.T
	gateway *Gateway
	path    string
	clock   *clock.Fake
	log     *logLines
}

func newRig(t *testing.T, auth, key string, transport http.RoundTripper) *rig {
	t.Helper()
	directory := t.TempDir()
	r := &rig{t: t, path: filepath.Join(directory, "FAKE-auth.json"), log: &logLines{}}
	r.clock = clock.NewFake(testkit.Now().Add(123456000))
	r.write(auth)
	gen, err := config.NewTestGeneration(config.Settings{
		GatewayHost: "127.0.0.1", GatewayKey: config.Secret(key), CodexAuthPath: r.path,
	}, nil, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	r.gateway, err = New(Deps{Gen: gen, Clock: r.clock, Log: slog.New(r.log), Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) write(text string) {
	r.t.Helper()
	if err := os.WriteFile(r.path, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read() record.Record {
	r.t.Helper()
	raw, err := os.ReadFile(r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	document, err := record.DecodeRecord(raw)
	if err != nil {
		r.t.Fatal(err)
	}
	return document
}

func fakeJWT(exp string) string {
	return "FAKE." + base64.RawURLEncoding.EncodeToString([]byte(`{"exp":`+exp+`}`)) + ".FAKE_SIGNATURE"
}

func authFile(access string) string {
	return `{"auth_mode":"chatgpt","tokens":{"access_token":"` + access +
		`","refresh_token":"FAKE-refresh","account_id":"FAKE-account"},"last_refresh":"` + timeprec.ISO(testkit.Now()) + `"}`
}

const farExpiry, nextExpiry, pastExpiry = "4102444800", "4102444801", "1"
