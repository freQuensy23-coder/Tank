package eventtools

import "github.com/freQuensy23-coder/Tank/internal/fault"

func guard(run func() (any, error)) (value any, err error) {
	err = fault.Guard(func() (err error) {
		value, err = run()
		return err
	})
	return value, err
}
