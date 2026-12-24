package webpage

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/idna"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	longestAddress = 65536

	fragmentQuoted = " \"<>`"
	queryQuoted    = " \"#<>"
	pathQuoted     = queryQuoted + "?`{}"
	userQuoted     = pathQuoted + "/;=@[\\]^|"
	hostQuoted     = " #/:<>?@[]^"
)

var (
	addressForm = regexp.MustCompile(
		`^(?:([a-zA-Z][a-zA-Z0-9+.-]*)?:)?(?://([^/?#]*))?([^?#]*)(\?[^#]*)?(#.*)?$`)
	authorityForm = regexp.MustCompile(`^(?:(.*)@)?(\[.*\]|[^:@]*):?(.*)$`)
	dottedNumbers = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$`)
)

type location struct{ scheme, netloc, path, query, fragment string }

func (l location) String() string {
	text := l.path
	if l.netloc != "" {
		text = "//" + l.netloc + text
	}
	if l.scheme != "" {
		text = l.scheme + ":" + text
	}
	return text + l.query + l.fragment
}

func normalize(raw string) (location, error) {
	invalid := fault.Value("Invalid URL")
	if pytext.Len(raw) > longestAddress || strings.ContainsFunc(raw, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return location{}, invalid
	}
	found := addressForm.FindStringSubmatch(raw)
	if found == nil {
		return location{}, invalid
	}
	netloc, err := normalizeAuthority(found[2], found[1])
	if err != nil {
		return location{}, err
	}
	l := location{scheme: strings.ToLower(found[1]), netloc: netloc, path: found[3]}
	switch {
	case netloc != "" && l.path != "" && l.path[0] != '/':
		return location{}, invalid
	case netloc == "" && l.scheme == "" && (strings.HasPrefix(l.path, "//") || strings.HasPrefix(l.path, ":")):
		return location{}, invalid
	}
	if netloc != "" || l.scheme != "" {
		l.path = withoutDots(l.path)
	}
	l.path = quote(l.path, pathQuoted)
	if found[4] != "" {
		l.query = "?" + quote(found[4][1:], queryQuoted)
	}
	if found[5] != "" {
		l.fragment = "#" + quote(found[5][1:], fragmentQuoted)
	}
	return l, nil
}

func normalizeAuthority(raw, scheme string) (string, error) {
	found := authorityForm.FindStringSubmatch(raw)
	if found == nil {
		return "", fault.Value("Invalid URL")
	}
	netloc, err := normalizeHost(found[2])
	if err != nil {
		return "", err
	}
	if found[1] != "" {
		netloc = quote(found[1], userQuoted) + "@" + netloc
	}
	if found[3] == "" {
		return netloc, nil
	}
	port, err := strconv.Atoi(found[3])
	if err != nil {
		return "", fault.Value("Invalid URL")
	}
	if scheme == "https" && port == 443 || scheme == "http" && port == 80 {
		return netloc, nil
	}
	return netloc + ":" + strconv.Itoa(port), nil
}

func normalizeHost(host string) (string, error) {
	var err error
	switch {
	case dottedNumbers.MatchString(host):
		_, err = netip.ParseAddr(host)
	case strings.HasPrefix(host, "["):
		_, err = netip.ParseAddr(host[1 : len(host)-1])
	case strings.ContainsFunc(host, func(r rune) bool { return r > 0x7f }):
		host, err = idna.Lookup.ToASCII(pytext.Lower(host))
	default:
		host = quote(strings.ToLower(host), hostQuoted)
	}
	if err != nil {
		return "", fault.Value("Invalid URL")
	}
	return host, nil
}

func withoutDots(path string) string {
	parts := strings.Split(path, "/")
	if !slices.Contains(parts, ".") && !slices.Contains(parts, "..") {
		return path
	}
	var kept []string
	for _, part := range parts {
		switch {
		case part == "..":
			if len(kept) > 1 || len(kept) == 1 && kept[0] != "" {
				kept = kept[:len(kept)-1]
			}
		case part != ".":
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "/")
}

func quote(text, quoted string) string {
	var out strings.Builder
	for i := range len(text) {
		if c := text[i]; c >= 0x7f || strings.IndexByte(quoted, c) >= 0 {
			fmt.Fprintf(&out, "%%%02X", c)
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}

func join(base location, raw string) (location, error) {
	to, err := normalize(raw)
	if err != nil {
		return location{}, err
	}
	if to == (location{}) {
		return base, nil
	}
	if to.scheme != "" && to.scheme != base.scheme {
		return to, nil
	}
	to.scheme = base.scheme
	switch {
	case to.netloc != "":
	case to.path == "":
		to.netloc, to.path = base.netloc, base.path
		if len(to.query) < 2 {
			to.query = base.query
		}
	default:
		to.netloc, to.path = base.netloc, joinPath(base.path, to.path)
	}
	if to.query == "?" {
		to.query = ""
	}
	if to.fragment == "#" {
		to.fragment = ""
	}
	return normalize(to.String())
}

func joinPath(base, path string) string {
	segments := strings.Split(path, "/")
	if path[0] != '/' {
		folder := strings.Split(base, "/")
		if folder[len(folder)-1] != "" {
			folder = folder[:len(folder)-1]
		}
		segments = append(folder, segments...)
		last := len(segments) - 1
		inner := slices.DeleteFunc(slices.Clone(segments[min(1, last):last]), func(part string) bool { return part == "" })
		segments = slices.Concat(segments[:min(1, last)], inner, segments[last:])
	}
	var kept []string
	for _, part := range segments {
		switch part {
		case "..":
			kept = kept[:max(len(kept)-1, 0)]
		case ".":
		default:
			kept = append(kept, part)
		}
	}
	if last := segments[len(segments)-1]; last == "." || last == ".." {
		kept = append(kept, "")
	}
	joined := strings.Join(kept, "/")
	if !strings.HasPrefix(joined, "/") {
		return "/" + joined
	}
	return joined
}
