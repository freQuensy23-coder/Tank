package cli

import (
	"context"
	"time"

	"github.com/spf13/cobra"

	"github.com/freQuensy23-coder/Tank/internal/app"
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
	return parent("review", "Cards and their delivery.", p.reviewList(), p.reviewShow())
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
	made := command("show EVENT_ID", "Open an event: card versions, evidence and delivery.",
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
