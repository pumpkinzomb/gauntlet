package db

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// skillRowState reports whether an (agent, skill) row exists and whether it is
// enabled. The distinction is the whole point of this file: seedBuiltinSkillVisibility
// is insert-if-absent, so "never seeded" and "explicitly turned off" must be
// different states. If turning a skill off removes the row, the next start sees
// "never seeded" and resurrects it.
func skillRowState(t *testing.T, d *DB, agentID int64, skill string) (exists, enabled bool) {
	t.Helper()
	err := d.QueryRow(`SELECT enabled FROM agent_skill_visibility WHERE agent_id=$1 AND skill_name=$2`, agentID, skill).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false
	}
	if err != nil {
		t.Fatalf("read skill visibility row (%d, %s): %v", agentID, skill, err)
	}
	return true, enabled
}

// TestSkillVisibilityOffIsNotResurrectedBySeed pins the behaviour the seed policy
// comment already claims: a toggle-off survives the next startup.
//
// The seeded map is api-recon -> {pentest, worker}; the agents it names are
// restored in cleanup so running this suite against a live dev database leaves no
// changed tool surface behind.
func TestSkillVisibilityOffIsNotResurrectedBySeed(t *testing.T) {
	const skill = "api-recon"
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}

	// Every agent the seed touches is restored on the way out, because the skill
	// delete-path subtest below clears rows for all of them at once. The restores and
	// the Close are ONE cleanup, in that order: t.Cleanup runs last-in-first-out, so a
	// separate Close registered after these restores would shut the pool first and every
	// restore would then fail silently against a closed connection — the test would pass
	// while leaving the database changed.
	type agentState struct {
		id    int64
		names []string
	}
	var states []agentState
	for _, key := range []string{"auto", "pentest", "worker"} {
		ag, err := d.GetAgentByKey(key)
		if err != nil || ag == nil {
			t.Fatalf("agent %q missing: %v", key, err)
		}
		orig, err := d.AgentSkillNames(ag.ID)
		if err != nil {
			t.Fatalf("read original visibility for %q: %v", key, err)
		}
		states = append(states, agentState{id: ag.ID, names: orig})
	}
	t.Cleanup(func() {
		for _, st := range states {
			if err := d.SetAgentSkillVisibility(st.id, st.names); err != nil {
				t.Errorf("restore skill visibility for agent %d: %v", st.id, err)
			}
		}
		d.Close()
	})

	worker, err := d.GetAgentByKey("worker")
	if err != nil || worker == nil {
		t.Fatalf("worker agent missing: %v", err)
	}

	// Baseline: the skill is visible, and seeding again is a no-op (control).
	if err := d.ToggleSkillVisibility(worker.ID, skill, true); err != nil {
		t.Fatal(err)
	}
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); !slices.Contains(names, skill) {
		t.Fatalf("baseline: %s should be visible to worker after seeding, got %v", skill, names)
	}

	// Toggle-off must leave a disabled row behind...
	if err := d.ToggleSkillVisibility(worker.ID, skill, false); err != nil {
		t.Fatal(err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); slices.Contains(names, skill) {
		t.Fatalf("after toggle-off %s is still visible: %v", skill, names)
	}
	exists, enabled := skillRowState(t, d, worker.ID, skill)
	if !exists {
		t.Fatalf("toggle-off deleted the %s row; an explicit off must be recorded, not erased "+
			"(otherwise the insert-if-absent seed cannot tell it apart from never-seeded)", skill)
	}
	if enabled {
		t.Fatalf("toggle-off left %s enabled=true", skill)
	}

	// ...and the next startup must respect it.
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seed after toggle-off: %v", err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); slices.Contains(names, skill) {
		t.Fatalf("seed resurrected %s for worker after an explicit toggle-off: %v", skill, names)
	}

	// Same for the bulk setter: "this agent sees no skills" is an explicit choice,
	// so clearing must survive the next seed as well.
	if err := d.ToggleSkillVisibility(worker.ID, skill, true); err != nil {
		t.Fatal(err)
	}
	if err := d.SetAgentSkillVisibility(worker.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seed after clear: %v", err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); len(names) != 0 {
		t.Fatalf("seed resurrected skills after SetAgentSkillVisibility(nil): %v", names)
	}

	// The skill-delete path is different on purpose: the skill is gone from disk, so
	// its rows go with it and a later re-install may seed it again as visible.
	if err := d.ToggleSkillVisibility(worker.ID, skill, true); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteSkillVisibility(skill); err != nil {
		t.Fatal(err)
	}
	if exists, _ := skillRowState(t, d, worker.ID, skill); exists {
		t.Fatalf("DeleteSkillVisibility left a %s row behind", skill)
	}
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seed after skill delete: %v", err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); !slices.Contains(names, skill) {
		t.Fatalf("a deleted-then-seeded %s should be visible again, got %v", skill, names)
	}
}

func TestBuiltinSkillVisibilityIncludesAndroidSurface(t *testing.T) {
	agents, ok := builtinSkillVisibility["android-surface"]
	if !ok {
		t.Fatalf("builtinSkillVisibility missing android-surface: %v", builtinSkillVisibility)
	}
	for _, want := range []string{"pentest", "worker"} {
		if !slices.Contains(agents, want) {
			t.Fatalf("builtinSkillVisibility[android-surface] = %v, want %q", agents, want)
		}
	}
}

// The device playbook is the second half of the Android workflow: a worker that
// sees android-surface must see android-device too, or the hand-off between the
// two skills names a skill it cannot load.
func TestBuiltinSkillVisibilityIncludesAndroidDevice(t *testing.T) {
	agents, ok := builtinSkillVisibility["android-device"]
	if !ok {
		t.Fatalf("builtinSkillVisibility missing android-device: %v", builtinSkillVisibility)
	}
	for _, want := range []string{"pentest", "worker"} {
		if !slices.Contains(agents, want) {
			t.Fatalf("builtinSkillVisibility[android-device] = %v, want %q", agents, want)
		}
	}
	if !slices.Equal(agents, builtinSkillVisibility["android-surface"]) {
		t.Fatalf("android-device is visible to %v, android-surface to %v: the two must match",
			agents, builtinSkillVisibility["android-surface"])
	}
}

func TestAndroidSurfaceSkillVisibilitySeedAndToggleOff(t *testing.T) {
	testSkillVisibilitySeedAndToggleOff(t, "android-surface")
}

func TestAndroidDeviceSkillVisibilitySeedAndToggleOff(t *testing.T) {
	testSkillVisibilitySeedAndToggleOff(t, "android-device")
}

func TestBuiltinSkillVisibilityIncludesGreyboxSource(t *testing.T) {
	agents, ok := builtinSkillVisibility["greybox-source"]
	if !ok {
		t.Fatalf("builtinSkillVisibility missing greybox-source: %v", builtinSkillVisibility)
	}
	for _, want := range []string{"pentest", "worker"} {
		if !slices.Contains(agents, want) {
			t.Fatalf("builtinSkillVisibility[greybox-source] = %v, want %q", agents, want)
		}
	}
}

func TestGreyboxSourceSkillVisibilitySeedAndToggleOff(t *testing.T) {
	testSkillVisibilitySeedAndToggleOff(t, "greybox-source")
}

// recentlyAddedPentestWorkerSkills are the 14 skills added to the skill library
// after builtinSkillVisibility was last touched (confirmed via `git log
// --diff-filter=A` on each SKILL.md: all land after api-recon/android-surface/
// android-device, the only three the map carried). Of those 14, twelve default
// to the same {pentest, worker} binding every existing entry uses; the other
// two (playwright-cli, scopesentry) are checked separately below because they
// are deliberately NOT in the map, and finding-evidence is checked separately
// because it also reaches planner/mainagent. The three audit skills
// (ad-network-audit, binary-security-review, cloud-k8s-audit) came later with
// the same {pentest, worker} binding, and so did the five Decepticon-derived
// skills (active-directory, cloud-exploitation, password-cracking,
// post-exploitation, social-engineering) and electron-fuses, which shipped
// without a map entry.
var recentlyAddedPentestWorkerSkills = []string{
	"ad-network-audit",
	"ai-app-security",
	"api-security",
	"bbot-recon",
	"binary-security-review",
	"cloud-k8s-audit",
	"codeaudit",
	"edr-bypass-re",
	"ghidra",
	"gsc-sast",
	"nuclei-scan",
	"patch-diff",
	"rea",
	"third-party-code-review",
	"active-directory",
	"cloud-exploitation",
	"electron-fuses",
	"password-cracking",
	"post-exploitation",
	"social-engineering",
}

// gatedInfraSkills ship without a default visibility binding on purpose:
// playwright-cli and scopesentry wait for infrastructure, homoglyph is
// operator-initiated by its own SKILL.md. See
// TestBuiltinSkillVisibilityOmitsGatedInfraSkills.
var gatedInfraSkills = []string{"playwright-cli", "scopesentry", "homoglyph"}

// TestNewlySeededSkillsAppearInVisibilityTable proves, for every skill added to
// the library after builtinSkillVisibility was last touched, that seeding binds
// it to pentest and worker: before their map entries none of these skills had any
// agent_skill_visibility row for any agent anywhere, so AgentSkillNames would
// never include them and the Skill meta-tool would never offer them.
func TestNewlySeededSkillsAppearInVisibilityTable(t *testing.T) {
	for _, skill := range recentlyAddedPentestWorkerSkills {
		t.Run(skill, func(t *testing.T) {
			testSkillVisibilitySeedAndToggleOff(t, skill)
		})
	}
}

// TestBuiltinSkillVisibilityIncludesNewSkills pins the map entries directly
// (not just the seeded DB rows), so a future edit that silently drops one of
// the newly-mapped skills, or narrows it below {pentest, worker}, fails
// here even before a database is involved.
func TestBuiltinSkillVisibilityIncludesNewSkills(t *testing.T) {
	for _, skill := range recentlyAddedPentestWorkerSkills {
		agents, ok := builtinSkillVisibility[skill]
		if !ok {
			t.Errorf("builtinSkillVisibility missing %s: %v", skill, builtinSkillVisibility)
			continue
		}
		for _, want := range []string{"pentest", "worker"} {
			if !slices.Contains(agents, want) {
				t.Errorf("builtinSkillVisibility[%s] = %v, want %q", skill, agents, want)
			}
		}
	}
}

// TestBuiltinSkillVisibilityOmitsGatedInfraSkills pins that playwright-cli,
// scopesentry and homoglyph stay out of the default map on purpose. homoglyph
// needs no infrastructure: its SKILL.md declares it opt-in and operator-initiated
// only, so offering it to agents by default would contradict the skill itself.
// playwright-cli and scopesentry gate on
// infrastructure that ships disabled/unconfigured (the browser MCP is seeded
// with enabled=false; scopesentry needs an operator-configured external
// ScopeSentry deployment before its MCP can even be enabled), so making the
// skill visible by default would be a dead end with nothing behind it. See the
// builtinSkillVisibility comment.
func TestBuiltinSkillVisibilityOmitsGatedInfraSkills(t *testing.T) {
	for _, skill := range gatedInfraSkills {
		if agents, ok := builtinSkillVisibility[skill]; ok {
			t.Errorf("builtinSkillVisibility[%s] = %v, want it absent (ships invisible by default)", skill, agents)
		}
	}
}

// TestEveryShippedSkillHasAVisibilityDecision pins the map to the skills/
// directory in both directions. A skill copied into skills/ without a map entry
// has no visibility rows, so the Skill tool never offers it and nothing else
// fails; a map entry without a directory seeds a skill that does not exist. A
// directory may be absent from the map only if it is listed in gatedInfraSkills.
func TestEveryShippedSkillHasAVisibilityDecision(t *testing.T) {
	root := filepath.Join("..", "skills")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read shipped skills: %v", err)
	}
	shipped := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		shipped[name] = true
		if _, mapped := builtinSkillVisibility[name]; !mapped && !slices.Contains(gatedInfraSkills, name) {
			t.Errorf("skills/%s has no builtinSkillVisibility entry and is not in gatedInfraSkills: no agent would ever be offered it", name)
		}
	}
	for name := range builtinSkillVisibility {
		if !shipped[name] {
			t.Errorf("builtinSkillVisibility names %s, but skills/%s does not exist", name, name)
		}
	}
	for _, name := range gatedInfraSkills {
		if !shipped[name] {
			t.Errorf("gatedInfraSkills names %s, but skills/%s does not exist", name, name)
		}
	}
}

// TestFindingEvidenceSkillVisibilityIncludesPlannerAndMainagent proves the fix
// for the second half of the stale-map bug: planner and mainagent previously had
// ZERO rows in agent_skill_visibility for any skill, so server/assembly.go's
// AgentSkillNames(a.ID) returned empty and the whole Skill-tool-wiring block
// (wireAgentAugment, db/db.go:56-74) never ran for either agent's turns. Adding
// finding-evidence to their builtinSkillVisibility entry is a one-line map
// change — no change to server/assembly.go's wiring logic is needed, because
// that logic already handles a non-empty AgentSkillNames correctly for any
// agent key; it only ever saw planner/mainagent as empty because no builtin
// skill named them.
func TestFindingEvidenceSkillVisibilityIncludesPlannerAndMainagent(t *testing.T) {
	const skill = "finding-evidence"
	wantAgents := []string{"pentest", "worker", "planner", "mainagent"}

	// Pin the map directly first.
	agents, ok := builtinSkillVisibility[skill]
	if !ok {
		t.Fatalf("builtinSkillVisibility missing %s: %v", skill, builtinSkillVisibility)
	}
	for _, want := range wantAgents {
		if !slices.Contains(agents, want) {
			t.Fatalf("builtinSkillVisibility[%s] = %v, want %q", skill, agents, want)
		}
	}

	// Then prove the seeded DB rows actually land for every one of those agents,
	// including planner and mainagent, which previously had no visibility rows
	// at all for any skill.
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	type agentState struct {
		id    int64
		names []string
	}
	var states []agentState
	for _, key := range wantAgents {
		ag, err := d.GetAgentByKey(key)
		if err != nil || ag == nil {
			t.Fatalf("agent %q missing: %v", key, err)
		}
		orig, err := d.AgentSkillNames(ag.ID)
		if err != nil {
			t.Fatalf("read original visibility for %q: %v", key, err)
		}
		states = append(states, agentState{id: ag.ID, names: orig})
	}
	t.Cleanup(func() {
		for _, st := range states {
			if err := d.SetAgentSkillVisibility(st.id, st.names); err != nil {
				t.Errorf("restore skill visibility for agent %d: %v", st.id, err)
			}
		}
		d.Close()
	})

	// Simulate an upgraded DB that never saw this skill: delete any existing
	// rows, then seed from scratch.
	if err := d.DeleteSkillVisibility(skill); err != nil {
		t.Fatal(err)
	}
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seedBuiltinSkillVisibility: %v", err)
	}
	for _, key := range wantAgents {
		ag, err := d.GetAgentByKey(key)
		if err != nil || ag == nil {
			t.Fatalf("agent %q missing: %v", key, err)
		}
		names, err := d.AgentSkillNames(ag.ID)
		if err != nil {
			t.Fatalf("AgentSkillNames(%q): %v", key, err)
		}
		if !slices.Contains(names, skill) {
			t.Fatalf("agent %q missing %s after seed: %v (planner/mainagent must get a non-empty "+
				"skill set so server/assembly.go's Skill-tool-wiring block runs for their turns)",
				key, skill, names)
		}
	}
}

// testSkillVisibilitySeedAndToggleOff checks, for one built-in skill, that
// startup seeding binds it to pentest and worker and that an explicit
// toggle-off survives the next seed.
func testSkillVisibilitySeedAndToggleOff(t *testing.T, skill string) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	// Save every existing agent_skill_visibility row for this skill so any
	// configured grants on non-default agents are preserved intact on cleanup.
	type savedSkillRow struct {
		agentID int64
		enabled bool
	}
	rows, err := d.Query(`SELECT agent_id, enabled FROM agent_skill_visibility WHERE skill_name=$1`, skill)
	if err != nil {
		d.Close()
		t.Fatalf("read original visibility rows for %q: %v", skill, err)
	}
	var saved []savedSkillRow
	for rows.Next() {
		var r savedSkillRow
		if err := rows.Scan(&r.agentID, &r.enabled); err != nil {
			rows.Close()
			d.Close()
			t.Fatalf("scan original visibility row for %q: %v", skill, err)
		}
		saved = append(saved, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		d.Close()
		t.Fatalf("iterate original visibility rows for %q: %v", skill, err)
	}
	rows.Close()
	t.Cleanup(func() {
		if err := d.DeleteSkillVisibility(skill); err != nil {
			t.Errorf("clear skill visibility for %q: %v", skill, err)
		}
		for _, r := range saved {
			if err := d.ToggleSkillVisibility(r.agentID, skill, r.enabled); err != nil {
				t.Errorf("restore skill visibility (%d, %s, %v): %v", r.agentID, skill, r.enabled, err)
			}
		}
		d.Close()
	})

	// Simulate an existing DB upgraded to a release that ships the skill as
	// visible by default: deleting rows leaves "never seeded", and startup
	// seeding must bind both pentest and worker.
	if err := d.DeleteSkillVisibility(skill); err != nil {
		t.Fatal(err)
	}
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seedBuiltinSkillVisibility: %v", err)
	}
	for _, key := range []string{"pentest", "worker"} {
		ag, err := d.GetAgentByKey(key)
		if err != nil || ag == nil {
			t.Fatalf("agent %q missing: %v", key, err)
		}
		names, err := d.AgentSkillNames(ag.ID)
		if err != nil {
			t.Fatalf("AgentSkillNames(%q): %v", key, err)
		}
		if !slices.Contains(names, skill) {
			t.Fatalf("agent %q missing %s after seed: %v", key, skill, names)
		}
	}

	// Explicit toggle-off must still be respected across restarts.
	worker, err := d.GetAgentByKey("worker")
	if err != nil || worker == nil {
		t.Fatalf("worker agent missing: %v", err)
	}
	if err := d.ToggleSkillVisibility(worker.ID, skill, false); err != nil {
		t.Fatal(err)
	}
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seed after toggle-off: %v", err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); slices.Contains(names, skill) {
		t.Fatalf("seed resurrected %s for worker after toggle-off: %v", skill, names)
	}
}
