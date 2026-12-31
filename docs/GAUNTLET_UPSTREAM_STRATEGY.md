# GAUNTLET ↔ ARTEX upstream strategy

GAUNTLET is a hard fork of [ARTEX](https://github.com/BaaRai/ARTEX) with its own
direction (RSI lesson loop, teacher/student curriculum, CTF reinforcement). This
document is the plan for staying healthy against a fast-moving upstream **without**
losing our identity.

## Goal (in priority order)

1. **Follow the ARTEX release baseline.** Rebase onto each ARTEX release so we keep
   getting its bug fixes, security hardening and infra for free, and never rot into
   an unmaintainable ancient fork. We track *releases* (`v<ARTEX>-gauntlet.<N>`), not
   raw upstream `main`. Current base: **ARTEX v0.7.2** (`0.7.2-gauntlet.1`).
2. **Selectively absorb — into ours.** GAUNTLET is the canonical path. We pull in the
   upstream improvements that serve our direction and adapt them to our codebase and
   design; we are NOT trying to re-converge onto upstream or absorb everything.
3. **Protect our differentiators.** Where our implementation *is* our path, we keep it
   even when upstream ships a parallel feature — we only replace ours if upstream's is
   clearly better *and* on-path.

The point is not “minimize divergence.” It is **lower the cost of version-following
while keeping our color.**

## Our differentiators (PROTECT)

| Asset | Modular core (new files, already isolated) | Coupling / wiring woven into upstream hot files (extraction targets) |
|---|---|---|
| **RSI lesson loop** | `agent/debrief_lessons.go`, `agent/lesson_abstract.go`, `db/lessons.go`, `db/debrief_lessons.go`, `server/lessons.go` (+tests) | `agent/{planner,worker,data_envelope}.go`, `server/{manager,server,task_llm}.go`, `db/{findings,relevance,task_outcome,notification}.go` |
| **Budget (env→DB + live per-task)** | `server/default_budget.go` + override hook `agent.SetDefaultTaskBudgetTokensOverride` | `agent/budget.go`, `server/engine_budget.go`, `server/server.go` (small — **already near-ideal; use as the template**) |
| **Skills set** | `skills/*/SKILL.md` (isolated) | `db/db.go` `builtinSkillVisibility` map literal (one in-place edit) |
| **Teacher/student + CTF harness** | `.work/` harness scripts (gitignored, external) | profile config / run wiring (inventory TODO) |
| **Safety floor** (scope-gate, deny-by-default egress, agent isolation, flag integrity) | partly `sandbox/`, egress proxy | footprint inventory TODO |

## Extraction pattern (the house model)

The budget customization is the template: upstream exposes a **registration hook**;
our module registers behavior at startup; the wiring inside upstream hot files shrinks
to a single hook call. Applying this pattern turns “180 conflicting edits” into “a
handful of one-line call sites + isolated `gauntlet/*` packages.”

Target module boundaries:

- **`gauntlet/rsi`** — consolidate the lesson core; replace the 8 wiring edits in
  planner/worker/manager/task_llm/db with hook calls. (Biggest differentiator, most
  coupling → highest value.)
- **Skills visibility** — move the `builtinSkillVisibility` map out of `db/db.go` into a
  **DB migration / seed** (upstream now has filename-ordered migrations, #2117) so it is
  additive and conflicts with nothing.
- **Branding** — centralize the scattered `gauntlet`/`GAUNTLET` strings into
  `web/src/config/app-config.ts` + `web/src/components/brand.tsx` (already the natural
  hubs).
- **Budget** — already hook-based; document it here as the reference pattern.

### Priority (conflict-heat × effort)

1. Skills visibility → migration (cheap; removes a `db/db.go` conflict point).
2. RSI wiring → hooks + `gauntlet/rsi` (most coupled, highest value).
3. Branding centralization (mechanical).
4. Budget — codify as the template (near-done).
5. Inventory + modularize the safety-floor and teacher/CTF footprints.

## Upstream-change triage (per release)

When a new ARTEX release lands, sort every change into one bucket:

1. **Baseline / infra / security / bug fixes** → take by default (this is version-following).
2. **Features that fit our path** → absorb selectively, adapted into GAUNTLET.
3. **Features irrelevant to us** (e.g. unrelated platform work) → take passively only if it
   rides the baseline; do not invest.
4. **Overlaps with a differentiator we protect** → keep ours; adopt upstream's only if
   clearly better *and* on-path.

**UI-bearing absorptions get a designer pass.** Any absorbed feature that ships UI is
re-skinned to GAUNTLET's design via a designer agent before it lands — we do not take
upstream UI as-is.

*Example — Android (worth absorbing, bucket 2):* the upstream Android feature is
**mostly backend** (APK static-surface extractor, ADB broker/relay, sandbox + agent +
db integration; `cmd/artex-adb*`, migrations). Its UI surface is small (i18n locales +
`web/src/lib`), so the designer re-skin is minor; the real work is backend integration.

## Per-release follow procedure

1. `git fetch upstream --tags` and check `git log v<current>..upstream/main` for the new
   release tag. (`upstream` = `https://github.com/BaaRai/ARTEX`, push-disabled.)
2. Rebase/merge the new ARTEX release as the baseline.
3. Re-apply protected differentiators; where they are already hooks/migrations, this is
   near-automatic. Resolve remaining conflicts **in our favor** for protected assets.
4. Run the triage checklist above on the release's new features; absorb bucket-2 items
   (designer pass for any UI).
5. Bump the version tag to `v<newARTEX>-gauntlet.<N>` and update CHANGELOG.

## Status

- `upstream` remote added (read-only). Upstream latest **release** = v0.7.2 (= our base),
  but `main` is ~663 commits ahead (unreleased). Nothing to pull until the next release;
  this document is the plan for when it lands.
