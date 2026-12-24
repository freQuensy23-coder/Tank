package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	defaultBash = 120000
	maxBash     = 600000
	maxImage    = 32 << 20
	lineBytes   = 4 * maxResultUnits
)

var imageExtensions = map[string]bool{"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true, "pdf": true}

type bashArgs struct {
	Command string   `json:"command"`
	Timeout *float64 `json:"timeout"`
}

func commandTime(asked *float64) time.Duration {
	milliseconds := float64(defaultBash)
	if asked != nil && *asked > 0 {
		milliseconds = min(*asked, maxBash)
	}
	return time.Duration(milliseconds * float64(time.Millisecond))
}

func (r result) report() string {
	text := r.output()
	if r.code != 0 {
		text += "\n[exit " + itoa(r.code) + "]"
	}
	return text
}

func bash(ctx context.Context, b *Box, a bashArgs) (answer, error) {
	r, err := b.script(ctx, a.Command, commandTime(a.Timeout))
	if err != nil {
		return answer{}, err
	}
	return answer{text: truncateResult(r.report(), r.extra)}, nil
}

type readArgs struct {
	FilePath string   `json:"file_path"`
	Offset   *float64 `json:"offset"`
	Limit    *float64 `json:"limit"`
}

func readTool(ctx context.Context, b *Box, a readArgs) (answer, error) {
	name, err := absolute(a.FilePath)
	if err != nil {
		return answer{}, err
	}
	extension := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if imageExtensions[extension] {
		return readImage(ctx, b, name, extension)
	}
	if a.Offset == nil && a.Limit == nil {
		content := &sink{limit: keepOutput}
		rest, err := b.look(ctx, content, "view", name, strconv.Itoa(keepOutput))
		if err != nil {
			return answer{}, err
		}
		return answer{text: truncateResult(content.text(), content.extra+rest)}, nil
	}
	lines := newSlicer(a.Offset, a.Limit)
	rest, err := b.look(ctx, lines, "lines", name, strconv.Itoa(lines.end))
	if err != nil {
		return answer{}, err
	}
	lines.count += rest
	return answer{text: lines.text()}, nil
}

func readImage(ctx context.Context, b *Box, name, extension string) (answer, error) {
	content, err := b.ReadFile(ctx, name, maxImage)
	if err != nil {
		var large *FileTooLarge
		if errors.As(err, &large) {
			return answer{}, err
		}
		return answer{text: "Error reading file (exit=1): " + pytext.UTF16Prefix(err.Error(), 200)}, nil
	}
	if len(content) == 0 {
		return answer{text: "Error: file is empty or unreadable"}, nil
	}
	return b.picture(content, extension)
}

type slicer struct {
	lineWriter
	start, end int
	kept       sink
}

func whole(value *float64, fallback int) int {
	if value == nil || math.IsNaN(*value) {
		return fallback
	}
	return int(max(min(*value, math.MaxInt32), math.MinInt32))
}

func newSlicer(offset, limit *float64) *slicer {
	s := &slicer{start: max(0, whole(offset, 1)-1), end: math.MaxInt, kept: sink{limit: keepOutput}}
	if limit != nil {
		s.end = s.start + max(whole(limit, 0), 0)
	}
	s.limit = lineBytes
	s.line = func(number int, text []byte) {
		if number > s.start && number <= s.end {
			if number > s.start+1 {
				_, _ = s.kept.Write([]byte("\n"))
			}
			_, _ = fmt.Fprintf(&s.kept, "%d\t%s", number, text)
		}
	}
	return s
}

func (s *slicer) text() string {
	s.lineWriter.end()
	text := s.kept.text()
	if s.end < s.count {
		text += "\n...(file has " + itoa(s.count) + " total lines)"
	}
	return truncateResult(text, s.kept.extra)
}

type writeArgs struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

func writeTool(ctx context.Context, b *Box, a writeArgs) (answer, error) {
	name, err := absolute(a.FilePath)
	if err != nil {
		return answer{}, err
	}
	if err := b.files(ctx, []byte(a.Content), io.Discard, "write", name, itoa(len(a.Content)), "rw"); err != nil {
		return answer{}, err
	}
	return answer{text: a.FilePath}, nil
}

type editArgs struct {
	FilePath   string `json:"file_path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll *bool  `json:"replace_all"`
}

func editTool(ctx context.Context, b *Box, a editArgs) (answer, error) {
	name, err := absolute(a.FilePath)
	if err != nil {
		return answer{}, err
	}
	request, err := json.Marshal(map[string]any{"old": a.OldString, "new": a.NewString, "all": a.ReplaceAll != nil && *a.ReplaceAll})
	if err != nil {
		return answer{}, err
	}
	reply := &sink{limit: maxResultUnits}
	if err := b.files(ctx, request, reply, "edit", name); err != nil {
		return answer{}, err
	}
	var done struct {
		Count   int  `json:"count"`
		Written bool `json:"written"`
	}
	if err := json.Unmarshal(reply.data, &done); err != nil {
		return answer{}, err
	}
	switch {
	case done.Written:
		return answer{text: a.FilePath}, nil
	case done.Count == 0:
		return answer{text: "Error: old_string not found in file"}, nil
	}
	return answer{text: "Error: old_string appears " + itoa(done.Count) + " times in file. " +
		"Provide more surrounding context to make it unique, or pass replace_all=true."}, nil
}
