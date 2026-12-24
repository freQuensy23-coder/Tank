package feedparser

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const newDeclaration = `<?xml version='1.0' encoding='utf-8'?>`

var (
	xmlDeclaration   = regexp.MustCompile(`^<\?xml[^>]*?>`)
	declaredEncoding = regexp.MustCompile(`^<\?.*encoding=['"](.*?)['"].*\?>`)

	firstElement = regexp.MustCompile(`<[0-9A-Za-z_]`)
	entityForm   = regexp.MustCompile(`(?m)^[\s\x0b]*<!ENTITY([^>]*?)>`)
	doctypeForm  = regexp.MustCompile(`(?m)^[\s\x0b]*<!DOCTYPE([^>]*?)>`)
	safeEntity   = regexp.MustCompile(`[\s\x0b]+(\w+)[\s\x0b]+"(&#\w+;|[^&"]*)"`)
	safeAtStart  = regexp.MustCompile(`^[\s\x0b]+(\w+)[\s\x0b]+"(&#\w+;|[^&"]*)"`)

	wideNames = strings.Fields("u16 utf-16 utf16 utf_16 u32 utf-32 utf32 utf_32 iso-10646-ucs-2 " +
		"iso-10646-ucs-4 csucs4 csunicode ucs-2 ucs-4")
	browserNames = strings.Fields("cn-big5 cseuckr cseucpkdfmtjapanese csgb2312 csiso88596e csiso88596i csiso88598e csiso88598i " +
		"csisolatin9 csksc56011987 csmacintosh csunicode dos-874 iso-10646-ucs-2 iso-2022-cn " +
		"iso-2022-cn-ext iso-8859-6-e iso-8859-6-i iso-8859-8-e iso-8859-8-i iso-ir-149 iso88591 " +
		"iso885910 iso885911 iso885913 iso885914 iso885915 iso88592 iso88593 iso88594 iso88595 iso88596 " +
		"iso88597 iso88598 iso88599 koi koi8 koi8-ru logical mac replacement ucs-2 unicode " +
		"unicode-1-1-utf-8 unicode11utf8 unicode20utf8 unicodefeff unicodefffe visual windows-874 " +
		"windows-949 x-cp1250 x-cp1251 x-cp1252 x-cp1253 x-cp1254 x-cp1255 x-cp1256 x-cp1257 x-cp1258 " +
		"x-euc-jp x-gbk x-mac-cyrillic x-mac-roman x-mac-ukrainian x-sjis x-unicode20utf8 x-user-defined " +
		"x-x-big5")
)

func sniff(data []byte) (encodingName string, rest []byte) {
	head := func(prefix string) bool { return bytes.HasPrefix(data, []byte(prefix)) }
	wide := len(data) >= 4 && data[2] == 0 && data[3] == 0
	switch {
	case head("\x00\x00\xfe\xff"):
		return "utf-32be", data[4:]
	case head("\xff\xfe\x00\x00"):
		return "utf-32le", data[4:]
	case head("\xfe\xff") && !wide:
		return "utf-16be", data[2:]
	case head("\xff\xfe"):
		return "utf-16le", data[2:]
	case head("\xef\xbb\xbf"):
		return "utf-8", data[3:]
	case head("\x4c\x6f\xa7\x94"):
		return "cp037", data
	case head("\x00<\x00?"):
		return "utf-16be", data
	case head("<\x00?\x00"):
		return "utf-16le", data
	case head("\x00\x00\x00<"):
		return "utf-32be", data
	case head("<\x00\x00\x00"):
		return "utf-32le", data
	}
	return "", data
}

func convertToUTF8(data []byte) (text, problem string) {
	mark, data := sniff(data)
	sample := string(data)
	if mark != "" {
		var ok bool
		if sample, ok = decodeAs(mark, data); !ok {
			sample = ""
		}
	}
	declared := ""
	if match := declaredEncoding.FindStringSubmatch(sample); match != nil {
		declared = strings.ToLower(match[1])
		if mark != "" && slices.Contains(wideNames, declared) {
			declared = mark
		}
	}
	if declared == "gb2312" {
		declared = "gb18030"
	}
	expected := declared
	if expected == "" {
		expected = "utf-8"
	}
	for _, name := range []string{expected, mark, "utf-8", "windows-1252", "iso-8859-2"} {
		if strings.Contains(name, "\x00") {
			raise(fault.ValueError, "embedded null character")
		}
		decoded, ok := decodeAs(name, data)
		if name == "" || !ok {
			continue
		}
		if name != expected {
			problem = fmt.Sprintf("document declared as %s, but parsed as %s", expected, name)
		}
		if opening := xmlDeclaration.FindString(decoded); opening != "" {
			return newDeclaration + decoded[len(opening):], problem
		}
		return newDeclaration + "\n" + decoded, problem
	}
	return "", problem
}

func decodeAs(name string, data []byte) (text string, ok bool) {
	key := strings.NewReplacer("_", "-", " ", "-").Replace(strings.ToLower(name))
	if slices.Contains(browserNames, key) {
		return "", false
	}
	switch key {
	case "utf-8-sig":
		data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
		return string(data), utf8.Valid(data)
	case "utf-8", "utf8", "u8", "cp65001":
		return string(data), utf8.Valid(data)
	case "ascii", "us-ascii", "646":
		for _, c := range data {
			if c >= utf8.RuneSelf {
				return "", false
			}
		}
		return string(data), true
	case "utf-16", "utf16", "u16":
		if bytes.HasPrefix(data, []byte("\xfe\xff")) {
			return decodeUTF16(data[2:], binary.BigEndian)
		}
		return decodeUTF16(bytes.TrimPrefix(data, []byte("\xff\xfe")), binary.LittleEndian)
	case "utf-16le", "utf-16-le":
		return decodeUTF16(data, binary.LittleEndian)
	case "utf-16be", "utf-16-be":
		return decodeUTF16(data, binary.BigEndian)
	case "utf-32", "utf32", "u32":
		if bytes.HasPrefix(data, []byte("\x00\x00\xfe\xff")) {
			return decodeUTF32(data[4:], binary.BigEndian)
		}
		return decodeUTF32(bytes.TrimPrefix(data, []byte("\xff\xfe\x00\x00")), binary.LittleEndian)
	case "utf-32le", "utf-32-le":
		return decodeUTF32(data, binary.LittleEndian)
	case "utf-32be", "utf-32-be":
		return decodeUTF32(data, binary.BigEndian)
	case "iso-8859-1", "iso8859-1", "latin-1", "latin1", "l1", "8859", "cp819":
		return decodeCharacterSet(charmap.ISO8859_1, data, false)
	case "cp037", "ibm037":
		return decodeEBCDIC(data)
	case "iso-8859-9", "iso8859-9", "latin5":
		return decodeCharacterSet(charmap.ISO8859_9, data, false)
	}
	if number, found := strings.CutPrefix(key, "cp125"); found {
		key = "windows-125" + number
	}
	set, err := htmlindex.Get(key)
	if err != nil {
		return "", false
	}
	return decodeCharacterSet(set, data, strings.HasPrefix(key, "windows-"))
}

func decodeCharacterSet(set encoding.Encoding, data []byte, strict bool) (text string, ok bool) {
	table, single := set.(*charmap.Charmap)
	printable := slices.Contains([]*charmap.Charmap{
		charmap.KOI8R, charmap.KOI8U, charmap.CodePage866, charmap.Macintosh, charmap.MacintoshCyrillic,
	}, table)
	if !single {
		decoded, err := set.NewDecoder().Bytes(data)
		return string(decoded), err == nil && !bytes.ContainsRune(decoded, utf8.RuneError)
	}
	var b strings.Builder
	for _, c := range data {
		r := table.DecodeByte(c)
		control := c >= 0x80 && c < 0xa0
		if control && !strict && !printable {
			r = rune(c)
		}
		if r == utf8.RuneError || control && r == rune(c) && strict {
			return "", false
		}
		b.WriteRune(r)
	}
	return b.String(), true
}

func decodeEBCDIC(data []byte) (text string, ok bool) {
	decoded, err := charmap.CodePage037.NewDecoder().Bytes(data)
	return string(decoded), err == nil
}

func decodeUTF16(data []byte, order binary.ByteOrder) (text string, ok bool) {
	if len(data)%2 != 0 {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(data); i += 2 {
		r := rune(order.Uint16(data[i:]))
		if utf16.IsSurrogate(r) {
			if i += 2; i >= len(data) {
				return "", false
			}
			if r = utf16.DecodeRune(r, rune(order.Uint16(data[i:]))); r == utf8.RuneError {
				return "", false
			}
		}
		b.WriteRune(r)
	}
	return b.String(), true
}

func decodeUTF32(data []byte, order binary.ByteOrder) (text string, ok bool) {
	if len(data)%4 != 0 {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(data); i += 4 {
		code := order.Uint32(data[i:])
		if code > utf8.MaxRune || utf16.IsSurrogate(rune(code)) {
			return "", false
		}
		b.WriteRune(rune(code))
	}
	return b.String(), true
}

func replaceDoctype(data string) (version, replaced string, entities map[string]string) {
	split := 0
	if start := firstElement.FindStringIndex(data); start != nil && start[0] > 0 {
		split = start[0] + 1
	}
	head, body := data[:split], data[split:]
	declared := entityForm.FindAllStringSubmatch(head, -1)
	head = entityForm.ReplaceAllString(head, "")
	doctypes := doctypeForm.FindAllStringSubmatch(head, -1)
	if len(doctypes) > 0 && strings.Contains(strings.ToLower(doctypes[0][1]), "netscape") {
		version = "rss091n"
	}
	var safe []string
	if len(doctypes) == 1 {
		for _, entity := range declared {
			if safeAtStart.MatchString(entity[1]) {
				safe = append(safe, entity[1])
			}
		}
	}
	replacement := ""
	if len(safe) > 0 {
		replacement = "<!DOCTYPE feed [\n<!ENTITY" + strings.Join(safe, ">\n<!ENTITY ") + ">\n]>"
	}
	entities = map[string]string{}
	for _, match := range safeEntity.FindAllStringSubmatch(replacement, -1) {
		entities[match[1]] = match[2]
	}
	return version, doctypeForm.ReplaceAllLiteralString(head, replacement) + body, entities
}
