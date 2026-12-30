package review

import (
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	UsageError fault.Kind = "UsageError"

	MostDecisions = 10000
)

type Service struct{ store *store.Store }

func New(s *store.Store) (*Service, error) {
	if s == nil {
		return nil, fault.Config("The review needs a store")
	}
	return &Service{store: s}, nil
}

func usage(format string, args ...any) error {
	return fault.Wrap(UsageError, nil, format, args...)
}
