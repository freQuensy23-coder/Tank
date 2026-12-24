package replay

import (
	"errors"
	"fmt"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	kindReplayError fault.Kind = "ReplayError"
	kindDivergence  fault.Kind = "ReplayDivergence"
	kindUnavailable fault.Kind = "ReplayEvidenceUnavailable"

	noEvidence = "REPLAY_EVIDENCE_UNAVAILABLE: no eligible recorded response for this request. " +
		"External network is disabled. This is missing replay evidence, not an empty search " +
		"or a live source failure; do not infer that confirmation is absent."
	noToolCapture = "insufficient_fixture: required replay tool capture is absent"
	noTransport   = "Uncaptured replay delivery transport request"
)

func refuse(format string, args ...any) error {
	return &fault.Error{Kind: kindReplayError, Text: fmt.Sprintf(format, args...)}
}

func diverge(format string, args ...any) error {
	return &fault.Error{Kind: kindDivergence, Text: fmt.Sprintf(format, args...)}
}

func textOf(err error, kind fault.Kind) (string, bool) {
	var found *fault.Error
	if !errors.As(err, &found) || found.Kind != kind {
		return "", false
	}
	return found.Text, true
}
