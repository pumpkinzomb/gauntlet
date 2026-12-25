package llmpolicy

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
)

// Class is the kind of failure an LLM call ended with. Retry, failover, breaker
// and metering decisions all start from it, so they cannot disagree about what
// one error means. The values are stored in llm_usage.error_class.
type Class string

const (
	ClassNone            Class = ""
	ClassRateLimit       Class = "rate_limit"
	ClassTransient       Class = "transient" // 408, 5xx, overload, network
	ClassQuota           Class = "quota_exhausted"
	ClassAuth            Class = "auth"
	ClassModelNotFound   Class = "model_not_found"
	ClassContextOverflow Class = "context_overflow"
	ClassContentRefusal  Class = "content_refusal"
	ClassInvalidRequest  Class = "invalid_request"
	ClassCanceled        Class = "canceled"
	ClassUnknown         Class = "unknown"
)

// FailFast reports a class only an operator can clear: the same profile keeps
// answering the same way until its key, balance or model name changes.
func (c Class) FailFast() bool {
	return c == ClassAuth || c == ClassQuota || c == ClassModelNotFound
}

// Unmetered reports whether a failed call stays out of the run budget. The
// provider refused it before doing any work, so it is neither a turn nor a
// sample of what a worker costs. A call that reported tokens is always metered.
// db.unmeteredCallSQL applies the same rule when a ledger is restored.
func (c Class) Unmetered(tokens int) bool { return c.FailFast() && tokens == 0 }

// Classify is the single decision point for provider errors. Norma flattens
// them to text ("openai: status 401: <body>"), so an explicit HTTP status
// decides first and the body only refines it. Text that fits no rule is
// ClassUnknown: callers keep their previous behavior for it and log it.
func Classify(err error) Class {
	if err == nil {
		return ClassNone
	}
	if errors.Is(err, context.Canceled) {
		return ClassCanceled
	}
	raw := err.Error()
	if IsQuotaExhaustedMessage(raw) {
		return ClassQuota
	}
	msg := strings.ToLower(raw)
	switch code := HTTPStatus(raw); {
	case code == http.StatusUnauthorized:
		return ClassAuth
	case code == http.StatusForbidden:
		switch {
		case refusalRE.MatchString(msg):
			return ClassContentRefusal
		case edgeBlockRE.MatchString(msg):
			return ClassUnknown // a WAF or proxy page says nothing about the key
		}
		return ClassAuth
	case code == http.StatusNotFound:
		if modelNotFoundRE.MatchString(msg) {
			return ClassModelNotFound
		}
		return ClassUnknown // most often a wrong base URL
	case code == http.StatusTooManyRequests:
		return ClassRateLimit
	case code == http.StatusRequestTimeout, code >= 500:
		return ClassTransient
	case code == http.StatusRequestEntityTooLarge:
		return ClassContextOverflow
	case code == http.StatusBadRequest, code == http.StatusUnprocessableEntity:
		if c := classifyText(msg); c != ClassUnknown {
			return c
		}
		return ClassInvalidRequest
	case code != 0:
		return ClassUnknown
	}
	// Without a status, a decode error quotes the response body, which can be
	// model output about someone else's API keys. Judge only the part before it.
	if i := strings.Index(msg, "(body:"); i >= 0 {
		msg = msg[:i]
	}
	if c := classifyText(msg); c != ClassUnknown {
		return c
	}
	var netErr net.Error
	switch {
	case rateLimitRE.MatchString(msg):
		return ClassRateLimit
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, io.EOF),
		errors.Is(err, io.ErrUnexpectedEOF), errors.As(err, &netErr), transientRE.MatchString(msg):
		return ClassTransient
	}
	return ClassUnknown
}

// classifyText recognizes the deterministic classes by the provider's own error
// codes and fixed phrases.
func classifyText(msg string) Class {
	switch {
	case refusalRE.MatchString(msg):
		return ClassContentRefusal
	case overflowRE.MatchString(msg):
		return ClassContextOverflow
	case authRE.MatchString(msg):
		return ClassAuth
	case modelNotFoundRE.MatchString(msg):
		return ClassModelNotFound
	}
	return ClassUnknown
}

var (
	// Codes, not loose words: OpenAI's safety_identifier and Gemini's
	// safety_settings also appear in malformed-request errors.
	refusalRE = regexp.MustCompile(`cyber_policy|content_policy_violation|invalid_prompt|content_filter|requires moderation|flagged for `)

	overflowRE = regexp.MustCompile(`(?:prompt|input|request) is too long|context[ _](?:length|window)|maximum context`)

	authRE = regexp.MustCompile(`authentication_error|invalid_api_key|(?:invalid|incorrect) (?:x-)?api[- ]key|api key not valid|no auth credentials found`)

	modelNotFoundRE = regexp.MustCompile(`model_not_found|no endpoints found|not a valid model id|"message"\s*:\s*"model: |\bmodel\b[^.{}\n]{0,120}\b(?:not found|does not exist|has been decommissioned)`)

	edgeBlockRE = regexp.MustCompile(`<!doctype|<html|cloudflare|captcha`)

	rateLimitRE = regexp.MustCompile(`rate[ _-]?limit|too many requests`)

	transientRE = regexp.MustCompile(`overloaded|time[d]?[ -]?out|connection (?:reset|refused|closed)|broken pipe|no such host|unexpected eof|network error|bad gateway|service unavailable|internal server error|server_error`)
)
