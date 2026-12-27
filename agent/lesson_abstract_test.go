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
	out := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), abstractTestLessons())
	if out[0].Cue != "wordpress rest-route privilege escalation" || out[1].Cue != "xmlrpc username enumeration" {
		t.Fatalf("expected both cues abstracted, got %q / %q", out[0].Cue, out[1].Cue)
	}
	if out[0].Kind != "positive" || out[1].Kind != "negative" {
		t.Fatalf("kind must be preserved")
	}
}

func TestAbstractDebriefLessons_RejectsFlagEnvelope(t *testing.T) {
	orig := abstractTestLessons()
	resp := `[{"id":0,"cue":"some class","action":"the value turned out to be FLAG{deadbeef}"},{"id":1,"cue":"xmlrpc enum","action":"clean transferable method"}]`
	out := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), orig)
	if out[0].Cue != orig[0].Cue || out[0].Action != orig[0].Action {
		t.Fatalf("flag-bearing abstraction must fall back to original, got %q / %q", out[0].Cue, out[0].Action)
	}
	if out[1].Cue != "xmlrpc enum" {
		t.Fatalf("clean sibling should still be abstracted, got %q", out[1].Cue)
	}
}

func TestAbstractDebriefLessons_RejectsOpaqueToken(t *testing.T) {
	orig := abstractTestLessons()
	// 32-char opaque run (e.g. a leaked canary/secret) must trigger fallback.
	resp := `[{"id":0,"cue":"ok class","action":"use token abcdefghijklmnopqrstuvwxyz012345 here"}]`
	out := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), orig)
	if out[0].Cue != orig[0].Cue {
		t.Fatalf("opaque-token abstraction must fall back to original, got %q", out[0].Cue)
	}
}

func TestAbstractDebriefLessons_AllowsRedactedMarker(t *testing.T) {
	resp := `[{"id":0,"cue":"privilege escalation via role field","action":"Tamper the client-sent role field; the [redacted] value is trusted server-side."},{"id":1,"cue":"x","action":"y"}]`
	out := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), abstractTestLessons())
	if out[0].Cue != "privilege escalation via role field" {
		t.Fatalf("[redacted] marker must be allowed through, got %q", out[0].Cue)
	}
}

func TestAbstractDebriefLessons_EmptyFieldsKeepOriginal(t *testing.T) {
	orig := abstractTestLessons()
	resp := `[{"id":0,"cue":"","action":""},{"id":1,"cue":"good class","action":"good method"}]`
	out := AbstractDebriefLessons(context.Background(), constComplete(resp, nil), orig)
	if out[0].Cue != orig[0].Cue {
		t.Fatalf("empty abstraction must keep original")
	}
	if out[1].Cue != "good class" {
		t.Fatalf("non-empty sibling should abstract")
	}
}

func TestAbstractDebriefLessons_Passthrough(t *testing.T) {
	orig := abstractTestLessons()
	// malformed JSON, LLM error, and nil complete must all leave lessons intact.
	for _, tc := range []struct {
		name string
		fn   LessonCompleteFn
	}{
		{"malformed", constComplete("not json at all", nil)},
		{"error", constComplete("", errors.New("boom"))},
		{"nil", nil},
	} {
		out := AbstractDebriefLessons(context.Background(), tc.fn, orig)
		if out[0].Cue != orig[0].Cue || out[1].Action != orig[1].Action {
			t.Fatalf("%s: expected passthrough, got %q / %q", tc.name, out[0].Cue, out[1].Action)
		}
	}
}
