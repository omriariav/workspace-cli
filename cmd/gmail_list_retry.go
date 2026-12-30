package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"time"

	"github.com/omriariav/workspace-cli/internal/apierr"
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
	return apierr.LimitType(e) == apierr.RateLimit || (e.Code >= 500 && e.Code < 600)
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
		after, _ := apierr.RetryAfter(apiErr.Header.Get("Retry-After"), time.Now())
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
