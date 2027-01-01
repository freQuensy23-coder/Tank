package llm

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema/openai"
	sdk "github.com/openai/openai-go/v3"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
)

const (
	failedEvent   = "session.error"
	contentFilter = "content-filter"
	overflowClass = "context_length_exceeded"
)

var (
	code = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

	overflowTexts = []string{"context window", "context_length", "maximum context length", "prompt is too long"}

	busy    = []string{"rate_limit_exceeded", "server_error", "server_is_overloaded", "overloaded_error", "slow_down"}
	lasting = []string{
		"codex_gateway_failed", "codex_redirect_refused", "codex_response_invalid", "codex_stream_failed", "codex_stream_invalid",
	}
)

type Failure struct {
	cause      *contracts.TurnFailure
	retryAfter time.Duration
	overflow   bool
}

func (f *Failure) Error() string             { return f.cause.Error() }
func (f *Failure) Unwrap() error             { return f.cause }
func (f *Failure) RetryAfter() time.Duration { return f.retryAfter }

func Failed(class, finish string) *Failure {
	return &Failure{cause: &contracts.TurnFailure{
		EventType: failedEvent, Type: class, FinishReason: finish, Reason: "Model request failed: " + class,
	}}
}

func Unavailable(err error) bool {
	var f *Failure
	return errors.As(err, &f) && f.cause.Unavailable
}

func Overflowed(err error) bool {
	var f *Failure
	return errors.As(err, &f) && f.overflow
}

type unfinished struct{ status, code, message, finish string }

func (u *unfinished) Error() string { return "model response " + u.status }

func finished(m Message) (cut bool, err error) {
	if m == nil || m.ResponseMeta == nil || m.ResponseMeta.OpenAIExtension == nil {
		return false, &unfinished{status: "invalid"}
	}
	meta := m.ResponseMeta.OpenAIExtension
	for _, block := range m.ContentBlocks {
		if text := block.AssistantGenText; text != nil && text.OpenAIExtension != nil && text.OpenAIExtension.Refusal != nil {
			return false, &unfinished{status: "refusal"}
		}
	}
	reason := ""
	if meta.IncompleteDetails != nil {
		reason = meta.IncompleteDetails.Reason
	}
	switch {
	case meta.Status == openai.ResponseStatusCompleted:
		return false, nil
	case meta.Status == openai.ResponseStatusIncomplete && reason == "max_output_tokens":
		return true, nil
	case meta.Status == openai.ResponseStatusIncomplete && reason == "content_filter":
		return false, &unfinished{status: "content_filter", finish: contentFilter}
	}
	found := &unfinished{status: string(meta.Status)}
	if meta.Error != nil {
		found.code, found.message = string(meta.Error.Code), meta.Error.Message
	}
	return false, found
}

type problem struct {
	class, finish       string
	status              int
	transient, overflow bool
	unavailable         bool
	retryAfter          time.Duration
}

func diagnose(err error, now time.Time) problem {
	var known *unfinished
	var answered *sdk.Error
	var direct *httpError
	switch {
	case errors.As(err, &known):
		overflow := tooLong(known.code, known.message)
		return problem{
			class: named(overflow, known.code, known.status, "invalid"), finish: known.finish, overflow: overflow,
			transient:   known.status == "failed" && !overflow && !strings.HasPrefix(known.code, "invalid_"),
			unavailable: known.status == "failed" && !overflow && slices.Contains(busy, known.code),
		}
	case errors.As(err, &answered):
		overflow := tooLong(answered.Code, answered.Message)
		p := problem{
			class:  named(overflow, answered.Code, "http_"+strconv.Itoa(answered.StatusCode), ""),
			status: answered.StatusCode, overflow: overflow,
			transient:   !overflow && temporary(answered.StatusCode),
			unavailable: !overflow && unavailable(answered.StatusCode, answered.Code),
		}
		if answered.Response != nil {
			p.retryAfter, _ = httpx.RetryAfter(answered.Response.Header, now)
		}
		return p
	case errors.As(err, &direct):
		overflow := tooLong(direct.code, direct.message)
		p := problem{
			class:  named(overflow, direct.code, "http_"+strconv.Itoa(direct.status), ""),
			status: direct.status, overflow: overflow,
			transient:   !overflow && temporary(direct.status),
			unavailable: !overflow && unavailable(direct.status, direct.code),
		}
		if direct.header != nil {
			p.retryAfter, _ = httpx.RetryAfter(direct.header, now)
		}
		return p
	}
	return problem{class: fault.KindOf(httpx.Classify(err)), transient: true}
}

func (p problem) failure(lost time.Duration) *Failure {
	f := Failed(p.class, p.finish)
	f.cause.Unavailable, f.cause.Lost = p.unavailable, lost
	f.retryAfter, f.overflow = p.retryAfter, p.overflow
	return f
}

func tooLong(kind, message string) bool {
	if kind == overflowClass {
		return true
	}
	message = strings.ToLower(message)
	return slices.ContainsFunc(overflowTexts, func(text string) bool { return strings.Contains(message, text) })
}

func named(overflow bool, names ...string) string {
	if overflow {
		return overflowClass
	}
	for _, name := range names {
		if code.MatchString(name) {
			return name
		}
	}
	return "unknown"
}

func unavailable(status int, kind string) bool {
	return (status == http.StatusTooManyRequests || status >= http.StatusInternalServerError) && !slices.Contains(lasting, kind)
}

func temporary(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusConflict, http.StatusTooManyRequests:
		return true
	}
	return status >= http.StatusInternalServerError
}
