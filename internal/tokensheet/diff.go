package tokensheet

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	diffColumns   = 110
	diffRowHeight = 24
	diffWidth     = 1200
	diffMaxRows   = (10_000 - diffWidth - 125) / diffRowHeight
	diffContext   = 2

	renderer   = "rsvg-convert"
	renderTime = 12 * time.Second
	renderExit = time.Second
)

type row struct{ marker, text string }

func diffRows(tokenID, before, after string) []row {
	name := tokenID + ".md"
	lines := pytext.UnifiedDiff(pytext.SplitLines(before), pytext.SplitLines(after), "a/"+name, "b/"+name, diffContext)
	var rows []row
	for _, line := range lines[min(2, len(lines)):] {
		marker := line[:1]
		if !strings.Contains("+-@", marker) {
			marker = " "
		}
		line = strings.Map(func(r rune) rune {
			if r < ' ' || r == '\ufffe' || r == '\uffff' {
				return -1
			}
			return r
		}, strings.ReplaceAll(line, "\t", "    "))
		shown := []rune(line)
		first := min(diffColumns, len(shown))
		rows = append(rows, row{marker, string(shown[:first])})
		for rest := shown[first:]; len(rest) > 0; {
			width := min(diffColumns-2, len(rest))
			rows = append(rows, row{marker, "  " + string(rest[:width])})
			rest = rest[width:]
		}
	}
	return rows
}

func checkDiffFits(tokenID, before, after string) error {
	if len(diffRows(tokenID, before, after)) > diffMaxRows {
		return fault.Value(
			"The change is too long to be shown in full in the Tank Ops image; propose a smaller change")
	}
	return nil
}

func colors(marker string) (background, text string) {
	switch marker {
	case "+":
		return "#dafbe1", "#116329"
	case "-":
		return "#ffebe9", "#82071e"
	case "@":
		return "#ddf4ff", "#0550ae"
	}
	return "#ffffff", "#24292f"
}

func diffSVG(tokenID, before, after string) string {
	shown := diffRows(tokenID, before, after)
	out := []string{
		fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d">`,
			diffWidth, 100+diffRowHeight*max(1, len(shown))+25),
		`<rect width="100%" height="100%" fill="#ffffff"/>`,
		`<rect width="100%" height="64" fill="#f6f8fa"/>`,
		`<rect x="0" y="63" width="100%" height="1" fill="#d0d7de"/>`,
		`<text x="24" y="26" font-size="19" font-family="DejaVu Sans, sans-serif" ` +
			`font-weight="bold" fill="#24292f">Token research update</text>`,
		fmt.Sprintf(`<text x="24" y="51" font-size="16" font-family="DejaVu Sans Mono, monospace" `+
			`fill="#57606a">%s.md</text>`, pytext.EscapeHTML(tokenID)),
	}
	for i, line := range shown {
		y := 77 + i*diffRowHeight
		background, text := colors(line.marker)
		out = append(out,
			fmt.Sprintf(`<rect y="%d" width="%d" height="%d" fill="%s"/>`, y-17, diffWidth, diffRowHeight, background),
			fmt.Sprintf(`<text x="24" y="%d" font-size="15" font-family="DejaVu Sans Mono, monospace" `+
				`fill="%s" xml:space="preserve">%s</text>`, y, text, pytext.EscapeHTML(line.text)))
	}
	return strings.Join(append(out, "</svg>"), "\n")
}

func (s *Service) DiffPNG(ctx context.Context, tokenID, before, after string) ([]byte, error) {
	limited, cancel := context.WithTimeout(ctx, renderTime)
	defer cancel()
	command := exec.CommandContext(limited, renderer, "--format", "png")
	command.Stdin = strings.NewReader(diffSVG(tokenID, before, after))
	command.WaitDelay = renderExit
	var image bytes.Buffer
	command.Stdout = &image
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fault.Wrap(fault.RuntimeError, err, "GitHub-style diff image could not be rendered")
	}
	return image.Bytes(), nil
}
