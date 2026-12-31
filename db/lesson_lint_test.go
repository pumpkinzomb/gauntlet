package db

import (
	"slices"
	"strings"
	"testing"
)

func TestLintAttackTechniques(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"nil", nil, nil},
		{"empty", []string{}, nil},
		{"valid kept", []string{"T1190", "T1078"}, []string{"T1190", "T1078"}},
		{"dedupe", []string{"T1190", "T1190"}, []string{"T1190"}},
		{"lowercase normalized", []string{"t1190"}, []string{"T1190"}},
		{"whitespace trimmed", []string{"  T1190  "}, []string{"T1190"}},
		{"malformed dropped", []string{"T119", "1190", "TXXXX", "nonsense"}, nil},
		{"well-formed but unknown dropped", []string{"T9999"}, nil},
		{"mixed keeps only valid known", []string{"T1190", "T9999", "garbage", "t1078"}, []string{"T1190", "T1078"}},
		{"sub-technique format accepted if known", []string{"T1059.007"}, nil}, // format ok but not in known set -> dropped
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := LintAttackTechniques(c.in)
			if !slices.Equal(got, c.want) {
				t.Fatalf("LintAttackTechniques(%v) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

// Everything the mapper emits must survive the linter unchanged (same set):
// the linter must never drop a legitimately-mapped tag.
func TestLintPassesMappedTags(t *testing.T) {
	for _, text := range []string{"sqli to rce", "reflected xss", "idor", "jwt forgery", "brute force login"} {
		mapped := MapAttackTechniques(text)
		linted := LintAttackTechniques(mapped)
		if !slices.Equal(mapped, linted) {
			t.Fatalf("linter altered mapped tags for %q: mapped=%v linted=%v", text, mapped, linted)
		}
	}
}

func TestLintLessonCleanAndIssues(t *testing.T) {
	// A well-formed lesson produces no issues.
	if got := LintLesson("positive", "sqli wordpress", "Confirmed sqli via union", []string{"T1190"}); len(got) != 0 {
		t.Fatalf("clean lesson reported issues: %v", got)
	}
	// Bad kind.
	if got := LintLesson("bogus", "cue", "action", nil); len(got) == 0 ||
		!strings.Contains(got[0], "invalid kind") {
		t.Fatalf("expected invalid-kind issue, got %v", got)
	}
	// Empty cue and action.
	got := LintLesson("positive", "  ", "", nil)
	if len(got) != 2 {
		t.Fatalf("expected empty cue + empty action issues, got %v", got)
	}
	// Over-length cue.
	long := strings.Repeat("a", lessonCueMax+1)
	if got := LintLesson("negative", long, "action", nil); len(got) == 0 ||
		!strings.Contains(got[0], "exceeds cap") {
		t.Fatalf("expected cue length issue, got %v", got)
	}
	// Malformed and unknown ATT&CK ids.
	got = LintLesson("positive", "cue", "action", []string{"nope", "T9999"})
	if len(got) != 2 {
		t.Fatalf("expected malformed + unknown tag issues, got %v", got)
	}
	if !strings.Contains(got[0], "malformed") || !strings.Contains(got[1], "unknown") {
		t.Fatalf("issue text unexpected: %v", got)
	}
}
