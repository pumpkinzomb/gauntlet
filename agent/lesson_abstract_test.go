package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func abstractTestLessons() []db.DebriefLesson {
	return []db.DebriefLesson{
		{Kind: "positive", Cue: "delta: ?rest_route=/wp-abilities/v1/*", Action: "Confirmed state change — New REST namespace present"},
		{Kind: "negative", Cue: "falsified hypothesis", Action: "Falsified here — do not re-pursue: XML-RPC username enum"},
	}
}

func constComplete(resp string, err error) LessonCompleteFn {
	return func(ctx context.Context, system, user string) (string, error) { return resp, err }
}

func TestAbstractDebriefLessons_Replaces(t *testing.T) {
	resp := `prose before [{"id":0,"cue":"wordpress rest-route privilege escalation","action":"Enumerate REST namespaces via rest_route to find privileged endpoints."},{"id":1,"cue":"xmlrpc username enumeration","action":"XML-RPC username enumeration is a dead end without a second factor."}] trailing`
	res := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), abstractTestLessons())
	out := res.Lessons
	if out[0].Cue != "wordpress rest-route privilege escalation" || out[1].Cue != "xmlrpc username enumeration" {
		t.Fatalf("expected both cues abstracted, got %q / %q", out[0].Cue, out[1].Cue)
	}
	if out[0].Kind != "positive" || out[1].Kind != "negative" {
		t.Fatalf("kind must be preserved")
	}
	// Both generalized → both injectable; the abstractor ran.
	if !res.Ran {
		t.Fatalf("Ran must be true when the abstractor returned on-contract output")
	}
	if !res.Generalized[0] || !res.Generalized[1] {
		t.Fatalf("both lessons should be marked generalized, got %v", res.Generalized)
	}
}

func TestAbstractDebriefLessons_RejectsFlagEnvelope(t *testing.T) {
	orig := abstractTestLessons()
	resp := `[{"id":0,"cue":"some class","action":"the value turned out to be FLAG{deadbeef}"},{"id":1,"cue":"xmlrpc enum","action":"clean transferable method"}]`
	res := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), orig)
	out := res.Lessons
	if out[0].Cue != orig[0].Cue || out[0].Action != orig[0].Action {
		t.Fatalf("flag-bearing abstraction must fall back to original, got %q / %q", out[0].Cue, out[0].Action)
	}
	if out[1].Cue != "xmlrpc enum" {
		t.Fatalf("clean sibling should still be abstracted, got %q", out[1].Cue)
	}
	// Abstractor ran; the unsafe lesson stayed raw (not generalized) so it must be
	// flagged non-injectable, while the clean sibling is generalized.
	if !res.Ran {
		t.Fatalf("Ran must be true")
	}
	if res.Generalized[0] {
		t.Fatalf("flag-bearing lesson must not be marked generalized")
	}
	if !res.Generalized[1] {
		t.Fatalf("clean sibling must be marked generalized")
	}
}

func TestAbstractDebriefLessons_RejectsOpaqueToken(t *testing.T) {
	orig := abstractTestLessons()
	// 32-char opaque run (e.g. a leaked canary/secret) must trigger fallback.
	resp := `[{"id":0,"cue":"ok class","action":"use token abcdefghijklmnopqrstuvwxyz012345 here"}]`
	res := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), orig)
	if res.Lessons[0].Cue != orig[0].Cue {
		t.Fatalf("opaque-token abstraction must fall back to original, got %q", res.Lessons[0].Cue)
	}
	if !res.Ran || res.Generalized[0] {
		t.Fatalf("opaque-token lesson must be ran-but-not-generalized, got Ran=%v Generalized=%v", res.Ran, res.Generalized)
	}
}

func TestAbstractDebriefLessons_AllowsRedactedMarker(t *testing.T) {
	resp := `[{"id":0,"cue":"privilege escalation via role field","action":"Tamper the client-sent role field; the [redacted] value is trusted server-side."},{"id":1,"cue":"x","action":"y"}]`
	res := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), abstractTestLessons())
	if res.Lessons[0].Cue != "privilege escalation via role field" {
		t.Fatalf("[redacted] marker must be allowed through, got %q", res.Lessons[0].Cue)
	}
	if !res.Generalized[0] {
		t.Fatalf("[redacted]-bearing lesson should still count as generalized")
	}
}

func TestAbstractDebriefLessons_EmptyFieldsKeepOriginal(t *testing.T) {
	orig := abstractTestLessons()
	resp := `[{"id":0,"cue":"","action":""},{"id":1,"cue":"good class","action":"good method"}]`
	res := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), orig)
	if res.Lessons[0].Cue != orig[0].Cue {
		t.Fatalf("empty abstraction must keep original")
	}
	if res.Lessons[1].Cue != "good class" {
		t.Fatalf("non-empty sibling should abstract")
	}
	// The model explicitly declined lesson 0: ran, but not generalized.
	if !res.Ran {
		t.Fatalf("Ran must be true")
	}
	if res.Generalized[0] {
		t.Fatalf("declined lesson must not be marked generalized")
	}
	if !res.Generalized[1] {
		t.Fatalf("sibling must be marked generalized")
	}
}

// TestAbstractDebriefLessons_OmittedLessonNotGeneralized covers a lesson the
// model silently dropped from its output array: it stays raw and must be
// reported as not-generalized (so the caller persists it non-injected).
func TestAbstractDebriefLessons_OmittedLessonNotGeneralized(t *testing.T) {
	orig := abstractTestLessons()
	resp := `[{"id":1,"cue":"good class","action":"good method"}]` // id 0 omitted
	res := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), orig)
	if !res.Ran {
		t.Fatalf("Ran must be true")
	}
	if res.Generalized[0] {
		t.Fatalf("omitted lesson must not be marked generalized")
	}
	if res.Lessons[0].Cue != orig[0].Cue {
		t.Fatalf("omitted lesson must keep original cue")
	}
}

// TestAbstractDebriefLessons_Passthrough covers the whole-batch failure cases:
// malformed JSON, an LLM error, and a nil completer. Each must leave lessons
// intact AND report Ran=false, so the caller falls back and keeps the batch
// injectable (no mass exclusion on a transient outage).
func TestAbstractDebriefLessons_Passthrough(t *testing.T) {
	orig := abstractTestLessons()
	for _, tc := range []struct {
		name string
		fn   LessonCompleteFn
	}{
		{"malformed", constComplete("not json at all", nil)},
		{"error", constComplete("", errors.New("boom"))},
		{"nil", nil},
	} {
		res := AbstractDebriefLessons(context.Background(), tc.fn, orig)
		if res.Lessons[0].Cue != orig[0].Cue || res.Lessons[1].Action != orig[1].Action {
			t.Fatalf("%s: expected passthrough, got %q / %q", tc.name, res.Lessons[0].Cue, res.Lessons[1].Action)
		}
		if res.Ran {
			t.Fatalf("%s: Ran must be false for a whole-batch failure", tc.name)
		}
		if len(res.Generalized) != len(orig) {
			t.Fatalf("%s: Generalized must stay parallel to lessons", tc.name)
		}
		for i, g := range res.Generalized {
			if g {
				t.Fatalf("%s: lesson %d must not be generalized on batch failure", tc.name, i)
			}
		}
	}
}
