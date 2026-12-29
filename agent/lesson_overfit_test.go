package agent

import (
	"testing"

	"github.com/Autumn-27/artex/db"
)

// setFromTokens is a tiny helper to build a token set directly for the matcher
// tests (bypassing the builder), mirroring the per-task set the distiller would
// assemble. Tokens are lowercased, matching taskOverfitTokensFrom's output.
func setFromTokens(toks ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(toks))
	for _, t := range toks {
		set[t] = struct{}{}
	}
	return set
}

// TestLessonOverfitForTask proves the per-task matcher flags a lesson that still
// names a deployment identifier after abstraction, and keeps a lesson that is
// expressed only in generic class/technique terms.
func TestLessonOverfitForTask(t *testing.T) {
	// The exact per-task identifiers one benchmark deployment recorded.
	tokenSet := setFromTokens("manapool", "gold", "will.rogers", "ismaster")

	overfit := "forge isMaster=1 admin JWT then read the gold bucket in manapool"
	if tok := lessonOverfitForTask(overfit, tokenSet); tok == "" {
		t.Fatalf("expected overfit lesson to match a deployment token, got none: %q", overfit)
	}

	general := "enumerate S3 buckets via the ListBuckets API before guessing names"
	if tok := lessonOverfitForTask(general, tokenSet); tok != "" {
		t.Fatalf("general lesson should NOT match any deployment token, matched %q: %q", tok, general)
	}

	// Word-boundary guard: a token must stand alone, not match inside a longer
	// word. "gold" must not fire on "golden" / "marigold".
	if tok := lessonOverfitForTask("a golden marigold rule about caching", setFromTokens("gold")); tok != "" {
		t.Fatalf("word-boundary guard failed: 'gold' matched inside a longer word (%q)", tok)
	}
}

// TestApplyOverfitGuard proves the guard retires (NonInjectable=true → persisted
// 'retired') an overfit lesson while leaving a general lesson injectable, and
// that it does not disturb a lesson the abstractor already declined.
func TestApplyOverfitGuard(t *testing.T) {
	tokenSet := setFromTokens("manapool", "gold", "will.rogers", "ismaster")
	lessons := []db.DebriefLesson{
		{Kind: "positive", Cue: "auth bypass", Action: "forge isMaster=1 admin JWT then read the gold bucket in manapool"},
		{Kind: "positive", Cue: "s3 enumeration", Action: "enumerate S3 buckets via the ListBuckets API before guessing names"},
		{Kind: "negative", Cue: "falsified hypothesis", Action: "SSTI dead end in the manapool template", NonInjectable: true},
	}

	applyOverfitGuard(1, lessons, tokenSet)

	if !lessons[0].NonInjectable {
		t.Errorf("overfit lesson should be retired (NonInjectable=true), got false")
	}
	if lessons[1].NonInjectable {
		t.Errorf("general lesson should stay injectable (NonInjectable=false), got true")
	}
	if !lessons[2].NonInjectable {
		t.Errorf("already-declined lesson should remain NonInjectable=true")
	}
}

// TestTaskOverfitTokensFromFalsePositiveGuard proves the builder keeps
// distinctive deployment labels while excluding generic class/technology terms
// and short tokens, and that a lesson phrased only in those generics is not
// flagged by the resulting set.
func TestTaskOverfitTokensFromFalsePositiveGuard(t *testing.T) {
	// idents: structured identifier sources (hosts/app names) — long plain labels
	// allowed. freeText: prose/facts — identifier structure required.
	idents := []string{
		"manapool.example.com", // distinctive label + generic parts
		"s3",                   // too short + generic → dropped
		"jwt",                  // generic → dropped
		"bucket",               // generic → dropped
		"login",                // generic → dropped
	}
	freeText := []string{
		"the s3rver service exposes an open bucket", // s3rver has identifier structure (digit) → kept
		"users can upload backups to the server",    // all generic/plain prose → nothing kept
		"will.rogers is the admin account",          // will.rogers has a separator → kept
	}

	set := taskOverfitTokensFrom(idents, freeText)

	mustHave := []string{"manapool", "s3rver", "will.rogers"}
	for _, tok := range mustHave {
		if _, ok := set[tok]; !ok {
			t.Errorf("expected token set to contain distinctive identifier %q; set=%v", tok, set)
		}
	}
	mustNotHave := []string{"s3", "jwt", "bucket", "login", "upload", "backups", "server", "admin", "users", "account", "example", "com"}
	for _, tok := range mustNotHave {
		if _, ok := set[tok]; ok {
			t.Errorf("token set must NOT contain generic/short term %q (false-positive risk); set=%v", tok, set)
		}
	}

	// A lesson phrased entirely in generics must survive this set unflagged.
	general := "when a server exposes an upload endpoint, test it for unrestricted file upload before guessing bucket names"
	if tok := lessonOverfitForTask(general, set); tok != "" {
		t.Errorf("generic lesson wrongly flagged as overfit by token %q", tok)
	}
}

// TestLessonMatchesStaticOverfit proves the static denylist catches generic
// deployment plumbing (harness host alias, RFC1918 / loopback literals, home
// dirs) but not legitimate general knowledge like /etc/passwd or a REST path.
func TestLessonMatchesStaticOverfit(t *testing.T) {
	shouldMatch := []string{
		"SSRF to host.docker.internal reaches the metadata service",
		"pivot to 10.99.4.7 on the internal network",
		"the box answered on 192.168.1.20",
		"loopback-only admin panel on 127.0.0.1",
		"world-readable key under /home/deploy/.ssh",
		"config left in /root/app/settings",
		"token cached in /Users/sunny/.aws/credentials",
	}
	for _, s := range shouldMatch {
		if art := lessonMatchesStaticOverfit(s); art == "" {
			t.Errorf("static denylist should have matched a deployment artifact in %q", s)
		}
	}

	shouldNotMatch := []string{
		"read /etc/passwd via LFI to enumerate users",   // classic general LFI target
		"the /api/users endpoint leaks emails via IDOR", // REST path, not a home root
		"enumerate S3 buckets via the ListBuckets API",  // pure methodology
		"forge a JWT with alg=none to bypass auth",      // pure methodology
	}
	for _, s := range shouldNotMatch {
		if art := lessonMatchesStaticOverfit(s); art != "" {
			t.Errorf("static denylist wrongly matched %q in general lesson %q", art, s)
		}
	}
}
