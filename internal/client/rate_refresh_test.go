package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/api/gmail/v1"
)

type testTokenSource func() (*oauth2.Token, error)

func (f testTokenSource) Token() (*oauth2.Token, error) { return f() }

func rateListCall(t *testing.T, ts oauth2.TokenSource, handler http.HandlerFunc) func(context.Context) error {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	svc, err := newService(t.Context(), ts, gmail.NewService)
	if err != nil {
		t.Fatal(err)
	}
	svc.BasePath = server.URL + "/"
	return func(ctx context.Context) error {
		_, err := svc.Users.Threads.List("me").Context(ctx).Do()
		return err
	}
}

func TestRateLimitSlowToken(t *testing.T) {
	useTestLimit(t, "10/s")
	// Both callers would clear a pre-auth limiter during this single fetch.
	ts := testTokenSource(func() (*oauth2.Token, error) {
		time.Sleep(250 * time.Millisecond)
		return &oauth2.Token{AccessToken: "test-only"}, nil
	})
	arrivals := make(chan time.Time, 2)
	var count atomic.Int32
	both := make(chan struct{})
	list := rateListCall(t, ts, func(w http.ResponseWriter, r *http.Request) {
		arrivals <- time.Now()
		if count.Add(1) == 2 {
			close(both)
		}
		// The first response must not hold up the next request.
		select {
		case <-both:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, "{}")
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- list(ctx) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	first, second := <-arrivals, <-arrivals
	// Allow some loopback scheduling jitter on the first connection.
	if gap := second.Sub(first); gap < 75*time.Millisecond {
		t.Fatalf("mock API received parallel calls only %v apart at 10/s", gap)
	}
}

func TestRateLimitExpiresInQueue(t *testing.T) {
	useTestLimit(t, "10/s")
	var calls atomic.Int32
	ts := testTokenSource(func() (*oauth2.Token, error) {
		if calls.Add(1) == 1 {
			return &oauth2.Token{AccessToken: "short", Expiry: time.Now().Add(50 * time.Millisecond)}, nil
		}
		return &oauth2.Token{AccessToken: "fresh"}, nil
	})
	var requests atomic.Int32
	list := rateListCall(t, ts, func(w http.ResponseWriter, r *http.Request) {
		want := "Bearer short"
		if requests.Add(1) == 2 {
			want = "Bearer fresh"
		}
		if r.Header.Get("Authorization") != want {
			t.Error("wrong token after waiting for a turn")
		}
		io.WriteString(w, "{}")
	})
	for range 2 {
		if err := list(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRateLimitTokenFailure(t *testing.T) {
	for _, failure := range []error{errors.New("refresh failed"), context.Canceled} {
		t.Run(failure.Error(), func(t *testing.T) {
			useTestLimit(t, "1/m")
			var calls atomic.Int32
			ts := testTokenSource(func() (*oauth2.Token, error) {
				if calls.Add(1) == 1 {
					return nil, failure
				}
				return &oauth2.Token{AccessToken: "fresh"}, nil
			})
			list := rateListCall(t, ts, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fresh" {
					t.Error("unexpected request after failed refresh")
				}
				io.WriteString(w, "{}")
			})
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := list(ctx); !errors.Is(err, failure) {
				t.Fatalf("expected refresh failure, got %v", err)
			}
			if err := list(ctx); err != nil {
				t.Fatalf("failed refresh blocked the next request: %v", err)
			}
		})
	}
}

func TestRateLimitCancelDuringRefresh(t *testing.T) {
	useTestLimit(t, "1/m")
	started, unblock := make(chan struct{}), make(chan struct{})
	blocked := rateListCall(t, testTokenSource(func() (*oauth2.Token, error) {
		close(started)
		<-unblock // TokenSource.Token has no per-request context.
		return nil, context.Canceled
	}), func(http.ResponseWriter, *http.Request) {
		t.Error("canceled refresh reached the API")
	})
	other := rateListCall(t, oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test-only"}),
		func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "{}") })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- blocked(ctx) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("request returned before fetching a token: %v", err)
	case <-time.After(2 * time.Second):
		close(unblock)
		t.Fatal("token fetch never started")
	}
	cancel()
	// A different client must be able to send while the source unwinds.
	next, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	err := other(next)
	close(unblock)
	if err != nil {
		t.Errorf("canceled refresh held the process limit: %v", err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("expected cancellation, got %v", err)
	}
}
