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
