package sourceparse

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type FilingMatcher struct {
	names []string
}

var (
	ambiguousNames = strings.Fields("near world curve quant cow lit lighter plasma")
	filingNames    = []string{
		"Curve Finance", "Curve DAO", "CoW Protocol", "CoW Swap", "CoW DAO", "Lighter.xyz", "Lighter DEX",
		"Lighter exchange", "Quant Network", "Overledger", "NEAR Protocol", "NEAR Foundation", "Plasma chain",
		"Plasma network", "Worldcoin", "World Network", "World App", "World Chain", "World ID",
		"Tools for Humanity",
	}
	cryptoWords = strings.Fields("crypto cryptocurrency cryptocurrencies cryptoasset cryptoassets bitcoin ether " +
		"ethereum blockchain token tokens tokenized stablecoin stablecoins defi decentralized")
	digitalAssets = regexp.MustCompile(`digital[\s\x0b\x1c-\x1f\x{85}\p{Z}]+assets?`)
)

func NewFilingMatcher(registry record.Record) *FilingMatcher {
	candidates := append([]string{}, filingNames...)
	for _, item := range record.List(registry, "tokens") {
		if token, ok := item.(record.Record); ok {
			candidates = append(candidates, record.Str(token, "name"), record.Str(token, "symbol"))
		}
	}
	for _, item := range record.List(registry, "entities") {
		entity, ok := item.(record.Record)
		if !ok || record.Str(entity, "kind") == "REGULATOR" {
			continue
		}
		names := record.Strings(entity, "names")
		if len(names) == 0 {
			names = []string{record.Str(entity, "name")}
		}
		candidates = append(candidates, names...)
		for _, alias := range record.Strings(entity, "aliases") {
			if !strings.Contains(alias, `"`) && !strings.Contains(alias, " only ") {
				candidates = append(candidates, alias)
			}
		}
	}
	matcher := &FilingMatcher{}
	known := map[string]bool{"": true}
	for _, name := range ambiguousNames {
		known[name] = true
	}
	for _, name := range candidates {
		if name = pytext.CaseFold(name); !known[name] {
			known[name] = true
			matcher.names = append(matcher.names, name)
		}
	}
	return matcher
}

func (m *FilingMatcher) Matches(row record.Record) bool {
	text := pytext.Lower(record.Str(row, "title") + " " + record.Str(row, "text"))
	has := func(word string) bool { return wordIndex(text, word, 0) >= 0 }
	if has("lighter") && has("lit") || has("plasma") && has("xpl") {
		return true
	}
	for _, name := range m.names {
		if standsAlone(text, name) {
			return true
		}
	}
	if !has("trust") && !has("etf") {
		return false
	}
	for _, word := range cryptoWords {
		if has(word) {
			return true
		}
	}
	for _, span := range digitalAssets.FindAllStringIndex(text, -1) {
		if pytext.IsWordBoundary(text, span[0]) && pytext.IsWordBoundary(text, span[1]) {
			return true
		}
	}
	return false
}

func standsAlone(text, name string) bool {
	for from := 0; ; {
		found := strings.Index(text[from:], name)
		if found < 0 {
			return false
		}
		found += from
		if !wordAt(text, found, false) && !wordAt(text, found+len(name), true) {
			return true
		}
		from = found + 1
	}
}

func wordAt(text string, at int, after bool) bool {
	r, size := utf8.DecodeLastRuneInString(text[:at])
	if after {
		r, size = utf8.DecodeRuneInString(text[at:])
	}
	return size > 0 && pytext.IsWord(r)
}
