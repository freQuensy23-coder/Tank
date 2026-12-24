package pyurl

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pyrepr"
)

type Parts struct {
	Scheme, Netloc, Path, Query, Fragment string
}

const (
	usesRelative = " ftp http gopher nntp imap wais file https shttp mms prospero rtsp rtsps rtspu sftp svn svn+ssh ws wss "
	usesNetloc   = " ftp http gopher nntp telnet imap wais file mms https shttp snews prospero rtsp rtsps rtspu rsync svn svn+ssh sftp nfs git git+ssh ws wss itms-services "
	usesParams   = " ftp hdl prospero http imap https shttp rtsp rtsps rtspu sip sips mms sftp tel "
)

var (
	schemeForm    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.\-]*:`)
	futureAddress = regexp.MustCompile(`^v[a-fA-F0-9]+\..+$`)
	unsafeBytes   = strings.NewReplacer("\t", "", "\r", "", "\n", "")
)

func in(list, scheme string) bool {
	return scheme == "" || strings.Contains(list, " "+scheme+" ")
}

func Split(raw string) (Parts, error) {
	return split(raw, "")
}

func split(raw, scheme string) (Parts, error) {
	rest := strings.TrimLeftFunc(raw, func(r rune) bool { return r <= ' ' })
	rest = unsafeBytes.Replace(rest)
	p := Parts{Scheme: scheme}
	if found := schemeForm.FindString(rest); found != "" {
		p.Scheme = strings.ToLower(found[:len(found)-1])
		rest = rest[len(found):]
	}
	if strings.HasPrefix(rest, "//") {
		rest = rest[2:]
		end := strings.IndexAny(rest, "/?#")
		if end < 0 {
			end = len(rest)
		}
		p.Netloc, rest = rest[:end], rest[end:]
		if err := checkBrackets(p.Netloc); err != nil {
			return Parts{}, err
		}
	}
	rest, p.Fragment, _ = strings.Cut(rest, "#")
	p.Path, p.Query, _ = strings.Cut(rest, "?")
	return p, checkNetloc(p.Netloc)
}

func checkBrackets(netloc string) error {
	opened, closed := strings.Contains(netloc, "["), strings.Contains(netloc, "]")
	if opened != closed {
		return fault.Value("Invalid IPv6 URL")
	}
	if !opened {
		return nil
	}
	host := netloc[strings.LastIndexByte(netloc, '@')+1:]
	before, inside, bracketed := strings.Cut(host, "[")
	if !bracketed {
		name, _, _ := strings.Cut(host, ":")
		return checkBracketedHost(name)
	}
	name, port, _ := strings.Cut(inside, "]")
	if before != "" || port != "" && !strings.HasPrefix(port, ":") {
		return fault.Value("Invalid IPv6 URL")
	}
	return checkBracketedHost(name)
}

func checkBracketedHost(name string) error {
	if strings.HasPrefix(name, "v") {
		if !futureAddress.MatchString(name) {
			return fault.Value("IPvFuture address is invalid")
		}
		return nil
	}
	address, err := netip.ParseAddr(name)
	if err != nil {
		return fault.Value("%s does not appear to be an IPv4 or IPv6 address", pyrepr.String(name))
	}
	if address.Is4() {
		return fault.Value("An IPv4 address cannot be in brackets")
	}
	return nil
}

func checkNetloc(netloc string) error {
	plain := strings.NewReplacer("@", "", ":", "", "#", "", "?", "").Replace(netloc)
	normal := norm.NFKC.String(plain)
	if plain != normal && strings.ContainsAny(normal, "/?#@:") {
		return fault.Value("netloc '%s' contains invalid characters under NFKC normalization", netloc)
	}
	return nil
}

func (p Parts) String() string {
	text := p.Path
	switch {
	case p.Netloc != "":
		if text != "" && text[0] != '/' {
			text = "/" + text
		}
		text = "//" + p.Netloc + text
	case strings.HasPrefix(text, "//"):
		text = "//" + text
	case p.Scheme != "" && in(usesNetloc, p.Scheme) && (text == "" || text[0] == '/'):
		text = "//" + text
	}
	if p.Scheme != "" {
		text = p.Scheme + ":" + text
	}
	if p.Query != "" {
		text += "?" + p.Query
	}
	if p.Fragment != "" {
		text += "#" + p.Fragment
	}
	return text
}

func parameters(p Parts) (path, params string) {
	if !in(usesParams, p.Scheme) {
		return p.Path, ""
	}
	last := strings.LastIndexByte(p.Path, '/') + 1
	name, params, _ := strings.Cut(p.Path[last:], ";")
	return p.Path[:last] + name, params
}

func withParameters(path, params string) string {
	if params == "" {
		return path
	}
	return path + ";" + params
}

func Join(base, raw string) (string, error) {
	if base == "" {
		return raw, nil
	}
	if raw == "" {
		return base, nil
	}
	from, err := split(base, "")
	if err != nil {
		return "", err
	}
	to, err := split(raw, from.Scheme)
	if err != nil {
		return "", err
	}
	if to.Scheme != from.Scheme || !in(usesRelative, to.Scheme) {
		return raw, nil
	}
	basePath, baseParams := parameters(from)
	path, params := parameters(to)
	if in(usesNetloc, to.Scheme) {
		if to.Netloc != "" {
			to.Path = withParameters(path, params)
			return to.String(), nil
		}
		to.Netloc = from.Netloc
	}
	if path == "" && params == "" {
		to.Path = withParameters(basePath, baseParams)
		if to.Query == "" {
			to.Query = from.Query
		}
		return to.String(), nil
	}
	to.Path = withParameters(resolve(basePath, path), params)
	return to.String(), nil
}

func resolve(base, path string) string {
	segments := strings.Split(path, "/")
	if path == "" || path[0] != '/' {
		parents := strings.Split(base, "/")
		if parents[len(parents)-1] != "" {
			parents = parents[:len(parents)-1]
		}
		segments = append(parents, segments...)
		if last := len(segments) - 1; last > 1 {
			inner := slices.DeleteFunc(slices.Clone(segments[1:last]), func(s string) bool { return s == "" })
			segments = slices.Concat(segments[:1], inner, segments[last:])
		}
	}
	resolved := make([]string, 0, len(segments)+1)
	for _, segment := range segments {
		switch segment {
		case "..":
			resolved = resolved[:max(len(resolved)-1, 0)]
		case ".":
		default:
			resolved = append(resolved, segment)
		}
	}
	if last := segments[len(segments)-1]; last == "." || last == ".." {
		resolved = append(resolved, "")
	}
	if joined := strings.Join(resolved, "/"); joined != "" {
		return joined
	}
	return "/"
}

func (p Parts) Hostname() string {
	host := p.Netloc[strings.LastIndexByte(p.Netloc, '@')+1:]
	if _, inside, ok := strings.Cut(host, "["); ok {
		host, _, _ = strings.Cut(inside, "]")
	} else {
		host, _, _ = strings.Cut(host, ":")
	}
	address, zone, scoped := strings.Cut(host, "%")
	if scoped {
		return strings.ToLower(address) + "%" + zone
	}
	return strings.ToLower(address)
}
