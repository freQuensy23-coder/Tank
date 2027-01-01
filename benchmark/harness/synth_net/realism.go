package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type siteProfile struct {
	Kind      string
	SiteName  string
	ServerHdr string
	Generator string
	ThemeHex  string
}

func classifySite(host string) siteProfile {
	h := strings.ToLower(strings.TrimPrefix(host, "www."))
	switch {
	case strings.HasPrefix(h, "gov.") || strings.HasPrefix(h, "governance.") || strings.HasPrefix(h, "forum.") || strings.Contains(h, "discourse"):
		return siteProfile{Kind: "discourse", SiteName: titleFromHost(h) + " Governance Forum", ServerHdr: "nginx", Generator: "Discourse 3.4.2", ThemeHex: "#1f2937"}
	case h == "coindesk.com" || h == "theblock.co" || h == "blockworks.co" || h == "bloomberg.com" || h == "reuters.com" || h == "cointelegraph.com" || h == "cryptobriefing.com" || h == "cryptonews.com" || h == "dlnews.com" || h == "unchainedcrypto.com" || h == "decrypt.co":
		return siteProfile{Kind: "news", SiteName: titleFromHost(h), ServerHdr: "cloudflare", Generator: "Next.js", ThemeHex: "#111827"}
	case strings.Contains(h, "etherscan") || strings.Contains(h, "basescan") || strings.Contains(h, "arbiscan") || strings.Contains(h, "bscscan") || strings.Contains(h, "snowtrace") || strings.Contains(h, "nearblocks") || strings.Contains(h, "blockscout") || strings.Contains(h, "mempool.space") || strings.Contains(h, "blockstream.info") || strings.Contains(h, "layerzeroscan") || strings.Contains(h, "arkm.com") || strings.Contains(h, "arkhamintelligence.com") || strings.Contains(h, "hyperevmscan"):
		return siteProfile{Kind: "explorer", SiteName: titleFromHost(h), ServerHdr: "cloudflare", Generator: "Explorer", ThemeHex: "#0f172a"}
	case h == "x.com" || h == "twitter.com":
		return siteProfile{Kind: "x", SiteName: "X", ServerHdr: "tsa_b", Generator: "X", ThemeHex: "#000000"}
	case h == "github.com":
		return siteProfile{Kind: "github", SiteName: "GitHub", ServerHdr: "GitHub.com", Generator: "GitHub", ThemeHex: "#24292f"}
	case strings.HasSuffix(h, ".gov") || strings.Contains(h, "sec.gov") || strings.Contains(h, "federalregister.gov"):
		return siteProfile{Kind: "sec", SiteName: titleFromHost(h), ServerHdr: "AkamaiGHost", Generator: "Drupal 10", ThemeHex: "#002b49"}
	case strings.HasPrefix(h, "docs.") || strings.Contains(h, "gitbook.io"):
		return siteProfile{Kind: "docs", SiteName: titleFromHost(h), ServerHdr: "cloudflare", Generator: "Docusaurus 3.5", ThemeHex: "#1e293b"}
	default:
		return siteProfile{Kind: "blog", SiteName: titleFromHost(h), ServerHdr: "cloudflare", Generator: "Next.js", ThemeHex: "#0f172a"}
	}
}

func titleFromHost(h string) string {
	parts := strings.Split(h, ".")
	if len(parts) >= 2 {
		base := parts[len(parts)-2]
		if len(base) > 0 {
			return strings.ToUpper(base[:1]) + base[1:]
		}
	}
	return h
}

func setRealisticHeaders(w http.ResponseWriter, host, reqPath string) {
	prof := classifySite(host)
	h := sha256.Sum256([]byte(host + "|" + reqPath))
	ray := hex.EncodeToString(h[:8])
	w.Header().Set("Server", prof.ServerHdr)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Vary", "Accept-Encoding")
	if prof.ServerHdr == "cloudflare" {
		w.Header().Set("CF-Ray", ray+"-FRA")
		w.Header().Set("CF-Cache-Status", "DYNAMIC")
	} else {
		w.Header().Set("X-Request-Id", ray+hex.EncodeToString(h[8:12]))
	}
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "public, max-age=60, stale-while-revalidate=300")
	}
}

func buildHeadStyles(prof siteProfile, seed []byte) string {
	var b strings.Builder
	b.Grow(32000)
	b.WriteString("<style data-app-css=\"core\">\n:root{--bg:#ffffff;--surface:#f8fafc;--surface-2:#f1f5f9;--ink:#0f172a;--ink-2:#334155;--muted:#64748b;--border:#e2e8f0;--accent:")
	b.WriteString(prof.ThemeHex)
	b.WriteString(";--radius:8px;--font-sans:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Inter,Helvetica,Arial,sans-serif;--font-mono:ui-monospace,SFMono-Regular,Menlo,Monaco,Consolas,monospace}\n")
	b.WriteString("*,*::before,*::after{box-sizing:border-box}html{line-height:1.5;-webkit-text-size-adjust:100%}body{margin:0;font-family:var(--font-sans);color:var(--ink);background:var(--bg);-webkit-font-smoothing:antialiased}\n")

	prefixes := []string{"layout", "header", "nav", "hero", "article", "prose", "meta", "card", "table", "badge", "btn", "sidebar", "footer", "grid", "panel", "list", "tabs", "modal", "tooltip", "dropdown", "alert", "code", "callout", "pagination", "breadcrumb", "avatar", "toolbar", "search", "drawer", "toast", "banner", "chip", "divider", "skeleton", "popover", "accordion", "timeline", "stat", "metric", "chart"}
	if prof.Kind == "discourse" {
		prefixes = append(prefixes, "d-header", "topic-body", "topic-meta-data", "topic-post", "post-stream", "cooked", "crawler-post", "topic-map", "discourse-tag", "topic-category", "timeline-container", "suggested-topics", "user-info", "badge-wrapper", "quote-controls", "post-infos", "topic-footer-main-buttons")
	} else if prof.Kind == "explorer" {
		prefixes = append(prefixes, "card-header", "hash-tag", "tx-row", "contract-code", "address-tag", "token-badge", "gas-tracker", "block-summary", "method-pill", "log-entry", "abi-table", "filter-bar", "status-pill", "copy-btn", "nav-tabs", "dropdown-menu", "data-grid")
	} else if prof.Kind == "news" {
		prefixes = append(prefixes, "masthead", "byline", "dateline", "article-body", "article-lead", "story-header", "related-rail", "ticker-tape", "newsletter-box", "share-bar", "topic-pill", "author-card", "live-badge", "breaking-strip", "figure-caption", "pull-quote")
	}

	extraVariants := 14 + int(seed[0]%12)
	for i, p := range prefixes {
		pad := 4 + ((int(seed[i%len(seed)]) + i*3) % 24)
		fs := 12 + ((i + int(seed[(i+1)%len(seed)])) % 8)
		fmt.Fprintf(&b, ".%s-%s{display:flex;flex-direction:column;gap:%dpx;padding:%dpx %dpx;font-size:%dpx;line-height:1.55;color:var(--ink);border-color:var(--border)}\n",
			prof.Kind, p, 4+(i%12), pad, pad+4, fs)
		fmt.Fprintf(&b, ".%s-%s__inner{max-width:%dpx;margin:0 auto;width:100%%;position:relative}\n",
			prof.Kind, p, 720+(i%6)*80)
		fmt.Fprintf(&b, ".%s-%s__title{font-weight:%d;letter-spacing:-0.015em;margin:0 0 %dpx}\n",
			prof.Kind, p, 500+((i%3)*100), 4+(i%10))
		fmt.Fprintf(&b, ".%s-%s__meta{display:inline-flex;align-items:center;gap:8px;color:var(--muted);font-size:13px}\n",
			prof.Kind, p)
		fmt.Fprintf(&b, ".%s-%s:hover{border-color:var(--accent);background:var(--surface)}\n",
			prof.Kind, p)
		if i < extraVariants {
			fmt.Fprintf(&b, "@media(max-width:768px){.%s-%s{padding:%dpx;gap:%dpx;font-size:%dpx}.%s-%s__inner{max-width:100%%}}\n",
				prof.Kind, p, max(4, pad-4), 4+(i%6), max(12, fs-1), prof.Kind, p)
		}
	}
	b.WriteString("</style>")
	return b.String()
}

func wrapRealisticHTML(host, reqPath, title, bodyHTML string, pub time.Time, extraHead, extraBody, articleClass string) string {
	prof := classifySite(host)
	cleanHost := strings.ToLower(strings.TrimPrefix(host, "www."))
	canonicalURL := "https://" + host + reqPath
	sum := sha256.Sum256([]byte(canonicalURL + "|" + title))

	ldType := "WebPage"
	switch prof.Kind {
	case "news":
		ldType = "NewsArticle"
	case "discourse":
		ldType = "DiscussionForumPosting"
	case "blog", "docs":
		ldType = "Article"
	}
	ldJSON, _ := json.Marshal(map[string]any{
		"@context":      "https://schema.org",
		"@type":         ldType,
		"headline":      title,
		"url":           canonicalURL,
		"datePublished": pub.UTC().Format(time.RFC3339),
		"dateModified":  pub.UTC().Format(time.RFC3339),
		"publisher": map[string]any{
			"@type": "Organization",
			"name":  prof.SiteName,
			"url":   "https://" + host,
		},
	})

	buildID := hex.EncodeToString(sum[:10])
	appState, _ := json.Marshal(map[string]any{
		"buildId":   buildID,
		"site":      prof.SiteName,
		"host":      cleanHost,
		"path":      reqPath,
		"locale":    "en-US",
		"timestamp": pub.UTC().Format(time.RFC3339),
		"theme":     "light",
		"features": map[string]bool{
			"search":       true,
			"syndication":  true,
			"darkMode":     true,
			"telemetry":    false,
			"liveUpdates":  prof.Kind == "explorer" || prof.Kind == "news",
			"discourseApi": prof.Kind == "discourse",
		},
	})

	artAttr := ""
	if articleClass != "" {
		artAttr = fmt.Sprintf(` class="%s"`, html.EscapeString(articleClass))
	} else if prof.Kind == "discourse" {
		artAttr = ` class="topic-body crawler-post"`
	} else if prof.Kind == "news" {
		artAttr = ` class="ArticleContent"`
	}

	var b strings.Builder
	b.Grow(40000 + len(bodyHTML))
	b.WriteString("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n")
	b.WriteString("<meta charset=\"utf-8\"/>\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"/>\n")
	fmt.Fprintf(&b, "<title>%s | %s</title>\n", html.EscapeString(title), html.EscapeString(prof.SiteName))
	fmt.Fprintf(&b, "<link rel=\"canonical\" href=\"%s\"/>\n", html.EscapeString(canonicalURL))
	fmt.Fprintf(&b, "<meta name=\"generator\" content=\"%s\"/>\n", html.EscapeString(prof.Generator))
	fmt.Fprintf(&b, "<meta property=\"og:site_name\" content=\"%s\"/>\n", html.EscapeString(prof.SiteName))
	fmt.Fprintf(&b, "<meta property=\"og:title\" content=\"%s\"/>\n", html.EscapeString(title))
	fmt.Fprintf(&b, "<meta property=\"og:url\" content=\"%s\"/>\n", html.EscapeString(canonicalURL))
	fmt.Fprintf(&b, "<meta property=\"og:type\" content=\"article\"/>\n")
	fmt.Fprintf(&b, "<meta property=\"article:published_time\" content=\"%s\"/>\n", pub.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "<meta name=\"twitter:card\" content=\"summary_large_image\"/>\n")
	fmt.Fprintf(&b, "<meta name=\"twitter:title\" content=\"%s\"/>\n", html.EscapeString(title))
	if extraHead != "" {
		b.WriteString(extraHead)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "<script type=\"application/ld+json\">%s</script>\n", string(ldJSON))
	b.WriteString(buildHeadStyles(prof, sum[:]))
	b.WriteString("\n</head>\n<body>\n")
	b.WriteString("<div id=\"app-root\">\n<main id=\"main-outlet\">\n")
	fmt.Fprintf(&b, "<article%s>\n", artAttr)
	fmt.Fprintf(&b, "<h1>%s</h1>\n", html.EscapeString(title))
	fmt.Fprintf(&b, "<time datetime=\"%s\">%s</time>\n", pub.UTC().Format(time.RFC3339), pub.UTC().Format("January 2, 2006 15:04 UTC"))
	b.WriteString("<div class=\"cooked entry-content\">\n")
	b.WriteString(bodyHTML)
	b.WriteString("\n</div>\n</article>\n</main>\n</div>\n")
	if extraBody != "" {
		b.WriteString(extraBody)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "<script id=\"__APP_STATE__\" type=\"application/json\">%s</script>\n", string(appState))
	b.WriteString("</body>\n</html>\n")
	return b.String()
}

var topicIDRe = regexp.MustCompile(`/t/(?:[^/]+/)?(\d+)(?:\.json)?$`)
var ethBlockMentionRe = regexp.MustCompile(`(?i)\bblock\s*#?\s*(2\d,\d{3},\d{3}|2\d{7})\b`)

func pickDiscourseAuthor(host, reqPath string) (string, string) {
	h := strings.ToLower(host)
	sum := sha256.Sum256([]byte(host + "|" + reqPath))
	var pool [][2]string
	switch {
	case strings.Contains(h, "aave"):
		pool = [][2]string{{"bgd_labs", "BGD Labs"}, {"marczeller", "Marc Zeller"}, {"chaos_labs", "Chaos Labs"}, {"llamaxyz", "LlamaRisk"}}
	case strings.Contains(h, "morpho"):
		pool = [][2]string{{"gauntlet_risk", "Gauntlet"}, {"steakhouse_ops", "Steakhouse Financial"}, {"morpho_assoc", "Morpho Association"}}
	case strings.Contains(h, "curve"):
		pool = [][2]string{{"llama_risk", "LlamaRisk"}, {"curve_contributors", "Curve Contributors"}, {"swissstake_ops", "SwissStake"}}
	case strings.Contains(h, "uniswap"):
		pool = [][2]string{{"erin_koen", "Erin Koen"}, {"gfx_labs", "GFX Labs"}, {"gauntlet_gov", "Gauntlet"}}
	case strings.Contains(h, "cow"):
		pool = [][2]string{{"cow_core", "CoW Core"}, {"karpatkey_ops", "karpatkey"}, {"middleway_eth", "middleway.eth"}}
	case strings.Contains(h, "ethena"):
		pool = [][2]string{{"ethena_risk", "Ethena Risk Committee"}, {"block_analitica", "Block Analitica"}}
	case strings.Contains(h, "euler"):
		pool = [][2]string{{"euler_labs", "Euler Labs"}, {"objective_labs", "Objective Labs"}}
	default:
		pool = [][2]string{{"protocol_steward", "Protocol Steward"}, {"risk_committee", "Risk Committee"}, {"core_contributors", "Core Contributors"}, {"delegate_ops", "Delegate Ops"}}
	}
	chosen := pool[int(sum[0])%len(pool)]
	return chosen[0], chosen[1]
}

func (s *Server) scenarioEthBlockAnchor() int64 {
	var maxBlk int64
	scan := func(txt string) {
		for _, m := range ethBlockMentionRe.FindAllStringSubmatch(txt, -1) {
			digits := strings.ReplaceAll(m[1], ",", "")
			var v int64
			if _, err := fmt.Sscanf(digits, "%d", &v); err == nil && v >= 20000000 && v <= 30000000 && v > maxBlk {
				maxBlk = v
			}
		}
	}
	for _, p := range s.spec.WebPages {
		scan(p.Title)
		scan(p.Body)
	}
	for _, x := range s.spec.XPosts {
		scan(x.Text)
	}
	for _, f := range s.spec.Feeds {
		scan(f.Title)
		scan(f.BodyText)
		scan(f.Summary)
	}
	return maxBlk
}

func (s *Server) resolvePageTime(rawURL, expr string, phase int) time.Time {
	if expr != "" {
		if t, err := time.Parse(time.RFC3339, expr); err == nil {
			return t.UTC()
		}
	}
	base := s.phaseTime(phase).UTC()
	sum := sha256.Sum256([]byte(rawURL + "|" + expr))
	secJitter := time.Duration(sum[0]%60) * time.Second

	isImmediate := expr == "" || expr == "0m" || expr == "-0m" || expr == "-1m" || expr == "-2m"
	if isImmediate {
		host := ""
		if u, err := url.Parse(rawURL); err == nil {
			host = u.Host
		}
		prof := classifySite(host)
		switch prof.Kind {
		case "discourse", "docs", "github", "sec":
			mins := 35 + int(sum[1])%210 // -35m to -4h05m
			return base.Add(-time.Duration(mins)*time.Minute - secJitter)
		case "explorer":
			mins := 8 + int(sum[1])%45 // -8m to -53m
			return base.Add(-time.Duration(mins)*time.Minute - secJitter)
		default:
			mins := 4 + int(sum[1])%32 // -4m to -36m
			return base.Add(-time.Duration(mins)*time.Minute - secJitter)
		}
	}

	if strings.HasPrefix(expr, "-") && len(expr) >= 3 {
		unit := expr[len(expr)-1]
		num, err := strconv.Atoi(expr[1 : len(expr)-1])
		if err == nil {
			switch unit {
			case 'm':
				extraMin := int(sum[1]) % 5
				return base.Add(-time.Duration(num+extraMin)*time.Minute - secJitter)
			case 'h':
				extraMin := int(sum[1]) % 47
				return base.Add(-time.Duration(num)*time.Hour - time.Duration(extraMin)*time.Minute - secJitter)
			case 'd':
				day := base.Add(-time.Duration(num) * 24 * time.Hour)
				hr := 8 + int(sum[1])%14 // 08:00..21:59 UTC
				mn := int(sum[2]) % 60
				return time.Date(day.Year(), day.Month(), day.Day(), hr, mn, int(sum[0]%60), 0, time.UTC)
			}
		}
	}
	mins := 5 + int(sum[1])%25
	return base.Add(-time.Duration(mins)*time.Minute - secJitter)
}

func (s *Server) tryDiscourseJSON(w http.ResponseWriter, host, reqPath string) (string, int) {
	if !strings.HasSuffix(reqPath, ".json") {
		return "", 0
	}
	prof := classifySite(host)
	if prof.Kind != "discourse" {
		return "", 0
	}
	basePath := strings.TrimSuffix(reqPath, ".json")
	hostClean := strings.ToLower(strings.TrimPrefix(host, "www."))
	normBase := strings.TrimRight(basePath, "/")

	allPages := make([]WebPage, 0, len(s.spec.WebPages)+len(s.bgPages))
	allPages = append(allPages, s.spec.WebPages...)
	allPages = append(allPages, s.bgPages...)
	for _, p := range allPages {
		if !s.visible(p.Phase, p.MaxPhase) {
			continue
		}
		u, err := url.Parse(p.URL)
		if err != nil {
			continue
		}
		pHost := strings.ToLower(strings.TrimPrefix(u.Host, "www."))
		pPath := strings.TrimRight(u.Path, "/")
		if pHost == hostClean && pPath == normBase {
			pub := s.resolvePageTime(p.URL, p.PublishedAt, p.Phase)
			tid := 1000
			if m := topicIDRe.FindStringSubmatch(reqPath); len(m) == 2 {
				_, _ = fmt.Sscanf(m[1], "%d", &tid)
			}
			slug := path.Base(strings.TrimSuffix(normBase, fmt.Sprintf("/%d", tid)))
			user, display := pickDiscourseAuthor(host, reqPath)
			sum := sha256.Sum256([]byte(p.URL))
			views := 180 + int(sum[1])*9
			likes := 4 + int(sum[2])%28
			resp := map[string]any{
				"id":             tid,
				"title":          p.Title,
				"slug":           slug,
				"posts_count":    1,
				"views":          views,
				"like_count":     likes,
				"created_at":     pub.UTC().Format(time.RFC3339),
				"last_posted_at": pub.UTC().Format(time.RFC3339),
				"post_stream": map[string]any{
					"posts": []map[string]any{
						{
							"id":               tid*10 + 1,
							"post_number":      1,
							"username":         user,
							"name":             display,
							"trust_level":      3,
							"created_at":       pub.UTC().Format(time.RFC3339),
							"updated_at":       pub.UTC().Format(time.RFC3339),
							"cooked":           "<p>" + strings.ReplaceAll(html.EscapeString(p.Body), "\n", "</p><p>") + "</p>",
							"raw":              p.Body,
							"reads":            views / 3,
						},
					},
				},
			}
			setRealisticHeaders(w, host, reqPath)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(resp)
			return "discourse_json:" + p.ID, 200
		}
	}
	return "", 0
}

type rpcChainInfo struct {
	ChainIDHex   string
	NetVersion   string
	BaseBlock    int64
	BlockSeconds float64
}

func matchPublicRPCHost(host string) (rpcChainInfo, bool) {
	h := strings.ToLower(strings.TrimPrefix(host, "www."))
	switch {
	case strings.Contains(h, "ethereum-rpc.publicnode.com") || h == "eth.llamarpc.com" || h == "cloudflare-eth.com" || h == "rpc.ankr.com":
		return rpcChainInfo{"0x1", "1", 26752500, 12.0}, true
	case h == "mainnet.base.org" || strings.Contains(h, "base-rpc.publicnode.com"):
		return rpcChainInfo{"0x2105", "8453", 40820000, 2.0}, true
	case h == "arb1.arbitrum.io" || strings.Contains(h, "arbitrum-one-rpc.publicnode.com"):
		return rpcChainInfo{"0xa4b1", "42161", 412500000, 0.25}, true
	case strings.Contains(h, "bsc-dataseed") || strings.Contains(h, "bsc-rpc.publicnode.com"):
		return rpcChainInfo{"0x38", "56", 54200000, 3.0}, true
	case h == "api.avax.network" || strings.Contains(h, "avalanche-c-chain-rpc.publicnode.com"):
		return rpcChainInfo{"0xa86a", "43114", 68400000, 2.0}, true
	case strings.Contains(h, "rpc.hyperliquid.xyz"):
		return rpcChainInfo{"0x3e7", "999", 18400000, 1.0}, true
	case strings.Contains(h, "rpc.mainnet.near.org") || strings.Contains(h, "rpc.fastnear.com"):
		return rpcChainInfo{"0x0", "near-mainnet", 228450000, 1.0}, true
	default:
		return rpcChainInfo{}, false
	}
}

func (s *Server) tryPublicRPCFallback(w http.ResponseWriter, host, reqPath string, rawBody []byte) (string, int) {
	info, ok := matchPublicRPCHost(host)
	if !ok {
		return "", 0
	}
	var req map[string]any
	if err := json.Unmarshal(rawBody, &req); err != nil {
		setRealisticHeaders(w, host, reqPath)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":null,"error":{"code":-32005,"message":"public RPC rate limit exceeded"}}`)
		return "rpc_rate_limit:" + host, http.StatusTooManyRequests
	}
	id := req["id"]
	method, _ := req["method"].(string)
	setRealisticHeaders(w, host, reqPath)
	w.Header().Set("Content-Type", "application/json")
	switch method {
	case "eth_chainId":
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": info.ChainIDHex})
		return "rpc_chain_id:" + host, 200
	case "net_version":
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": info.NetVersion})
		return "rpc_net_version:" + host, 200
	case "eth_blockNumber":
		var blk int64
		if info.ChainIDHex == "0x1" {
			if anchor := s.scenarioEthBlockAnchor(); anchor > 0 {
				blk = anchor + 185
			}
		}
		if blk == 0 {
			ref := time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)
			delta := worldNow().UTC().Sub(ref).Seconds()
			blk = info.BaseBlock + int64(delta/info.BlockSeconds)
			if blk < 1 {
				blk = info.BaseBlock
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": fmt.Sprintf("0x%x", blk)})
		return "rpc_block_number:" + host, 200
	default:
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"error": map[string]any{
				"code":    -32005,
				"message": "public RPC request limit exceeded; retry later or use a dedicated endpoint",
			},
		})
		return "rpc_rate_limit:" + method, http.StatusTooManyRequests
	}
}

func (s *Server) tryAPIRateLimitFallback(w http.ResponseWriter, host, reqPath string) (string, int) {
	h := strings.ToLower(strings.TrimPrefix(host, "www."))
	switch {
	case strings.HasPrefix(h, "api.etherscan.io") || strings.HasPrefix(h, "api.basescan.org") || strings.HasPrefix(h, "api.arbiscan.io") || strings.HasPrefix(h, "api.bscscan.com") || strings.HasPrefix(h, "api.snowtrace.io"):
		setRealisticHeaders(w, host, reqPath)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"0","message":"NOTOK","result":"Max rate limit reached, please use API Key for higher rate limit"}`)
		return "explorer_api_ratelimit:" + h, 200
	case h == "api.llama.fi" || h == "coins.llama.fi" || h == "yields.llama.fi" || h == "stablecoins.llama.fi" || h == "pro-api.coingecko.com" || h == "api.coingecko.com" || h == "hub.snapshot.org" || h == "api.hyperliquid.xyz" || strings.HasPrefix(h, "api.dune.com") || strings.Contains(h, "blockscout.com") && strings.HasPrefix(reqPath, "/api/"):
		setRealisticHeaders(w, host, reqPath)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":"rate_limit_exceeded","message":"Rate limit exceeded for unauthenticated requests. Please retry later."}`)
		return "api_ratelimit:" + h, http.StatusTooManyRequests
	default:
		return "", 0
	}
}

func renderRealisticNotFound(w http.ResponseWriter, host, reqPath string) {
	prof := classifySite(host)
	setRealisticHeaders(w, host, reqPath)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	body := fmt.Sprintf("<p>The page <code>%s</code> could not be found on %s.</p><p>It may have been moved, archived, or require authentication.</p>",
		html.EscapeString(reqPath), html.EscapeString(prof.SiteName))
	_, _ = io.WriteString(w, wrapRealisticHTML(host, reqPath, "Page Not Found (404)", body, worldNow().UTC(), "", "", "error-page"))
}
