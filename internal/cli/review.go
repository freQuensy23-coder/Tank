package cli

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/review"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const mostRows = 100000

type pageFlags struct {
	limit        int
	since, until string
	after        string
	event        string
	versions     []int32
}

func (f *pageFlags) add(c *cobra.Command) {
	c.Flags().IntVar(&f.limit, "limit", 100, "Rows of one page.")
	c.Flags().StringVar(&f.since, "since", "", "Inclusive UTC start.")
	c.Flags().StringVar(&f.until, "until", "", "Exclusive UTC end.")
	c.Flags().StringVar(&f.after, "after", "", "next_after of the previous page.")
}

func moment(option, text string) (*time.Time, error) {
	if text == "" {
		return nil, nil
	}
	at, err := timeprec.ParseTime(text)
	if err != nil {
		return nil, usage("Invalid value for '--%s': %s", option, err.Error())
	}
	return &at, nil
}

func between(option string, value, least, most int) error {
	if value < least || value > most {
		return usage("Invalid value for '--%s': %d is not in the range %d<=x<=%d.", option, value, least, most)
	}
	return nil
}

func choice(name, value string, allowed []string) error {
	if slices.Contains(allowed, value) {
		return nil
	}
	return usage("Invalid value for '%s': '%s' is not one of '%s'.", name, value, strings.Join(allowed, "', '"))
}

func (f *pageFlags) page() (page review.Page, err error) {
	if err := between("limit", f.limit, 1, mostRows); err != nil {
		return page, err
	}
	page = review.Page{EventID: f.event, Versions: f.versions, Limit: f.limit}
	if f.after != "" {
		if page.After, err = review.ParseCursor(f.after); err != nil {
			return page, usage("Invalid value: %s", err.Error())
		}
	}
	if page.Since, err = moment("since", f.since); err != nil {
		return page, err
	}
	page.Until, err = moment("until", f.until)
	return page, err
}

func (p *program) reviewing(ctx context.Context, work func(s *review.Service) (any, error)) error {
	return p.opened(ctx, func(a *app.App) (any, error) {
		s, err := a.Review()
		if err != nil {
			return nil, err
		}
		return work(s)
	})
}

func (p *program) review() *cobra.Command {
	return parent("review", "Cards, delivery and outcomes.", p.reviewList(), p.reviewShow(), p.reviewMetrics(), p.reviewLabel())
}

func (p *program) reviewList() *cobra.Command {
	var f pageFlags
	made := command("list", "List cards and updates generated in [--since, --until).", func(ctx context.Context, _ []string) error {
		page, err := f.page()
		if err != nil {
			return err
		}
		return p.reviewing(ctx, func(s *review.Service) (any, error) { return s.List(ctx, page) })
	})
	f.add(made)
	made.Flags().StringVar(&f.event, "event-id", "", "Only the cards of this event.")
	return made
}

func (p *program) reviewShow() *cobra.Command {
	var f pageFlags
	made := command("show EVENT_ID", "Open an event: versions, evidence, delivery, realized move at the outlook horizon.",
		func(ctx context.Context, args []string) error {
			f.event = args[0]
			page, err := f.page()
			if err != nil {
				return err
			}
			return p.reviewing(ctx, func(s *review.Service) (any, error) { return s.Show(ctx, page) })
		})
	f.add(made)
	made.Flags().Int32SliceVar(&f.versions, "version", nil, "Only this version of the card; repeat for several.")
	return made
}

func (p *program) reviewMetrics() *cobra.Command {
	var since, until, file string
	made := command("metrics", "Compute S1-S9 and descriptive realized outcomes from stored evidence.", func(ctx context.Context, _ []string) error {
		for _, one := range [][2]string{{"since", since}, {"until", until}} {
			if one[1] == "" {
				return usage("Missing option '--%s'.", one[0])
			}
		}
		from, err := moment("since", since)
		if err != nil {
			return err
		}
		to, err := moment("until", until)
		if err != nil {
			return err
		}
		var checks review.Checks
		if file != "" {
			if info, err := os.Stat(file); err != nil {
				return usage("Invalid value for '--checks-file': File '%s' does not exist.", file)
			} else if info.IsDir() {
				return usage("Invalid value for '--checks-file': File '%s' is a directory.", file)
			}
			data, err := os.ReadFile(file)
			if err == nil {
				checks, err = review.ParseChecks(data)
			}
			if err != nil {
				return fault.Runtime("Invalid review checks JSON: %s", fault.KindOf(err))
			}
		}
		return p.reviewing(ctx, func(s *review.Service) (any, error) { return s.Metrics(ctx, *from, *to, checks) })
	})
	made.Flags().StringVar(&since, "since", "", "Inclusive UTC reporting start.")
	made.Flags().StringVar(&until, "until", "", "Exclusive UTC reporting end.")
	made.Flags().StringVar(&file, "checks-file", "", "JSON file with the manual checks.")
	return made
}

func (p *program) reviewLabel() *cobra.Command {
	var reason, notes, reviewer, version string
	made := command("label EVENT_ID LABEL", "Record what a person thinks of a card or of a silent event.", func(ctx context.Context, args []string) error {
		label := review.Label{EventID: args[0], Label: args[1], Reviewer: reviewer, Notes: notes}
		if err := choice("LABEL", label.Label, slices.Concat(review.CardLabels, review.EventLabels)); err != nil {
			return err
		}
		if reviewer == "" {
			return usage("Missing option '--reviewer'.")
		}
		if reason != "" {
			if err := choice("--miss-reason", reason, review.MissReasons); err != nil {
				return err
			}
			label.MissReason = &reason
		}
		if label.Label == "MISS" && reason == "" {
			return usage("MISS requires --miss-reason")
		}
		if version != "" {
			number, err := strconv.ParseInt(version, 10, 32)
			if err != nil || number < 1 {
				return usage("Invalid value for '--version': '%s' is not in the range x>=1.", version)
			}
			chosen := int32(number)
			label.Version = &chosen
		}
		return p.reviewing(ctx, func(s *review.Service) (any, error) { return s.Label(ctx, label) })
	})
	made.Flags().StringVar(&reason, "miss-reason", "", strings.Join(review.MissReasons, ", "))
	made.Flags().StringVar(&notes, "notes", "", "Free text.")
	made.Flags().StringVar(&reviewer, "reviewer", "", "Who decided.")
	made.Flags().StringVar(&version, "version", "", "Card version; defaults to the latest.")
	return made
}
