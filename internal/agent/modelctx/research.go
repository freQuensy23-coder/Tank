package modelctx

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	defaultResearchMinutes = 30
	defaultReportMinutes   = 25
	defaultWakeMinutes     = 10

	researchOpening = "RESEARCH. The first card of this event was delivered to the reader at message.card_sent_at; " +
		"this turn started at turn.started_at. If much time lies between the two, begin with what changed since the card. " +
		"The card was fast and short. Now understand the event deeply: within about {limit} minutes prepare the most " +
		"detailed, verified report you can, such that an investor can make a weighed decision from it. " +
		"Dig up everything there is. The speed limits of the first card do not apply to this turn. " +
		"Keep every answer short and to the point."

	researchResumed = "RESEARCH, continued. Tank ended your research turn early because a more urgent input of this " +
		"event arrived; it has been handled since. The report is not published yet. Continue from what you already " +
		"established in this conversation and do not repeat finished work. The times in turn count from this turn. " +
		"The task is repeated below."

	researchFinal = "RESEARCH, final turn. The research of this event ended without its report, and the first card " +
		"promised one. Publish now what you have: call publish_research with what you established so far, and say in " +
		"not_verified what was not verified. Start no new investigation. Tank ends this turn {limit} minutes after it " +
		"started, at turn.ends_at, and opens no other research turn: a report that is not published now reaches nobody."

	researchLevel = "Judge the level of the event anew from what you found, and give it in the report with a short " +
		"reason. If the first card was wrong or misleading in anything, say so plainly in card_was_wrong. End with " +
		"your recommendation for the investor in your own words: what to do, at what risk, and what would change " +
		"your mind; Tank takes no action of its own."

	researchOwn = "First write your own list of the questions an expert on this token and this kind of event " +
		"would ask about this specific event. Then answer them, and answer each mandatory question below, " +
		"with numbers, the calculation and the sources:"

	researchPages = "When fetch_page fails or returns only navigation, go on another way: web_fetch, then the browser, " +
		"then the site's own public API or another primary source; an exchange is read only with fetch_page. " +
		"A failed page is no reason to publish early while time remains."

	researchDelivery = "Publish the report with publish_research: one short answer per mandatory question, " +
		"the verdict, what is not verified, the watch plan, and your own questions with their answers in the " +
		"free-form field. It reaches the reader once, as a reply to the card. Publish it no later than " +
		"{report} minutes after this turn started, by turn.publish_by, even if the work is not complete, and name in " +
		"not_verified what you could not check: Tank ends this turn {limit} minutes after it started, at turn.ends_at, " +
		"and a report that was not published reaches nobody. Tank Alerts gets one short message from it: the level, what " +
		"the card got wrong, the verdict and your recommendation; when the level is LOW, only the level with its reason " +
		"and what the card got wrong. The full report goes to Tank Ops. After it, post_finding is only for a new fact " +
		"that changes the verdict or the recommendation."

	researchClock = "The times of this message are UTC. You do not feel time passing: read the clock with `date -u` " +
		"in the sandbox before every long step and compare it with turn.publish_by. Tank also ends this turn early " +
		"when a more urgent input of this event arrives, such as a reader's question or, at most twice in one " +
		"research, news of the event; the research then continues in a later turn, unless the report is already " +
		"published. All its turns together have a limit too, so a later turn may be shorter."

	researchWatch = "Decide explicitly whether this event must be watched, and arm the watching before you publish. " +
		"If it must, set a recurring wake schedule with set_wake_schedule, one-shot conditions with " +
		"set_watch_condition, or both. For example, when the answer is \"if the counterparty confirms the deal, " +
		"this is critical\": check every 30 minutes with exactly that question, plus a price condition on the token. " +
		"Every wake brings you the stored question: investigate it, send post_finding only when there is a new " +
		"fact that changes the verdict or the recommendation, and switch the schedule off as soon as watching is no longer needed. " +
		"Describe what you armed in watch_plan; if the event needs no watching, say so there."

	wakeOpening = "SCHEDULE_WAKE. This is one tick of the wake schedule you set for this event; the message carries " +
		"the stored question, the interval, the time of this tick and the time the schedule ends. " +
		"This turn started at turn.started_at, which may be later than the tick. " +
		"Investigate the question now, against the sources and the market data."

	wakeDelivery = "If you found a new fact that changes the verdict or the recommendation, send it with post_finding, short and " +
		"to the point, with its numbers and sources. A price move by itself, a repeat of what the reader already has, " +
		"or \"nothing has changed\" is not a finding. If nothing changed, end the turn without sending anything: " +
		"silence is the right answer then. A new fact about the event itself goes to report_event: Tank records it " +
		"and decides whether the reader gets an update card."

	wakeUpkeep = "Switch the schedule off with set_wake_schedule OFF as soon as watching is no longer needed; " +
		"SET it again when a better question or interval is due. A tick that finds this session busy is skipped, " +
		"not queued. Tank ends this turn {limit} minutes after it started, at turn.ends_at (UTC; read the clock with " +
		"`date -u` in the sandbox), and earlier when a more urgent input of this event arrives; " +
		"the question then waits for the next tick."
)

var researchQuestions = []string{
	"(a) What exactly happened, according to the primary sources of BOTH sides? Read the counterparty's own " +
		"release, posts or filings. If the counterparty is silent, say so, and say what its silence means.",
	"(b) How big is it in numbers, against the token's market cap, revenue, volume or supply? Show the calculation. " +
		"If a number cannot be obtained, say exactly which input is missing.",
	"(c) By what mechanism does it reach the token and its holders?",
	"(d) Who else wins or loses? Suppliers, partners, competitors, execution venues: name them and their tokens, each with " +
		"the mechanism, or say that no other is credible. The token of the headline is not always the main one. " +
		"get_registry gives a start.",
	"(e) What did the market already know, and how did price and flows move before and after the news? " +
		"When the data allows, say who traded before the news.",
	"(f) What is still unknown, and how and when will it be resolved?",
	"(g) A plain verdict: is this important or not, and why?",
}

func minutes(n float64) string { return strconv.FormatFloat(math.Round(10*n)/10, 'f', -1, 64) }

func researchText(limit, report float64, resumed, final bool) string {
	filled := strings.NewReplacer("{limit}", minutes(limit), "{report}", minutes(report))
	if final {
		return filled.Replace(researchFinal)
	}
	lines := []string{researchOpening, researchOwn}
	if resumed {
		lines = []string{researchResumed, researchOpening, researchOwn}
	}
	lines = append(lines, researchQuestions...)
	return filled.Replace(strings.Join(append(lines, researchPages, researchLevel, researchDelivery, researchClock, researchWatch), "\n"))
}

func wakeText(limit float64) string {
	return strings.ReplaceAll(strings.Join([]string{wakeOpening, wakeDelivery, wakeUpkeep}, "\n"), "{limit}", minutes(limit))
}

func after(start time.Time, n float64) string {
	return timeprec.ISO(start.Add(time.Duration(n * float64(time.Minute))))
}

func (c *Context) research(ctx context.Context, q store.Querier, s rows.Session, message record.Record) (record.Record, error) {
	limit := c.researchMinutes
	if own, given := record.Float(message, "turn_minutes"); given && own > 0 {
		limit = own
	}
	report := math.Floor(limit * c.reportMinutes / c.researchMinutes)
	text := researchText(limit, report, record.Truthy(message["resumed"]), record.Truthy(message["final"]))
	for _, key := range []string{"turn_minutes", "spent_minutes", "interruptions", "undisturbed"} {
		delete(message, key)
	}
	return c.background(ctx, q, s, message, "research", text, func(start time.Time) record.Record {
		return record.Record{
			"started_at": timeprec.ISO(start), "publish_by": after(start, report), "ends_at": after(start, limit),
		}
	})
}

func (c *Context) wake(ctx context.Context, q store.Querier, s rows.Session, message record.Record) (record.Record, error) {
	return c.background(ctx, q, s, message, "wake", wakeText(c.wakeMinutes), func(start time.Time) record.Record {
		return record.Record{"started_at": timeprec.ISO(start), "ends_at": after(start, c.wakeMinutes)}
	})
}

func (c *Context) background(
	ctx context.Context, q store.Querier, s rows.Session, message record.Record, name, text string,
	times func(start time.Time) record.Record,
) (record.Record, error) {
	if s.TurnStartedAt == nil {
		return nil, fault.Runtime("Agent session %s has no turn whose times a background message could carry", s.SessionID)
	}
	content, err := c.input(ctx, q, s, message)
	if err != nil {
		return nil, err
	}
	delete(content, "item")
	content["turn"], content[name] = times(*s.TurnStartedAt), text
	return content, nil
}
