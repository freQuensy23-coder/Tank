package workloop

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

func guard(run func() error) (err error) {
	defer func() {
		if recover() != nil {
			err = &panicError{site: panicSite()}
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
		inRuntime := strings.HasPrefix(frame.Function, "runtime.")
		if raised && !inRuntime {
			name := frame.Function[strings.LastIndexByte(frame.Function, '/')+1:]
			return fmt.Sprintf("%s:%d:%s", filepath.Base(frame.File), frame.Line, name)
		}
		raised = raised || frame.Function == "runtime.gopanic"
		if !more {
			return "?"
		}
	}
}

func site(err error) string {
	var raised *panicError
	if errors.As(err, &raised) {
		return raised.site
	}
	return fault.Site(err)
}
