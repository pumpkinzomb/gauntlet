package db

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Lesson linter: static QA of a lesson's STRUCTURE and METADATA. It is
// deliberately distinct from — and never touches or weakens — the two
// content-safety layers that run before it in the agent layer:
//
//   - secret suppression (agent.lessonSecretRe / lessonOpaqueTokenRe) strips
//     flags, provider keys, benchmark ids, and opaque tokens;
//   - the overfit guard (agent.applyOverfitGuard / lessonStaticOverfitRe) retires
//     a lesson that still names one deployment's identifiers.
//
// Those judge CONTENT (is this text dangerous / overfit?). The linter judges
// SHAPE (is this record well-formed?): a valid kind, a non-empty cue and action
// within the length caps, and ATT&CK ids that match the id format and a known-
// technique set. It runs on text the safety layers have already cleared and can
// only drop invalid metadata or surface a structural issue — it can never make
// a lesson more injectable, admit a lesson a safety layer rejected, or relax a
// guard. A clean lint is therefore a quality signal, never a safety clearance.

// attackTechniqueIDRe matches a well-formed Enterprise ATT&CK technique id:
// "T" + 4 digits, optionally a ".NNN" sub-technique (e.g. T1190, T1059.007).
var attackTechniqueIDRe = regexp.MustCompile(`^T\d{4}(\.\d{3})?$`)

// LintAttackTechniques returns the sanitized ATT&CK tag set to persist. It
// trims, upper-cases, de-duplicates, and keeps only ids that both match the
// ATT&CK id format and are in the recognised set (attackTechniqueKnown). It
// never errors and never adds a tag, so any source — the deterministic mapper
// today or an LLM distiller later — can only ever produce fewer, valid tags,
// never a malformed or invented id in the store. First-seen order is preserved.
func LintAttackTechniques(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(tags))
	var out []string
	for _, t := range tags {
		id := strings.ToUpper(strings.TrimSpace(t))
		if id == "" || seen[id] {
			continue
		}
		if !attackTechniqueIDRe.MatchString(id) || !attackTechniqueKnown[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// LintLesson reports a lesson's static structural issues for operator QA and
// tests. An empty slice means the record is well-formed. It mirrors the write-
// path invariants (the evidence gate already refuses an empty cue/action, and
// lessonText caps lengths), so in normal operation it reports nothing; its value
// is catching a drifted producer or a future non-deterministic tag source. It
// does NOT inspect for secrets or overfit — a clean result is a shape check, not
// a safety clearance.
func LintLesson(kind, cue, action string, attackTechniques []string) []string {
	var issues []string
	switch kind {
	case "positive", "negative", "caution":
	default:
		issues = append(issues, fmt.Sprintf("invalid kind %q (want positive|negative|caution)", kind))
	}
	if strings.TrimSpace(cue) == "" {
		issues = append(issues, "empty cue")
	} else if n := utf8.RuneCountInString(cue); n > lessonCueMax {
		issues = append(issues, fmt.Sprintf("cue %d runes exceeds cap %d", n, lessonCueMax))
	}
	if strings.TrimSpace(action) == "" {
		issues = append(issues, "empty action")
	} else if n := utf8.RuneCountInString(action); n > lessonActionMax {
		issues = append(issues, fmt.Sprintf("action %d runes exceeds cap %d", n, lessonActionMax))
	}
	for _, t := range attackTechniques {
		id := strings.ToUpper(strings.TrimSpace(t))
		switch {
		case !attackTechniqueIDRe.MatchString(id):
			issues = append(issues, fmt.Sprintf("malformed ATT&CK id %q", t))
		case !attackTechniqueKnown[id]:
			issues = append(issues, fmt.Sprintf("unknown ATT&CK id %q", t))
		}
	}
	return issues
}
