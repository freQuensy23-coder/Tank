package fault_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
)

func TestParity_error_classes(t *testing.T) {
	golden.Run(t, "testdata/golden/errors.jsonl.gz", map[string]func(golden.Case) (any, error){
		"error_family": func(c golden.Case) (any, error) {
			kind := regexp.MustCompile(`\w+"\]$`).FindString(string(c.Args))
			kind = kind[:len(kind)-2]
			err := fault.Wrap(fault.Kind(kind), nil, "text")
			_, safe := fault.SafeText(err)
			return map[string]any{"kind": fault.KindOf(err), "refusal": fault.IsRefusal(err), "safe": safe}, nil
		},
		"key_text": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			return fault.Key(args[0].(string)).Error(), nil
		},
	}, golden.CompareOptions{})
}

func TestConstructorsNameTheirClass(t *testing.T) {
	for kind, err := range map[string]error{
		"ValueError":         fault.Value("a %d", 1),
		"KeyError":           fault.Key("a 1"),
		"TypeError":          fault.Type("a %d", 1),
		"RuntimeError":       fault.Runtime("a %d", 1),
		"ConfigurationError": fault.Config("a %d", 1),
		"TimeoutError":       fault.Timeout("a %d", 1),
		"ReadTimeout":        fault.Wrap(fault.ReadTimeout, io.EOF, "a %d", 1),
	} {
		want := "a 1"
		if kind == "KeyError" {
			want = "'a 1'"
		}
		if fault.KindOf(err) != kind || err.Error() != want {
			t.Errorf("%s: %s %s", kind, fault.KindOf(err), err)
		}
	}
}

func TestKindOfForeignErrors(t *testing.T) {
	dial := &net.OpError{Op: "dial", Err: errors.New("refused")}
	for _, c := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{context.DeadlineExceeded, "TimeoutError"},
		{fmt.Errorf("x: %w", context.Canceled), "CancelledError"},
		{fmt.Errorf("x: %w", dial), "ConnectError"},
		{&net.OpError{Op: "read", Err: errors.New("reset")}, "RuntimeError"},
		{io.EOF, "RuntimeError"},
		{fmt.Errorf("x: %w", fault.Value("v")), "ValueError"},
		{fault.Wrap(fault.RuntimeError, fault.Value("v"), "r"), "RuntimeError"},
		{errors.Join(io.EOF, fault.Key("k")), "KeyError"},
		{fault.Wrap(fault.ReadTimeout, context.DeadlineExceeded, "r"), "ReadTimeout"},
	} {
		if got := fault.KindOf(c.err); got != c.want {
			t.Errorf("%v is %s, want %s", c.err, got, c.want)
		}
	}
}

func TestRefusalFollowsTheFirstNamedError(t *testing.T) {
	if !fault.IsRefusal(fmt.Errorf("x: %w", fault.Key("k"))) {
		t.Error("wrapped KeyError")
	}
	if fault.IsRefusal(fault.Wrap(fault.RuntimeError, fault.Value("v"), "r")) || fault.IsRefusal(nil) || fault.IsRefusal(io.EOF) {
		t.Error("not a refusal")
	}
}

func TestSafeTextHidesUnnamedErrors(t *testing.T) {
	if text, ok := fault.SafeText(fmt.Errorf("secret: %w", fault.Value("shown"))); !ok || text != "shown" {
		t.Error(text, ok)
	}
	for _, err := range []error{nil, errors.New("secret"), fault.Timeout("secret"), context.Canceled} {
		if text, ok := fault.SafeText(err); ok || text != "" {
			t.Error(text, ok)
		}
	}
}

func TestCauseStaysReachableButIsNotShown(t *testing.T) {
	err := fault.Wrap(fault.TransportError, io.EOF, "request failed")
	if !errors.Is(err, io.EOF) || err.Error() != "request failed" {
		t.Fatal(err)
	}
}

func TestSiteListsFramesFromTheOutside(t *testing.T) {
	inner := fault.Value("inner")
	outer := fault.Wrap(fault.RuntimeError, fmt.Errorf("between: %w", errors.Join(inner)), "outer")
	pattern := `^fault_test\.go:\d+:TestSiteListsFramesFromTheOutside > fault_test\.go:\d+:TestSiteListsFramesFromTheOutside$`
	if site := fault.Site(outer); !regexp.MustCompile(pattern).MatchString(site) {
		t.Fatal(site)
	}
	if site := fault.Site(io.EOF); site != "" || fault.Site(nil) != "" {
		t.Fatal(site)
	}
}
