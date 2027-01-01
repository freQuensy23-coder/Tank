package sandbox

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

func TestBrowserReplies(t *testing.T) {
	ok := replyPrefix + `{"version":1,"ok":true,"result":{"status":200},"url":"https://x/"}`
	for raw, want := range map[string]string{
		"":                           "Sandbox browser worker must return exactly one protocol reply",
		"noise\n" + ok + "\r\n" + ok: "Sandbox browser worker must return exactly one protocol reply",
		ok + "\n[exit 1]":            "Sandbox browser transport reported a failed command",
		"[error: lost]\n" + ok:       "Sandbox browser transport reported a failed command",
		replyPrefix + "{":            "Sandbox browser worker returned an invalid response; verify the sandbox image and execution status",
		replyPrefix + "[]":           "Sandbox browser protocol mismatch",
		replyPrefix + "null":         "Sandbox browser protocol mismatch",
		replyPrefix + `{"version":2,"ok":true,"result":1}`:           "Sandbox browser protocol mismatch",
		replyPrefix + `{"version":1,"ok":1,"result":1}`:              "Sandbox browser protocol mismatch",
		replyPrefix + `{"version":1,"ok":true}`:                      "Sandbox browser protocol mismatch",
		replyPrefix + `{"version":1,"ok":true,"result":1,"url":7}`:   "Sandbox browser protocol mismatch",
		replyPrefix + `{"version":1,"ok":false}`:                     "Sandbox browser protocol mismatch",
		replyPrefix + `{"version":1,"ok":false,"error":"100% gone"}`: "100% gone",
		"warning: x\r\n" + ok + "\r\n":                               "",
		replyPrefix + `{"version":1,"ok":true,"result":null}`:        "",
	} {
		text, err := readReply(raw)
		if err == nil {
			_, err = parseReply(text)
		}
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", raw, got, want)
		}
	}
	if _, err := readReply(replyPrefix + strings.Repeat("x", maxReplyUnits+1)); err == nil || err.Error() != "Sandbox browser reply exceeds size limit" {
		t.Errorf("got %v", err)
	}
	if _, err := readReply(strings.Repeat("x", 2*maxReplyUnits+1)); err == nil || err.Error() != "Sandbox browser transport output exceeds size limit" {
		t.Errorf("got %v", err)
	}
}

func TestBrowserCommand(t *testing.T) {
	script, err := browserCommand("SES-1", "goto", map[string]any{"url": "'; rm -rf /"})
	if err != nil {
		t.Fatal(err)
	}
	head, encoded, _ := strings.Cut(script, " --request ")
	if want := "'python3' '/opt/tank/browser-worker.py' '--state-dir' '/workspace/.tank-browser/4b034a7f1a8a7f9f4e8c8b467f6b7bbc'"; head != want {
		t.Errorf("got %s", head)
	}
	request, err := base64.StdEncoding.DecodeString(strings.Trim(encoded, "'"))
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Version int               `json:"version"`
		Op      string            `json:"op"`
		Args    map[string]string `json:"args"`
	}
	if err := json.Unmarshal(request, &sent); err != nil || sent.Version != 1 || sent.Op != "goto" || sent.Args["url"] != "'; rm -rf /" {
		t.Errorf("got %s, %v", request, err)
	}
}

func TestMarkdown(t *testing.T) {
	for page, want := range map[string]string{
		"<h1>A <em>b</em></h1><p>one<br>two</p>":                            "# A _b_\n\none\ntwo",
		"<title>T &amp; t</title><p>x</p>":                                  "# T & t\n\nx",
		"<p>a <b>bold</b>, <a href='/x y'> link </a>end</p>":                "a **bold**, [link](/x%20y) end",
		"<ul><li>a<ul><li>b</li></ul></li><li><p>c</p><p>d</p></li></ul>":   "- a\n  - b\n- c\n\n  d",
		"<ol start=3><li>a</li><li>b</li></ol>":                             "3. a\n4. b",
		"<pre><code>x  = 1\n  y</code></pre>":                               "```\nx  = 1\n  y\n```",
		"<blockquote><p>a</p><p>b</p></blockquote>":                         "> a\n>\n> b",
		"<table><tr><th>A</th><th>B</th></tr><tr><td>1|2</td></tr></table>": "| A | B |\n| --- | --- |\n| 1\\|2 |  |",
		"<table><tr><td><p>layout</p></td></tr></table>":                    "layout",
		"<script>x</script><nav>menu</nav><style>y</style><p>text</p>":      "text",
		"<img src='data:x' alt='gone'><img src=/a.png alt='A'>":             "gone![A](/a.png)",
		"<p>use <code>a_b</code> now</p><hr>":                               "use `a_b` now\n\n---",
		"<a href='/card'><h2>Title</h2><p>More</p></a>":                     "[Title More](/card)",
		"<a href='javascript:x()'>press</a>":                                "press",
		"":                                                                  "",
	} {
		if got, _ := markdown(page, never); got != want {
			t.Errorf("%s:\n got %q\nwant %q", page, got, want)
		}
	}
	deep, _ := markdown(strings.Repeat("<div>", 5000)+"end"+strings.Repeat("</div>", 5000), never)
	if !strings.Contains(deep, "end") {
		t.Errorf("a deep page gave %q", deep)
	}
}

func TestPageAddresses(t *testing.T) {
	for given, want := range map[string]string{
		" HTTPS://x.org/a b?c=d e\n": "HTTPS://x.org/a%20b?c=d%20e",
		"http://x.org/100%":          "http://x.org/100%",
		"http://x.org/%zz?q=5%":      "http://x.org/%zz?q=5%",
		"http://x.org/a%20b":         "http://x.org/a%20b",
		"http://x.\torg/новости":     "http://x.org/новости",
	} {
		if got, err := pageAddress(given); err != nil || got != want {
			t.Errorf("%q: got %q, %v", given, got, err)
		}
	}
	for given, want := range map[string]string{
		"x.org":          "Invalid URL",
		"http://":        "Invalid URL",
		"http://a b/c":   "Invalid URL",
		"file:///etc/x":  "URL protocol \"file:\" is not allowed (only http/https)",
		"mailto:a@b.org": "URL protocol \"mailto:\" is not allowed (only http/https)",
	} {
		if _, err := pageAddress(given); err == nil || err.Error() != want {
			t.Errorf("%q: got %v", given, err)
		}
	}
}

func TestPageForms(t *testing.T) {
	for _, c := range []struct {
		page fetched
		want string
	}{
		{fetched{status: 200, contentType: "", body: []byte("<p>x</p>")}, "x"},
		{fetched{status: 200, contentType: "text/html; charset=windows-1251", body: []byte("<p>\xf2\xe5\xea\xf1\xf2</p>")}, "текст"},
		{fetched{status: 200, contentType: "application/rss+xml", body: []byte("<rss>x</rss>")}, "<rss>x</rss>"},
		{fetched{status: 500, contentType: "text/html", body: []byte("<p>x</p>")}, rawNote + "<p>x</p>"},
		{fetched{status: 200, contentType: "application/pdf", body: []byte("%PDF\xff")}, rawNote + "%PDF\uFFFD"},
	} {
		if got := present(c.page, 1000, never); got != c.want {
			t.Errorf("%+v: got %q", c.page, got)
		}
	}
	const cut = "\n\n…[truncated to 50000 chars]"
	if got := present(fetched{status: 200, contentType: "application/json", body: []byte(strings.Repeat("x", 60000))}, 50000, never); got != rawNote+strings.Repeat("x", 50000-len([]rune(rawNote)))+cut {
		t.Errorf("a long raw page ends with %q", got[len(got)-60:])
	}
	if got := present(fetched{status: 404, contentType: "text/plain", body: []byte(strings.Repeat("x", 60000))}, 60000, never); got != rawNote+strings.Repeat("x", 50000)+"\n...(truncated, total 60000 chars)" {
		t.Errorf("got %d characters", len(got))
	}
}

func TestSearchCommands(t *testing.T) {
	number := func(n float64) *float64 { return &n }
	yes, no := true, false
	for _, c := range []struct {
		args grepArgs
		want string
	}{
		{grepArgs{Pattern: "it's"}, `set -o pipefail; rg -l -e 'it'\''s' -- '/workspace' | head -n 250`},
		{grepArgs{Pattern: "a", Path: "/x", Mode: "count", HeadLimit: number(0)}, `set -o pipefail; rg -c --with-filename -e 'a' -- '/x'`},
		{grepArgs{Pattern: "a", Mode: "content", IgnoreCase: &yes, Multiline: &yes, After: number(1), Before: number(2), Around: number(0), Glob: "*.{ts,js}", Type: "js", HeadLimit: number(5)},
			`set -o pipefail; rg -n -i -U --multiline-dotall -A1 -B2 -C0 --glob='*.{ts,js}' --type='js' -e 'a' -- '/workspace' | head -n 5`},
		{grepArgs{Pattern: "a", Mode: "content", Numbers: &no}, `set -o pipefail; rg -e 'a' -- '/workspace' | head -n 250`},
	} {
		if got := grepCommand(c.args); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
	for _, c := range []struct {
		mode string
		r    result
		want string
	}{
		{"count", result{}, "0\n"},
		{"content", result{}, "(matches found, but result body is empty)"},
		{"content", result{finished: finished{code: 141}, stdout: "x\n"}, "x"},
		{"count", result{stdout: "a:2\nb:3\n"}, "a:2\nb:3\n\nFound 5 total occurrences across 2 files."},
	} {
		if got := grepResult(c.mode, c.r); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestAnswerOfAStoppedContainerIsNotOutput(t *testing.T) {
	for _, text := range []string{
		"FailedPrecondition: container a0 init process is not running: failed precondition",
		"OCI runtime exec failed: exec failed: cannot exec in a stopped container\r\n",
		"cannot exec in a stopped state",
		"cannot exec in a deleted state",
		"Error response from daemon: no running task found: task a0 not found\n",
	} {
		kept := &sink{limit: 1000}
		w := &firstLine{found: func(string) { t.Error("a process number was found") }, next: kept}
		_, _ = w.Write([]byte(text))
		if err := w.flush(); err != nil || !w.refused || kept.text() != "" {
			t.Errorf("%q: refused %v, kept %q, %v", text, w.refused, kept.text(), err)
		}
	}
	kept := &sink{limit: 1000}
	w := &firstLine{found: func(string) {}, next: kept}
	_, _ = w.Write([]byte("17\nthe container is not running\n"))
	if err := w.flush(); err != nil || w.refused || kept.text() != "the container is not running\n" {
		t.Errorf("refused %v, kept %q, %v", w.refused, kept.text(), err)
	}
}

func never() bool { return false }

func TestHostilePagesAreConvertedInTime(t *testing.T) {
	for name, page := range map[string]string{
		"a run of backticks":       "<pre>" + strings.Repeat("`", 1<<20),
		"a wide and a long table":  "<table><tr>" + strings.Repeat("<td>a", 1<<12) + strings.Repeat("<tr><td>b", 1<<14),
		"much text in nested tags": strings.Repeat("<div>", 390) + strings.Repeat("abc de\n", 1<<18),
	} {
		start := clock.System{}.Mono()
		if text := present(fetched{status: 200, contentType: "text/html", body: []byte(page)}, 100, never); text == "" {
			t.Errorf("%s: no text", name)
		}
		if took := (clock.System{}).Mono() - start; took > 20*time.Second {
			t.Errorf("%s took %s", name, took)
		}
	}
	page := fetched{status: 200, contentType: "text/html", body: []byte(strings.Repeat("<blockquote>", 390) + strings.Repeat("a<br>", 1<<15))}
	calls := 0
	got := present(page, 1000, func() bool { calls++; return calls > 500 })
	if !strings.HasPrefix(got, rawNote+"<blockquote>") || calls > 501 {
		t.Errorf("got %.200q after %d calls", got, calls)
	}
	calls = 0
	slow := strings.Repeat("a</x>", 1<<17)
	if got, finished := markdown(slow, func() bool { calls++; return calls > 5 }); got != slow || finished || calls != 6 {
		t.Errorf("a page stopped while it is read gave %.200q, finished %t after %d calls", got, finished, calls)
	}
	wide, _ := markdown("<table><tr><td>a<td>b<tr><td>c</table>", never)
	if wide != "| a | b |\n| --- | --- |\n| c |  |" {
		t.Errorf("got %q", wide)
	}
}
