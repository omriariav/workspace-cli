package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
	"google.golang.org/api/googleapi"
)

// One budget covers all ID pages and thread lookups in a single listing.
const (
	maxGmailListRetries = 12
	maxGmailListWait    = 3 * time.Minute
)

type gmailListReads struct {
	progress io.Writer
	retries  int
	waited   time.Duration
	ctx      context.Context
	wait     func(context.Context, time.Duration) error
}

func newGmailListReads(ctx context.Context, wait func(context.Context, time.Duration) error) *gmailListReads {
	r := &gmailListReads{ctx: ctx, wait: wait}
	// Redirected JSON/YAML stderr must remain one parseable error document.
	if !quiet && (GetFormat() == "text" || term.IsTerminal(int(os.Stderr.Fd()))) {
		r.progress = os.Stderr
	}
	return r
}

func waitForGmailRead(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func retryGmailListError(e *googleapi.Error) bool {
	switch e.Code {
	case http.StatusTooManyRequests:
		return true
	case http.StatusForbidden:
		// Never retry a mixed response containing a permanent denial.
		for _, item := range e.Errors {
			if item.Reason != "rateLimitExceeded" && item.Reason != "userRateLimitExceeded" {
				return false
			}
		}
		return len(e.Errors) > 0
	}
	return e.Code >= 500 && e.Code < 600
}

func gmailRetryAfter(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}
	if seconds, err := strconv.ParseUint(header, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		if seconds > math.MaxInt64/uint64(time.Second) {
			return math.MaxInt64
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(header); err == nil {
		return when.Sub(now)
	}
	return 0
}

func (r *gmailListReads) exhausted() bool {
	return r.retries >= maxGmailListRetries || r.waited >= maxGmailListWait
}

// Retry the same SDK read, preserving page tokens and request options.
// A successful read resets the backoff, but does not replenish the budget.
func gmailListRead[T any](r *gmailListReads, do func(...googleapi.CallOption) (*T, error)) (*T, error) {
	for attempt := 0; ; attempt++ {
		if err := r.ctx.Err(); err != nil {
			return nil, err
		}
		result, err := do()
		var apiErr *googleapi.Error
		if !errors.As(err, &apiErr) || !retryGmailListError(apiErr) {
			return result, err
		}
		remaining := maxGmailListWait - r.waited
		after := gmailRetryAfter(apiErr.Header.Get("Retry-After"), time.Now())
		if r.exhausted() || after > remaining {
			return nil, err
		}
		backoff := min((time.Second<<attempt)+rand.N(time.Second), 64*time.Second, remaining)
		delay := max(backoff, after)
		if r.progress != nil {
			fmt.Fprintf(r.progress, "Gmail read failed (HTTP %d). Waiting %s before retrying.\n", apiErr.Code, delay.Round(time.Millisecond))
		}
		r.retries++
		r.waited += delay
		if err := r.wait(r.ctx, delay); err != nil {
			return nil, err
		}
	}
}
