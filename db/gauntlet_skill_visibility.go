package db

import (
	"fmt"
	"slices"
)

// gauntletSkillVisibility holds GAUNTLET's own shipped-skill → built-in-agent-key
// default visibility bindings.
//
// WHY THIS FILE EXISTS (rebase isolation): upstream ARTEX owns the
// builtinSkillVisibility map literal in db/db.go and edits it whenever it ships a
// new built-in skill. GAUNTLET also adds skills, and when our entries lived inside
// that same literal every upstream release collided on it during a rebase. Keeping
// our data in this separate, GAUNTLET-owned file means db/db.go stays byte-for-byte
// upstream at that spot, so a rebase onto a new ARTEX release merges cleanly and our
// additions ride along untouched.
//
// The entries are merged into builtinSkillVisibility in init() below, so every
// existing consumer — seedBuiltinSkillVisibility (startup seeding) and the
// db/skill_visibility_test.go suite (which reads the map directly) — sees our
// skills with no change to upstream code. Each defaults to {"pentest", "worker"},
// the two agent keys that execute recon/exploitation/analysis work, matching the
// convention every upstream entry already follows.
//
// To add a GAUNTLET skill: drop its directory under skills/ and add a line here.
// TestEveryShippedSkillHasAVisibilityDecision enforces that every shipped skill
// directory is accounted for (here, in the upstream map, or in gatedInfraSkills).
var gauntletSkillVisibility = map[string][]string{
	"active-directory":    {"pentest", "worker"},
	"cloud-exploitation":  {"pentest", "worker"},
	"electron-fuses":      {"pentest", "worker"},
	"password-cracking":   {"pentest", "worker"},
	"post-exploitation":   {"pentest", "worker"},
	"social-engineering":  {"pentest", "worker"},
	"gauntlet-web-engine": {"pentest", "worker"},
	"http-desync":         {"pentest", "worker"},
	"client-side-web":     {"pentest", "worker"},
	"crypto-attacks":      {"pentest", "worker"},
	"deserialization":     {"pentest", "worker"},
	"forensics":           {"pentest", "worker"},
	"binary-exploitation": {"pentest", "worker"},
	"container-escape":    {"pentest", "worker"},
	"race-conditions":     {"pentest", "worker"},
	"steganography":       {"pentest", "worker"},
	"exploit-chaining":    {"pentest", "worker"},
}

// init merges GAUNTLET's skill-visibility bindings into the upstream
// builtinSkillVisibility map. Package-level var initialization completes before any
// init() runs, so builtinSkillVisibility's literal is fully built first and we only
// ever add to it — the upstream literal is never edited in source.
//
// A collision with an upstream key that carries a DIFFERENT value is almost
// certainly a future ARTEX release adopting one of our skill-dir names: that must be
// reconciled by hand during the rebase (drop our entry, or rename our skill), not
// silently overridden, so we fail loudly. An identical-value collision is harmless
// and simply means the entry here is now redundant with upstream.
func init() {
	for skill, keys := range gauntletSkillVisibility {
		if existing, ok := builtinSkillVisibility[skill]; ok {
			if !slices.Equal(existing, keys) {
				panic(fmt.Sprintf("gauntlet_skill_visibility: %q collides with an upstream "+
					"builtinSkillVisibility entry that has a different value (upstream=%v, "+
					"gauntlet=%v); reconcile this during the rebase", skill, existing, keys))
			}
			continue
		}
		builtinSkillVisibility[skill] = keys
	}
}
