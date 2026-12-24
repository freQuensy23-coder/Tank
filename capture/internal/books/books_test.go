package books_test

import "time"

type still struct{}

func (still) Monotonic() time.Duration { return 0 }
