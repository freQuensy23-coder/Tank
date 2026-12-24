package fault

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

const panicFrames = 64

type panicError struct{ site string }

func (e *panicError) Error() string     { return "panic at " + e.site }
func (e *panicError) ErrorKind() string { return string(Panic) }

func Guard(run func() error) (err error) {
	defer func() {
		if recover() != nil {
			err = &panicError{site: PanicSite()}
		}
	}()
	return run()
}

func PanicSite() string {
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
