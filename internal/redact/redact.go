package redact

import (
	"io"
	"log/slog"
)

type Set struct{ known map[string]struct{} }

func NewSet(secrets ...string) *Set
func (s *Set) Add(secrets ...string)
func (s *Set) Text(value string) string
func (s *Set) Value(v any) any
func (s *Set) Arguments(v any) (clean any, reason string)
func (s *Set) Contains(value string) bool
func NewHandler(w io.Writer, s *Set, level slog.Level) slog.Handler
