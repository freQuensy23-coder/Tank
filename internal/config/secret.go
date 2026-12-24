package config

import (
	"encoding/json"
	"log/slog"

	"github.com/freQuensy23-coder/Tank/internal/redact"
)

type Secret string

func (Secret) String() string { return redact.Mask }

func (Secret) GoString() string { return redact.Mask }

func (Secret) LogValue() slog.Value { return slog.StringValue(redact.Mask) }

func (Secret) MarshalJSON() ([]byte, error) { return json.Marshal(redact.Mask) }

func (s Secret) Reveal() string { return string(s) }
