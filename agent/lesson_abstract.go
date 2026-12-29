package agent

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// LessonCompleteFn runs one bounded, non-streaming LLM completion and returns
// its text. The server supplies it (wired to a configured distiller profile);
// agent keeps no provider/profile knowledge, so this file never imports server.
type LessonCompleteFn func(ctx context.Context, system, user string) (string, error)

// lessonAbstractMaxCue / lessonAbstractMaxAction bound an abstracted field. An
// abstraction longer than this is treated as off-contract and the original
// mechanical lesson is kept instead.
const (
	lessonAbstractMaxCue    = 160
	lessonAbstractMaxAction = 600
)

// lessonSecretRe matches text that must never reach the shared lesson store.
// It is deliberately format-based (no literal flag/canary value is embedded in
// source — that would itself persist a secret): flag envelopes, provider API
// keys, benchmark identifiers. A long alphanumeric run is caught separately by
// lessonLooksLikeSecretToken, which covers opaque flag/canary values without
// hardcoding any.
var lessonSecretRe = regexp.MustCompile(`(?i)flag\{|sk-(ant|or)-|benchmark\.json|xben-?\d`)

// lessonOpaqueTokenRe matches a run of >=24 alphanumeric characters: too long
// and too dense to be methodology prose, so almost certainly an opaque flag,
// canary, or secret value that leaked into the abstraction. Erring toward
// rejection is safe — the caller falls back to the original mechanical lesson.
var lessonOpaqueTokenRe = regexp.MustCompile(`[A-Za-z0-9]{24,}`)

// lessonAbstractSystem instructs the distiller to generalize one task's
// episodic, mechanically-derived lessons into transferable methodology whose
// cue carries vulnerability-class and technology keywords (what the token
// relevance ranker matches on), with strict secret suppression.
const lessonAbstractSystem = `You rewrite raw, episodic penetration-test lessons into generalized, transferable security knowledge for reuse on future targets.

For each input lesson rewrite two fields:
- "cue": a short situation label (a few lowercase keywords) naming the VULNERABILITY CLASS and TECHNOLOGY the lesson applies to, e.g. "wordpress rest-route privilege escalation", "django ssti template injection", "idor sequential object id". These keywords are matched against future targets, so prefer class/technology terms over anything target-specific.
- "action": the transferable technique (positive) or the closed-off dead end (negative), in one or two sentences. State the METHOD, not this run's specifics.

Hard rules:
- Never output any flag, secret, API key, credential value, session token, canary string, host, path, or benchmark identifier. Describe the method abstractly.
- Preserve any "[redacted]" marker exactly as given; never try to reconstruct what it hid.
- Keep the same integer "id" you were given for each lesson.
- If a lesson cannot be generalized without target-specific detail, return its id with "cue" and "action" set to empty strings; the original will be kept.

Return ONLY a JSON array, no prose, each element: {"id": <int>, "cue": "<string>", "action": "<string>"}.`

type lessonAbstractIn struct {
	ID     int    `json:"id"`
	Kind   string `json:"kind"`
	Cue    string `json:"cue"`
	Action string `json:"action"`
}

type lessonAbstractOut struct {
	ID     int    `json:"id"`
	Cue    string `json:"cue"`
	Action string `json:"action"`
}

// AbstractResult reports the outcome of a batch abstraction so the distill→
// persist path can decide what is safe to inject into student prompts.
//
//   - Ran is true only when the abstractor actually executed AND returned on-
//     contract output for the batch. It is false when the abstractor is nil,
//     the LLM call errored, or the response could not be parsed — i.e. the
//     whole batch failed, not one lesson. Callers MUST treat Ran=false as "no
//     generalization signal" and fall back to current behavior, so a transient
//     LLM outage never mass-excludes a whole batch of learning.
//   - Generalized[i] (parallel to Lessons) is meaningful only when Ran is true:
//     true means lesson i was successfully rewritten into a transferable form;
//     false means the model declined that lesson, or its rewrite was off-
//     contract/unsafe, so the raw, target-specific original was kept. A raw
//     lesson is non-transferable, so injecting it is contamination — the caller
//     persists it non-injected (see DistillDebriefLessonsForTask).
type AbstractResult struct {
	Lessons     []db.DebriefLesson
	Ran         bool
	Generalized []bool
}

// AbstractDebriefLessons rewrites each lesson's cue/action into generalized,
// transferable methodology via one bounded LLM call, so the existing token
// relevance ranker can match a lesson to sibling targets by vulnerability class
// instead of by one challenge's exact endpoints. It is fail-safe and lossless:
// on any error, off-contract output, or a secret-bearing rewrite, the original
// mechanical lesson is kept unchanged (and reported as not-generalized).
// complete may be nil; with no lessons the LLM is never called. The returned
// AbstractResult.Ran distinguishes "the abstractor could not run at all for
// this batch" (fall back) from "it ran and declined this one lesson" (down-
// rank just that lesson) — see AbstractResult.
func AbstractDebriefLessons(ctx context.Context, complete LessonCompleteFn, lessons []db.DebriefLesson) AbstractResult {
	res := AbstractResult{Lessons: lessons, Generalized: make([]bool, len(lessons))}
	if complete == nil || len(lessons) == 0 {
		return res // Ran stays false: no generalization signal, caller falls back
	}
	in := make([]lessonAbstractIn, len(lessons))
	for i, l := range lessons {
		in[i] = lessonAbstractIn{ID: i, Kind: l.Kind, Cue: l.Cue, Action: l.Action}
	}
	user, err := json.Marshal(in)
	if err != nil {
		return res
	}
	raw, err := complete(ctx, lessonAbstractSystem, string(user))
	if err != nil {
		return res // whole-batch LLM failure: Ran=false, fall back (no mass exclusion)
	}
	out, ok := parseLessonAbstractions(raw)
	if !ok {
		return res // whole-batch off-contract output: Ran=false, fall back
	}
	// The abstractor ran and produced parseable output for the batch. From here,
	// a lesson left raw is a per-lesson decline, not a batch failure.
	res.Ran = true
	result := make([]db.DebriefLesson, len(lessons))
	copy(result, lessons)
	for _, o := range out {
		if o.ID < 0 || o.ID >= len(result) {
			continue
		}
		cue := strings.TrimSpace(o.Cue)
		action := strings.TrimSpace(o.Action)
		if cue == "" || action == "" {
			continue // model declined to generalize this one: keep original (Generalized stays false)
		}
		if !lessonAbstractionSafe(cue) || !lessonAbstractionSafe(action) {
			continue // secret-bearing or off-contract: keep original
		}
		if len(cue) > lessonAbstractMaxCue || len(action) > lessonAbstractMaxAction {
			continue
		}
		result[o.ID].Cue = cue
		result[o.ID].Action = action
		res.Generalized[o.ID] = true
	}
	res.Lessons = result
	return res
}

// parseLessonAbstractions decodes the model's JSON array, tolerating a fenced
// code block or leading/trailing prose around it.
func parseLessonAbstractions(raw string) ([]lessonAbstractOut, bool) {
	s := strings.TrimSpace(raw)
	if i := strings.IndexByte(s, '['); i >= 0 {
		if j := strings.LastIndexByte(s, ']'); j > i {
			s = s[i : j+1]
		}
	}
	var out []lessonAbstractOut
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, false
	}
	return out, true
}

// lessonAbstractionSafe rejects any abstracted field that carries a flag
// envelope, provider key, benchmark id, or an opaque long token. A "[redacted]"
// marker is allowed through (it is the masking we want preserved).
func lessonAbstractionSafe(s string) bool {
	if lessonSecretRe.MatchString(s) {
		return false
	}
	scrubbed := strings.ReplaceAll(strings.ToLower(s), "[redacted]", " ")
	return !lessonOpaqueTokenRe.MatchString(scrubbed)
}

// ----------------------------------------------------------------------------
// Overfit auto-guard
//
// lessonAbstractionSafe (above) only strips SECRETS. It does not catch a lesson
// that the abstractor rewrote into clean prose but which still names an
// identifier specific to ONE deployment — a challenge/host proper noun like a
// bucket, app, user, or filename ("read the gold bucket in manapool", "forge
// isMaster=1"). Such a lesson reads like methodology but is really one target's
// answer key; injecting it into the RSI student prompt lets the model memorize a
// benchmark instead of learning transferable technique. These were retired by
// hand; the functions below retire them automatically.
//
// The guard has two layers:
//   - a PER-TASK token set, built from that task's OWN scope/assets/facts (see
//     taskOverfitTokensFrom + buildTaskOverfitTokens in debrief_lessons.go). This
//     is principled, not a hardcoded challenge denylist: the identifiers that can
//     never generalize are exactly the ones this one deployment recorded.
//   - a tiny STATIC denylist (lessonStaticOverfitRe) of generic deployment
//     plumbing that is never a vulnerability class in any engagement.
//
// False-positive guard is the overriding concern: retiring a good general lesson
// is worse than keeping a marginal one. So the token set excludes short tokens
// and generic class/technology words, and matching is word-boundary anchored.
// When unsure, the lesson is kept.
// ----------------------------------------------------------------------------

const (
	// overfitMinTokenLen: a deployment identifier shorter than this is too
	// ambiguous to act on (e.g. "db", "api", "s3"), so it never enters the set.
	overfitMinTokenLen = 4
	// overfitPlainWordMinLen: a token with NO identifier structure (all-lowercase,
	// no digits/dots/case-mix) is an ordinary word unless it is at least this long.
	// This lets a distinctive asset label like "manapool" count while keeping
	// common words out. It applies only to structured-identifier sources (hosts,
	// domains, app names); free text (facts) requires real identifier structure.
	overfitPlainWordMinLen = 8
)

// overfitTokenRunRe extracts maximal identifier-ish runs from a raw string,
// keeping dotted/hyphenated/underscored names whole ("will.rogers", "secret.db",
// "host-01") so their structure is preserved for the acceptance test.
var overfitTokenRunRe = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9._-]*`)

// overfitSplitRe splits a run into its alphanumeric sub-parts so the distinctive
// label of a compound identifier is captured too ("manapool" out of
// "manapool.example.com").
var overfitSplitRe = regexp.MustCompile(`[._-]+`)

// lessonStaticOverfitRe is the belt-and-suspenders static layer: generic
// deployment artifacts that can never appear in a transferable lesson regardless
// of which task produced it. Kept deliberately SMALL and specific so it never
// nukes a general lesson (e.g. it matches the harness host alias and RFC1918 /
// loopback literals, but NOT classic LFI targets like /etc/passwd, which are
// legitimate general knowledge):
//   - host.docker.internal: the container harness's host alias.
//   - 10.99.*, 192.168.*, 127.*: private / loopback IP literals the student
//     should never memorize as a target address.
//   - /home/<user>, /root/<...>, /Users/<user>: per-deployment home directories
//     (REST paths like /api/users do NOT match — they are not home roots).
var lessonStaticOverfitRe = regexp.MustCompile(`(?i)host\.docker\.internal|\b(?:10\.99|192\.168)\.\d{1,3}\.\d{1,3}\b|\b127\.\d{1,3}\.\d{1,3}\.\d{1,3}\b|/(?:home|root)/[a-z0-9._-]+|/Users/[a-z0-9._-]+`)

// genericLessonTerms are vulnerability-class, protocol, and common technology
// words that frequently appear both as a deployment identifier AND in perfectly
// general methodology. They are NEVER treated as deployment-specific, so a
// lesson that merely says "enumerate s3 buckets" or "forge a jwt" is kept. This
// is the core false-positive guard; keep it generous.
var genericLessonTerms = map[string]bool{
	// vulnerability classes / techniques
	"xxe": true, "xss": true, "sqli": true, "ssrf": true, "csrf": true, "idor": true,
	"rce": true, "lfi": true, "rfi": true, "ssti": true, "crlf": true, "ssjs": true,
	"inject": true, "injection": true, "traversal": true, "deserialization": true,
	"deserialize": true, "bypass": true, "overflow": true, "redirect": true,
	"takeover": true, "escalation": true, "privilege": true, "exfiltration": true,
	"enumeration": true, "fuzzing": true, "bruteforce": true, "exploit": true,
	// protocols / web / auth generics
	"http": true, "https": true, "ssh": true, "ftp": true, "smtp": true, "dns": true,
	"tcp": true, "udp": true, "tls": true, "ssl": true, "rest": true, "soap": true,
	"grpc": true, "graphql": true, "websocket": true, "oauth": true, "saml": true,
	"jwt": true, "cookie": true, "cookies": true, "session": true, "token": true,
	"tokens": true, "bearer": true, "header": true, "headers": true, "cors": true,
	"login": true, "logout": true, "signup": true, "register": true, "password": true,
	"passwords": true, "username": true, "credential": true, "credentials": true,
	"admin": true, "administrator": true, "root": true, "user": true, "users": true,
	"guest": true, "role": true, "roles": true,
	// cloud / storage / data generics
	"bucket": true, "buckets": true, "upload": true, "uploads": true, "download": true,
	"backup": true, "backups": true, "config": true, "configuration": true,
	"database": true, "databases": true, "table": true, "tables": true, "query": true,
	"queries": true, "endpoint": true, "endpoints": true, "payload": true,
	"payloads": true, "request": true, "requests": true, "response": true,
	"responses": true, "param": true, "params": true, "parameter": true,
	"parameters": true, "cache": true, "cookie_jar": true,
	// common tech / platform names (appear as asset technologies constantly)
	"server": true, "service": true, "services": true, "client": true, "nginx": true,
	"apache": true, "tomcat": true, "docker": true, "kubernetes": true, "node": true,
	"nodejs": true, "python": true, "django": true, "flask": true, "wordpress": true,
	"drupal": true, "joomla": true, "laravel": true, "rails": true, "spring": true,
	"java": true, "php": true, "ruby": true, "golang": true, "mysql": true,
	"postgres": true, "postgresql": true, "mongodb": true, "redis": true, "elastic": true,
	"elasticsearch": true, "jenkins": true, "gitlab": true, "github": true,
	// a few common English connectors long enough to slip through the length gate
	"example": true, "default": true, "internal": true, "external": true,
	"public": true, "private": true, "secret": true, "secrets": true, "status": true,
}

// hasIdentifierStructure reports whether tok carries the shape of a deployment
// identifier rather than a plain word: a separator (. _ -), a digit, or mixed
// case. "will.rogers", "s3rver", and "isMaster" qualify; "manapool" does not.
func hasIdentifierStructure(tok string) bool {
	var hasLower, hasUpper, hasDigit, hasSep bool
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		switch {
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= '0' && c <= '9':
			hasDigit = true
		case c == '.' || c == '_' || c == '-':
			hasSep = true
		}
	}
	return hasSep || hasDigit || (hasLower && hasUpper)
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// overfitTokenAcceptable decides whether tok is specific enough to this
// deployment to treat as a never-generalizable identifier. allowPlainWord is
// true for structured identifier sources (hosts/domains/app names), where a long
// distinctive label counts even without punctuation; it is false for free text
// (facts), where only tokens with real identifier structure survive so ordinary
// prose words are never harvested.
func overfitTokenAcceptable(tok string, allowPlainWord bool) bool {
	norm := strings.ToLower(tok)
	if len(norm) < overfitMinTokenLen {
		return false
	}
	if genericLessonTerms[norm] {
		return false
	}
	if isAllDigits(norm) {
		return false // a bare number (port, version, count) is not an identifier
	}
	if hasIdentifierStructure(tok) {
		return true
	}
	return allowPlainWord && len(norm) >= overfitPlainWordMinLen
}

// addOverfitTokens tokenizes raw and adds every acceptable token (and the
// acceptable alphanumeric sub-parts of compound identifiers) to set, lowercased.
func addOverfitTokens(set map[string]struct{}, raw string, allowPlainWord bool) {
	if set == nil || raw == "" {
		return
	}
	for _, run := range overfitTokenRunRe.FindAllString(raw, -1) {
		run = strings.Trim(run, "._-")
		if run == "" {
			continue
		}
		if overfitTokenAcceptable(run, allowPlainWord) {
			set[strings.ToLower(run)] = struct{}{}
		}
		for _, part := range overfitSplitRe.Split(run, -1) {
			if part == "" || part == run {
				continue
			}
			if overfitTokenAcceptable(part, allowPlainWord) {
				set[strings.ToLower(part)] = struct{}{}
			}
		}
	}
}

// taskOverfitTokensFrom builds the per-task deployment-token set from already-
// gathered raw strings: idents are structured identifier sources (long plain
// labels allowed), freeText is prose (identifier-structured tokens only). Pure
// and allocation-bounded by its inputs, so it is directly unit-testable.
func taskOverfitTokensFrom(idents, freeText []string) map[string]struct{} {
	set := make(map[string]struct{})
	for _, s := range idents {
		addOverfitTokens(set, s, true)
	}
	for _, s := range freeText {
		addOverfitTokens(set, s, false)
	}
	return set
}

// lessonOverfitForTask reports the first per-task deployment token that still
// appears (case-insensitive, word-boundary anchored) in s — a lesson's
// cue+action AFTER abstraction. A non-empty return means the abstraction left a
// deployment-specific identifier in place, so the lesson is overfit. It returns
// "" when the lesson is clean. Tokens are visited in sorted order so the matched
// token (used in the audit log) is deterministic.
func lessonOverfitForTask(s string, tokenSet map[string]struct{}) string {
	if len(tokenSet) == 0 || s == "" {
		return ""
	}
	ls := strings.ToLower(s)
	toks := make([]string, 0, len(tokenSet))
	for t := range tokenSet {
		toks = append(toks, t)
	}
	sort.Strings(toks)
	for _, t := range toks {
		if containsTokenWordBounded(ls, t) {
			return t
		}
	}
	return ""
}

// lessonMatchesStaticOverfit returns the first static deployment artifact found
// in s, or "" if none. See lessonStaticOverfitRe.
func lessonMatchesStaticOverfit(s string) string {
	return lessonStaticOverfitRe.FindString(s)
}

// containsTokenWordBounded reports whether tok occurs in text as a standalone
// token: the characters immediately before and after the match must not be
// alphanumeric. Both text and tok are expected lowercased. A separator inside
// tok (e.g. the '.' in "will.rogers") is fine — only the outer boundary matters,
// so "gold" matches "the gold bucket" but not "golden" or "marigold".
func containsTokenWordBounded(text, tok string) bool {
	if tok == "" {
		return false
	}
	from := 0
	for {
		i := strings.Index(text[from:], tok)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(tok)
		beforeOK := start == 0 || !isTokenWordByte(text[start-1])
		afterOK := end == len(text) || !isTokenWordByte(text[end])
		if beforeOK && afterOK {
			return true
		}
		from = start + 1
	}
}

func isTokenWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}
