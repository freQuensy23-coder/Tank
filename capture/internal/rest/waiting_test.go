package rest

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

type stuckExchange struct{ asked chan struct{} }

func (e stuckExchange) RoundTrip(req *http.Request) (*http.Response, error) {
	e.asked <- struct{}{}
	<-req.Context().Done()
	return nil, req.Context().Err()
}

func TestARequestDoesNotWaitForASharedAnswerLongerThanItsOwnTime(t *testing.T) {
	c, _, _ := newClient(t)
	stuck := stuckExchange{asked: make(chan struct{}, 2)}
	c.HTTP = &http.Client{Transport: stuck}
	body := map[string]any{"type": "metaAndAssetCtxs"}
	ask := func(ctx context.Context) <-chan error {
		answer := make(chan error, 1)
		go func() {
			_, err := c.Do(ctx, http.MethodPost, "https://api.hyperliquid.xyz/info", nil, body, 0)
			answer <- err
		}()
		return answer
	}
	long, stop := context.WithCancel(t.Context())
	first := ask(long)
	<-stuck.asked
	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	second := ask(short)
	select {
	case err := <-second:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Error("the request outlived its time behind another request")
	}
	stop()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}
