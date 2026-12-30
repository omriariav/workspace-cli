// Package apierr classifies Google API failures for retry decisions and diagnostics.
package apierr

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"google.golang.org/api/googleapi"
)

const (
	RateLimit     = "rate_limit"
	QuotaExceeded = "quota_exceeded"
)

// LimitType requires every reason on a 403 to agree. Never recommend a
// retry for a mixed denial, even if its first reason is a rate limit.
func LimitType(e *googleapi.Error) string {
	if e.Code == http.StatusTooManyRequests {
		return RateLimit
	}
	if e.Code != http.StatusForbidden {
		return ""
	}
	var kind string
	for _, item := range e.Errors {
		var next string
		switch item.Reason {
		case "rateLimitExceeded", "userRateLimitExceeded":
			next = RateLimit
		case "quotaExceeded", "dailyLimitExceeded", "dailyLimitExceededUnreg", "variableTermExpiredDailyExceeded":
			next = QuotaExceeded
		default:
			return ""
		}
		if kind != "" && kind != next {
			return ""
		}
		kind = next
	}
	return kind
}

// RetryAfter preserves the exact wait for retry loops. Overflow exceeds
// any retry budget, but must not be printed as a shorter server minimum.
func RetryAfter(header string, now time.Time) (time.Duration, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseUint(header, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		if seconds > math.MaxInt64/uint64(time.Second) {
			return math.MaxInt64, false
		}
		return time.Duration(seconds) * time.Second, true
	}
	when, err := http.ParseTime(header)
	if err != nil {
		return 0, false
	}
	delay := when.Sub(now)
	return delay, delay >= 0 && delay != math.MaxInt64
}
