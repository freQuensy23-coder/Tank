package eventtools

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/toolargs"
)

type failure struct {
	kind, reason, category string
	status                 rows.ToolStatus
}

func (f failure) object() record.Record {
	return record.Record{
		"ok":    false,
		"error": record.Record{"type": f.kind, "reason": f.reason, "category": f.category},
	}
}

type credentialError struct{ reason string }

func (e *credentialError) Error() string     { return e.reason }
func (e *credentialError) ErrorKind() string { return "CredentialRejected" }

func (d *Dispatcher) refuseCredentials(raw []byte) error {
	given, err := toolargs.Read(raw)
	if err != nil {
		return nil
	}
	if _, reason := d.secrets.Arguments(given); reason != "" {
		return &credentialError{reason: reason}
	}
	return nil
}

func (d *Dispatcher) failureOf(err error) failure {
	kind := fault.KindOf(err)
	var (
		credential *credentialError
		refusal    *contracts.Refusal
	)
	switch {
	case errors.As(err, &credential):
		return refused(kind, credential.reason)
	case kind == string(fault.ConfigurationError):
		return failure{
			kind, "Resolved session prompt provenance unavailable; versioned outputs refused", "PROVENANCE",
			rows.ToolRefused,
		}
	case errors.As(err, &refusal):
		return refused(string(fault.ValueError), d.withoutCredentials(refusal.Reason))
	case fault.IsRefusal(err):
		text, _ := fault.SafeText(err)
		return refused(kind, d.withoutCredentials(text))
	}
	reason, category := sourceFailure(err)
	return failure{kind, reason, category, rows.ToolError}
}

func refused(kind, reason string) failure {
	return failure{kind, reason, "VALIDATION", rows.ToolRefused}
}

func (d *Dispatcher) withoutCredentials(text string) string {
	if _, found := d.secrets.Arguments(text); found != "" {
		return "Tool input rejected; credential-bearing diagnostic withheld"
	}
	return text
}

func sourceFailure(err error) (reason, category string) {
	var (
		limited *contracts.RateLimitedError
		search  *contracts.SearchError
		status  *httpx.StatusError
	)
	switch {
	case errors.As(err, &limited):
		return rateLimited(wholeSeconds(limited.After))
	case errors.As(err, &search):
		return search.Text, search.Category
	case errors.As(err, &status):
		return statusFailure(status)
	case !fromTransport(err):
	case httpx.IsTimeout(err):
		return "Source did not answer within the fetch timeout", "SOURCE_TIMEOUT"
	case fault.KindOf(httpx.Classify(err)) == string(fault.TooManyRedirects):
		return "Source redirected too many times", "SOURCE_REDIRECT"
	case httpx.IsHTTPError(err):
		return "Source transport failed", "SOURCE_TRANSPORT"
	}
	return "Tool execution failed; inspect the audited call and implementation", "TOOL_EXECUTION"
}

func fromTransport(err error) bool {
	var (
		kinded  fault.Kinded
		network net.Error
	)
	if errors.As(err, &kinded) {
		return true
	}
	if !errors.As(err, &network) {
		return false
	}
	_, ofFile := network.(syscall.Errno)
	return !ofFile
}

func statusFailure(e *httpx.StatusError) (reason, category string) {
	switch e.Status {
	case http.StatusTooManyRequests:
		return rateLimited(e.Header.Get("Retry-After"))
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Sprintf("Source refused access to the page (HTTP %d)", e.Status), "SOURCE_ACCESS_DENIED"
	}
	return fmt.Sprintf("Source request failed (HTTP %d)", e.Status), "SOURCE_HTTP"
}

func rateLimited(after string) (reason, category string) {
	reason = "Source rate-limited the request (HTTP 429)"
	if after != "" && strings.Trim(after, "0123456789") == "" {
		reason += "; Retry-After " + after + " s"
	}
	return reason, "SOURCE_RATE_LIMITED"
}

func wholeSeconds(d time.Duration) string {
	if d <= 0 || d%time.Second != 0 {
		return ""
	}
	return strconv.FormatInt(int64(d/time.Second), 10)
}
