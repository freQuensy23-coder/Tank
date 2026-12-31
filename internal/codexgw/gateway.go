package codexgw

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

const (
	responsesURL = "https://chatgpt.com/backend-api/codex/responses"
	tokenURL     = "https://auth.openai.com/oauth/token"
	clientID     = "app_EMoamEEZ73f0CkXaXp7hrann"

	connectLimit     = 15 * time.Second
	responseIdle     = 120 * time.Second
	tokenIdle        = 30 * time.Second
	credentialsLimit = 45 * time.Second
	shutdownGrace    = 5 * time.Second
	sharedFailure    = time.Second
)

var _ contracts.ModelGateway = (*Gateway)(nil)

type Deps struct {
	Gen          *config.Generation
	Clock        clock.Clock
	Log          *slog.Logger
	Transport    http.RoundTripper
	AllowedModel string
}

type Gateway struct {
	key          string
	address      string
	authPath     string
	upstreamURL  string
	upstreamKey  string
	allowedModel string
	clock        clock.Clock
	log          *slog.Logger
	model        *http.Client
	tokens       *http.Client
	secrets      *secretSet

	credentialsLimit time.Duration
	shutdownGrace    time.Duration
	rename           func(from, to string) error
	listening        func(net.Addr)

	refreshing chan struct{}
	failure    *refreshFailure
	refreshes  int

	mu     sync.Mutex
	tasks  map[*credentialsTask]struct{}
	closed bool
}

func New(d Deps) (*Gateway, error) {
	if d.Gen == nil || d.Clock == nil || d.Log == nil {
		return nil, fault.Config("The model gateway needs settings, a clock and a logger")
	}
	s := d.Gen.Settings()
	client := func(idle time.Duration) *http.Client {
		return httpx.NewClient(httpx.Options{
			Connect: connectLimit, Read: idle, HTTP1Only: true, Transport: d.Transport,
		})
	}
	allowed := strings.TrimSpace(d.AllowedModel)
	if allowed == "" {
		if agentCfg, err := d.Gen.Agent(); err == nil && strings.TrimSpace(agentCfg.ModelID) != "" {
			allowed = strings.TrimSpace(agentCfg.ModelID)
		} else {
			allowed = defaultModel
		}
	}
	return &Gateway{
		key:              s.GatewayKey.Reveal(),
		address:          net.JoinHostPort(s.GatewayHost, strconv.Itoa(s.GatewayPort)),
		authPath:         s.CodexAuthPath,
		upstreamURL:      strings.TrimSpace(s.CodexUpstreamURL),
		upstreamKey:      s.CodexUpstreamKey.Reveal(),
		allowedModel:     allowed,
		clock:            d.Clock,
		log:              d.Log.With(redact.LoggerKey, "tank.codex_gateway"),
		model:            client(responseIdle),
		tokens:           client(tokenIdle),
		secrets:          &secretSet{},
		credentialsLimit: credentialsLimit,
		shutdownGrace:    shutdownGrace,
		rename:           os.Rename,
		listening:        func(net.Addr) {},
		refreshing:       make(chan struct{}, 1),
		tasks:            map[*credentialsTask]struct{}{},
	}, nil
}

func (g *Gateway) Preflight(context.Context) error {
	if g.key != "" {
		if clean(g.key) == "" {
			return errKeyMissing
		}
		if err := g.secrets.remember(g.key); err != nil {
			return errKeyMissing
		}
	}
	if g.upstreamURL != "" {
		parsed, err := url.Parse(g.upstreamURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || clean(g.upstreamKey) == "" {
			return errUpstreamConfig
		}
		if err := g.secrets.remember(g.upstreamKey); err != nil {
			return errUpstreamConfig
		}
		return nil
	}
	current, err := g.load()
	if err != nil {
		return err
	}
	if current.needsRefresh(g.clock.Now()) && current.refresh == "" {
		return errLoginRequired
	}
	return nil
}

func (g *Gateway) Run(ctx context.Context) error {
	if err := g.Preflight(ctx); err != nil {
		return err
	}
	g.reopen()
	defer g.release()
	if g.key == "" {
		<-ctx.Done()
		return nil
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", g.address)
	if err != nil {
		return err
	}
	requests, abort := context.WithCancel(context.WithoutCancel(ctx))
	defer abort()
	var running sync.RWMutex
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			running.RLock()
			defer running.RUnlock()
			g.serve(w, r)
		}),
		BaseContext: func(net.Listener) context.Context { return requests },
		ErrorLog:    log.New(io.Discard, "", 0),
	}
	served := make(chan error, 1)
	go func() {
		served <- g.guard(func() error { return server.Serve(listener) })
	}()
	g.listening(listener.Addr())
	select {
	case err := <-served:
		return errors.Join(err, server.Close())
	case <-ctx.Done():
	}
	grace, cancel := context.WithTimeout(requests, g.shutdownGrace)
	defer cancel()
	err = server.Shutdown(grace)
	if errors.Is(err, context.DeadlineExceeded) {
		err = server.Close()
	}
	abort()
	running.Lock()
	defer running.Unlock()
	<-served
	if err != nil {
		return errCloseFailed
	}
	return nil
}

func (g *Gateway) reopen() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = false
}

func (g *Gateway) release() {
	g.mu.Lock()
	g.closed = true
	waiting := make([]*credentialsTask, 0, len(g.tasks))
	for task := range g.tasks {
		waiting = append(waiting, task)
	}
	g.mu.Unlock()
	for _, task := range waiting {
		<-task.done
	}
	g.model.CloseIdleConnections()
	g.tokens.CloseIdleConnections()
}

func (g *Gateway) guard(work func() error) (err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fault.Wrap(fault.Panic, nil, "%s", fault.Panic)
			g.log.Error("Codex gateway panicked", "error", string(fault.Panic), "site", fault.PanicSite())
		}
	}()
	return work()
}

func (g *Gateway) warn(format string, args ...any) {
	g.log.Warn(fmt.Sprintf(format, args...))
}

func (g *Gateway) closeBody(body io.Closer) {
	if body.Close() != nil {
		g.log.Warn("Codex upstream response cleanup failed")
	}
}
