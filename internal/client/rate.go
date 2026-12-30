package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Commands can create multiple factories, including from background contexts.
// Publish one schedule before dispatch, without changing any global HTTP client.
var processLimit atomic.Pointer[rateLimit]

type rateLimit struct {
	interval time.Duration
	turn     chan struct{}
	next     time.Time // protected by turn
}

// ConfigureRateLimit runs once before the command starts any API requests.
// An explicitly empty flag is invalid, whereas an omitted flag disables pacing.
func ConfigureRateLimit(value string, set bool) error {
	if !set {
		processLimit.Store(nil)
		return nil
	}
	number, unit, _ := strings.Cut(value, "/")
	period := map[string]time.Duration{"s": time.Second, "m": time.Minute}[unit]
	n, err := strconv.ParseUint(number, 10, 64)
	if err != nil || n == 0 || n > uint64(period) {
		return errors.New("--rate-limit requires a positive whole number of requests per second or minute (e.g. 5/s or 30/m)")
	}
	// Round up to whole nanoseconds so even fractional intervals stay under the cap.
	interval := (period + time.Duration(n) - 1) / time.Duration(n)
	processLimit.Store(&rateLimit{interval: interval, turn: make(chan struct{}, 1)})
	return nil
}

// Only the next request runs a timer. Queued callers can cancel without
// reserving a future slot. On success the caller owns the turn until release.
func (l *rateLimit) acquire(ctx context.Context) error {
	select {
	case l.turn <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if delay := time.Until(l.next); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		l.release(false)
		return err
	}
	return nil
}

func (l *rateLimit) release(sent bool) {
	if sent {
		l.next = time.Now().Add(l.interval)
	}
	<-l.turn
}

type limitedTransport struct {
	limit  *rateLimit
	base   http.RoundTripper
	signed bool
}

func (t *limitedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.limit.acquire(req.Context()); err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	if !t.signed {
		t.limit.release(true)
		return t.base.RoundTrip(req)
	}

	// Queue before the SDK selects a token, but start the interval only
	// after authentication, when the request headers go out. A slow refresh
	// cannot bunch requests together, and responses can still overlap.
	// Trace hooks may run more than once or after RoundTrip returns.
	var once sync.Once
	release := func(sent bool) { once.Do(func() { t.limit.release(sent) }) }
	// A token source can outlive the request that triggered its refresh.
	stop := context.AfterFunc(req.Context(), func() { release(false) })
	defer stop()
	trace := &httptrace.ClientTrace{WroteHeaders: func() { release(true) }}
	resp, err := t.base.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	// Free the turn on auth failure. Count a response even if the transport
	// did not report a header write.
	release(resp != nil)
	return resp, err
}

// APIClient applies the process limit only to API traffic. Never install
// this transport on token exchange, update checks or external downloads.
func APIClient(base *http.Client) *http.Client {
	limit := processLimit.Load()
	if limit == nil {
		return base
	}
	c := *base
	rt := c.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	c.Transport = &limitedTransport{limit: limit, base: rt}
	return &c
}
