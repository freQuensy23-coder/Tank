package inbox

import "github.com/freQuensy23-coder/Tank/internal/fault"

func guarded(work func() error) (site string, err error) {
	defer func() {
		if recover() != nil {
			site = fault.PanicSite()
			err = fault.Wrap(fault.Panic, nil, "panic while reading Telegram updates")
		}
	}()
	err = work()
	return fault.Site(err), err
}
