package agent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestRetryAfterDelaysTheNextRequest(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		status       int
		body         string
		want         time.Duration
	}{
		{"seconds", "7", 429, "rate limited", 7 * time.Second},
		{"overloaded", "3", 503, "busy", 3 * time.Second},
		{"absent", "", 429, "rate limited", 0},
		{"longer than one request may wait", "3600", 429, "rate limited", 0},
		{"overflowing", "9223372036854775807", 429, "rate limited", 0},
		{"garbage", "soon", 429, "rate limited", 0},
		{"quota is not a rate limit", "7", 429, "insufficient_quota", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rt := quotaAwareTransport{retryAfter: &retryAfterGate{}, base: roundTripperFunc(func(*http.Request) (*http.Response, error) {
					h := http.Header{}
					h.Set("Retry-After", tc.header)
					return &http.Response{StatusCode: tc.status, Header: h, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				})}
				send := func(ctx context.Context) error {
					req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://model.test", strings.NewReader("{}"))
					resp, err := rt.RoundTrip(req)
					if err == nil {
						resp.Body.Close()
					}
					return err
				}
				if err := send(t.Context()); err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				if err := send(t.Context()); err != nil {
					t.Fatal(err)
				}
				if got := time.Since(start); got != tc.want {
					t.Fatalf("waited %v, want %v", got, tc.want)
				}
				if tc.want > 0 {
					ctx, cancel := context.WithCancel(t.Context())
					cancel()
					if err := send(ctx); !errors.Is(err, context.Canceled) {
						t.Fatalf("canceled wait: %v", err)
					}
				}
			})
		})
	}
}
