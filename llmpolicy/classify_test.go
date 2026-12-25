package llmpolicy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		err  string
		want Class
	}{
		{`openai: status 401: {"error":{"message":"User not found.","code":401}}`, ClassAuth},
		{`anthropic: status 403: {"type":"error","error":{"type":"permission_error"}}`, ClassAuth},
		{`openai: status 400: {"error":{"message":"API key not valid. Please pass a valid API key."}}`, ClassAuth},
		{`anthropic: invalid x-api-key`, ClassAuth},
		{`openai: status 403: {"error":{"message":"The chosen model requires moderation and your input was flagged"}}`, ClassContentRefusal},
		{`openai: status 403: <!DOCTYPE html><title>Attention Required! | Cloudflare</title>`, ClassUnknown},
		{`openai: status 402: {"error":{"message":"Insufficient credits"}}`, ClassQuota},
		{`openai: status 429: {"error":{"code":"insufficient_quota"}}`, ClassQuota},
		{`openai: status 429: {"error":{"message":"Rate limit reached for requests per minute"}}`, ClassRateLimit},
		{`openai: rate limit exceeded`, ClassRateLimit},
		{`openai: status 404: {"error":{"message":"The model 'gpt-x' does not exist"}}`, ClassModelNotFound},
		{`openai: status 404: {"error":{"message":"No endpoints found for z-ai/glm-9."}}`, ClassModelNotFound},
		{`anthropic: status 404: {"error":{"type":"not_found_error","message":"model: claude-x"}}`, ClassModelNotFound},
		{`openai: status 400: {"error":{"message":"z-ai/nope is not a valid model ID"}}`, ClassModelNotFound},
		{`openai: status 404: 404 page not found`, ClassUnknown},
		{`openai: status 400: {"error":{"code":"context_length_exceeded"}}`, ClassContextOverflow},
		{`anthropic: status 413: request_too_large`, ClassContextOverflow},
		{`openai: status 400: {"error":{"code":"cyber_policy"}}`, ClassContentRefusal},
		{`openai: status 400: {"error":{"message":"unknown parameter safety_identifier"}}`, ClassInvalidRequest},
		{`openai: status 503: invalid api key cache unavailable`, ClassTransient},
		{`openai: status 408: slow`, ClassTransient},
		{`anthropic: overloaded_error`, ClassTransient},
		{`read tcp 10.0.0.1:443: connection reset by peer`, ClassTransient},
		{`request took too long`, ClassUnknown},
		{`something odd`, ClassUnknown},
		// Model output quoted by a decode error is not the provider's verdict.
		{`openai: decode response: invalid character (body: {"text":"the app says invalid api key"})`, ClassUnknown},
	} {
		if got := Classify(errors.New(tc.err)); got != tc.want {
			t.Errorf("Classify(%q) = %q, want %q", tc.err, got, tc.want)
		}
	}
	for err, want := range map[error]Class{
		nil:                                      ClassNone,
		fmt.Errorf("x: %w", context.Canceled):    ClassCanceled,
		fmt.Errorf("x: %w", io.ErrUnexpectedEOF): ClassTransient,
		context.DeadlineExceeded:                 ClassTransient,
	} {
		if got := Classify(err); got != want {
			t.Errorf("Classify(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestClassUnmetered(t *testing.T) {
	for c, want := range map[Class]bool{
		ClassAuth: true, ClassQuota: true, ClassModelNotFound: true,
		ClassNone: false, ClassRateLimit: false, ClassTransient: false, ClassContextOverflow: false,
		ClassContentRefusal: false, ClassInvalidRequest: false, ClassCanceled: false, ClassUnknown: false,
	} {
		if c.Unmetered(0) != want {
			t.Errorf("%q.Unmetered(0) = %v, want %v", c, !want, want)
		}
		if c.Unmetered(1) {
			t.Errorf("%q with tokens must be metered", c)
		}
	}
}
