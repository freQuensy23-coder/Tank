package dryrun

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

type Routing struct {
	Articles []Routed
	Stories  int
}

type Routed struct {
	Item
	Result     string  `json:"result"`
	Candidates int     `json:"candidates"`
	Calls      int     `json:"calls"`
	Seconds    float64 `json:"seconds"`
}

func Route(ctx context.Context, d Deps, items []Item, scores bool) (Routing, error) {
	if len(items) == 0 {
		return Routing{}, fault.Value("There is no article to route")
	}
	s, err := openServer(ctx, d.ServerURL, d.IDs)
	if err != nil {
		return Routing{}, err
	}
	sorted := inOrder(items)
	var stories grouping
	err = d.play(ctx, s, sorted[0].ObservedAt, mode{scores: scores}, func(ctx context.Context, on *scene) error {
		for _, item := range sorted {
			routed, story, err := on.route(ctx, item)
			if err != nil {
				return err
			}
			stories.add(routed, story)
		}
		return nil
	})
	return stories.routing(), errors.Join(err, s.close(ctx))
}

func (on *scene) route(ctx context.Context, item Item) (Routed, string, error) {
	routed, began := Routed{Item: item}, on.Clock.Mono()
	id, err := on.give(ctx, item)
	if err != nil {
		return routed, "", err
	}
	var stored *rows.Item
	err = on.wait(ctx, func(ctx context.Context) (bool, error) {
		stored, err = newsdb.Get(ctx, on.Store, id)
		return err == nil && stored != nil && stored.Status != rows.ItemNew, err
	})
	if err != nil {
		return routed, "", err
	}
	routed.Seconds = seconds(on.Clock.Mono() - began)
	routed.Result, routed.Calls = string(stored.Status), int(stored.ScoringCalls)
	if stored.Route != nil {
		routed.Candidates = len(stored.Route.Candidates)
		routed.Result = stored.Route.Decision
	}
	if stored.EventID == nil {
		return routed, "", nil
	}
	return routed, *stored.EventID, nil
}

func seconds(took time.Duration) float64 { return float64(took.Milliseconds()) / 1000 }

type grouping struct {
	places map[string]int
	groups [][]Routed
	alone  []Routed
}

func (g *grouping) add(routed Routed, story string) {
	if story == "" {
		routed.Case = ""
		g.alone = append(g.alone, routed)
		return
	}
	place, known := g.places[story]
	if !known {
		if g.places == nil {
			g.places = map[string]int{}
		}
		place = len(g.groups)
		g.places[story], g.groups = place, append(g.groups, nil)
	}
	routed.Case = "story-" + strconv.Itoa(place+1)
	g.groups[place] = append(g.groups[place], routed)
}

func (g *grouping) routing() Routing {
	made := Routing{Stories: len(g.groups)}
	for _, group := range g.groups {
		made.Articles = append(made.Articles, group...)
	}
	made.Articles = append(made.Articles, g.alone...)
	return made
}

func (r Routing) Write(w io.Writer) error {
	lines := json.NewEncoder(w)
	lines.SetEscapeHTML(false)
	for _, article := range r.Articles {
		if err := lines.Encode(article); err != nil {
			return err
		}
	}
	return nil
}
