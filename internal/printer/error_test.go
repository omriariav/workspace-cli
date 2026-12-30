package printer

import (
	"net/http"
	"testing"
	"time"

	"google.golang.org/api/googleapi"
)

func TestRetryAfterSeconds(t *testing.T) {
	now := time.Date(2026, 12, 31, 0, 0, 0, 250000000, time.UTC)
	for _, tc := range []struct {
		header string
		want   int64
	}{
		{now.Add(8 * time.Second).Format(http.TimeFormat), 8},
		{now.Add(-time.Second).Format(http.TimeFormat), -1},
		{"0", 0}, {"-1", -1}, {"", -1}, {"18446744073709551616", -1},
	} {
		err := &googleapi.Error{Code: 429, Header: http.Header{"Retry-After": {tc.header}}}
		out := describeError(err, now)
		got := int64(-1)
		if out.RetryAfterSeconds != nil {
			got = *out.RetryAfterSeconds
		}
		if got != tc.want {
			t.Errorf("Retry-After %q: got %d, want %d (-1 means omitted)", tc.header, got, tc.want)
		}
	}
}
