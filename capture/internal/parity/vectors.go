package parity

import (
	"encoding/json"
	"errors"

	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
)

type semantic struct{ *pyval.SemanticError }

func (semantic) ErrorKind() string { return "SemanticError" }

func PythonError(err error) error {
	var found *pyval.SemanticError
	if errors.As(err, &found) {
		return semantic{found}
	}
	return err
}

func VectorArgs(raw json.RawMessage) (*venue.Instrument, []any, error) {
	decoded, err := pyval.Decode(raw)
	if err != nil {
		return nil, nil, err
	}
	args := pyval.List(decoded)
	if len(args) == 0 {
		return nil, nil, errors.New("a vector without arguments")
	}
	return venue.FromRegistry(pyval.Map(args[0])), args[1:], nil
}

func VectorResult(row marketdata.Row, err error) (any, error) {
	if err != nil {
		return nil, PythonError(err)
	}
	return Wire(row)
}
