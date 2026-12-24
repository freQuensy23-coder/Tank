package loop

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

const panicFrames = 64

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
