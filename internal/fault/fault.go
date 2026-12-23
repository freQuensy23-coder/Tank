package fault

import "time"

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
)

type Error struct {
	Kind  Kind
	Text  string
	Cause error
}

func (e *Error) Error() string
func (e *Error) Unwrap() error
func (e *Error) ErrorKind() string

func Value(format string, args ...any) error
func Key(key string) error
func Type(format string, args ...any) error
func Runtime(format string, args ...any) error
func Config(format string, args ...any) error
func Timeout(format string, args ...any) error
func Wrap(kind Kind, cause error, format string, args ...any) error

type Kinded interface {
	error
	ErrorKind() string
}

type Retryable interface {
	error
	RetryAfter() time.Duration
}

func KindOf(err error) string
func IsRefusal(err error) bool
func SafeText(err error) (text string, ok bool)
func Site(err error) string
