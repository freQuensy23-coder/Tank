package codexgw

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	maxAuthBytes  = 1024 * 1024
	expiryMargin  = 300
	refreshPeriod = 8 * 86400
	accountClaims = "https://api.openai.com/auth"
)

var (
	documentStyle = record.Style{ASCII: true, AllowNaN: true}
	jwtShape      = regexp.MustCompile(`^[A-Za-z0-9_-]+\.([A-Za-z0-9_-]+)\.[A-Za-z0-9_-]+$`)
	digitsOnly    = regexp.MustCompile(`^[0-9.]*$`)
	compactDate   = regexp.MustCompile(`^([0-9]{4})([0-9]{2})([0-9]{2})$`)
	tokenNames    = []string{"access_token", "refresh_token", "id_token"}
)

type credentials struct {
	document    record.Object
	tokens      record.Object
	access      string
	refresh     string
	account     string
	expiry      *float64
	fingerprint string
}

func clean(value any) string {
	text, _ := value.(string)
	for i := range len(text) {
		if text[i] < 0x20 || text[i] > 0x7e {
			return ""
		}
	}
	if strings.Trim(text, " ") != text {
		return ""
	}
	return text
}

func claims(token string) (record.Record, error) {
	match := jwtShape.FindStringSubmatch(token)
	if match == nil {
		return nil, errAuthInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(match[1])
	if err != nil {
		return nil, errAuthInvalid
	}
	value, err := record.DecodeRecord(payload)
	if err != nil {
		return nil, errAuthInvalid
	}
	return value, nil
}

func expiryOf(token string, after float64) (expiry *float64, inRange bool, err error) {
	value, err := claims(token)
	if err != nil {
		return nil, false, err
	}
	var seconds float64
	switch given := value["exp"].(type) {
	case nil:
		return nil, true, nil
	case float64:
		seconds = given
	case json.Number:
		seconds, _ = given.Float64()
	default:
		return nil, false, nil
	}
	return &seconds, after < seconds && seconds < 1e12, nil
}

func readAuth(path string) (raw []byte, err error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	raw, err = io.ReadAll(io.LimitReader(file, maxAuthBytes+1))
	if err == nil && len(raw) > maxAuthBytes {
		err = errAuthInvalid
	}
	return raw, err
}

func (g *Gateway) load() (*credentials, error) {
	raw, err := readAuth(g.authPath)
	if err != nil {
		return nil, errAuthInvalid
	}
	value, err := record.DecodeOrdered(raw)
	if err != nil {
		return nil, errAuthInvalid
	}
	document, ok := value.(record.Object)
	if !ok {
		return nil, errAuthInvalid
	}
	if mode, _ := document.Get("auth_mode"); mode != nil && mode != "chatgpt" {
		return nil, errAuthInvalid
	}
	section, _ := document.Get("tokens")
	tokens, ok := section.(record.Object)
	if !ok {
		return nil, errAuthInvalid
	}
	if err := g.rememberTokens(tokens); err != nil {
		return nil, errAuthInvalid
	}
	apiKey, _ := document.Get("OPENAI_API_KEY")
	if err := g.secrets.remember(apiKey); err != nil {
		return nil, errAuthInvalid
	}
	return parseCredentials(document, tokens)
}

func (g *Gateway) rememberTokens(tokens record.Object) error {
	for _, name := range tokenNames {
		value, _ := tokens.Get(name)
		if err := g.secrets.remember(value); err != nil {
			return err
		}
	}
	return nil
}

func parseCredentials(document, tokens record.Object) (*credentials, error) {
	field := func(name string) any {
		value, _ := tokens.Get(name)
		return value
	}
	access := clean(field("access_token"))
	expiry, inRange, err := expiryOf(access, 0)
	if err != nil {
		return nil, err
	}
	account := clean(field("account_id"))
	if account == "" {
		identity, err := claims(clean(field("id_token")))
		if err != nil {
			return nil, err
		}
		account = clean(record.Path(identity, accountClaims, "chatgpt_account_id"))
	}
	refresh := clean(field("refresh_token"))
	unreadable := refresh == "" && field("refresh_token") != nil && field("refresh_token") != ""
	if account == "" || !inRange || unreadable {
		return nil, errAuthInvalid
	}
	identity := record.Object{}
	for _, name := range append([]string{"account_id"}, tokenNames...) {
		identity = append(identity, record.Field{Key: name, Value: field(name)})
	}
	fingerprint, err := record.Dumps(identity, documentStyle)
	if err != nil {
		return nil, errAuthInvalid
	}
	return &credentials{
		document: document, tokens: tokens, access: access, refresh: refresh, account: account,
		expiry: expiry, fingerprint: string(fingerprint),
	}, nil
}

func epoch(at time.Time) float64 { return float64(at.UnixMicro()) / 1e6 }

func (c *credentials) needsRefresh(now time.Time) bool {
	if c.expiry != nil {
		return *c.expiry <= epoch(now)+expiryMargin
	}
	last, _ := c.document.Get("last_refresh")
	text, ok := last.(string)
	text = compactDate.ReplaceAllString(text, "$1-$2-$3")
	if !ok || digitsOnly.MatchString(text) {
		return true
	}
	refreshed, err := timeprec.ParseTime(text)
	return err != nil || epoch(now)-epoch(refreshed) >= refreshPeriod
}

func (g *Gateway) persist(used *credentials, update record.Object) (*credentials, error) {
	current, err := g.load()
	if err != nil {
		return nil, err
	}
	if current.fingerprint != used.fingerprint {
		return current, nil
	}
	tokens := current.tokens
	for _, field := range update {
		tokens = tokens.Set(field.Key, field.Value)
	}
	document := current.document.Set("tokens", tokens).Set("last_refresh", timeprec.ISO(g.clock.Now()))
	encoded, err := record.Dumps(document, documentStyle)
	if err != nil {
		return nil, err
	}
	if err := g.replaceAuth(encoded); err != nil {
		return nil, errAuthWrite
	}
	return g.load()
}

func (g *Gateway) replaceAuth(encoded []byte) error {
	directory := filepath.Dir(g.authPath)
	temporary, err := os.CreateTemp(directory, ".auth-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	_, err = temporary.Write(encoded)
	if err = errors.Join(err, temporary.Chmod(0o600), temporary.Sync(), temporary.Close()); err != nil {
		return err
	}
	if err := g.rename(temporary.Name(), g.authPath); err != nil {
		return err
	}
	parent, err := os.Open(directory)
	if err != nil {
		return err
	}
	return errors.Join(parent.Sync(), parent.Close())
}
