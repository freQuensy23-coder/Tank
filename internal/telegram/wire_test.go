package telegram_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/testkit/botapi"
)

const wireToken = "12345:wire-test"

func telegramCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	now := clock.System{}.Now()
	shape := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{"api.telegram.org"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, shape, shape, key.Public(), key)
	must(t, err)
	path := filepath.Join(t.TempDir(), "roots.pem")
	must(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	t.Setenv("SSL_CERT_FILE", path)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func tunnelTo(t *testing.T, address string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = from.Close() }()
				in := bufio.NewReader(from)
				req, err := http.ReadRequest(in)
				if err != nil || req.Method != http.MethodConnect || req.Host != "api.telegram.org:443" {
					return
				}
				to, err := net.Dial("tcp", address)
				if err != nil {
					return
				}
				defer func() { _ = to.Close() }()
				_, _ = io.WriteString(from, "HTTP/1.1 200 OK\r\n\r\n")
				go func() { _, _ = io.Copy(to, in) }()
				_, _ = io.Copy(from, to)
			}()
		}
	}()
	return "http://" + listener.Addr().String()
}

func TestTheClientOverTLSAndHTTP2(t *testing.T) {
	bot := botapi.New(t, wireToken)
	bot.AddChat(botapi.Chat{ID: -5, Name: "chat"})
	bot.AddFile("f", "a.bin", bytes.Repeat([]byte("x"), botapi.MostDownload), 0)
	var second atomic.Int32
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		if req.ProtoMajor == 2 {
			second.Add(1)
		}
		bot.ServeHTTP(out, req)
	}))
	front.EnableHTTP2 = true
	front.TLS = &tls.Config{Certificates: []tls.Certificate{telegramCertificate(t)}, MinVersion: tls.VersionTLS12}
	front.StartTLS()
	t.Cleanup(front.Close)
	t.Setenv("HTTPS_PROXY", tunnelTo(t, front.Listener.Addr().String()))
	t.Setenv("NO_PROXY", "")

	client, err := client(t, wireToken, nil)
	must(t, err)
	ctx := testkit.Context(t)
	sent, err := client.SendText(ctx, contracts.TextMessage{ChatID: -5, Text: "one"})
	must(t, err)
	must(t, client.EditText(ctx, -5, sent.MessageID, "<b>two</b>"))
	content := bytes.Repeat([]byte{0, 1, 2, 3}, 45<<18)
	file, err := client.SendDocument(ctx, contracts.FileMessage{ChatID: -5, Filename: "big.bin", Content: content})
	must(t, err)
	if m := bot.Message(-5, file.MessageID); !bytes.Equal(m.File, content) {
		t.Error("the file arrived changed")
	}
	data, err := client.Download(ctx, "f", botapi.MostDownload)
	must(t, err)
	if len(data) != botapi.MostDownload {
		t.Errorf("%d bytes", len(data))
	}
	bot.Fail("sendMessage", botapi.Fault{Accept: true})
	if _, err := client.SendText(ctx, contracts.TextMessage{ChatID: -5, Text: "three"}); err == nil {
		t.Error("a dropped connection was taken for an answer")
	}
	if texts := len(bot.Messages(-5)); texts != 3 {
		t.Errorf("%d messages: the client must not repeat a request by itself", texts)
	}
	bot.Fail("editMessageText", botapi.Fault{Hang: true})
	system := clock.System{}
	started := system.Mono()
	if err := client.EditText(ctx, -5, sent.MessageID, "four"); err == nil {
		t.Error("silence was taken for an answer")
	}
	if waited := system.Mono() - started; waited < 7*time.Second || waited > 25*time.Second {
		t.Errorf("waited %s for a silent Telegram", waited)
	}
	polling, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := client.GetUpdates(polling, 0, 20*time.Second)
		done <- err
	}()
	testkit.Eventually(t, 20*time.Second, func() bool { return second.Load() >= 8 })
	stop()
	select {
	case err := <-done:
		if err == nil {
			t.Error("an interrupted poll has no error")
		}
	case <-time.After(15 * time.Second):
		t.Error("the poll does not stop")
	}
	if second.Load() == 0 {
		t.Error("HTTP/2 was not used")
	}
}
