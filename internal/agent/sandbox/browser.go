package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	workerPath     = "/opt/tank/browser-worker.py"
	browserState   = "/workspace/.tank-browser"
	replyPrefix    = "__TANK_BROWSER_RPC_V1__ "
	maxReplyUnits  = 32 << 20
	browserTimeout = 90 * time.Second
	pageTimeout    = 30000
	textUnits      = 30000
	blankPage      = "about:blank"
)

var commandFailure = regexp.MustCompile(`^\[(?:exit(?:\s|\])|error:)`)

func readReply(raw string) (string, error) {
	if pytext.UTF16Len(raw) > maxReplyUnits*2 {
		return "", fault.Runtime("Sandbox browser transport output exceeds size limit")
	}
	var replies []string
	failed := false
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if reply, found := strings.CutPrefix(line, replyPrefix); found {
			replies = append(replies, reply)
		} else if commandFailure.MatchString(line) {
			failed = true
		}
	}
	switch {
	case failed:
		return "", fault.Runtime("Sandbox browser transport reported a failed command")
	case len(replies) != 1:
		return "", fault.Runtime("Sandbox browser worker must return exactly one protocol reply")
	case pytext.UTF16Len(replies[0]) > maxReplyUnits:
		return "", fault.Runtime("Sandbox browser reply exceeds size limit")
	}
	return replies[0], nil
}

type reply struct {
	result  json.RawMessage
	address *string
}

func parseReply(text string) (reply, error) {
	if !json.Valid([]byte(text)) {
		return reply{}, fault.Runtime("Sandbox browser worker returned an invalid response; verify the sandbox image and execution status")
	}
	mismatch := fault.Runtime("Sandbox browser protocol mismatch")
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &fields); err != nil || fields == nil {
		return reply{}, mismatch
	}
	var version float64
	var ok *bool
	if json.Unmarshal(fields["version"], &version) != nil || version != 1 || json.Unmarshal(fields["ok"], &ok) != nil || ok == nil {
		return reply{}, mismatch
	}
	var parsed reply
	if address, present := fields["url"]; present {
		if json.Unmarshal(address, &parsed.address) != nil || parsed.address == nil {
			return reply{}, mismatch
		}
	}
	if *ok {
		answer, present := fields["result"]
		if !present {
			return reply{}, mismatch
		}
		parsed.result = answer
		return parsed, nil
	}
	var problem *string
	if json.Unmarshal(fields["error"], &problem) != nil || problem == nil {
		return reply{}, mismatch
	}
	return reply{}, fault.Runtime("%s", *problem)
}

func browserCommand(sessionID, operation string, args map[string]any) (string, error) {
	if args == nil {
		args = map[string]any{}
	}
	request, err := json.Marshal(map[string]any{"version": 1, "op": operation, "args": args})
	if err != nil {
		return "", err
	}
	identity := sha256.Sum256([]byte(sessionID))
	state := browserState + "/" + hex.EncodeToString(identity[:])[:32]
	words := []string{"python3", workerPath, "--state-dir", state}
	for i, word := range words {
		words[i] = quote(word)
	}
	return strings.Join(words, " ") + " --request " + quote(base64.StdEncoding.EncodeToString(request)), nil
}

func quote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func (b *Box) call(ctx context.Context, operation string, args map[string]any) (json.RawMessage, error) {
	script, err := browserCommand(b.session, operation, args)
	if err != nil {
		return nil, err
	}
	stdout, stderr := &sink{limit: 2*maxReplyUnits + 1}, &sink{limit: maxResultUnits}
	done, err := b.run(ctx, command{
		argv: []string{shell, "-c", script}, timeout: browserTimeout, stdout: stdout, stderr: stderr,
	})
	if err != nil {
		return nil, err
	}
	if done.code != 0 {
		return nil, fault.Runtime("Sandbox browser transport reported a failed command")
	}
	raw, err := readReply(stdout.text())
	if err != nil {
		return nil, err
	}
	answer, err := parseReply(raw)
	if err != nil {
		return nil, err
	}
	if answer.address != nil {
		b.address = *answer.address
	}
	return answer.result, nil
}

func (b *Box) page(ctx context.Context, operation string, args map[string]any) (json.RawMessage, error) {
	if !b.opened {
		b.address = blankPage
		if _, err := b.call(ctx, "open", nil); err != nil {
			return nil, err
		}
		b.opened = true
	}
	return b.call(ctx, operation, args)
}

func (b *Box) closeBrowser(ctx context.Context) error {
	b.browser.Lock()
	defer b.browser.Unlock()
	if !b.opened {
		return nil
	}
	if _, err := b.call(ctx, "close", nil); err != nil {
		return err
	}
	b.opened = false
	return nil
}

type browserArgs struct {
	URL        string   `json:"url"`
	FullPage   *bool    `json:"full_page"`
	Selector   *string  `json:"selector"`
	Text       string   `json:"text"`
	Submit     *bool    `json:"submit"`
	MaxChars   *float64 `json:"max_chars"`
	Expression string   `json:"expression"`
}

type browserTool struct {
	problem string
	act     func(ctx context.Context, b *Box, a browserArgs) (answer, error)
}

var browserTools = map[string]browserTool{
	"browser_navigate":   {"Navigate error: ", navigate},
	"browser_screenshot": {"Screenshot error: ", screenshot},
	"browser_click":      {"Click error: ", click},
	"browser_type":       {"Type error: ", typeText},
	"browser_get_text":   {"Get text error: ", pageText},
	"browser_eval":       {"Eval error: ", evaluate},
	"browser_close":      {"Error: ", closePage},
}

func (t browserTool) run(ctx context.Context, b *Box, raw json.RawMessage) (answer, error) {
	var args browserArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return answer{}, err
	}
	if t.problem == "Error: " {
		return t.act(ctx, b, args)
	}
	b.browser.Lock()
	defer b.browser.Unlock()
	made, err := t.act(ctx, b, args)
	if err != nil && ctx.Err() == nil {
		return answer{text: t.problem + err.Error()}, nil
	}
	return made, err
}

func navigate(ctx context.Context, b *Box, a browserArgs) (answer, error) {
	raw, err := b.page(ctx, "goto", map[string]any{"url": a.URL, "waitUntil": "domcontentloaded", "timeout": pageTimeout})
	if err != nil {
		return answer{}, err
	}
	var loaded struct {
		Status *int `json:"status"`
	}
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return answer{}, fault.Runtime("Sandbox browser protocol mismatch")
	}
	status := "?"
	if loaded.Status != nil {
		status = itoa(*loaded.Status)
	}
	return answer{text: "Loaded " + b.address + " (HTTP " + status + ")"}, nil
}

func screenshot(ctx context.Context, b *Box, a browserArgs) (answer, error) {
	raw, err := b.page(ctx, "screenshot", map[string]any{"fullPage": a.FullPage != nil && *a.FullPage, "type": "png"})
	if err != nil {
		return answer{}, err
	}
	var encoded string
	if err := json.Unmarshal(raw, &encoded); err != nil {
		return answer{}, fault.Runtime("Sandbox browser protocol mismatch")
	}
	content, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return answer{}, fault.Runtime("Sandbox browser protocol mismatch")
	}
	return b.picture(content, "png")
}

func (b *Box) picture(content []byte, extension string) (answer, error) {
	saved, err := b.folder.saveImage(content, extension)
	if err != nil {
		return answer{}, err
	}
	return answer{images: []contracts.ImageRef{{Path: saved}}}, nil
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func click(ctx context.Context, b *Box, a browserArgs) (answer, error) {
	selector := text(a.Selector)
	if _, err := b.page(ctx, "click", map[string]any{"selector": selector, "timeout": pageTimeout}); err != nil {
		return answer{}, err
	}
	return answer{text: "Clicked: " + selector}, nil
}

func typeText(ctx context.Context, b *Box, a browserArgs) (answer, error) {
	selector := text(a.Selector)
	if _, err := b.page(ctx, "fill", map[string]any{"selector": selector, "text": a.Text, "timeout": pageTimeout}); err != nil {
		return answer{}, err
	}
	done := "Typed " + itoa(pytext.UTF16Len(a.Text)) + " chars into: " + selector
	if a.Submit != nil && *a.Submit {
		if _, err := b.page(ctx, "press", map[string]any{"selector": selector, "key": "Enter"}); err != nil {
			return answer{}, err
		}
		done += " (submitted)"
	}
	return answer{text: done}, nil
}

func pageText(ctx context.Context, b *Box, a browserArgs) (answer, error) {
	selector := text(a.Selector)
	if selector == "" {
		selector = "body"
	}
	raw, err := b.page(ctx, "inner_text", map[string]any{"selector": selector, "timeout": pageTimeout})
	if err != nil {
		return answer{}, err
	}
	var content string
	if err := json.Unmarshal(raw, &content); err != nil {
		return answer{}, fault.Runtime("Sandbox browser protocol mismatch")
	}
	limit := textUnits
	if a.MaxChars != nil {
		limit = max(int(*a.MaxChars), 0)
	}
	if total := pytext.UTF16Len(content); total > limit {
		content = pytext.UTF16Prefix(content, limit) + "\n\n...[truncated; " + itoa(total-limit) + " more chars]"
	}
	if content == "" {
		content = "(empty)"
	}
	return answer{text: content}, nil
}

func evaluate(ctx context.Context, b *Box, a browserArgs) (answer, error) {
	raw, err := b.page(ctx, "evaluate", map[string]any{"expression": a.Expression})
	if err != nil {
		return answer{}, err
	}
	value, err := record.DecodeOrdered(raw)
	if err != nil {
		return answer{}, err
	}
	shown, err := record.Dumps(value, record.FileStyle)
	if err != nil {
		return answer{}, err
	}
	return answer{text: pytext.UTF16Prefix(string(shown), textUnits)}, nil
}

func closePage(ctx context.Context, b *Box, _ browserArgs) (answer, error) {
	b.browser.Lock()
	opened := b.opened
	b.browser.Unlock()
	if !opened {
		return answer{text: "No browser session to close."}, nil
	}
	if err := b.closeBrowser(ctx); err != nil {
		return answer{}, err
	}
	return answer{text: "Browser session closed."}, nil
}
