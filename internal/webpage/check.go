package webpage

import (
	"bytes"
	"net/url"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/redact"
)

const shortestSecret = 8

type Checker struct {
	secrets []string
}

func NewChecker(gen *config.Generation) *Checker {
	s := gen.Settings()
	c := &Checker{}
	for _, secret := range []config.Secret{
		s.EtherscanAPIKey, s.FirecrawlAPIKey, s.FoundryAPIKey, s.TelegramToken, s.GatewayKey,
	} {
		if secret != "" {
			c.secrets = append(c.secrets, secret.Reveal())
		}
	}
	return c
}

func (c *Checker) Address(raw string) error {
	parts, err := split(raw)
	if err != nil {
		return err
	}
	return c.address(raw, parts)
}

func (c *Checker) address(raw string, parts address) error {
	refused := fault.Value("Credential-bearing URLs cannot be stored as evidence")
	if user, _, found := cutLast(parts.netloc, "@"); found {
		if name, password, _ := strings.Cut(user, ":"); name != "" || password != "" {
			return refused
		}
	}
	for _, pair := range strings.Split(parts.query, "&") {
		name, _, _ := strings.Cut(pair, "=")
		if namesCredential(redact.Unquote(strings.ReplaceAll(name, "+", " "))) {
			return refused
		}
	}
	decoded := redact.Unquote(raw)
	for _, secret := range c.secrets {
		if strings.Contains(decoded, secret) {
			return refused
		}
	}
	return nil
}

func (c *Checker) Content(data []byte) error {
	for _, secret := range c.secrets {
		if pytext.Len(secret) >= shortestSecret && bytes.Contains(data, []byte(secret)) {
			return fault.Value("Credential-bearing content cannot be stored as evidence")
		}
	}
	return nil
}

func (c *Checker) fetchable(raw string) (*url.URL, error) {
	parts, err := split(raw)
	if err != nil {
		return nil, err
	}
	if err := c.address(raw, parts); err != nil {
		return nil, err
	}
	if parts.scheme != "https" {
		return nil, fault.Value("Only HTTPS evidence fetches are allowed")
	}
	known, err := normalize(clean(raw))
	if err != nil {
		return nil, err
	}
	target, err := url.Parse(escapeStrayPercents(known.String()))
	if err != nil || target.Hostname() == "" {
		return nil, fault.Value("Invalid URL")
	}
	return target, nil
}

func namesCredential(name string) bool {
	switch pytext.CaseFold(name) {
	case "apikey", "api_key", "access_token", "authorization", "client_secret", "api-token", "auth_token":
		return true
	}
	return false
}

type address struct{ scheme, netloc, query string }

func clean(raw string) string {
	raw = strings.TrimLeftFunc(raw, func(r rune) bool { return r <= ' ' })
	return strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(raw)
}

func split(raw string) (address, error) {
	raw = clean(raw)
	var parts address
	if name, rest, found := strings.Cut(raw, ":"); found && isScheme(name) {
		parts.scheme, raw = strings.ToLower(name), rest
	}
	if strings.HasPrefix(raw, "//") {
		raw = raw[2:]
		end := strings.IndexAny(raw, "/?#")
		if end < 0 {
			end = len(raw)
		}
		parts.netloc, raw = raw[:end], raw[end:]
		if strings.Contains(parts.netloc, "[") != strings.Contains(parts.netloc, "]") {
			return address{}, fault.Value("Invalid IPv6 URL")
		}
		if hidesDelimiter(parts.netloc) {
			return address{}, fault.Value(
				"netloc '%s' contains invalid characters under NFKC normalization", parts.netloc)
		}
	}
	raw, _, _ = strings.Cut(raw, "#")
	_, parts.query, _ = strings.Cut(raw, "?")
	return parts, nil
}

func hidesDelimiter(netloc string) bool {
	plain := strings.NewReplacer("@", "", ":", "", "#", "", "?", "").Replace(netloc)
	folded := norm.NFKC.String(plain)
	return folded != plain && strings.ContainsAny(folded, "/?#@:")
}

func isScheme(name string) bool {
	for i, c := range []byte(name) {
		letter := 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
		if !letter && (i == 0 || (c < '0' || c > '9') && c != '+' && c != '-' && c != '.') {
			return false
		}
	}
	return name != ""
}

func cutLast(text, sep string) (before, after string, found bool) {
	if at := strings.LastIndex(text, sep); at >= 0 {
		return text[:at], text[at+len(sep):], true
	}
	return text, "", false
}

func escapeStrayPercents(raw string) string {
	var out strings.Builder
	for i := range len(raw) {
		out.WriteByte(raw[i])
		if raw[i] == '%' && (i+2 >= len(raw) || !isHex(raw[i+1]) || !isHex(raw[i+2])) {
			out.WriteString("25")
		}
	}
	return out.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
