package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/freQuensy23-coder/Tank/capture/internal/capture"
)

const (
	handshakeTime = 30 * time.Second
	frameLimit    = 32 << 20
)

func dial(userAgent string) capture.Dialer {
	dialer := websocket.Dialer{
		Proxy: http.ProxyFromEnvironment, HandshakeTimeout: handshakeTime,
		ReadBufferSize: 1 << 16, WriteBufferSize: 1 << 14,
	}
	return func(ctx context.Context, url string) (capture.Conn, error) {
		conn, resp, err := dialer.DialContext(ctx, url, http.Header{"User-Agent": []string{userAgent}})
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err != nil {
			if resp != nil {
				endpoint, _, _ := strings.Cut(url, "?")
				return nil, fmt.Errorf("%s: handshake HTTP %d", endpoint, resp.StatusCode)
			}
			return nil, err
		}
		conn.SetReadLimit(frameLimit)
		return conn, nil
	}
}
