package xsensor_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/entryerrors"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/xsensor"
)

func gqlTweet(id, screenName, fullText string, extra map[string]any) map[string]any {
	legacy := map[string]any{
		"full_text":  fullText,
		"created_at": "Wed Dec 30 15:59:48 +0000 2026",
		"entities":   map[string]any{"urls": []any{}},
	}
	if extraLegacy, ok := extra["legacy"].(map[string]any); ok {
		for k, v := range extraLegacy {
			legacy[k] = v
		}
	}
	tw := map[string]any{
		"__typename": "Tweet",
		"rest_id":    id,
		"core": map[string]any{
			"user_results": map[string]any{
				"result": map[string]any{
					"core": map[string]any{"screen_name": screenName},
				},
			},
		},
		"legacy": legacy,
	}
	for k, v := range extra {
		if k != "legacy" {
			tw[k] = v
		}
	}
	return tw
}

func gqlTimelineBody(t *testing.T, entries ...map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"data": map[string]any{
			"list": map[string]any{
				"tweets_timeline": map[string]any{
					"timeline": map[string]any{
						"instructions": []any{
							map[string]any{
								"type":    "TimelineAddEntries",
								"entries": entries,
							},
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func gqlItemEntry(tweet map[string]any) map[string]any {
	return map[string]any{
		"content": map[string]any{
			"__typename": "TimelineTimelineItem",
			"itemContent": map[string]any{
				"tweet_results": map[string]any{"result": tweet},
			},
		},
	}
}

func gqlCursorEntry(cursorType, value string) map[string]any {
	return map[string]any{
		"content": map[string]any{
			"__typename": "TimelineTimelineCursor",
			"cursorType": cursorType,
			"value":      value,
		},
	}
}

func TestXListBaselineThenNewPostsWithQuotesAndFilters(t *testing.T) {
	const (
		listID    = "2138811561200275839"
		authToken = "FAKE-auth-token-secret"
		csrfToken = "FAKE-ct0-token-secret"
	)

	baselineBody := gqlTimelineBody(t,
		gqlItemEntry(gqlTweet("2138304000000000100", "ethereum", "Baseline post", nil)),
		gqlItemEntry(gqlTweet("2138304000000000120", "unmonitored", "Other list post", nil)),
	)

	quoted := gqlTweet("2138304000000000101", "ethena", "USA₮ backing live", nil)
	freshNote := map[string]any{
		"__typename": "TweetWithVisibilityResults",
		"tweet": gqlTweet("2138304053960679587", "VitalikButerin", "Short https://t.co/abc", map[string]any{
			"note_tweet": map[string]any{
				"note_tweet_results": map[string]any{
					"result": map[string]any{
						"text": "Full EIP-8141 update https://t.co/abc https://t.co/media",
						"entity_set": map[string]any{
							"urls": []any{
								map[string]any{"url": "https://t.co/abc", "expanded_url": "https://eips.ethereum.org/EIPS/eip-8141"},
							},
						},
					},
				},
			},
			"quoted_status_result": map[string]any{"result": quoted},
		}),
	}
	selfReply := gqlTweet("2138304053960679590", "VitalikButerin", "Part 2 of thread", map[string]any{
		"legacy": map[string]any{
			"in_reply_to_status_id_str": "2138304053960679587",
			"in_reply_to_screen_name":   "VitalikButerin",
		},
	})
	replyToOther := gqlTweet("2138304053960679591", "VitalikButerin", "@someone nice", map[string]any{
		"legacy": map[string]any{
			"in_reply_to_status_id_str": "2138304000000000099",
			"in_reply_to_screen_name":   "someone",
		},
	})
	retweet := gqlTweet("2138304053960679592", "ethereum", "RT @VitalikButerin: Full EIP-8141", map[string]any{
		"legacy": map[string]any{
			"retweeted_status_result": map[string]any{"result": quoted},
		},
	})
	secondBody := gqlTimelineBody(t,
		gqlItemEntry(freshNote),
		gqlItemEntry(selfReply),
		gqlItemEntry(replyToOther),
		gqlItemEntry(retweet),
		gqlCursorEntry("Bottom", "NEXT-PAGE-CURSOR"),
	)
	page2Body := gqlTimelineBody(t,
		gqlItemEntry(gqlTweet("2138304000000000100", "ethereum", "Baseline post", nil)),
	)

	s, a := sensor(t, xsensor.Deps{
		List: xsensor.ListConfig{
			ListID:    listID,
			AuthToken: authToken,
			CSRFToken: csrfToken,
		},
	},
		answer{status: http.StatusOK, body: baselineBody},
		answer{status: http.StatusOK, body: secondBody},
		answer{status: http.StatusOK, body: page2Body},
	)
	ctx := testkit.Context(t)

	first, err := s.Posts(ctx, address, []string{"ethereum", "VitalikButerin", "aave"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "baseline rows", len(first.Rows), 0)
	same(t, "baseline cursors", first.Cursors, map[string]string{
		"ethereum":       "2138304000000000100",
		"vitalikbuterin": "2138304000000000120",
		"aave":           "2138304000000000120",
	})
	same(t, "csrf header", a.headers[0].Get("X-Csrf-Token"), csrfToken)
	same(t, "cookie header", a.headers[0].Get("Cookie"), "auth_token="+authToken+"; ct0="+csrfToken)
	if !strings.Contains(a.targets[0], "/i/api/graphql/") || !strings.Contains(a.targets[0], "ListLatestTweetsTimeline") {
		t.Errorf("target = %q", a.targets[0])
	}

	second, err := s.Posts(ctx, address, []string{"ethereum", "VitalikButerin", "aave"}, first.Cursors)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "paginated requests", len(a.targets), 3)
	if !strings.Contains(a.targets[2], url.QueryEscape(`"cursor":"NEXT-PAGE-CURSOR"`)) {
		t.Errorf("page 2 target = %q", a.targets[2])
	}
	same(t, "new rows", len(second.Rows), 2)
	same(t, "first external_id", second.Rows[0]["external_id"], any("2138304053960679587"))
	if text, _ := second.Rows[0]["text"].(string); !strings.Contains(text, "https://eips.ethereum.org/EIPS/eip-8141") || strings.Contains(text, "t.co") {
		t.Errorf("text = %q", text)
	}
	if quotedText, _ := second.Rows[0]["quoted"].(string); !strings.Contains(quotedText, "USA₮ backing live") {
		t.Errorf("quoted = %q", quotedText)
	}
	same(t, "second external_id", second.Rows[1]["external_id"], any("2138304053960679590"))
	if replyCtx, _ := second.Rows[1]["quoted"].(string); !strings.Contains(replyCtx, "replied to") || !strings.Contains(replyCtx, "EIP-8141") {
		t.Errorf("reply context = %q", replyCtx)
	}
	same(t, "updated cursors", second.Cursors, map[string]string{
		"ethereum":       "2138304000000000100",
		"vitalikbuterin": "2138304053960679590",
		"aave":           "2138304000000000120",
	})
	same(t, "failures", len(second.Failures), 0)
}

func TestXListValidationErrors(t *testing.T) {
	for name, cfg := range map[string]xsensor.ListConfig{
		"non-numeric list id": {ListID: "abc", AuthToken: "a", CSRFToken: "b"},
		"missing auth token":  {ListID: "12345", AuthToken: "", CSRFToken: "b"},
		"missing ct0":         {ListID: "12345", AuthToken: "a", CSRFToken: ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := xsensor.New(xsensor.Deps{List: cfg})
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.Posts(testkit.Context(t), address, []string{"ethereum"}, nil)
			if fault.KindOf(err) != "ValueError" {
				t.Fatalf("error = %v (kind %s)", err, fault.KindOf(err))
			}
		})
	}
}

func TestXListAuthAndGraphQLErrorsAreReportedAndRedacted(t *testing.T) {
	const (
		authToken = "FAKE-auth-secret-123"
		csrfToken = "FAKE-ct0-secret-456"
	)

	cases := []struct {
		name      string
		resp      answer
		wantError string
	}{
		{
			name:      "http 401 auth expired",
			resp:      answer{status: http.StatusUnauthorized, body: `{"errors":[{"code":32,"message":"Could not authenticate you auth_token=` + authToken + `"}]}`},
			wantError: "X_LIST_AUTH_EXPIRED",
		},
		{
			name:      "http 429 rate limited",
			resp:      answer{status: http.StatusTooManyRequests, body: `rate limited ct0=` + csrfToken},
			wantError: "X_LIST_RATE_LIMITED",
		},
		{
			name:      "graphql auth code 326",
			resp:      answer{status: http.StatusOK, body: `{"errors":[{"code":326,"message":"Account locked"}]}`},
			wantError: "X_LIST_AUTH_EXPIRED",
		},
		{
			name:      "empty timeline",
			resp:      answer{status: http.StatusOK, body: gqlTimelineBody(t)},
			wantError: "X_LIST_EMPTY",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := sensor(t, xsensor.Deps{
				List: xsensor.ListConfig{ListID: "12345", AuthToken: authToken, CSRFToken: csrfToken},
			}, tc.resp)
			_, err := s.Posts(testkit.Context(t), address, []string{"ethereum"}, nil)
			var runErr *xsensor.RunFailedError
			if !errors.As(err, &runErr) {
				t.Fatalf("error = %v", err)
			}
			same(t, "reason", runErr.Failure["reason"], any(entryerrors.XListFailure))
			same(t, "error", runErr.Failure["error"], any(tc.wantError))
			raw, _ := json.Marshal(runErr.Failure)
			if strings.Contains(runErr.Error(), "FAKE") || strings.Contains(string(raw), "FAKE") {
				t.Fatalf("secret leaked: %v %s", runErr.Error(), string(raw))
			}
		})
	}

	t.Run("cancelled context", func(t *testing.T) {
		s, _ := sensor(t, xsensor.Deps{
			List: xsensor.ListConfig{ListID: "12345", AuthToken: authToken, CSRFToken: csrfToken},
		})
		ctx, cancel := context.WithCancel(testkit.Context(t))
		cancel()
		_, err := s.Posts(ctx, address, []string{"ethereum"}, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
	})
}
