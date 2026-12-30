package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func useTestLimit(t *testing.T, rate string) {
	t.Helper()
	previous := processLimit.Load()
	t.Cleanup(func() { processLimit.Store(previous) })
	if err := ConfigureRateLimit(rate, true); err != nil {
		t.Fatal(err)
	}
}

func TestRateLimitSpacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useTestLimit(t, "3/s")
		start := time.Now()
		var mu sync.Mutex
		var times []time.Duration
		base := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			times = append(times, time.Since(start))
			mu.Unlock()
			// Pacing starts must not serialize the responses.
			time.Sleep(2 * time.Second)
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})}
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() {
				res, err := APIClient(base).Get("https://example.invalid/")
				if err != nil {
					t.Error(err)
					return
				}
				res.Body.Close()
			})
		}
		wg.Wait()
		if len(times) != 5 {
			t.Fatalf("got starts %v", times)
		}
		for i, got := range times {
			if want := time.Duration(i) * 333333334; got != want {
				t.Errorf("start %d at %v, want %v", i, got, want)
			}
		}
		if err := ConfigureRateLimit("", false); err != nil || APIClient(base) != base {
			t.Fatal("unset rate must return original client")
		}
	})
}

type trackedBody struct {
	io.Reader
	closed bool
}

func (b *trackedBody) Close() error { b.closed = true; return nil }

func TestRateLimitCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useTestLimit(t, "1/m")
		client := APIClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})})
		send := func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, "GET", "https://example.invalid", nil)
			if err != nil {
				return err
			}
			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			return resp.Body.Close()
		}
		start := time.Now()
		if err := send(t.Context()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- send(ctx) }()
		synctest.Wait()
		// A second waiter must be cancellable even while the first owns the timer.
		queued, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		body := &trackedBody{Reader: strings.NewReader("upload")}
		req, err := http.NewRequestWithContext(queued, "POST", "https://example.invalid", body)
		if err != nil {
			t.Fatal(err)
		}
		c := APIClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("canceled request reached transport")
			return nil, nil
		})})
		_, err = c.Do(req)
		if !errors.Is(err, context.DeadlineExceeded) || !body.closed || time.Since(start) != time.Second {
			t.Fatalf("queued cancellation: %v, closed %t, elapsed %s", err, body.closed, time.Since(start))
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) || time.Since(start) != time.Second {
			t.Fatalf("timer cancellation: %v after %s", err, time.Since(start))
		}
		if err := send(t.Context()); err != nil || time.Since(start) != time.Minute {
			t.Fatal("canceled waiters consumed a slot")
		}
		time.Sleep(3 * time.Minute)
		for range 2 {
			if err := send(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if time.Since(start) != 5*time.Minute {
			t.Fatal("idle time accrued burst credit")
		}
	})
}
