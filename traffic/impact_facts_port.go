package traffic

import (
	"slices"
	"strings"

	"regexp"
)

// This file backports three impact-fact helpers that the ported API-protocol
// verifiers (agent/probe_jwt.go) depend on. Upstream defines them in
// traffic/impact_facts.go (commit cdd12782, lines 211, 273, 364), a file this
// fork never had. We lift ONLY the three functions probe_jwt.go references, plus
// the single regex they need (volatileWordRe), rather than porting the whole
// impact_facts.go wholesale: that file also defines PlainAnswer, SameAnswer,
// DelaySplit, MarkupEcho and many other symbols whose names would collide with
// existing fork code. Every dependency used below already exists in the fork:
// accessJWTs (access_replay.go), accessDeniedRe/accessPasswordInputRe
// (access_replay.go), and ProbePage.{Status,Location,Unusable,words}
// (probe_compare.go). The bodies are verbatim from upstream cdd12782.

// volatileWordRe matches words that look like a time or a token — verbatim from
// upstream traffic/impact_facts.go:253. Missing from this fork before the port.
var volatileWordRe = regexp.MustCompile(`\d{1,2}:\d{2}|\d{8,}|[0-9a-fA-F]{12,}|[A-Za-z0-9+_-]{24,}`)

// RequestJWTs returns the JSON Web Tokens that a request sends.
// Verbatim from upstream traffic/impact_facts.go:211.
func RequestJWTs(x AccessExchange) []string {
	split := strings.NewReplacer("/", " ", "?", " ", "{", " ", "}", " ", "[", " ", "]", " ", "\r", " ", "\n", " ")
	tokens := accessJWTs(split.Replace(x.URL))
	for _, h := range x.Headers {
		tokens = append(tokens, accessJWTs(h.Value)...)
	}
	tokens = append(tokens, accessJWTs(split.Replace(string(x.Body)))...)
	slices.Sort(tokens)
	return slices.Compact(tokens)
}

// AlikePages reports whether two pages show the same, with two words in a
// hundred of tolerance and without the words that look like a time or a token.
// known is false when a page was too large to compare.
// Verbatim from upstream traffic/impact_facts.go:273.
func AlikePages(a, b ProbePage) (alike, known bool) {
	if a.Unusable || b.Unusable {
		return false, false
	}
	if a.Status != b.Status || a.Location != b.Location {
		return false, true
	}
	left := max(len(a.words), len(b.words)) / 50
	within := func(x, y ProbePage) bool {
		for w := range x.words {
			if !y.words[w] && !volatileWordRe.MatchString(w) {
				if left--; left < 0 {
					return false
				}
			}
		}
		return true
	}
	return within(a, b) && within(b, a), true
}

// DeniesAccess reports whether a body asks for a login or refuses access.
// Verbatim from upstream traffic/impact_facts.go:364.
func DeniesAccess(body []byte) bool {
	return accessDeniedRe.Match(body) || accessPasswordInputRe.Match(body)
}
