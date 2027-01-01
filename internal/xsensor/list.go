package xsensor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/entryerrors"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	defaultListBaseURL = "https://x.com"
	defaultListQueryID = "UMc_lPEeKz_WiKSY8ZT7yw"
	xWebBearerToken    = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA"
	xBrowserUserAgent  = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36"
	listPageCount      = 20
	listMaxPages       = 3
	listMaxBytes       = 16 << 20
	snowflakeEpochMS   = int64(1288834974657)
	firstDatedID       = int64(100000000000)

	xListFeaturesJSON = `{"rweb_video_screen_enabled":false,"profile_label_improvements_pcf_label_in_post_enabled":true,` +
		`"responsive_web_profile_redirect_enabled":false,"rweb_tipjar_consumption_enabled":true,"verified_phone_label_enabled":false,` +
		`"creator_subscriptions_tweet_preview_api_enabled":true,"responsive_web_graphql_timeline_navigation_enabled":true,` +
		`"responsive_web_graphql_skip_user_profile_image_extensions_enabled":false,"premium_content_api_read_enabled":false,` +
		`"communities_web_enable_tweet_community_results_fetch":true,"c9s_tweet_anatomy_moderator_badge_enabled":true,` +
		`"responsive_web_grok_analyze_button_fetch_trends_enabled":false,"responsive_web_grok_analyze_post_followups_enabled":true,` +
		`"responsive_web_jetfuel_frame":true,"responsive_web_grok_share_attachment_enabled":true,"articles_preview_enabled":true,` +
		`"responsive_web_edit_tweet_api_enabled":true,"graphql_is_translatable_rweb_tweet_is_translatable_enabled":true,` +
		`"view_counts_everywhere_api_enabled":true,"longform_notetweets_consumption_enabled":true,` +
		`"responsive_web_twitter_article_tweet_consumption_enabled":true,"tweet_awards_web_tipping_enabled":false,` +
		`"responsive_web_grok_show_grok_translated_post":false,"responsive_web_grok_analysis_button_from_backend":false,` +
		`"creator_subscriptions_quote_tweet_preview_enabled":false,"freedom_of_speech_not_reach_fetch_enabled":true,` +
		`"standardized_nudges_misinfo":true,"tweet_with_visibility_prefer_posts_demoted_actions":true,` +
		`"longform_notetweets_rich_text_read_enabled":true,"longform_notetweets_inline_media_enabled":true,` +
		`"responsive_web_grok_image_annotation_enabled":true,"responsive_web_enhance_cards_enabled":false}`
)

var (
	validListID   = regexp.MustCompile(`^[1-9][0-9]{0,24}$`)
	validPostID   = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	validHandleRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)
	shortLinkRe   = regexp.MustCompile(`[ \t]*https://t\.co/[A-Za-z0-9]+`)
	statusURLRe   = regexp.MustCompile(`(?i)^https?://(?:www\.|mobile\.)?(?:x|twitter)\.com/(?:@)?([A-Za-z0-9_]{1,15})/status/(\d{1,20})(?:[/?#]|$)`)
)

type ListConfig struct {
	ListID    string
	QueryID   string
	AuthToken string
	CSRFToken string
	BaseURL   string
}

func (c ListConfig) enabled() bool {
	return strings.TrimSpace(c.ListID) != ""
}

func (s *Sensor) listPosts(
	ctx context.Context, accounts []string, cursors map[string]string,
) (contracts.XScan, error) {
	listID := strings.TrimSpace(s.list.ListID)
	if !validListID.MatchString(listID) {
		return contracts.XScan{}, fault.Value("X_LIST_ID must be a numeric X list ID")
	}
	if strings.TrimSpace(s.list.AuthToken) == "" || strings.TrimSpace(s.list.CSRFToken) == "" {
		return contracts.XScan{}, fault.Value("X_AUTH_TOKEN and X_CT0 are required when X_LIST_ID is set")
	}
	queryID := cmp.Or(strings.TrimSpace(s.list.QueryID), defaultListQueryID)
	baseURL := strings.TrimRight(cmp.Or(strings.TrimSpace(s.list.BaseURL), defaultListBaseURL), "/")

	highWater := highWaterCursor(cursors)
	var pages []map[string]any
	var lastRaw []byte
	var pageCursor string

	for page := range listMaxPages {
		raw, err := s.fetchListPage(ctx, baseURL, queryID, listID, pageCursor)
		if err != nil {
			return contracts.XScan{}, err
		}
		lastRaw = raw
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return contracts.XScan{}, s.listFailed("X_LIST_INVALID_JSON", "X list response is not valid JSON")
		}
		if reason := graphQLErrorReason(decoded); reason != "" {
			return contracts.XScan{}, s.listFailed(reason, reason)
		}
		pages = append(pages, decoded)
		if highWater == nil || page+1 >= listMaxPages {
			break
		}
		oldest := oldestPageTweetID(decoded)
		bottom := bottomCursor(decoded)
		if oldest == nil || bottom == "" || oldest.Cmp(highWater) <= 0 {
			break
		}
		pageCursor = bottom
	}

	run, err := buildListRun(pages, accounts, cursors)
	if err != nil {
		return contracts.XScan{}, err
	}
	if run.health == "failed" {
		cause := s.secrets.Text(either(run.cause, "X_LIST_EMPTY"))
		return contracts.XScan{}, s.listFailed(cause, cause)
	}
	return scan(run, accounts, cursors, lastRaw)
}

func (s *Sensor) fetchListPage(
	ctx context.Context, baseURL, queryID, listID, cursor string,
) ([]byte, error) {
	variables := map[string]any{"listId": listID, "count": listPageCount}
	if cursor != "" {
		variables["cursor"] = cursor
	}
	varsJSON, err := json.Marshal(variables)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf(
		"%s/i/api/graphql/%s/ListLatestTweetsTimeline?variables=%s&features=%s",
		baseURL,
		url.PathEscape(queryID),
		url.QueryEscape(string(varsJSON)),
		url.QueryEscape(xListFeaturesJSON),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, s.listTransportError(err)
	}
	req.Header.Set("User-Agent", xBrowserUserAgent)
	req.Header.Set("Authorization", "Bearer "+xWebBearerToken)
	req.Header.Set("X-Csrf-Token", s.list.CSRFToken)
	req.Header.Set("X-Twitter-Auth-Type", "OAuth2Session")
	req.Header.Set("X-Twitter-Active-User", "yes")
	req.Header.Set("X-Twitter-Client-Language", "en")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", "auth_token="+s.list.AuthToken+"; ct0="+s.list.CSRFToken)

	resp, err := s.actor.Do(req)
	if err != nil {
		return nil, s.listTransportError(err)
	}
	raw, err := httpx.ReadLimited(resp, listMaxBytes)
	if err != nil {
		return nil, s.listTransportError(err)
	}
	if resp.StatusCode/100 != http.StatusOK/100 {
		return nil, s.listHTTPError(resp, raw)
	}
	return raw, nil
}

func (s *Sensor) listTransportError(err error) error {
	classified := httpx.Classify(err)
	if errors.Is(err, context.Canceled) {
		return classified
	}
	msg := s.secrets.Text(classified.Error())
	return s.listFailed("X_LIST_TRANSPORT_ERROR", msg)
}

func (s *Sensor) listHTTPError(resp *http.Response, body []byte) error {
	code := fmt.Sprintf("X_LIST_HTTP_%d", resp.StatusCode)
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		code = "X_LIST_AUTH_EXPIRED"
	case http.StatusTooManyRequests:
		code = "X_LIST_RATE_LIMITED"
	}
	return &RunFailedError{
		Text: "X list request failed: " + code,
		Failure: record.Record{
			"account": nil,
			"reason":  entryerrors.XListFailure,
			"error":   code,
			"response": record.Record{
				"status":        resp.StatusCode,
				"reason_phrase": reasonPhrase(resp),
				"headers":       s.headers(resp.Header),
				"body":          s.secrets.Text(decoded(body)),
				"body_bytes":    len(body),
			},
		},
	}
}

func (s *Sensor) listFailed(code, detail string) error {
	cleanCode := s.secrets.Text(code)
	cleanDetail := s.secrets.Text(detail)
	return &RunFailedError{
		Text: "X list read failed: " + cleanDetail,
		Failure: record.Record{
			"account": nil,
			"reason":  entryerrors.XListFailure,
			"error":   cleanCode,
		},
	}
}

func graphQLErrorReason(payload map[string]any) string {
	errs, _ := payload["errors"].([]any)
	if len(errs) == 0 {
		return ""
	}
	if timelineInstructions(payload) != nil {
		return ""
	}
	for _, raw := range errs {
		item, _ := raw.(map[string]any)
		if code, ok := item["code"].(float64); ok {
			switch int(code) {
			case 32, 64, 89, 215, 239, 326:
				return "X_LIST_AUTH_EXPIRED"
			case 88:
				return "X_LIST_RATE_LIMITED"
			}
		}
		msg := strings.ToLower(asString(item["message"]))
		switch {
		case strings.Contains(msg, "not found") || strings.Contains(msg, "does not exist"):
			return "X_LIST_NOT_FOUND"
		case strings.Contains(msg, "unauthorized") || strings.Contains(msg, "authenticate") ||
			strings.Contains(msg, "suspended") || strings.Contains(msg, "locked"):
			return "X_LIST_AUTH_EXPIRED"
		}
	}
	return "X_LIST_GRAPHQL_ERROR"
}

func timelineInstructions(payload map[string]any) []any {
	v := pathValue(payload, "data", "list", "tweets_timeline", "timeline", "instructions")
	list, _ := v.([]any)
	return list
}

func extractTimelineEntries(payload map[string]any) []map[string]any {
	var out []map[string]any
	for _, raw := range timelineInstructions(payload) {
		inst, _ := raw.(map[string]any)
		if inst == nil {
			continue
		}
		if entries, ok := inst["entries"].([]any); ok {
			for _, e := range entries {
				if m, ok := e.(map[string]any); ok {
					out = append(out, m)
				}
			}
		}
		if single, ok := inst["entry"].(map[string]any); ok {
			out = append(out, single)
		}
	}
	return out
}

func bottomCursor(payload map[string]any) string {
	for _, entry := range extractTimelineEntries(payload) {
		content, _ := entry["content"].(map[string]any)
		if content == nil {
			continue
		}
		if asString(content["cursorType"]) == "Bottom" {
			return asString(content["value"])
		}
	}
	return ""
}

func entryTweets(entry map[string]any) []map[string]any {
	var found []map[string]any
	content, _ := entry["content"].(map[string]any)
	if content == nil {
		return found
	}
	if tw := unwrapTweet(pathValue(content, "itemContent", "tweet_results", "result")); tw != nil {
		found = append(found, tw)
	}
	if items, ok := content["items"].([]any); ok {
		for _, wrapped := range items {
			if tw := unwrapTweet(pathValue(wrapped, "item", "itemContent", "tweet_results", "result")); tw != nil {
				found = append(found, tw)
			}
		}
	}
	return found
}

func oldestPageTweetID(payload map[string]any) *big.Int {
	var oldest *big.Int
	for _, entry := range extractTimelineEntries(payload) {
		for _, tw := range entryTweets(entry) {
			id := asString(tw["rest_id"])
			if !validPostID.MatchString(id) {
				continue
			}
			val, err := number(id)
			if err != nil {
				continue
			}
			if oldest == nil || val.Cmp(oldest) < 0 {
				oldest = val
			}
		}
	}
	return oldest
}

func highWaterCursor(cursors map[string]string) *big.Int {
	var best *big.Int
	for _, cursor := range cursors {
		trimmed := strings.TrimSpace(cursor)
		if !validPostID.MatchString(trimmed) {
			continue
		}
		val, err := number(trimmed)
		if err != nil {
			continue
		}
		if best == nil || val.Cmp(best) > 0 {
			best = val
		}
	}
	return best
}

func buildListRun(pages []map[string]any, accounts []string, cursors map[string]string) (actorRun, error) {
	var monitored []string
	allowed := map[string]bool{}
	for _, raw := range accounts {
		clean := strings.TrimLeft(strings.TrimSpace(raw), "@")
		if !validHandleRe.MatchString(clean) {
			continue
		}
		low := pytext.Lower(clean)
		if !allowed[low] {
			allowed[low] = true
			monitored = append(monitored, low)
		}
	}

	knownCursors := map[string]string{}
	for handle, cursor := range cursors {
		trimmed := strings.TrimSpace(cursor)
		if validPostID.MatchString(trimmed) {
			knownCursors[pytext.Lower(strings.TrimLeft(strings.TrimSpace(handle), "@"))] = trimmed
		}
	}

	allTweets := map[string]map[string]any{}
	var listMax *big.Int
	for _, page := range pages {
		for _, entry := range extractTimelineEntries(page) {
			for _, tw := range entryTweets(entry) {
				tid := asString(tw["rest_id"])
				if !validPostID.MatchString(tid) {
					continue
				}
				allTweets[tid] = tw
				if val, err := number(tid); err == nil && (listMax == nil || val.Cmp(listMax) > 0) {
					listMax = val
				}
				if quoted := unwrapTweet(pathValue(tw, "quoted_status_result", "result")); quoted != nil {
					qid := asString(quoted["rest_id"])
					if validPostID.MatchString(qid) {
						if _, exists := allTweets[qid]; !exists {
							allTweets[qid] = quoted
						}
					}
				}
			}
		}
	}

	if listMax == nil {
		cause := "X_LIST_EMPTY"
		return actorRun{health: "failed", nextCursors: map[string]string{}, cause: &cause}, nil
	}

	authorMax := map[string]*big.Int{}
	authorHasPosts := map[string]bool{}
	var collected []post

	for tid, tw := range allTweets {
		if isRetweet(tw) {
			continue
		}
		author := tweetAuthor(tw)
		if author == "" || !allowed[pytext.Lower(author)] {
			continue
		}
		_, replyUser := replyTarget(tw)
		if replyUser != "" && pytext.Lower(replyUser) != pytext.Lower(author) {
			continue
		}
		text, links, ok := tweetTextAndLinks(tw)
		if !ok {
			continue
		}
		published, ok := tweetPublishedAt(tid, tw)
		if !ok {
			continue
		}
		lowAuthor := pytext.Lower(author)
		authorHasPosts[lowAuthor] = true
		if val, err := number(tid); err == nil {
			if prev := authorMax[lowAuthor]; prev == nil || val.Cmp(prev) > 0 {
				authorMax[lowAuthor] = val
			}
		}
		collected = append(collected, post{
			id:         tid,
			author:     author,
			text:       text,
			url:        "https://x.com/" + author + "/status/" + tid,
			published:  published,
			referenced: extractTweetReferences(tid, tw, links, allTweets),
		})
	}

	slices.SortFunc(collected, func(a, b post) int {
		if a.published != b.published {
			return strings.Compare(a.published, b.published)
		}
		ai, _ := number(a.id)
		bi, _ := number(b.id)
		if ai != nil && bi != nil {
			return ai.Cmp(bi)
		}
		return strings.Compare(a.id, b.id)
	})

	run := actorRun{
		health:      "healthy",
		posts:       collected,
		accounts:    make([]accountRun, 0, len(monitored)),
		nextCursors: make(map[string]string, len(monitored)),
	}
	listMaxStr := listMax.String()
	for _, handle := range monitored {
		prev, hasPrev := knownCursors[handle]
		newest := authorMax[handle]
		var next string
		switch {
		case hasPrev && newest != nil:
			prevInt, err := number(prev)
			if err == nil && prevInt.Cmp(newest) >= 0 {
				next = prev
			} else {
				next = newest.String()
			}
		case hasPrev:
			next = prev
		case newest != nil:
			next = newest.String()
		default:
			next = listMaxStr
		}
		run.nextCursors[handle] = next
		run.accounts = append(run.accounts, accountRun{
			handle: handle,
			failed: false,
			posts:  authorHasPosts[handle],
		})
	}
	return run, nil
}

func pathValue(node any, keys ...string) any {
	cur := node
	for _, key := range keys {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[key]
	}
	return cur
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func unwrapTweet(node any) map[string]any {
	m, ok := node.(map[string]any)
	if !ok {
		return nil
	}
	switch asString(m["__typename"]) {
	case "TweetWithVisibilityResults":
		inner, _ := m["tweet"].(map[string]any)
		return inner
	case "Tweet":
		return m
	default:
		if asString(m["rest_id"]) != "" && m["legacy"] != nil {
			return m
		}
		return nil
	}
}

func tweetAuthor(tw map[string]any) string {
	for _, candidate := range []string{
		asString(pathValue(tw, "core", "user_results", "result", "core", "screen_name")),
		asString(pathValue(tw, "core", "user_results", "result", "legacy", "screen_name")),
	} {
		clean := strings.TrimLeft(strings.TrimSpace(candidate), "@")
		if validHandleRe.MatchString(clean) {
			return clean
		}
	}
	return ""
}

func isRetweet(tw map[string]any) bool {
	legacy, _ := tw["legacy"].(map[string]any)
	if legacy == nil {
		return false
	}
	if legacy["retweeted_status_result"] != nil {
		return true
	}
	return strings.HasPrefix(asString(legacy["full_text"]), "RT @")
}

func replyTarget(tw map[string]any) (id, user string) {
	legacy, _ := tw["legacy"].(map[string]any)
	if legacy == nil {
		return "", ""
	}
	rawID := asString(legacy["in_reply_to_status_id_str"])
	if validPostID.MatchString(rawID) {
		id = rawID
	}
	rawUser := strings.TrimLeft(strings.TrimSpace(asString(legacy["in_reply_to_screen_name"])), "@")
	if validHandleRe.MatchString(rawUser) {
		user = rawUser
	}
	return id, user
}

func expandTweetLinks(text string, rawURLs any) (string, []string) {
	var expanded []string
	if list, ok := rawURLs.([]any); ok {
		for _, item := range list {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			short := asString(m["url"])
			target := asString(m["expanded_url"])
			if target != "" {
				expanded = append(expanded, target)
			}
			if short != "" {
				text = strings.ReplaceAll(text, short, target)
			}
		}
	}
	return strings.TrimSpace(shortLinkRe.ReplaceAllString(text, "")), expanded
}

func tweetTextAndLinks(tw map[string]any) (string, []string, bool) {
	note := pathValue(tw, "note_tweet", "note_tweet_results", "result")
	if noteText, ok := pathValue(note, "text").(string); ok {
		urls := pathValue(note, "entity_set", "urls")
		if urls == nil {
			urls = pathValue(tw, "legacy", "entities", "urls")
		}
		text, links := expandTweetLinks(html.UnescapeString(noteText), urls)
		return text, links, true
	}
	fullText, ok := pathValue(tw, "legacy", "full_text").(string)
	if !ok {
		return "", nil, false
	}
	text, links := expandTweetLinks(html.UnescapeString(fullText), pathValue(tw, "legacy", "entities", "urls"))
	return text, links, true
}

func tweetPublishedAt(postID string, tw map[string]any) (string, bool) {
	if created := asString(pathValue(tw, "legacy", "created_at")); created != "" {
		if parsed, err := time.Parse(time.RubyDate, created); err == nil {
			return timeprec.ISO(parsed.UTC()), true
		}
	}
	if validPostID.MatchString(postID) {
		if id, err := strconv.ParseInt(postID, 10, 64); err == nil && id >= firstDatedID {
			ms := (id >> 22) + snowflakeEpochMS
			sec := ms / 1000
			nsec := (ms % 1000) * int64(time.Millisecond)
			if sec >= 0 && sec < math.MaxInt64/2 {
				return timeprec.ISO(time.Unix(sec, nsec).UTC()), true
			}
		}
	}
	return "", false
}

func buildReference(
	relation, postID, fallbackAuthor string, inline map[string]any, allTweets map[string]map[string]any,
) referencedPost {
	resolved := inline
	if resolved == nil {
		resolved = allTweets[postID]
	}
	author := fallbackAuthor
	if resolved != nil {
		if resolvedAuthor := tweetAuthor(resolved); resolvedAuthor != "" {
			author = resolvedAuthor
		}
	}
	var authorPtr *string
	if author != "" {
		authorPtr = &author
	}
	urlAuthor := cmp.Or(author, "i")
	ref := referencedPost{
		relation: relation,
		id:       postID,
		author:   authorPtr,
		url:      "https://x.com/" + urlAuthor + "/status/" + postID,
	}
	if pub, ok := tweetPublishedAt(postID, resolved); ok {
		ref.published = &pub
	}
	if resolved != nil {
		if text, _, ok := tweetTextAndLinks(resolved); ok {
			ref.text = &text
			return ref
		}
	}
	cause := "NOT_IN_TIMELINE"
	ref.cause = &cause
	return ref
}

func extractTweetReferences(
	postID string, tw map[string]any, links []string, allTweets map[string]map[string]any,
) []referencedPost {
	var refs []referencedPost
	seen := map[string]bool{postID: true}

	if quoted := unwrapTweet(pathValue(tw, "quoted_status_result", "result")); quoted != nil {
		qid := asString(quoted["rest_id"])
		if validPostID.MatchString(qid) && !seen[qid] {
			seen[qid] = true
			refs = append(refs, buildReference("quoted", qid, tweetAuthor(quoted), quoted, allTweets))
		}
	}
	if replyID, replyUser := replyTarget(tw); replyID != "" && !seen[replyID] {
		seen[replyID] = true
		refs = append(refs, buildReference("replied_to", replyID, replyUser, nil, allTweets))
	}
	for _, link := range links {
		match := statusURLRe.FindStringSubmatch(link)
		if match == nil {
			continue
		}
		lid := match[2]
		if seen[lid] {
			continue
		}
		seen[lid] = true
		author := match[1]
		if strings.EqualFold(author, "i") {
			author = ""
		}
		refs = append(refs, buildReference("linked", lid, author, nil, allTweets))
	}
	return refs
}
