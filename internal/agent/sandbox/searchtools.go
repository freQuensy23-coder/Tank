package sandbox

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

const defaultHead = 250

var lineTotal = regexp.MustCompile(`:(\d+)$`)

type globArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func globCommand(a globArgs) string {
	loop := "for f in " + a.Pattern + `; do printf '%s\t%s\n' "$(stat -c %Y "$f" 2>/dev/null || echo 0)" "$f"; done | sort -rn | head -n 250 | cut -f2-`
	return "cd " + quote(orWorkDir(a.Path)) + " 2>/dev/null && bash -O globstar -O nullglob -c " + quote(loop)
}

func orWorkDir(name string) string {
	if name == "" {
		return WorkDir
	}
	return name
}

func globTool(ctx context.Context, b *Box, a globArgs) (answer, error) {
	r, err := b.shell(ctx, globCommand(a), nil, 0)
	if err != nil {
		return answer{}, err
	}
	return answer{text: globResult(r)}, nil
}

func globResult(r result) string {
	text := r.output()
	switch {
	case r.code != 0:
		return truncateResult("Error: glob exited with code "+itoa(r.code)+"\n"+text, r.extra)
	case text == "":
		return "No files matched the pattern"
	}
	return truncateResult(foundFiles(text), r.extra)
}

func filled(text string) []string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func foundFiles(text string) string {
	files := filled(text)
	return "Found " + itoa(len(files)) + " file" + plural(len(files)) + "\n" + strings.Join(files, "\n")
}

type grepArgs struct {
	Pattern    string   `json:"pattern"`
	Path       string   `json:"path"`
	Mode       string   `json:"output_mode"`
	Glob       string   `json:"glob"`
	Type       string   `json:"type"`
	IgnoreCase *bool    `json:"-i"`
	Numbers    *bool    `json:"-n"`
	After      *float64 `json:"-A"`
	Before     *float64 `json:"-B"`
	Around     *float64 `json:"-C"`
	Multiline  *bool    `json:"multiline"`
	HeadLimit  *float64 `json:"head_limit"`
}

func (a grepArgs) mode() string {
	if a.Mode == "" {
		return "files_with_matches"
	}
	return a.Mode
}

func set(flag *bool) bool { return flag != nil && *flag }

func grepCommand(a grepArgs) string {
	flags := []string{"rg"}
	switch mode := a.mode(); {
	case mode == "files_with_matches":
		flags = append(flags, "-l")
	case mode == "count":
		flags = append(flags, "-c", "--with-filename")
	case a.Numbers == nil || *a.Numbers:
		flags = append(flags, "-n")
	}
	if set(a.IgnoreCase) {
		flags = append(flags, "-i")
	}
	if set(a.Multiline) {
		flags = append(flags, "-U", "--multiline-dotall")
	}
	for _, context := range []struct {
		flag  string
		lines *float64
	}{{"-A", a.After}, {"-B", a.Before}, {"-C", a.Around}} {
		if context.lines != nil {
			flags = append(flags, context.flag+itoa(max(whole(context.lines, 0), 0)))
		}
	}
	if a.Glob != "" {
		flags = append(flags, "--glob="+quote(a.Glob))
	}
	if a.Type != "" {
		flags = append(flags, "--type="+quote(a.Type))
	}
	flags = append(flags, "-e", quote(a.Pattern), "--", quote(orWorkDir(a.Path)))
	script := "set -o pipefail; " + strings.Join(flags, " ")
	head := defaultHead
	if a.HeadLimit != nil {
		head = max(whole(a.HeadLimit, defaultHead), 0)
	}
	if head > 0 {
		script += " | head -n " + itoa(head)
	}
	return script
}

func grepTool(ctx context.Context, b *Box, a grepArgs) (answer, error) {
	r, err := b.shell(ctx, grepCommand(a), nil, 0)
	if err != nil {
		return answer{}, err
	}
	return answer{text: grepResult(a.mode(), r)}, nil
}

func grepResult(mode string, r result) string {
	text := r.output()
	switch r.code {
	case 0, 141:
	case 1:
		return "No matches found"
	default:
		return truncateResult("Error: grep exited with code "+itoa(r.code)+"\n"+text, r.extra)
	}
	switch {
	case text == "" && mode == "count":
		return "0\n"
	case text == "":
		return "(matches found, but result body is empty)"
	case mode == "files_with_matches":
		return truncateResult(foundFiles(text), r.extra)
	case mode != "count":
		return truncateResult(text, r.extra)
	}
	lines, total := filled(text), 0
	for _, line := range lines {
		if match := lineTotal.FindStringSubmatch(line); match != nil {
			n, _ := strconv.Atoi(match[1])
			total += n
		}
	}
	return truncateResult(text+"\n\nFound "+itoa(total)+" total occurrences across "+itoa(len(lines))+" file"+plural(len(lines))+".", r.extra)
}
