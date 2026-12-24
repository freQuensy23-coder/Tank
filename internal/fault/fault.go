package fault

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
)

type Kind string

const (
	ValueError         Kind = "ValueError"
	KeyError           Kind = "KeyError"
	TypeError          Kind = "TypeError"
	RuntimeError       Kind = "RuntimeError"
	TimeoutError       Kind = "TimeoutError"
	ConfigurationError Kind = "ConfigurationError"
	HTTPStatusError    Kind = "HTTPStatusError"
	ConnectError       Kind = "ConnectError"
	ConnectTimeout     Kind = "ConnectTimeout"
	ReadTimeout        Kind = "ReadTimeout"
	TransportError     Kind = "TransportError"
	TooManyRedirects   Kind = "TooManyRedirects"
	JSONDecodeError    Kind = "JSONDecodeError"
	CancelledError     Kind = "CancelledError"
	Panic              Kind = "Panic"

	DecodingError       Kind = "DecodingError"
	ReadError           Kind = "ReadError"
	RemoteProtocolError Kind = "RemoteProtocolError"
	UnsupportedProtocol Kind = "UnsupportedProtocol"
	WriteError          Kind = "WriteError"
	WriteTimeout        Kind = "WriteTimeout"

	DivisionByZero     Kind = "DivisionByZero"
	FileNotFoundError  Kind = "FileNotFoundError"
	InvalidOperation   Kind = "InvalidOperation"
	OSError            Kind = "OSError"
	OverflowError      Kind = "OverflowError"
	RecursionError     Kind = "RecursionError"
	StatisticsError    Kind = "StatisticsError"
	UnicodeDecodeError Kind = "UnicodeDecodeError"
	UnicodeEncodeError Kind = "UnicodeEncodeError"
	YAMLError          Kind = "YAMLError"
)

func base(kind string) Kind {
	switch kind {
	case "ValueError", "ConfigurationError", "JSONDecodeError", "StatisticsError",
		"UnicodeDecodeError", "UnicodeEncodeError", "ValidationError",
		"CalibrationError", "FileTooLarge", "ImmutableRecordError", "ReplayDivergence",
		"ReplayError", "ReplayEvidenceError", "ReplayEvidenceUnavailable",
		"RequiredFieldError", "SemanticError":
		return ValueError
	case "KeyError":
		return KeyError
	case "RuntimeError", "NotImplementedError", "RecursionError",
		"ApifyRunFailed", "DeliveryDeferred", "DeliveryError":
		return RuntimeError
	}
	return ""
}

type Error struct {
	Kind  Kind
	Text  string
	Cause error

	site string
}

func (e *Error) Error() string     { return e.Text }
func (e *Error) Unwrap() error     { return e.Cause }
func (e *Error) ErrorKind() string { return string(e.Kind) }

func Value(format string, args ...any) error {
	return &Error{Kind: ValueError, Text: fmt.Sprintf(format, args...), site: caller()}
}

func Key(key string) error {
	return &Error{Kind: KeyError, Text: pyrepr.String(key), site: caller()}
}

func Type(format string, args ...any) error {
	return &Error{Kind: TypeError, Text: fmt.Sprintf(format, args...), site: caller()}
}

func Runtime(format string, args ...any) error {
	return &Error{Kind: RuntimeError, Text: fmt.Sprintf(format, args...), site: caller()}
}

func Config(format string, args ...any) error {
	return &Error{Kind: ConfigurationError, Text: fmt.Sprintf(format, args...), site: caller()}
}

func Timeout(format string, args ...any) error {
	return &Error{Kind: TimeoutError, Text: fmt.Sprintf(format, args...), site: caller()}
}

func Wrap(kind Kind, cause error, format string, args ...any) error {
	return &Error{Kind: kind, Text: fmt.Sprintf(format, args...), Cause: cause, site: caller()}
}

type Kinded interface {
	error
	ErrorKind() string
}

type Retryable interface {
	error
	RetryAfter() time.Duration
}

func KindOf(err error) string {
	if err == nil {
		return ""
	}
	var kinded Kinded
	if errors.As(err, &kinded) {
		return kinded.ErrorKind()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return string(TimeoutError)
	}
	if errors.Is(err, context.Canceled) {
		return string(CancelledError)
	}
	var operation *net.OpError
	if errors.As(err, &operation) && operation.Op == "dial" {
		return string(ConnectError)
	}
	return string(RuntimeError)
}

func IsRefusal(err error) bool {
	parent := base(KindOf(err))
	return parent == ValueError || parent == KeyError
}

func SafeText(err error) (text string, ok bool) {
	var kinded Kinded
	if !errors.As(err, &kinded) || base(kinded.ErrorKind()) == "" {
		return "", false
	}
	return kinded.Error(), true
}

func Site(err error) string {
	var raised *panicError
	if errors.As(err, &raised) {
		return raised.site
	}
	var frames []string
	collectSites(err, &frames)
	return strings.Join(frames, " > ")
}

func collectSites(err error, frames *[]string) {
	if err == nil {
		return
	}
	if located, ok := err.(*Error); ok && located.site != "" {
		*frames = append(*frames, located.site)
	}
	switch wrapper := err.(type) {
	case interface{ Unwrap() error }:
		collectSites(wrapper.Unwrap(), frames)
	case interface{ Unwrap() []error }:
		for _, inner := range wrapper.Unwrap() {
			collectSites(inner, frames)
		}
	}
}

func caller() string {
	pc, file, line, ok := runtime.Caller(2)
	if !ok {
		return ""
	}
	name := "?"
	if function := runtime.FuncForPC(pc); function != nil {
		name = function.Name()
		name = name[strings.LastIndexByte(name, '/')+1:]
		if _, local, found := strings.Cut(name, "."); found {
			name = local
		}
	}
	return fmt.Sprintf("%s:%d:%s", filepath.Base(file), line, name)
}
