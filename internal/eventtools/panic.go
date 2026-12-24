package eventtools

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const panicFrames = 32

type panicError struct{ site string }

func (e *panicError) Error() string     { return "panic at " + e.site }
func (e *panicError) ErrorKind() string { return string(fault.Panic) }

func guard(run func() (any, error)) (value any, err error) {
	defer func() {
		if recover() != nil {
			value, err = nil, &panicError{site: panicSite()}
		}
	}()
	return run()
}

func panicSite() string {
	callers := make([]uintptr, panicFrames)
	frames := runtime.CallersFrames(callers[:runtime.Callers(1, callers)])
	raised := false
	for {
		frame, more := frames.Next()
		if raised && !strings.HasPrefix(frame.Function, "runtime.") {
			return fmt.Sprintf("%s:%d", filepath.Base(frame.File), frame.Line)
		}
		raised = raised || frame.Function == "runtime.gopanic"
		if !more {
			return "?"
		}
	}
}

func siteOf(err error) string {
	var raised *panicError
	if errors.As(err, &raised) {
		return raised.site
	}
	return fault.Site(err)
}
