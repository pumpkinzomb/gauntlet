package agent

import (
	"context"
	"encoding/json"
	"regexp"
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

// AbstractDebriefLessons rewrites each lesson's cue/action into generalized,
// transferable methodology via one bounded LLM call, so the existing token
// relevance ranker can match a lesson to sibling targets by vulnerability class
// instead of by one challenge's exact endpoints. It is fail-safe and lossless:
// on any error, off-contract output, or a secret-bearing rewrite, the original
// mechanical lesson is kept unchanged. complete must be non-nil; with no
// lessons it is never called.
func AbstractDebriefLessons(ctx context.Context, complete LessonCompleteFn, lessons []db.DebriefLesson) []db.DebriefLesson {
	if complete == nil || len(lessons) == 0 {
		return lessons
	}
	in := make([]lessonAbstractIn, len(lessons))
	for i, l := range lessons {
		in[i] = lessonAbstractIn{ID: i, Kind: l.Kind, Cue: l.Cue, Action: l.Action}
	}
	user, err := json.Marshal(in)
	if err != nil {
		return lessons
	}
	raw, err := complete(ctx, lessonAbstractSystem, string(user))
	if err != nil {
		return lessons
	}
	out, ok := parseLessonAbstractions(raw)
	if !ok {
		return lessons
	}
	result := make([]db.DebriefLesson, len(lessons))
	copy(result, lessons)
	for _, o := range out {
		if o.ID < 0 || o.ID >= len(result) {
			continue
		}
		cue := strings.TrimSpace(o.Cue)
		action := strings.TrimSpace(o.Action)
		if cue == "" || action == "" {
			continue // model declined to generalize this one: keep original
		}
		if !lessonAbstractionSafe(cue) || !lessonAbstractionSafe(action) {
			continue // secret-bearing or off-contract: keep original
		}
		if len(cue) > lessonAbstractMaxCue || len(action) > lessonAbstractMaxAction {
			continue
		}
		result[o.ID].Cue = cue
		result[o.ID].Action = action
	}
	return result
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
