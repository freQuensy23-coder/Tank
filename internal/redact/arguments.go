package redact

import (
	"regexp"
	"strings"
)

const argumentsReason = "Tool arguments contain credentials; provide public evidence without authentication."

var userinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/` + space + `?#@]+@`)

var authKeys = []string{"api_key", "apikey", "access_token", "password", "secret", "auth", "authorization"}

var sharpS = strings.NewReplacer("ß", "ss", "ẞ", "ss")

func isAuthKey(key string, extra ...string) bool {
	key = sharpS.Replace(key)
	for _, names := range [][]string{authKeys, extra} {
		for _, name := range names {
			if strings.EqualFold(key, name) {
				return true
			}
		}
	}
	return false
}

func (s *Set) Arguments(v any) (clean any, reason string) {
	var forms []string
	for _, secret := range s.list() {
		quoted := Quote(secret)
		forms = append(forms, secret, quoted, strings.ReplaceAll(quoted, "%20", "+"))
	}
	forms = longestFirst(forms)
	found := false
	clean = walk(v,
		func(text string) string {
			out, hit := cleanArgument(text, forms)
			found = found || hit
			return out
		},
		func(key string, child any) (any, bool) {
			if child == nil || child == any("") || !isAuthKey(key) {
				return nil, false
			}
			found = true
			return Mask, true
		})
	if found {
		reason = argumentsReason
	}
	return clean, reason
}

func cleanArgument(text string, forms []string) (string, bool) {
	found := false
	if userinfo.MatchString(text) {
		found = true
		text = userinfo.ReplaceAllString(text, "${1}"+Mask+"@")
	}
	if cleaned, ok := cleanQuery(text); ok {
		found = true
		text = cleaned
	}
	for _, form := range forms {
		if strings.Contains(text, form) {
			found = true
			text = strings.ReplaceAll(text, form, Mask)
		}
	}
	return text, found
}

func cleanQuery(text string) (string, bool) {
	parts, ok := splitURL(text)
	if !ok || parts.scheme != "http" && parts.scheme != "https" || parts.netloc == "" {
		return "", false
	}
	pairs := parseQuery(parts.query)
	found := false
	for i, pair := range pairs {
		if isAuthKey(pair[0], "token") {
			pairs[i][1] = Mask
			found = true
		}
	}
	if !found {
		return "", false
	}
	encoded := make([]string, len(pairs))
	for i, pair := range pairs {
		encoded[i] = quotePlus(pair[0]) + "=" + quotePlus(pair[1])
	}
	parts.query = strings.Join(encoded, "&")
	return parts.join(), true
}
