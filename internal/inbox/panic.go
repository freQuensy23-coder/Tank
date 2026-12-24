package inbox

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const panicFrames = 32

func guarded(work func() error) (site string, err error) {
	defer func() {
		if recover() != nil {
			site = panicSite()
			err = fault.Wrap(fault.Panic, nil, "panic while reading Telegram updates")
		}
	}()
	err = work()
	return fault.Site(err), err
}

func panicSite() string {
	callers := make([]uintptr, panicFrames)
	frames := runtime.CallersFrames(callers[:runtime.Callers(1, callers)])
	raised := false
	for {
		frame, more := frames.Next()
		if raised && !strings.HasPrefix(frame.Function, "runtime.") {
			name := frame.Function[strings.LastIndexByte(frame.Function, '/')+1:]
			return fmt.Sprintf("%s:%d:%s", filepath.Base(frame.File), frame.Line, name)
		}
		raised = raised || frame.Function == "runtime.gopanic"
		if !more {
			return "?"
		}
	}
}
