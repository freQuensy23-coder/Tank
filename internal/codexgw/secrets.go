package codexgw

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

type secretSet struct {
	mu      sync.RWMutex
	longest [][]byte
}

func (s *secretSet) list() [][]byte {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.longest
}

func (s *secretSet) remember(value any) error {
	text, ok := value.(string)
	if !ok || text == "" {
		return nil
	}
	if !utf8.ValidString(text) {
		return fault.Wrap(fault.UnicodeEncodeError, nil, "surrogates not allowed")
	}
	escaped, err := record.Dumps(text, record.Style{ASCII: true})
	if err != nil {
		return err
	}
	quoted := redact.Quote(text)
	s.add(text, string(escaped[1:len(escaped)-1]), quoted, strings.ReplaceAll(quoted, "%20", "+"))
	return nil
}

func (s *secretSet) add(variants ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.longest)
	for _, variant := range variants {
		secret := []byte(variant)
		if !slices.ContainsFunc(next, func(known []byte) bool { return bytes.Equal(known, secret) }) {
			next = append(next, secret)
		}
	}
	slices.SortStableFunc(next, func(a, b []byte) int { return cmp.Compare(len(b), len(a)) })
	s.longest = next
}

type redactor struct {
	secrets *secretSet
	pending []byte
}

func (r *redactor) feed(data []byte, final bool) []byte {
	value := slices.Concat(r.pending, data)
	secrets := r.secrets.list()
	for _, secret := range secrets {
		if bytes.Contains(value, secret) {
			value = bytes.ReplaceAll(value, secret, []byte(redact.Mask))
		}
	}
	hold := 0
	if !final {
		for _, secret := range secrets {
			for length := min(len(value), len(secret)-1); length > hold; length-- {
				if bytes.HasSuffix(value, secret[:length]) {
					hold = length
				}
			}
		}
	}
	keep := len(value) - hold
	r.pending = slices.Clone(value[keep:])
	return value[:keep]
}
