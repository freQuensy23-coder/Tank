package queue

import "time"

const (
	timeoutScale       = 15
	decisionRetryFirst = 15 * time.Second
	decisionRetryLimit = 900 * time.Second
	generalRetryLimit  = 60 * time.Second
	agentMessageExpiry = 24 * time.Hour
)

func RetryDelay(kind Kind, attempt int) time.Duration {
	if kind == FilterItem || kind == RouteItem {
		return doubled(decisionRetryFirst, attempt-1, decisionRetryLimit)
	}
	return doubled(time.Second, attempt, generalRetryLimit)
}

func doubled(delay time.Duration, times int, limit time.Duration) time.Duration {
	for ; times > 0 && delay < limit; times-- {
		delay *= 2
	}
	return min(delay, limit)
}

func DefaultExpiry(kind Kind) (time.Duration, bool) {
	switch kind {
	case FilterItem, RouteItem, ReactionCapture:
		return 6 * time.Hour, true
	case AgentMessage:
		return agentMessageExpiry, true
	case Deliver:
		return 24 * time.Hour, true
	case RunMarketTruth:
		return 30 * time.Minute, true
	case EvalConditions:
		return 5 * time.Minute, true
	case ScoutReview:
		return 7 * 24 * time.Hour, true
	}
	return 0, false
}

func HandlerTimeout(kind Kind) time.Duration {
	switch kind {
	case FilterItem, AgentMessage, EscalateTokens, Deliver, TelegramAnswer:
		return timeoutScale * 10 * time.Second
	case RouteItem, EvalConditions:
		return timeoutScale * 20 * time.Second
	case RunMarketTruth, MilestoneCheck:
		return timeoutScale * 90 * time.Second
	case ReactionCapture:
		return timeoutScale * 120 * time.Second
	case ScoutReview:
		return timeoutScale * 300 * time.Second
	}
	return 0
}

func Admitted(kind Kind) bool { return kind == AgentMessage || kind == ScoutReview }
