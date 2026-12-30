package dryrun

import (
	"cmp"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const slowShare = 0.9

var inMarkdown = strings.NewReplacer(
	`\`, `\\`, "[", `\[`, "]", `\]`, "*", `\*`, "_", `\_`, "`", "\\`", "<", "&lt;", ">", "&gt;", "|", `\|`,
)

func Write(w io.Writer, outcomes []Outcome) error {
	var text strings.Builder
	text.WriteString("# Dry run\n")
	for i, o := range outcomes {
		_, _ = fmt.Fprintf(&text, "\n## %d. %s\n\n", i+1, plain(cmp.Or(o.Item.Title, o.Item.URL, o.Item.ExternalID)))
		for _, line := range lines(o) {
			text.WriteString("- " + line + "\n")
		}
	}
	text.WriteString(totals(outcomes))
	_, err := io.WriteString(w, text.String())
	return err
}

func plain(text string) string { return inMarkdown.Replace(pytext.CollapseSpace(text)) }

func quote(text string) string {
	var made strings.Builder
	for line := range strings.Lines(text) {
		made.WriteString(strings.TrimRight("\n  > "+plain(line), " "))
	}
	return made.String()
}

func lines(o Outcome) []string {
	article := o.Item.SourceID
	if o.Item.URL != "" {
		article += ", <" + o.Item.URL + ">"
	}
	if o.Item.PublishedAt != nil {
		article += ", published " + moment(*o.Item.PublishedAt)
	}
	before := "no"
	if o.Item.CardBefore {
		before = "yes"
	}
	found := []string{
		"Article: " + article + ", seen " + moment(o.Item.ObservedAt), "Case: " + plain(o.Case), "Card before: " + before,
	}
	switch {
	case o.Failure != "":
		found = append(found, "**No decision**: "+plain(o.Failure))
	case o.Sent:
		found = append(found, "**Would send**:"+quote(o.Text), "Source: <"+o.SourceURL+">", "Reason: "+plain(o.Reason))
	default:
		found = append(found, "**Would not send**: "+plain(o.Reason))
	}
	return append(found, fmt.Sprintf("%.1f minutes, %d model calls, %d tokens", o.Minutes, o.Calls, o.Tokens))
}

func totals(outcomes []Outcome) string {
	var sent, silent, before int
	var minutes []float64
	var failures strings.Builder
	for i, o := range outcomes {
		if o.Item.CardBefore {
			before++
		}
		switch {
		case o.Failure != "":
			_, _ = fmt.Fprintf(&failures, "- %d. %s\n", i+1, plain(o.Failure))
			continue
		case o.Sent:
			sent++
		default:
			silent++
		}
		minutes = append(minutes, o.Minutes)
	}
	average, slow := spread(minutes)
	text := fmt.Sprintf("\n## Totals\n\n- %d articles, %d with a card before\n- %d would be sent, %d would not be sent, %d without a decision\n"+
		"- Minutes for a decision: average %.1f, p90 %.1f\n", len(outcomes), before, sent, silent, len(outcomes)-len(minutes), average, slow)
	if failures.Len() > 0 {
		text += "\n### Without a decision\n\n" + failures.String()
	}
	return text
}

func spread(minutes []float64) (average, slow float64) {
	if len(minutes) == 0 {
		return 0, 0
	}
	sorted, sum := slices.Sorted(slices.Values(minutes)), 0.0
	for _, one := range sorted {
		sum += one
	}
	place := int(math.Ceil(slowShare*float64(len(sorted)))) - 1
	return sum / float64(len(sorted)), sorted[place]
}
