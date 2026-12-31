package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// --- Data Model for Scenario World Spec ---

type WorldSpec struct {
	ScenarioID        string       `json:"scenario_id"`
	BaseTimeOffsetS   int64        `json:"base_time_offset_s"`
	Feeds             []FeedItem   `json:"feeds"`
	XPosts            []XPost      `json:"x_posts"`
	WebPages          []WebPage    `json:"web_pages"`
	APIRoutes         []APIRoute   `json:"api_routes"`
	RoutingKeywords   []string     `json:"routing_keywords"`
	ActiveTokens      []string     `json:"active_tokens"`
	ActiveInstruments []StreamInfo `json:"active_instruments"`
	Live              *LiveWorld   `json:"live"`
}

type StreamInfo struct {
	InstrumentID string `json:"instrument_id"`
	TokenID      string `json:"token_id"`
	Venue        string `json:"venue"`
	MarketType   string `json:"market_type"`
}

type FeedItem struct {
	Phase        int            `json:"phase"`     // 0=baseline, 1=trigger, 2=follow-up
	MaxPhase     int            `json:"max_phase"` // 0=no upper bound
	SourceID     string         `json:"source_id"` // e.g. S09, S15, S23, S33, S34
	FeedHost     string         `json:"feed_host"` // e.g. blog.uniswap.org, www.coindesk.com
	FeedPath     string         `json:"feed_path"` // e.g. /latest.rss, /feed/
	Kind         string         `json:"kind"`      // rss, atom, json_binance, json_bybit, json_fedreg, graphql_snapshot, html_index
	GUID         string         `json:"guid"`
	Title        string         `json:"title"`
	URL          string         `json:"url"`
	Summary      string         `json:"summary"`
	BodyHTML     string         `json:"body_html"`
	BodyText     string         `json:"body_text"`
	PubOffsetMin int            `json:"pub_offset_min"` // relative to phase activation time (e.g. -2 means 2m ago; -8640 means 6 days ago)
	PublishedAt  string         `json:"published_at"`   // the real time of a real item, in place of the offset
	Extra        map[string]any `json:"extra,omitempty"`
}

type XRefPost struct {
	Relation     string `json:"relation"` // quoted, replied_to, linked
	ID           string `json:"id"`
	Author       string `json:"author"`
	URL          string `json:"url"`
	Text         string `json:"text"`
	PubOffsetMin int    `json:"pub_offset_min"`
	PublishedAt  string `json:"published_at"`
}

type XPost struct {
	Phase        int        `json:"phase"`
	ID           string     `json:"id"`
	Author       string     `json:"author"`
	Text         string     `json:"text"`
	URL          string     `json:"url"`
	PubOffsetMin int        `json:"pub_offset_min"`
	PublishedAt  string     `json:"published_at"`
	Referenced   []XRefPost `json:"referenced,omitempty"`
}

type WebPage struct {
	ID          string   `json:"id"`
	Phase       int      `json:"phase"`
	MaxPhase    int      `json:"max_phase"`
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Snippet     string   `json:"snippet"`
	ContentType string   `json:"content_type"` // default text/html
	Body        string   `json:"body"`         // HTML or plain text or JSON
	PublishedAt string   `json:"published_at"` // optional explicit ISO date or relative offset string like "-6d", "-2h", "-5m"
	Keywords    []string `json:"keywords"`
	Searchable  *bool    `json:"searchable"`  // default true
	StatusCode  int      `json:"status_code"` // default 200
}

type APIRoute struct {
	ID           string            `json:"id"`
	Phase        int               `json:"phase"`
	MaxPhase     int               `json:"max_phase"`
	Host         string            `json:"host"`        // e.g. api.etherscan.io, api.llama.fi, mempool.space
	PathPrefix   string            `json:"path_prefix"` // exact or prefix
	QueryMatch   map[string]string `json:"query_match"` // subset of query params that must match (case-insensitive)
	BodyContains string            `json:"body_contains"`
	StatusCode   int               `json:"status_code"`
	ContentType  string            `json:"content_type"`
	Body         json.RawMessage   `json:"body"`
}

type SentTelegram struct {
	Seq       int    `json:"seq"`
	TS        string `json:"ts"`
	Method    string `json:"method"`
	ChatID    int64  `json:"chat_id"`
	MessageID int64  `json:"message_id"`
	ReplyTo   int64  `json:"reply_to,omitempty"`
	Text      string `json:"text,omitempty"`
	RawBody   string `json:"raw_body"`
}

type AuditEntry struct {
	TS          string `json:"ts"`
	Caller      string `json:"caller"` // "tank" or "sandbox"
	Method      string `json:"method"`
	Host        string `json:"host"`
	Path        string `json:"path"`
	Query       string `json:"query,omitempty"`
	Phase       int    `json:"phase"`
	Status      int    `json:"status"`
	Handler     string `json:"handler"`
	MatchedID   string `json:"matched_id,omitempty"`
	SearchQuery string `json:"search_query,omitempty"`
	SearchHits  int    `json:"search_hits,omitempty"`
	LatencyMS   int64  `json:"latency_ms"`
}

// --- Synonym / Alias Map for Smart Crypto Search ---

var cryptoSynonyms = map[string][]string{
	"btc": {"bitcoin", "satoshi", "patoshi"}, "bitcoin": {"btc"},
	"eth": {"ethereum", "ether"}, "ethereum": {"eth"},
	"uni": {"uniswap", "unichain", "unification"}, "uniswap": {"uni"},
	"cake": {"pancakeswap"}, "pancakeswap": {"cake"},
	"aero": {"aerodrome", "veaero", "dromos"}, "aerodrome": {"aero"},
	"crv": {"curve", "vecrv"}, "curve": {"crv"},
	"1inch": {"oneinch"}, "zrx": {"0x", "matcha"},
	"cow": {"cowswap", "cowprotocol"}, "cowswap": {"cow"},
	"hype": {"hyperliquid", "hip"}, "hyperliquid": {"hype"},
	"lit": {"lighter", "litentry", "heima"}, "lighter": {"lit"},
	"aave":   {"aavev3", "aavev4"},
	"morpho": {"metamorpho"},
	"eul":    {"euler"}, "euler": {"eul"},
	"ondo": {"ousg", "usdy"},
	"zro":  {"layerzero", "oft", "stargate"}, "layerzero": {"zro"},
	"qnt": {"quant", "overledger"}, "quant": {"qnt"},
	"avax": {"avalanche"}, "avalanche": {"avax"},
	"near": {"nearprotocol"},
	"xpl":  {"plasma"}, "plasma": {"xpl"},
	"ena": {"ethena", "usde", "sena"}, "ethena": {"ena"},
	"wld": {"world", "worldcoin", "worldpay", "tfh"}, "worldcoin": {"wld", "world"},
	"arkham":    {"arkhamintel", "arkhamintelligence"},
	"sec":       {"edgar", "securities"},
	"cftc":      {"commodities", "federalregister"},
	"robinhood": {"hood"},
	"blackrock": {"buidl"},
	"buyback":   {"repurchase", "burn", "treasury"},
	"hack":      {"exploit", "drain", "compromise", "breach", "vulnerability"},
	"exploit":   {"hack", "drain", "compromise"},
	"denial":    {"denied", "false", "fake", "compromised", "retracted", "debunked"},
}

var stopWords = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true, "of": true, "to": true,
	"in": true, "on": true, "for": true, "is": true, "are": true, "was": true, "with": true,
	"by": true, "at": true, "from": true, "as": true, "that": true, "this": true, "be": true,
	"it": true, "not": true, "has": true, "have": true, "about": true, "into": true,
}

var wordRe = regexp.MustCompile(`[a-z0-9_]+`)

func tokenize(s string) []string {
	raw := wordRe.FindAllString(strings.ToLower(s), -1)
	out := make([]string, 0, len(raw))
	for _, w := range raw {
		if len(w) > 1 && !stopWords[w] {
			out = append(out, w)
		}
	}
	return out
}

// --- Server State ---

type Server struct {
	mu         sync.RWMutex
	phase      int
	phaseTimes map[int]time.Time
	spec       WorldSpec
	bgPages    []WebPage
	bgAPIs     []APIRoute
	sentTG     []SentTelegram
	tgUpdates  []map[string]any
	xPollCount int
	auditFile  *os.File
	auditMu    sync.Mutex

	caCert    *x509.Certificate
	caKey     *rsa.PrivateKey
	certMu    sync.Mutex
	certCache map[string]*tls.Certificate

	live *livePages
}

func newServer(specPath, bgPath, caCertPath, caKeyPath, auditPath string) (*Server, error) {
	rawSpec, err := os.ReadFile(specPath)
	if err != nil {
		return nil, fmt.Errorf("read spec: %w", err)
	}
	var spec WorldSpec
	if err := json.Unmarshal(rawSpec, &spec); err != nil {
		return nil, fmt.Errorf("parse spec: %w", err)
	}

	s := &Server{
		phase:      0,
		phaseTimes: map[int]time.Time{0: worldNow().UTC()},
		spec:       spec,
		certCache:  map[string]*tls.Certificate{},
	}

	if bgPath != "" {
		if rawBg, err := os.ReadFile(bgPath); err == nil {
			var bg struct {
				WebPages  []WebPage  `json:"web_pages"`
				APIRoutes []APIRoute `json:"api_routes"`
			}
			if err := json.Unmarshal(rawBg, &bg); err != nil {
				return nil, fmt.Errorf("parse background corpus: %w", err)
			}
			s.bgPages = bg.WebPages
			s.bgAPIs = bg.APIRoutes
		}
	}

	if caCertPath != "" && caKeyPath != "" {
		certPEM, err := os.ReadFile(caCertPath)
		if err != nil {
			return nil, fmt.Errorf("read CA cert: %w", err)
		}
		keyPEM, err := os.ReadFile(caKeyPath)
		if err != nil {
			return nil, fmt.Errorf("read CA key: %w", err)
		}
		cb, _ := pem.Decode(certPEM)
		kb, _ := pem.Decode(keyPEM)
		if cb == nil || kb == nil {
			return nil, fmt.Errorf("invalid CA PEM")
		}
		s.caCert, err = x509.ParseCertificate(cb.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse CA cert: %w", err)
		}
		if key, kErr := x509.ParsePKCS8PrivateKey(kb.Bytes); kErr == nil {
			s.caKey = key.(*rsa.PrivateKey)
		} else {
			s.caKey, err = x509.ParsePKCS1PrivateKey(kb.Bytes)
			if err != nil {
				return nil, fmt.Errorf("parse CA key: %w", err)
			}
		}
	}

	if auditPath != "" {
		_ = os.MkdirAll(filepathDir(auditPath), 0o755)
		f, err := os.OpenFile(auditPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, fmt.Errorf("open audit log: %w", err)
		}
		s.auditFile = f
	}
	return s, nil
}

func filepathDir(p string) string {
	idx := strings.LastIndex(p, "/")
	if idx <= 0 {
		return "."
	}
	return p[:idx]
}

func (s *Server) logAudit(e AuditEntry) {
	if s.auditFile == nil {
		return
	}
	e.TS = worldNow().UTC().Format(time.RFC3339Nano)
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	s.auditMu.Lock()
	_, _ = s.auditFile.Write(append(line, '\n'))
	s.auditMu.Unlock()
}

func (s *Server) currentPhase() (int, time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.phaseTimes[s.phase]
	if !ok {
		t = worldNow().UTC()
	}
	return s.phase, t
}

func (s *Server) phaseTime(p int) time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if t, ok := s.phaseTimes[p]; ok {
		return t
	}
	return worldNow().UTC()
}

func (s *Server) resolveTimestamp(phase int, offsetMin int) time.Time {
	base := s.phaseTime(phase)
	return base.Add(time.Duration(offsetMin) * time.Minute).UTC()
}

func (s *Server) published(phase, offsetMin int, exact string) time.Time {
	if at, ok := parseMoment(exact); ok {
		return at
	}
	return s.resolveTimestamp(phase, offsetMin)
}

func (s *Server) resolveDateExpr(expr string, phase int) time.Time {
	if expr == "" {
		return s.phaseTime(phase).Add(-2 * time.Minute)
	}
	if t, err := time.Parse(time.RFC3339, expr); err == nil {
		return t.UTC()
	}
	base := s.phaseTime(phase)
	if strings.HasPrefix(expr, "-") && len(expr) >= 3 {
		unit := expr[len(expr)-1]
		num, err := strconv.Atoi(expr[1 : len(expr)-1])
		if err == nil {
			switch unit {
			case 'm':
				return base.Add(-time.Duration(num) * time.Minute)
			case 'h':
				return base.Add(-time.Duration(num) * time.Hour)
			case 'd':
				return base.Add(-time.Duration(num) * 24 * time.Hour)
			}
		}
	}
	return base
}

func (s *Server) visible(phase, maxPhase int) bool {
	cur, _ := s.currentPhase()
	if phase > cur {
		return false
	}
	if maxPhase > 0 && cur > maxPhase {
		return false
	}
	return true
}

// --- TLS Dynamic Leaf Cert Minting for Sandbox HTTPS Proxy ---

func (s *Server) certForHost(host string) (*tls.Certificate, error) {
	hostOnly := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		hostOnly = h
	}
	s.certMu.Lock()
	if c, ok := s.certCache[hostOnly]; ok {
		s.certMu.Unlock()
		return c, nil
	}
	s.certMu.Unlock()

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: hostOnly},
		NotBefore:    worldNow().Add(-24 * time.Hour),
		NotAfter:     worldNow().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{hostOnly},
	}
	if ip := net.ParseIP(hostOnly); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, s.caCert, &priv.PublicKey, s.caKey)
	if err != nil {
		return nil, err
	}
	leaf := &tls.Certificate{
		Certificate: [][]byte{der, s.caCert.Raw},
		PrivateKey:  priv,
	}
	s.certMu.Lock()
	s.certCache[hostOnly] = leaf
	s.certMu.Unlock()
	return leaf, nil
}

// --- Main HTTP Handler (Handles Direct Tank Requests + HTTP Proxy + HTTPS CONNECT MITM) ---

func (s *Server) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodConnect {
		s.handleConnect(w, req)
		return
	}
	if strings.HasPrefix(req.URL.Path, "/__bench/") {
		s.handleControl(w, req)
		return
	}

	caller := req.Header.Get("X-Tank-Caller")
	host := req.Header.Get("X-Tank-Target-Host")
	if host == "" {
		// Standard HTTP proxy request from sandbox (e.g. GET http://example.com/path)
		if req.URL.Host != "" {
			host = req.URL.Host
		} else {
			host = req.Host
		}
		if caller == "" {
			caller = "sandbox"
		}
	}
	s.dispatch(w, req, caller, stripDefaultPort(host))
}

func stripDefaultPort(host string) string {
	h, p, err := net.SplitHostPort(host)
	if err != nil {
		return host
	}
	if p == "443" || p == "80" {
		return h
	}
	return host
}

func (s *Server) handleConnect(w http.ResponseWriter, req *http.Request) {
	targetHost := req.Host
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, _, err := hijacker.Hijack()
	if err != nil {
		return
	}
	_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	leaf, err := s.certForHost(targetHost)
	if err != nil {
		_ = clientConn.Close()
		return
	}
	tlsConn := tls.Server(clientConn, &tls.Config{
		Certificates: []tls.Certificate{*leaf},
	})
	if err := tlsConn.Handshake(); err != nil {
		_ = tlsConn.Close()
		return
	}
	defer func() { _ = tlsConn.Close() }()

	br := bufio.NewReader(tlsConn)
	for {
		_ = tlsConn.SetReadDeadline(time.Now().Add(30 * time.Second))
		innerReq, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		rec := newBufferedResponseWriter()
		h := innerReq.Host
		if h == "" {
			h = targetHost
		}
		s.dispatch(rec, innerReq, "sandbox", stripDefaultPort(h))
		_ = rec.writeHTTP(tlsConn, innerReq)
		if innerReq.Close || strings.EqualFold(innerReq.Header.Get("Connection"), "close") {
			return
		}
	}
}

type bufferedRW struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func newBufferedResponseWriter() *bufferedRW {
	return &bufferedRW{header: http.Header{}, code: http.StatusOK}
}
func (b *bufferedRW) Header() http.Header         { return b.header }
func (b *bufferedRW) WriteHeader(code int)        { b.code = code }
func (b *bufferedRW) Write(p []byte) (int, error) { return b.body.Write(p) }
func (b *bufferedRW) writeHTTP(w io.Writer, req *http.Request) error {
	resp := &http.Response{
		StatusCode:    b.code,
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        b.header,
		Body:          io.NopCloser(bytes.NewReader(b.body.Bytes())),
		ContentLength: int64(b.body.Len()),
		Request:       req,
	}
	return resp.Write(w)
}

// --- Control API ---

func (s *Server) handleControl(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.URL.Path {
	case "/__bench/phase":
		if req.Method == http.MethodPost {
			var body struct {
				Phase int `json:"phase"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			s.mu.Lock()
			s.phase = body.Phase
			if _, ok := s.phaseTimes[body.Phase]; !ok {
				s.phaseTimes[body.Phase] = worldNow().UTC()
			}
			s.mu.Unlock()
		}
		p, t := s.currentPhase()
		_ = json.NewEncoder(w).Encode(map[string]any{"phase": p, "since": t.Format(time.RFC3339)})
	case "/__bench/state":
		s.mu.RLock()
		defer s.mu.RUnlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"scenario_id":   s.spec.ScenarioID,
			"phase":         s.phase,
			"telegram_sent": s.sentTG,
			"x_polls":       s.xPollCount,
		})
	case "/__bench/reply":
		var body struct {
			ChatID  int64  `json:"chat_id"`
			ReplyTo int64  `json:"reply_to"`
			Text    string `json:"text"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		id := int64(100 + len(s.tgUpdates))
		s.tgUpdates = append(s.tgUpdates, map[string]any{
			"update_id": id,
			"message": map[string]any{
				"message_id": 9000 + id,
				"date":       worldNow().Unix(),
				"chat":       map[string]any{"id": body.ChatID},
				"from":       map[string]any{"id": 9},
				"text":       body.Text,
				"reply_to_message": map[string]any{
					"message_id": body.ReplyTo,
					"from":       map[string]any{"id": 7},
					"text":       "card",
				},
			},
		})
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "update_id": id})
	case "/__bench/healthz":
		_, _ = io.WriteString(w, `{"ok":true}`)
	default:
		http.NotFound(w, req)
	}
}

// --- Core Request Dispatcher ---

func (s *Server) dispatch(w http.ResponseWriter, req *http.Request, caller, host string) {
	started := time.Now()
	phase, _ := s.currentPhase()
	rawBody, _ := io.ReadAll(req.Body)
	req.Body = io.NopCloser(bytes.NewReader(rawBody))

	audit := AuditEntry{
		Caller: caller,
		Method: req.Method,
		Host:   host,
		Path:   req.URL.Path,
		Query:  req.URL.RawQuery,
		Phase:  phase,
	}

	var status int
	switch {
	case host == "api.telegram.org":
		audit.Handler = "telegram"
		status = s.handleTelegram(w, req, rawBody)
	case strings.HasSuffix(host, ".services.ai.azure.com"):
		audit.Handler = "decision1"
		status = s.handleDecision1(w, req, rawBody)
	case strings.Contains(host, "firecrawl"):
		audit.Handler = "firecrawl"
		var sq string
		var hits int
		status, sq, hits = s.handleFirecrawl(w, req, rawBody)
		audit.SearchQuery, audit.SearchHits = sq, hits
	case strings.Contains(host, "apify.com"):
		audit.Handler = "apify_x"
		status = s.handleApifyX(w, req, rawBody)
	case (strings.HasSuffix(host, ":8791") || strings.HasPrefix(host, "tank-capture")) && strings.HasPrefix(req.URL.Path, "/streams"):
		audit.Handler = "capture_streams"
		status = s.handleCaptureStreams(w)
	case (strings.HasSuffix(host, ":8791") || strings.HasPrefix(host, "tank-capture")) && strings.HasPrefix(req.URL.Path, "/repair"):
		audit.Handler = "capture_repair"
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"instruments":{}}`)
		status = 200
	case (strings.HasSuffix(host, ":8791") || strings.HasPrefix(host, "tank-capture")) && strings.HasPrefix(req.URL.Path, "/fetch"):
		audit.Handler = "capture_fetch"
		status = s.handleCaptureFetch(w, rawBody)
	default:
		// 1. Check API routes (scenario first, then background)
		if matched, code := s.handleAPIRoute(w, host, req.URL.Path, req.URL.Query(), rawBody); matched != "" {
			audit.Handler = "api_route"
			audit.MatchedID = matched
			status = code
		} else if matched, code := s.handleFeed(w, host, req.URL.Path, req.URL.Query(), rawBody); matched != "" {
			audit.Handler = "feed"
			audit.MatchedID = matched
			status = code
		} else if matched, code := s.handleWebPage(w, host, req.URL.Path, req.URL.RawQuery); matched != "" {
			audit.Handler = "web_page"
			audit.MatchedID = matched
			status = code
		} else if s.spec.Live != nil {
			audit.Handler, audit.MatchedID, status = s.serveLive(w, req, host, rawBody)
		} else if matched, code := s.handleDynamicFallback(w, host, req.URL.Path, req.URL.Query()); matched != "" {
			audit.Handler = "dynamic_fallback"
			audit.MatchedID = matched
			status = code
		} else {
			audit.Handler = "not_found"
			status = http.StatusNotFound
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, "<html><head><title>404 Not Found</title></head><body><h1>404 Not Found</h1><p>The requested resource %s was not found on this server.</p></body></html>", html.EscapeString(req.URL.Path))
		}
	}

	audit.Status = status
	audit.LatencyMS = time.Since(started).Milliseconds()
	s.logAudit(audit)
}

// --- Telegram Bot API ---

func (s *Server) handleTelegram(w http.ResponseWriter, req *http.Request, raw []byte) int {
	method := path.Base(req.URL.Path)
	body := map[string]any{}
	_ = json.Unmarshal(raw, &body)
	chat, _ := body["chat_id"].(float64)
	result := "true"
	switch {
	case method == "getMe":
		result = `{"id":7,"is_bot":true,"first_name":"Tank","username":"tank_alerts_bot"}`
	case method == "getUpdates":
		offset, _ := body["offset"].(float64)
		patience, _ := body["timeout"].(float64)
		due := s.updatesFrom(int64(offset))
		for until := time.Now().Add(time.Duration(min(patience, 25) * float64(time.Second))); len(due) == 0 && time.Now().Before(until) && req.Context().Err() == nil; {
			time.Sleep(200 * time.Millisecond)
			due = s.updatesFrom(int64(offset))
		}
		if len(due) > 0 {
			b, _ := json.Marshal(due)
			result = string(b)
		} else {
			result = "[]"
		}
	case strings.HasPrefix(method, "send") && method != "sendChatAction":
		s.mu.Lock()
		id := int64(5000 + len(s.sentTG))
		var replyTo int64
		if rp, ok := body["reply_parameters"].(map[string]any); ok {
			if mid, ok := rp["message_id"].(float64); ok {
				replyTo = int64(mid)
			}
		} else if rid, ok := body["reply_to_message_id"].(float64); ok {
			replyTo = int64(rid)
		}
		txt, _ := body["text"].(string)
		s.sentTG = append(s.sentTG, SentTelegram{
			Seq:       len(s.sentTG) + 1,
			TS:        worldNow().UTC().Format(time.RFC3339),
			Method:    method,
			ChatID:    int64(chat),
			MessageID: id,
			ReplyTo:   replyTo,
			Text:      txt,
			RawBody:   string(raw),
		})
		s.mu.Unlock()
		result = fmt.Sprintf(`{"message_id":%d,"date":%d}`, id, worldNow().Unix())
	case method == "editMessageText":
		s.mu.Lock()
		txt, _ := body["text"].(string)
		mid, _ := body["message_id"].(float64)
		s.sentTG = append(s.sentTG, SentTelegram{
			Seq:       len(s.sentTG) + 1,
			TS:        worldNow().UTC().Format(time.RFC3339),
			Method:    method,
			ChatID:    int64(chat),
			MessageID: int64(mid),
			Text:      txt,
			RawBody:   string(raw),
		})
		s.mu.Unlock()
		result = fmt.Sprintf(`{"message_id":%d,"date":%d}`, int64(mid), worldNow().Unix())
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"ok":true,"result":`+result+`}`)
	return 200
}

func (s *Server) updatesFrom(offset int64) []map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var due []map[string]any
	for _, u := range s.tgUpdates {
		if u["update_id"].(int64) >= offset {
			due = append(due, u)
		}
	}
	return due
}

// --- Decision-1 Classifier ---

func (s *Server) handleDecision1(w http.ResponseWriter, req *http.Request, raw []byte) int {
	var asked struct {
		State     any            `json:"state"`
		Questions map[string]any `json:"questions"`
	}
	_ = json.Unmarshal(raw, &asked)
	stateBytes, _ := json.Marshal(asked.State)
	stateLower := strings.ToLower(string(stateBytes))

	answers := map[string]any{}
	for name := range asked.Questions {
		score := 0.96
		if s.spec.Live != nil && s.spec.Live.Relevance != nil {
			score = *s.spec.Live.Relevance
		}
		if name == "same_event" {
			// Check keyword overlap between candidate event and new item, plus scenario routing keywords
			matched := 0
			for _, kw := range s.spec.RoutingKeywords {
				if strings.Contains(stateLower, strings.ToLower(kw)) {
					matched++
				}
			}
			if len(s.spec.RoutingKeywords) > 0 && matched == 0 {
				score = 0.08
			} else {
				score = 0.94
			}
		}
		answers[name] = map[string]any{"type": "noul", "noul": score}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"model":   "microsoft-decision-1",
		"answers": answers,
		"usage":   map[string]any{"input_tokens": 120, "output_tokens": 2},
	})
	return 200
}

// --- Capture /streams & /fetch ---

func (s *Server) handleCaptureStreams(w http.ResponseWriter) int {
	now := worldNow().UTC()
	since := now.Add(-2 * time.Hour)
	lastMsg := now.Add(-2 * time.Second)
	sealed := now.Truncate(time.Minute)
	streams := make([]map[string]any, 0, len(s.spec.ActiveInstruments)*2)
	for _, inst := range s.spec.ActiveInstruments {
		streams = append(streams, map[string]any{
			"instrument_id":   inst.InstrumentID,
			"token_id":        inst.TokenID,
			"venue":           inst.Venue,
			"market_type":     inst.MarketType,
			"stream":          "trades",
			"state":           "CONNECTED",
			"updated_at":      now.Format(time.RFC3339),
			"connected_since": since.Format(time.RFC3339),
			"last_message_at": lastMsg.Format(time.RFC3339),
			"watermark_ts":    lastMsg.Format(time.RFC3339),
			"last_trade_ts":   lastMsg.Format(time.RFC3339),
			"sealed_through":  sealed.Format(time.RFC3339),
			"recent_polls":    []string{},
		})
		if inst.MarketType == "SPOT" {
			streams = append(streams, map[string]any{
				"instrument_id":   inst.InstrumentID,
				"token_id":        inst.TokenID,
				"venue":           inst.Venue,
				"market_type":     inst.MarketType,
				"stream":          "book",
				"state":           "CONNECTED",
				"updated_at":      now.Format(time.RFC3339),
				"connected_since": since.Format(time.RFC3339),
				"last_message_at": lastMsg.Format(time.RFC3339),
				"watermark_ts":    lastMsg.Format(time.RFC3339),
				"sealed_through":  sealed.Format(time.RFC3339),
				"recent_polls":    []string{},
			})
		} else {
			streams = append(streams, map[string]any{
				"instrument_id":   inst.InstrumentID,
				"token_id":        inst.TokenID,
				"venue":           inst.Venue,
				"market_type":     inst.MarketType,
				"stream":          "liquidations",
				"state":           "CONNECTED",
				"updated_at":      now.Format(time.RFC3339),
				"connected_since": since.Format(time.RFC3339),
				"last_message_at": lastMsg.Format(time.RFC3339),
				"watermark_ts":    lastMsg.Format(time.RFC3339),
				"sealed_through":  sealed.Format(time.RFC3339),
				"recent_polls":    []string{},
			})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"now":     now.Format(time.RFC3339),
		"writer":  "active",
		"streams": streams,
	})
	return 200
}

func (s *Server) handleCaptureFetch(w http.ResponseWriter, raw []byte) int {
	var freq struct {
		Method string            `json:"method"`
		URL    string            `json:"url"`
		Params map[string]string `json:"params"`
		Body   json.RawMessage   `json:"body"`
	}
	_ = json.Unmarshal(raw, &freq)
	parsed, err := url.Parse(freq.URL)
	if err != nil {
		http.Error(w, "bad url", 400)
		return 400
	}
	q := parsed.Query()
	for k, v := range freq.Params {
		q.Set(k, v)
	}
	rec := newBufferedResponseWriter()
	host := stripDefaultPort(parsed.Host)
	if m, _ := s.handleAPIRoute(rec, host, parsed.Path, q, freq.Body); m == "" {
		if m2, _ := s.handleFeed(rec, host, parsed.Path, q, freq.Body); m2 == "" {
			if m3, _ := s.handleWebPage(rec, host, parsed.Path, q.Encode()); m3 == "" {
				rec.WriteHeader(200)
				rec.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(rec, `{"code":"000000","data":{"catalogs":[],"articles":[]},"retCode":0,"result":{"list":[]}}`)
			}
		}
	}
	ct := rec.Header().Get("Content-Type")
	if ct == "" {
		ct = "application/json"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status_code":  rec.code,
		"content_type": ct,
		"fetched_at":   worldNow().UTC().Format(time.RFC3339),
		"sha256":       "0000000000000000000000000000000000000000000000000000000000000000",
		"body":         rec.body.String(),
	})
	return 200
}

// --- Apify X Actor (S29) ---

func (s *Server) handleApifyX(w http.ResponseWriter, req *http.Request, raw []byte) int {
	var input struct {
		Handles []string          `json:"handles"`
		Cursors map[string]string `json:"cursors"`
	}
	_ = json.Unmarshal(raw, &input)
	s.mu.Lock()
	s.xPollCount++
	s.mu.Unlock()

	posts := []map[string]any{}
	nextCursors := map[string]string{}
	for k, v := range input.Cursors {
		nextCursors[k] = v
	}
	postCountByAuthor := map[string]int{}

	for _, xp := range s.spec.XPosts {
		if !s.visible(xp.Phase, 0) {
			continue
		}
		authorLower := strings.ToLower(xp.Author)
		cursor := ""
		for k, v := range input.Cursors {
			if strings.ToLower(k) == authorLower {
				cursor = v
				break
			}
		}
		if cursor != "" && xp.ID <= cursor {
			continue
		}
		pub := s.published(xp.Phase, xp.PubOffsetMin, xp.PublishedAt)
		refs := []map[string]any{}
		for _, r := range xp.Referenced {
			rPub := s.published(xp.Phase, r.PubOffsetMin, r.PublishedAt)
			refs = append(refs, map[string]any{
				"relation":    r.Relation,
				"id":          r.ID,
				"author":      r.Author,
				"url":         r.URL,
				"publishedAt": rPub.Format(time.RFC3339),
				"text":        r.Text,
			})
		}
		posts = append(posts, map[string]any{
			"id":              xp.ID,
			"author":          xp.Author,
			"text":            xp.Text,
			"url":             xp.URL,
			"publishedAt":     pub.Format(time.RFC3339),
			"referencedPosts": refs,
		})
		postCountByAuthor[authorLower]++
		if xp.ID > nextCursors[authorLower] {
			nextCursors[authorLower] = xp.ID
		}
	}

	accounts := make([]map[string]any, 0, len(input.Handles))
	for _, h := range input.Handles {
		hl := strings.ToLower(h)
		if _, ok := nextCursors[hl]; !ok {
			nextCursors[hl] = "2000000000000000000"
		}
		accounts = append(accounts, map[string]any{
			"handle":     h,
			"status":     "ok",
			"posts":      postCountByAuthor[hl],
			"historyGap": false,
		})
	}
	// If no handles passed, include scenario post authors
	if len(accounts) == 0 {
		seen := map[string]bool{}
		for _, xp := range s.spec.XPosts {
			hl := strings.ToLower(xp.Author)
			if !seen[hl] {
				seen[hl] = true
				if _, ok := nextCursors[hl]; !ok {
					nextCursors[hl] = "2000000000000000000"
				}
				accounts = append(accounts, map[string]any{
					"handle":     xp.Author,
					"status":     "ok",
					"posts":      postCountByAuthor[hl],
					"historyGap": false,
				})
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"health":      "healthy",
		"posts":       posts,
		"accounts":    accounts,
		"nextCursors": nextCursors,
	})
	return 200
}

// --- Smart BM25 Synthetic Search Engine (Firecrawl /v2/search) ---

type searchDoc struct {
	URL         string
	Title       string
	Snippet     string
	FullText    string
	Host        string
	Keywords    []string
	IsScenario  bool
	PublishedAt time.Time
}

func (s *Server) collectSearchDocs() []searchDoc {
	var docs []searchDoc
	seen := map[string]bool{}

	addPage := func(p WebPage, isScenario bool) {
		if !s.visible(p.Phase, p.MaxPhase) {
			return
		}
		if p.Searchable != nil && !*p.Searchable {
			return
		}
		if p.StatusCode >= 400 {
			return
		}
		if seen[p.URL] {
			return
		}
		seen[p.URL] = true
		u, _ := url.Parse(p.URL)
		host := ""
		if u != nil {
			host = strings.ToLower(u.Host)
		}
		snip := p.Snippet
		if snip == "" {
			plain := stripHTML(p.Body)
			if len(plain) > 260 {
				plain = plain[:260] + "..."
			}
			snip = plain
		}
		docs = append(docs, searchDoc{
			URL:         p.URL,
			Title:       p.Title,
			Snippet:     snip,
			FullText:    stripHTML(p.Body),
			Host:        host,
			Keywords:    p.Keywords,
			IsScenario:  isScenario,
			PublishedAt: s.resolveDateExpr(p.PublishedAt, p.Phase),
		})
	}

	// Scenario pages first (take precedence over background for same URL)
	for _, p := range s.spec.WebPages {
		addPage(p, true)
	}
	// Scenario visible feed items are also searchable on the open web!
	for _, f := range s.spec.Feeds {
		if !s.visible(f.Phase, f.MaxPhase) || f.URL == "" {
			continue
		}
		if seen[f.URL] {
			continue
		}
		seen[f.URL] = true
		u, _ := url.Parse(f.URL)
		host := ""
		if u != nil {
			host = strings.ToLower(u.Host)
		}
		txt := f.BodyText
		if txt == "" {
			txt = stripHTML(f.BodyHTML)
		}
		snip := f.Summary
		if snip == "" && len(txt) > 260 {
			snip = txt[:260] + "..."
		} else if snip == "" {
			snip = txt
		}
		docs = append(docs, searchDoc{
			URL:         f.URL,
			Title:       f.Title,
			Snippet:     snip,
			FullText:    txt,
			Host:        host,
			IsScenario:  true,
			PublishedAt: s.published(f.Phase, f.PubOffsetMin, f.PublishedAt),
		})
	}
	// Scenario visible X posts are searchable!
	for _, xp := range s.spec.XPosts {
		if !s.visible(xp.Phase, 0) || xp.URL == "" {
			continue
		}
		if seen[xp.URL] {
			continue
		}
		seen[xp.URL] = true
		docs = append(docs, searchDoc{
			URL:         xp.URL,
			Title:       fmt.Sprintf("@%s on X: %s", xp.Author, truncate(xp.Text, 85)),
			Snippet:     truncate(xp.Text, 240),
			FullText:    xp.Author + " " + xp.Text,
			Host:        "x.com",
			IsScenario:  true,
			PublishedAt: s.published(xp.Phase, xp.PubOffsetMin, xp.PublishedAt),
		})
	}
	// Background corpus
	for _, p := range s.bgPages {
		addPage(p, false)
	}
	return docs
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

func stripHTML(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(html.UnescapeString(htmlTagRe.ReplaceAllString(s, " "))), " "))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

var siteRe = regexp.MustCompile(`(?i)\bsite:([^\s]+)`)
var quoteRe = regexp.MustCompile(`"([^"]+)"`)

func (s *Server) handleFirecrawl(w http.ResponseWriter, req *http.Request, raw []byte) (int, string, int) {
	var body struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	_ = json.Unmarshal(raw, &body)
	query := strings.TrimSpace(body.Query)
	limit := body.Limit
	if limit <= 0 || limit > 10 {
		limit = 10
	}
	if s.spec.Live != nil {
		status, hits := s.searchLive(w, query, limit)
		return status, query, hits
	}

	// Extract site: filters and quoted phrases
	var siteFilters []string
	cleanQ := siteRe.ReplaceAllStringFunc(query, func(m string) string {
		parts := siteRe.FindStringSubmatch(m)
		if len(parts) == 2 {
			siteFilters = append(siteFilters, strings.ToLower(strings.TrimPrefix(parts[1], "www.")))
		}
		return " "
	})
	var phrases []string
	for _, m := range quoteRe.FindAllStringSubmatch(cleanQ, -1) {
		if len(m) == 2 && strings.TrimSpace(m[1]) != "" {
			phrases = append(phrases, strings.ToLower(strings.TrimSpace(m[1])))
		}
	}
	qTokens := tokenize(cleanQ)
	expanded := map[string]float64{}
	for _, t := range qTokens {
		expanded[t] = 1.0
		for _, syn := range cryptoSynonyms[t] {
			if _, exists := expanded[syn]; !exists {
				expanded[syn] = 0.55
			}
		}
	}

	docs := s.collectSearchDocs()
	// Compute document frequency for IDF
	df := map[string]int{}
	docTokenSets := make([]map[string]int, len(docs))
	for i, d := range docs {
		tf := map[string]int{}
		for _, t := range tokenize(d.Title) {
			tf[t] += 3
		}
		for _, kw := range d.Keywords {
			for _, t := range tokenize(kw) {
				tf[t] += 2
			}
		}
		for _, t := range tokenize(d.FullText) {
			tf[t]++
		}
		docTokenSets[i] = tf
		for t := range tf {
			df[t]++
		}
	}

	type scored struct {
		doc   searchDoc
		score float64
	}
	var results []scored
	N := float64(max(len(docs), 1))

	for i, d := range docs {
		// Site filter check
		if len(siteFilters) > 0 {
			hostClean := strings.TrimPrefix(d.Host, "www.")
			ok := false
			for _, sf := range siteFilters {
				if strings.Contains(hostClean, sf) || strings.Contains(strings.ToLower(d.URL), sf) {
					ok = true
					break
				}
			}
			if !ok {
				continue
			}
		}

		tf := docTokenSets[i]
		score := 0.0
		directMatches := 0
		for term, weight := range expanded {
			if freq, ok := tf[term]; ok && freq > 0 {
				idf := math.Log(1.0 + (N+1.0)/(float64(df[term])+1.0))
				bm := (float64(freq) * 2.2) / (float64(freq) + 1.2)
				score += weight * idf * bm
				if weight >= 1.0 {
					directMatches++
				}
			}
		}

		lowerBlob := strings.ToLower(d.Title + " " + d.FullText + " " + d.URL)
		for _, ph := range phrases {
			if strings.Contains(lowerBlob, ph) {
				score += 4.0
				directMatches++
			}
		}

		// If query only had site: filter, return all docs on that site
		if len(qTokens) == 0 && len(phrases) == 0 && len(siteFilters) > 0 {
			score = 1.0
		}
		if score <= 0.0 {
			continue
		}
		// Require reasonable match threshold so irrelevant queries don't pollute results
		if len(qTokens) >= 2 && directMatches == 0 && score < 1.2 {
			continue
		}
		if d.IsScenario {
			score *= 1.25
		}
		results = append(results, scored{doc: d, score: score})
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].score != results[j].score {
			return results[i].score > results[j].score
		}
		return results[i].doc.PublishedAt.After(results[j].doc.PublishedAt)
	})
	if len(results) > limit {
		results = results[:limit]
	}

	web := make([]map[string]any, 0, len(results))
	for _, r := range results {
		web = append(web, map[string]any{
			"url":         r.doc.URL,
			"title":       r.doc.Title,
			"description": r.doc.Snippet,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success":     true,
		"data":        map[string]any{"web": web},
		"creditsUsed": 2,
	})
	return 200, query, len(web)
}

// --- API Routes ---

func (s *Server) handleAPIRoute(w http.ResponseWriter, host, reqPath string, q url.Values, rawBody []byte) (string, int) {
	all := append(append([]APIRoute{}, s.spec.APIRoutes...), s.bgAPIs...)
	bodyStr := strings.ToLower(string(rawBody))
	hostClean := strings.ToLower(strings.TrimPrefix(host, "www."))

	for _, r := range all {
		if !s.visible(r.Phase, r.MaxPhase) {
			continue
		}
		rHost := strings.ToLower(strings.TrimPrefix(r.Host, "www."))
		if rHost != "" && rHost != hostClean {
			continue
		}
		if r.PathPrefix != "" && !strings.HasPrefix(reqPath, r.PathPrefix) {
			continue
		}
		if r.BodyContains != "" && !strings.Contains(bodyStr, strings.ToLower(r.BodyContains)) {
			continue
		}
		ok := true
		for k, want := range r.QueryMatch {
			got := q.Get(k)
			if !strings.EqualFold(got, want) && !strings.Contains(strings.ToLower(got), strings.ToLower(want)) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		code := r.StatusCode
		if code == 0 {
			code = 200
		}
		ct := r.ContentType
		if ct == "" {
			ct = "application/json"
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(code)
		_, _ = w.Write(r.Body)
		return r.ID, code
	}
	return "", 0
}

// --- Feeds (RSS / Atom / JSON / HTML index) ---

func (s *Server) handleFeed(w http.ResponseWriter, host, reqPath string, q url.Values, rawBody []byte) (string, int) {
	hostClean := strings.ToLower(strings.TrimPrefix(host, "www."))
	var matched []FeedItem
	var feedKind string

	for _, f := range s.spec.Feeds {
		fHost := strings.ToLower(strings.TrimPrefix(f.FeedHost, "www."))
		if fHost != hostClean {
			continue
		}
		// Match feed path (exact or prefix for query-parameterized APIs)
		if f.FeedPath == reqPath || (f.Kind == "json_binance" && strings.Contains(reqPath, "/article/list/query")) ||
			(f.Kind == "json_bybit" && strings.Contains(reqPath, "/announcements/index")) ||
			(f.Kind == "json_fedreg" && strings.Contains(reqPath, "/documents.json")) ||
			(f.Kind == "graphql_snapshot" && strings.Contains(reqPath, "/graphql")) {
			feedKind = f.Kind
			if s.visible(f.Phase, f.MaxPhase) {
				matched = append(matched, f)
			}
		}
		// Also check Binance detail endpoint
		if f.Kind == "json_binance" && strings.Contains(reqPath, "/article/detail/query") {
			code := q.Get("articleCode")
			if code != "" && code == f.GUID && s.visible(f.Phase, f.MaxPhase) {
				pub := s.published(f.Phase, f.PubOffsetMin, f.PublishedAt)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": "000000",
					"data": map[string]any{
						"code":        f.GUID,
						"title":       f.Title,
						"body":        f.BodyText,
						"publishDate": pub.UnixMilli(),
						"catalogName": "New Cryptocurrency Listing",
					},
				})
				return "binance_detail:" + f.GUID, 200
			}
		}
	}

	if feedKind == "" {
		return "", 0
	}

	switch feedKind {
	case "rss", "":
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>`+html.EscapeString(host)+`</title>`)
		for i := len(matched) - 1; i >= 0; i-- {
			f := matched[i]
			pub := s.published(f.Phase, f.PubOffsetMin, f.PublishedAt)
			guid := f.GUID
			if guid == "" {
				guid = f.URL
			}
			desc := f.Summary
			if desc == "" {
				desc = f.BodyText
			}
			_, _ = fmt.Fprintf(w, "<item><title>%s</title><link>%s</link><guid>%s</guid><pubDate>%s</pubDate><description>%s</description></item>",
				html.EscapeString(f.Title), html.EscapeString(f.URL), html.EscapeString(guid),
				pub.Format(time.RFC1123Z), html.EscapeString(desc))
		}
		_, _ = io.WriteString(w, "</channel></rss>")
		return "rss:" + host + reqPath, 200

	case "atom":
		w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"><title>`+html.EscapeString(host)+`</title>`)
		for i := len(matched) - 1; i >= 0; i-- {
			f := matched[i]
			pub := s.published(f.Phase, f.PubOffsetMin, f.PublishedAt)
			guid := f.GUID
			if guid == "" {
				guid = f.URL
			}
			_, _ = fmt.Fprintf(w, `<entry><id>%s</id><title>%s</title><link href="%s"/><updated>%s</updated><summary>%s</summary></entry>`,
				html.EscapeString(guid), html.EscapeString(f.Title), html.EscapeString(f.URL),
				pub.Format(time.RFC3339), html.EscapeString(f.Summary))
		}
		_, _ = io.WriteString(w, "</feed>")
		return "atom:" + host + reqPath, 200

	case "json_binance":
		articles := []map[string]any{}
		for i := len(matched) - 1; i >= 0; i-- {
			f := matched[i]
			pub := s.published(f.Phase, f.PubOffsetMin, f.PublishedAt)
			articles = append(articles, map[string]any{
				"id":          100000 + i,
				"code":        f.GUID,
				"title":       f.Title,
				"body":        f.BodyText,
				"releaseDate": pub.UnixMilli(),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": "000000",
			"data": map[string]any{
				"catalogs": []map[string]any{{
					"catalogId":   48,
					"catalogName": "New Cryptocurrency Listing",
					"articles":    articles,
				}},
			},
		})
		return "json_binance:" + host, 200

	case "json_bybit":
		list := []map[string]any{}
		for i := len(matched) - 1; i >= 0; i-- {
			f := matched[i]
			pub := s.published(f.Phase, f.PubOffsetMin, f.PublishedAt)
			list = append(list, map[string]any{
				"title":         f.Title,
				"description":   f.BodyText,
				"type":          map[string]any{"key": "new_crypto", "title": "New Listings"},
				"tags":          []string{"Spot"},
				"url":           f.URL,
				"dateTimestamp": pub.UnixMilli(),
				"publishTime":   pub.UnixMilli(),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"retCode": 0,
			"result":  map[string]any{"list": list},
		})
		return "json_bybit:" + host, 200

	case "json_fedreg":
		results := []map[string]any{}
		for i := len(matched) - 1; i >= 0; i-- {
			f := matched[i]
			pub := s.published(f.Phase, f.PubOffsetMin, f.PublishedAt)
			docType := "Proposed Rule"
			if dt, ok := f.Extra["type"].(string); ok {
				docType = dt
			}
			results = append(results, map[string]any{
				"document_number":  f.GUID,
				"title":            f.Title,
				"type":             docType,
				"abstract":         f.BodyText,
				"html_url":         f.URL,
				"pdf_url":          f.URL + ".pdf",
				"publication_date": pub.Format("2006-01-02"),
				"agencies":         []map[string]any{{"name": "Commodity Futures Trading Commission"}, {"name": "Department of the Treasury"}},
				"excerpts":         f.Summary,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"count": len(results), "results": results})
		return "json_fedreg", 200

	case "graphql_snapshot":
		proposals := []map[string]any{}
		for i := len(matched) - 1; i >= 0; i-- {
			f := matched[i]
			pub := s.published(f.Phase, f.PubOffsetMin, f.PublishedAt)
			space := "uniswapgovernance.eth"
			if sp, ok := f.Extra["space"].(string); ok {
				space = sp
			}
			state := "closed"
			if st, ok := f.Extra["state"].(string); ok {
				state = st
			}
			proposals = append(proposals, map[string]any{
				"id":           f.GUID,
				"title":        f.Title,
				"body":         f.BodyText,
				"state":        state,
				"start":        pub.Add(-5 * 24 * time.Hour).Unix(),
				"end":          pub.Unix(),
				"scores":       []float64{125342017, 742},
				"scores_total": 125342759,
				"space":        map[string]any{"id": space},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"proposals": proposals},
		})
		return "graphql_snapshot", 200

	case "html_index":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var buf strings.Builder
		buf.WriteString("<html><head><title>Newsroom</title></head><body><main><ul>")
		nextArticles := make([]map[string]any, 0, len(matched))
		for i := len(matched) - 1; i >= 0; i-- {
			f := matched[i]
			u, _ := url.Parse(f.URL)
			href := f.URL
			if u != nil && strings.EqualFold(strings.TrimPrefix(u.Host, "www."), hostClean) {
				href = u.Path
			}
			buf.WriteString(fmt.Sprintf(`<li><a href="%s">%s</a></li>`, html.EscapeString(href), html.EscapeString(f.Title)))
			nextArticles = append(nextArticles, map[string]any{
				"canonicalUrl": href,
				"title":        f.Title,
			})
		}
		buf.WriteString("</ul></main>")
		if hostClean == "robinhood.com" {
			nd, _ := json.Marshal(map[string]any{"props": map[string]any{"pageProps": map[string]any{"articles": nextArticles}}})
			buf.WriteString(`<script id="__NEXT_DATA__" type="application/json">`)
			buf.Write(nd)
			buf.WriteString(`</script>`)
		}
		buf.WriteString("</body></html>")
		_, _ = io.WriteString(w, buf.String())
		return "html_index:" + host + reqPath, 200
	}
	return "", 0
}

// --- Web Pages (fetch_page + sandbox web_fetch/curl) ---

func (s *Server) handleWebPage(w http.ResponseWriter, host, reqPath, rawQuery string) (string, int) {
	hostClean := strings.ToLower(strings.TrimPrefix(host, "www."))
	if hostClean == "intel.arkm.com" {
		hostClean = "intel.arkhamintelligence.com"
	}
	normPath := strings.TrimRight(reqPath, "/")
	if normPath == "" {
		normPath = "/"
	}

	matchPages := func(pages []WebPage) (WebPage, bool) {
		for _, p := range pages {
			if !s.visible(p.Phase, p.MaxPhase) {
				continue
			}
			u, err := url.Parse(p.URL)
			if err != nil {
				continue
			}
			pHost := strings.ToLower(strings.TrimPrefix(u.Host, "www."))
			pPath := strings.TrimRight(u.Path, "/")
			if pPath == "" {
				pPath = "/"
			}
			if pHost == hostClean && pPath == normPath {
				return p, true
			}
		}
		return WebPage{}, false
	}

	if p, ok := matchPages(s.spec.WebPages); ok {
		return s.serveWebPage(w, p)
	}
	// Check if URL belongs to a visible FeedItem article page
	for _, f := range s.spec.Feeds {
		if s.spec.Live != nil || !s.visible(f.Phase, f.MaxPhase) || f.URL == "" {
			continue
		}
		u, err := url.Parse(f.URL)
		if err != nil {
			continue
		}
		fHost := strings.ToLower(strings.TrimPrefix(u.Host, "www."))
		fPath := strings.TrimRight(u.Path, "/")
		if fHost == hostClean && fPath == normPath {
			pub := s.published(f.Phase, f.PubOffsetMin, f.PublishedAt)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if f.BodyHTML != "" {
				_, _ = io.WriteString(w, f.BodyHTML)
			} else if f.SourceID == "S13" {
				// Robinhood Newsroom uses Next.js Contentful __NEXT_DATA__ JSON (article.go:contentfulArticle)
				paras := []map[string]any{}
				for _, para := range strings.Split(f.BodyText, "\n") {
					if strings.TrimSpace(para) != "" {
						paras = append(paras, map[string]any{
							"nodeType": "paragraph",
							"content":  []map[string]any{{"nodeType": "text", "value": strings.TrimSpace(para)}},
						})
					}
				}
				nextData, _ := json.Marshal(map[string]any{
					"props": map[string]any{
						"pageProps": map[string]any{
							"article": map[string]any{
								"fields": map[string]any{
									"title":       f.Title,
									"publishedAt": pub.Format(time.RFC3339),
									"content":     map[string]any{"nodeType": "document", "content": paras},
								},
							},
						},
					},
				})
				_, _ = fmt.Fprintf(w,
					"<!DOCTYPE html><html><head><title>%s</title><meta property=\"article:published_time\" content=\"%s\"/></head><body><main><article><h1>%s</h1><time datetime=\"%s\">%s</time><p>%s</p></article></main><script id=\"__NEXT_DATA__\" type=\"application/json\">%s</script></body></html>",
					html.EscapeString(f.Title), pub.Format(time.RFC3339),
					html.EscapeString(f.Title), pub.Format(time.RFC3339), pub.Format("January 2, 2006 15:04 UTC"),
					strings.ReplaceAll(html.EscapeString(f.BodyText), "\n", "</p><p>"), string(nextData))
			} else {
				// Include main .ArticleContent for S15 Uniswap blog and .field--name-body for S01 SEC
				bodyClass := "ArticleContent"
				if f.SourceID == "S01" {
					bodyClass = "field--name-body"
				}
				_, _ = fmt.Fprintf(w,
					"<!DOCTYPE html><html><head><title>%s</title><meta property=\"article:published_time\" content=\"%s\"/></head><body><main><article class=\"%s\"><h1>%s</h1><time datetime=\"%s\">%s</time><p>%s</p></article></main></body></html>",
					html.EscapeString(f.Title), pub.Format(time.RFC3339), bodyClass,
					html.EscapeString(f.Title), pub.Format(time.RFC3339), pub.Format("January 2, 2006 15:04 UTC"),
					strings.ReplaceAll(html.EscapeString(f.BodyText), "\n", "</p><p>"))
			}
			return "feed_article:" + f.GUID, 200
		}
	}
	// Check if URL is a visible X post status page
	if hostClean == "x.com" || hostClean == "twitter.com" {
		for _, xp := range s.spec.XPosts {
			if !s.visible(xp.Phase, 0) {
				continue
			}
			u, _ := url.Parse(xp.URL)
			if u != nil && strings.TrimRight(u.Path, "/") == normPath {
				pub := s.published(xp.Phase, xp.PubOffsetMin, xp.PublishedAt)
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = fmt.Fprintf(w,
					"<!DOCTYPE html><html><head><title>@%s on X</title></head><body><article><h2>@%s</h2><time datetime=\"%s\">%s</time><p>%s</p></article></body></html>",
					html.EscapeString(xp.Author), html.EscapeString(xp.Author),
					pub.Format(time.RFC3339), pub.Format("Jan 2, 2006 15:04 UTC"),
					html.EscapeString(xp.Text))
				return "x_status:" + xp.ID, 200
			}
		}
	}
	if p, ok := matchPages(s.bgPages); ok {
		return s.serveWebPage(w, p)
	}
	return "", 0
}

func (s *Server) serveWebPage(w http.ResponseWriter, p WebPage) (string, int) {
	code := p.StatusCode
	if code == 0 {
		code = 200
	}
	ct := p.ContentType
	if ct == "" {
		ct = "text/html; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	w.WriteHeader(code)
	if strings.Contains(ct, "html") && !strings.Contains(strings.ToLower(p.Body), "<html") {
		pub := s.resolveDateExpr(p.PublishedAt, p.Phase)
		_, _ = fmt.Fprintf(w,
			"<!DOCTYPE html><html><head><title>%s</title></head><body><article><h1>%s</h1><time datetime=\"%s\">%s</time><div>%s</div></article></body></html>",
			html.EscapeString(p.Title), html.EscapeString(p.Title),
			pub.Format(time.RFC3339), pub.Format("January 2, 2006 15:04 UTC"),
			strings.ReplaceAll(html.EscapeString(p.Body), "\n", "<br/>\n"))
	} else {
		_, _ = io.WriteString(w, p.Body)
	}
	return p.ID, code
}

// --- Realistic Dynamic Fallback for Etherscan / X profiles / DefiLlama / Explorers ---

func (s *Server) handleDynamicFallback(w http.ResponseWriter, host, reqPath string, q url.Values) (string, int) {
	hostClean := strings.ToLower(strings.TrimPrefix(host, "www."))
	switch {
	case hostClean == "api.etherscan.io":
		action := q.Get("action")
		w.Header().Set("Content-Type", "application/json")
		if action == "tokenbalance" || action == "balance" {
			_, _ = io.WriteString(w, `{"status":"1","message":"OK","result":"0"}`)
		} else {
			_, _ = io.WriteString(w, `{"status":"0","message":"No transactions found","result":[]}`)
		}
		return "etherscan_empty:" + action, 200

	case hostClean == "x.com" || hostClean == "twitter.com":
		// Serve profile page showing any visible posts for this handle
		handle := strings.Trim(reqPath, "/")
		if handle != "" && !strings.Contains(handle, "/") {
			var buf strings.Builder
			buf.WriteString(fmt.Sprintf("<!DOCTYPE html><html><head><title>@%s / X</title></head><body><main><h1>@%s</h1>", html.EscapeString(handle), html.EscapeString(handle)))
			found := 0
			for _, xp := range s.spec.XPosts {
				if strings.EqualFold(xp.Author, handle) && s.visible(xp.Phase, 0) {
					pub := s.published(xp.Phase, xp.PubOffsetMin, xp.PublishedAt)
					buf.WriteString(fmt.Sprintf("<article><time datetime=\"%s\">%s</time><p>%s</p><a href=\"%s\">View post</a></article>",
						pub.Format(time.RFC3339), pub.Format("Jan 2, 2006 15:04 UTC"),
						html.EscapeString(xp.Text), html.EscapeString(xp.URL)))
					found++
				}
			}
			if found == 0 {
				buf.WriteString("<p>No recent announcements posted in the last 24 hours.</p>")
			}
			buf.WriteString("</main></body></html>")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, buf.String())
			return "x_profile:" + handle, 200
		}

	case hostClean == "yields.llama.fi" && strings.HasPrefix(reqPath, "/lendBorrow"):
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"success","data":[]}`)
		return "llama_lendborrow", 200

	case hostClean == "stablecoins.llama.fi" && strings.HasPrefix(reqPath, "/stablecoincharts/"):
		now := worldNow().UTC().Truncate(24 * time.Hour)
		series := make([]map[string]any, 0, 8)
		for i := 7; i >= 0; i-- {
			series = append(series, map[string]any{
				"date":                fmt.Sprintf("%d", now.Add(-time.Duration(i)*24*time.Hour).Unix()),
				"totalCirculatingUSD": map[string]any{"peggedUSD": 12450000000.0 + float64(7-i)*18000000.0},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(series)
		return "llama_stablecoins", 200

	case hostClean == "api.llama.fi" && strings.HasPrefix(reqPath, "/summary/fees/"):
		slug := path.Base(reqPath)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":           slug,
			"total24h":       125000,
			"total7d":        890000,
			"total30d":       3750000,
			"totalDataChart": [][]any{},
		})
		return "llama_fees_default:" + slug, 200

	case hostClean == "api.coingecko.com" && strings.HasPrefix(reqPath, "/api/v3/coins/"):
		slug := strings.Trim(strings.TrimPrefix(reqPath, "/api/v3/coins/"), "/")
		type cgRow struct {
			Sym string
			P   float64
			MC  float64
			CS  float64
			TS  float64
		}
		cgData := map[string]cgRow{
			"bitcoin":           {"btc", 76400.0, 1536e9, 20.11e6, 20.11e6},
			"ethereum":          {"eth", 2061.43, 251.9e9, 122.21e6, 122.21e6},
			"uniswap":           {"uni", 7.05, 4.29e9, 608.0e6, 899.0e6},
			"pancakeswap-token": {"cake", 1.84, 584.2e6, 317.6e6, 329.1e6},
			"aerodrome-finance": {"aero", 0.56, 448.0e6, 800.0e6, 1.45e9},
			"curve-dao-token":   {"crv", 0.44, 572.0e6, 1.30e9, 2.20e9},
			"1inch":             {"1inch", 0.0765, 107.55e6, 1405.6e6, 1500.0e6},
			"0x":                {"zrx", 0.0885, 75.11e6, 848.4e6, 1000.0e6},
			"cow-protocol":      {"cow", 0.112, 64.3e6, 574.5e6, 1000.0e6},
			"hyperliquid":       {"hype", 24.80, 8.28e9, 333.9e6, 1000.0e6},
			"lighter":           {"lit", 1.92, 576.0e6, 300.0e6, 981.9e6},
			"aave":              {"aave", 128.50, 1.93e9, 15.0e6, 16.0e6},
			"morpho":            {"morpho", 2.08, 1.46e9, 703.8e6, 1000.0e6},
			"euler":             {"eul", 0.9206, 22.12e6, 24.03e6, 27.18e6},
			"ondo-finance":      {"ondo", 0.62, 1.96e9, 3.16e9, 10.0e9},
			"layerzero":         {"zro", 1.62, 648.0e6, 400.0e6, 1000.0e6},
			"quant-network":     {"qnt", 78.50, 1.14e9, 14.54e6, 14.61e6},
			"avalanche-2":       {"avax", 8.65, 3.85e9, 445.8e6, 470.0e6},
			"near":              {"near", 2.75, 3.35e9, 1.22e9, 1.25e9},
			"plasma":            {"xpl", 0.0536, 255.4e6, 4.76e9, 10.0e9},
			"ethena":            {"ena", 0.162, 950.0e6, 5.86e9, 15.0e9},
			"worldcoin-wld":     {"wld", 0.88, 1.85e9, 2.10e9, 10.0e9},
		}
		if row, ok := cgData[slug]; ok {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     slug,
				"symbol": row.Sym,
				"market_data": map[string]any{
					"current_price":      map[string]any{"usd": row.P},
					"market_cap":         map[string]any{"usd": row.MC},
					"circulating_supply": row.CS,
					"total_supply":       row.TS,
				},
			})
			return "coingecko_coin:" + slug, 200
		}

	case (hostClean == "etherscan.io" || hostClean == "arbiscan.io" || hostClean == "basescan.org") && strings.HasPrefix(reqPath, "/token/"):
		addr := path.Base(reqPath)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, "<!DOCTYPE html><html><head><title>Token Tracker %s</title></head><body><main><h1>ERC-20 Token Contract %s</h1><p>Verified contract on %s. See token research context and Etherscan V2 API for live balances and transfer logs.</p></main></body></html>",
			html.EscapeString(addr), html.EscapeString(addr), html.EscapeString(hostClean))
		return "explorer_token:" + addr, 200
	}

	// Dynamic homepage / index fallback for any host with visible pages or feed articles
	norm := strings.TrimRight(reqPath, "/")
	if norm == "" || norm == "/" || norm == "/blog" || norm == "/news" || norm == "/newsroom" {
		var links []string
		seen := map[string]bool{}
		for _, p := range append(append([]WebPage{}, s.spec.WebPages...), s.bgPages...) {
			if !s.visible(p.Phase, p.MaxPhase) {
				continue
			}
			u, err := url.Parse(p.URL)
			if err == nil && strings.EqualFold(strings.TrimPrefix(u.Host, "www."), hostClean) && !seen[p.URL] {
				seen[p.URL] = true
				links = append(links, fmt.Sprintf(`<li><a href="%s">%s</a> — %s</li>`, html.EscapeString(p.URL), html.EscapeString(p.Title), html.EscapeString(truncate(p.Snippet, 160))))
			}
		}
		for _, f := range s.spec.Feeds {
			if !s.visible(f.Phase, f.MaxPhase) || f.URL == "" {
				continue
			}
			u, err := url.Parse(f.URL)
			if err == nil && strings.EqualFold(strings.TrimPrefix(u.Host, "www."), hostClean) && !seen[f.URL] {
				seen[f.URL] = true
				links = append(links, fmt.Sprintf(`<li><a href="%s">%s</a> — %s</li>`, html.EscapeString(f.URL), html.EscapeString(f.Title), html.EscapeString(truncate(f.Summary, 160))))
			}
		}
		if len(links) > 0 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprintf(w, "<!DOCTYPE html><html><head><title>%s</title></head><body><main><h1>%s</h1><ul>%s</ul></main></body></html>",
				html.EscapeString(hostClean), html.EscapeString(hostClean), strings.Join(links, "\n"))
			return "dynamic_index:" + hostClean, 200
		}
	}
	return "", 0
}

func main() {
	listen := flag.String("listen", ":3128", "listen address")
	specPath := flag.String("spec", "/data/scenario.json", "scenario world spec JSON")
	bgPath := flag.String("bg", "/data/background_corpus.json", "shared background corpus JSON")
	caCert := flag.String("ca-cert", "/ca/egress-root-ca.crt", "root CA cert path")
	caKey := flag.String("ca-key", "/ca/egress-root-ca.key", "root CA key path")
	auditLog := flag.String("audit", "/logs/synth_net_log.jsonl", "audit JSONL output path")
	shift := flag.Int64("clock-shift", 0, "seconds between the real present and the present of the world")
	recording := flag.String("recording", "/recording", "folder of the recorded real pages and searches")
	show := flag.String("show", "", "folder of recorded pages: print what the rule and the guard would see, and end")
	market := flag.String("market", "", "address of the market database whose clock follows the world")
	marketListen := flag.String("market-listen", ":8123", "listen address of the market database with the clock of the world")
	flag.Parse()
	clockShift = time.Duration(*shift) * time.Second

	srv, err := newServer(*specPath, *bgPath, *caCert, *caKey, *auditLog)
	if err != nil {
		log.Fatalf("init synth-net: %v", err)
	}
	if *show != "" {
		if err := showRecorded(srv.spec.Live, *show); err != nil {
			log.Fatal(err)
		}
		return
	}
	if srv.spec.Live != nil {
		srv.live = newLivePages(*recording)
	}
	if *market != "" {
		go func() { log.Fatal(http.ListenAndServe(*marketListen, marketClock(*market))) }()
	}
	log.Printf("synth-net listening on %s (scenario=%s)", *listen, srv.spec.ScenarioID)
	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv,
		ReadHeaderTimeout: 30 * time.Second,
	}
	if err := httpSrv.ListenAndServe(); err != nil {
		log.Fatalf("listen: %v", err)
	}
}
