package codexgw

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type credentialsTask struct {
	done  chan struct{}
	value *credentials
	err   error
}

type refreshFailure struct {
	fingerprint string
	at          time.Duration
	err         *gatewayError
}

func (g *Gateway) credentials(ctx context.Context, rejected *credentials) (*credentials, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	task := &credentialsTask{done: make(chan struct{})}
	if !g.track(task) {
		return nil, fault.Runtime("The model gateway is closed")
	}
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), g.credentialsLimit)
	go func() {
		defer cancel()
		task.err = g.guard(func() (err error) {
			task.value, err = g.currentCredentials(detached, rejected)
			return err
		})
		g.mu.Lock()
		delete(g.tasks, task)
		g.mu.Unlock()
		close(task.done)
	}()
	select {
	case <-task.done:
		return task.value, task.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *Gateway) track(task *credentialsTask) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.closed {
		g.tasks[task] = struct{}{}
	}
	return !g.closed
}

func (g *Gateway) currentCredentials(ctx context.Context, rejected *credentials) (*credentials, error) {
	select {
	case g.refreshing <- struct{}{}:
		defer func() { <-g.refreshing }()
	case <-ctx.Done():
		return nil, errRefreshTimeout
	}
	current, err := g.load()
	if err != nil {
		return nil, err
	}
	forced := rejected != nil && current.fingerprint == rejected.fingerprint
	if !forced && !current.needsRefresh(g.clock.Now()) {
		return current, nil
	}
	if current.refresh == "" {
		return nil, errLoginRequired
	}
	if last := g.failure; last != nil && last.fingerprint == current.fingerprint &&
		g.clock.Mono()-last.at < sharedFailure {
		return nil, last.err
	}
	reason := "proactive_expiry"
	if forced {
		reason = "unauthorized_recovery"
	}
	renewed, err := g.rotate(ctx, current, reason)
	if err != nil {
		return nil, g.refreshFailed(ctx, current, reason, err)
	}
	g.failure = nil
	g.refreshes++
	g.log.Info(fmt.Sprintf("Codex OAuth refresh succeeded: reason=%s refreshes=%d", reason, g.refreshes))
	return renewed, nil
}

func (g *Gateway) refreshFailed(ctx context.Context, used *credentials, reason string, err error) error {
	var known *gatewayError
	if !errors.As(err, &known) {
		switch {
		case ctx.Err() != nil:
			return errRefreshTimeout
		case !httpx.IsHTTPError(err) && !fault.IsRefusal(err):
			return err
		}
		known = errRefreshFailed
	}
	g.failure = &refreshFailure{fingerprint: used.fingerprint, at: g.clock.Mono(), err: known}
	g.warn("Codex OAuth refresh failed: reason=%s code=%s", reason, known.code)
	return known
}

func (g *Gateway) rotate(ctx context.Context, used *credentials, reason string) (*credentials, error) {
	answer, err := g.exchange(ctx, used.refresh, reason)
	if err != nil {
		return nil, err
	}
	update, err := g.checkAnswer(answer)
	if err != nil {
		return nil, err
	}
	return g.persist(used, update)
}

func (g *Gateway) exchange(ctx context.Context, refresh, reason string) ([]byte, error) {
	body, err := record.Dumps(record.Object{
		{Key: "grant_type", Value: "refresh_token"},
		{Key: "client_id", Value: clientID},
		{Key: "refresh_token", Value: refresh},
		{Key: "refresh_reason", Value: reason},
	}, record.Style{Compact: true})
	if err != nil {
		return nil, err
	}
	resp, err := post(ctx, g.tokens, tokenURL, http.Header{
		"Content-Type": {"application/json"}, "Accept": nil, "User-Agent": nil,
	}, body)
	if err != nil {
		return nil, err
	}
	defer g.closeBody(resp.Body)
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return nil, errLoginRequired
	default:
		return nil, errRefreshFailed
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAuthBytes+1))
	switch {
	case len(raw) > maxAuthBytes:
		return nil, errRefreshInvalid
	case err != nil:
		return nil, httpx.Classify(err)
	}
	return raw, nil
}

func (g *Gateway) checkAnswer(raw []byte) (record.Object, error) {
	value, err := record.DecodeOrdered(raw)
	if err != nil {
		return nil, err
	}
	answer, ok := value.(record.Object)
	if !ok {
		return nil, errRefreshInvalid
	}
	if err := g.rememberTokens(answer); err != nil {
		return nil, err
	}
	given, _ := answer.Get("access_token")
	access := clean(given)
	if access == "" {
		return nil, errRefreshInvalid
	}
	_, inRange, err := expiryOf(access, epoch(g.clock.Now()))
	if err != nil {
		return nil, err
	}
	if !inRange {
		return nil, errRefreshInvalid
	}
	selected := record.Object{{Key: "access_token", Value: access}}
	for _, name := range tokenNames[1:] {
		given, present := answer.Get(name)
		if !present {
			continue
		}
		token := clean(given)
		if token == "" {
			return nil, errRefreshInvalid
		}
		if name == "id_token" {
			if _, err := claims(token); err != nil {
				return nil, err
			}
		}
		selected = append(selected, record.Field{Key: name, Value: token})
	}
	return selected, nil
}

func post(ctx context.Context, client *http.Client, url string, header http.Header, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header = header
	req.Header["Accept-Encoding"] = nil
	req.Header["Connection"] = nil
	resp, err := client.Do(req)
	if err != nil {
		return nil, httpx.Classify(err)
	}
	return resp, nil
}
