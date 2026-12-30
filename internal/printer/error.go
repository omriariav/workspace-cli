package printer

import (
	"errors"
	"math"
	"time"

	"github.com/omriariav/workspace-cli/internal/apierr"
	"google.golang.org/api/googleapi"
)

type errorOutput struct {
	Error             string `json:"error" yaml:"error"`
	ErrorType         string `json:"error_type,omitempty" yaml:"error_type,omitempty"`
	RetryAfterSeconds *int64 `json:"retry_after_seconds,omitempty" yaml:"retry_after_seconds,omitempty"`
}

func describeError(err error, now time.Time) errorOutput {
	out := errorOutput{Error: err.Error()}
	var api *googleapi.Error
	if !errors.As(err, &api) {
		return out
	}
	out.ErrorType = apierr.LimitType(api)
	if out.ErrorType != "" || (api.Code >= 500 && api.Code < 600) {
		if delay, ok := apierr.RetryAfter(api.Header.Get("Retry-After"), now); ok {
			seconds := int64(math.Ceil(delay.Seconds()))
			out.RetryAfterSeconds = &seconds
		}
	}
	return out
}
