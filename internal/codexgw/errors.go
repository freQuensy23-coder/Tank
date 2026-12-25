package codexgw

import (
	"net/http"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const jsonType = "application/json; charset=utf-8"

type gatewayError struct {
	code   string
	status int
}

func (e *gatewayError) Error() string     { return e.code }
func (e *gatewayError) ErrorKind() string { return "GatewayError" }

var (
	errAuthInvalid     = &gatewayError{"codex_auth_invalid", http.StatusServiceUnavailable}
	errAuthWrite       = &gatewayError{"codex_auth_write_failed", http.StatusServiceUnavailable}
	errLoginRequired   = &gatewayError{"codex_login_required", http.StatusServiceUnavailable}
	errRefreshFailed   = &gatewayError{"codex_refresh_failed", http.StatusServiceUnavailable}
	errRefreshInvalid  = &gatewayError{"codex_refresh_invalid", http.StatusServiceUnavailable}
	errRefreshTimeout  = &gatewayError{"codex_refresh_timeout", http.StatusServiceUnavailable}
	errKeyMissing      = &gatewayError{"codex_gateway_key_missing", http.StatusServiceUnavailable}
	errUpstreamConfig  = &gatewayError{"codex_upstream_invalid", http.StatusServiceUnavailable}
	errCloseFailed     = &gatewayError{"codex_gateway_close_failed", http.StatusServiceUnavailable}
	errUnauthorized    = &gatewayError{"unauthorized", http.StatusUnauthorized}
	errJSON            = &gatewayError{"invalid_json", http.StatusBadRequest}
	errModel           = &gatewayError{"unsupported_model", http.StatusBadRequest}
	errStream          = &gatewayError{"invalid_stream", http.StatusBadRequest}
	errInput           = &gatewayError{"invalid_input", http.StatusBadRequest}
	errInstructions    = &gatewayError{"invalid_instructions", http.StatusBadRequest}
	errRedirect        = &gatewayError{"codex_redirect_refused", http.StatusBadGateway}
	errUnavailable     = &gatewayError{"codex_upstream_unavailable", http.StatusBadGateway}
	errFailed          = &gatewayError{"codex_gateway_failed", http.StatusBadGateway}
	errStreamInvalid   = &gatewayError{"codex_stream_invalid", http.StatusBadGateway}
	errStreamFailed    = &gatewayError{"codex_stream_failed", http.StatusBadGateway}
	errStreamCut       = &gatewayError{"codex_stream_incomplete", http.StatusBadGateway}
	errResponseInvalid = &gatewayError{"codex_response_invalid", http.StatusBadGateway}
)

func envelope(err *gatewayError) *reply {
	body, _ := record.Dumps(record.Object{{Key: "error", Value: record.Object{
		{Key: "type", Value: "codex_gateway_error"},
		{Key: "code", Value: err.code},
		{Key: "message", Value: err.code},
	}}}, record.Style{ASCII: true})
	return fixed(err.status, http.Header{"Content-Type": {jsonType}}, body)
}

func decodeText(text []byte) (any, error) {
	if len(text) >= 3 && string(text[:3]) == "\ufeff" {
		return nil, fault.Wrap(fault.JSONDecodeError, nil,
			"Unexpected UTF-8 BOM (decode using utf-8-sig): line 1 column 1 (char 0)")
	}
	return record.DecodeOrdered(text)
}
