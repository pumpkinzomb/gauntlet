# Gauntlet web engine doctrine

The operating doctrine distilled from the gauntlet engine's lab work.
The skill's SKILL.md implements this as a process; this file records
the reasoning so an agent can apply the same discipline when the
situation does not match a listed phase exactly.

## 1. The ledger comes first

Every executed attempt gets a ledger entry: the exact request, the
surface it targeted, the technique family and row, and the response
class. Two rules follow:

- **Never re-fire an attempt whose exact request was already
  answered.** Identical requests produce identical answers; re-firing
  burns rounds and budget.
- **Close families that exhausted their ladder in a given state.** If
  a family's whole vocabulary produced no transition, mark it closed
  for that state; only a *state change* (new session, new surface
  discovered, privilege change) re-opens it.

The failure mode this prevents: fixating on one technique family and
grinding it (a classic no-change loop), while three other families
never get their first row.

## 2. Transitions, not echoes

Judge every response by what changed, in this priority order:

1. Privilege or authorization change (data of another principal
   visible, action performed under another identity).
2. New surface reached (endpoint, parameter, or page not previously
   accessible).
3. Body-structure change around the injected point (rendered
   template, executed code, error text that reflects database output).
4. Declared progress (the target says the operation happened).

A response that merely echoes the payload — including computed echo
(`{{ 7*7 }}` → `49`) — is a *lead*: it says the injection point
executes, not that anything was extracted. A finding requires the
effect arm: observable data movement or state change. Pair every readout
observation with an extraction attempt through the same channel before
claiming.

## 3. Binding rules for stateful requests

- The response that carries a form is the source of truth for its
  hidden fields and CSRF tokens. Harvest from **that response**, feed
  the token store, and make the next POST carry the observed token.
  A POST that omits the observed token is a wasted attempt that
  teaches nothing new — do not interpret its 403 as a closed door.
- A single fetch can both carry a form and serve another purpose
  (e.g., an API resolver GET whose body happens to include a login
  form). Any response the observer holds is a harvest candidate; parse
  it once, store what it carries, and never re-parse a page a pass
  already handled.
- Sessions and identities are resources. Track which session carried
  which principal; cross-principal attempts are generated only for
  **confirmed** relations (same object space, shared identifier
  format), never speculatively.

## 4. Shape-based playbooks, never target names

Classify every surface by its shape (API spec, auth form, identifier
resource, hidden field, staged workflow) and follow that shape's
playbook. Branching on target names or fixed paths produces target-
specific code paths that do not transfer. In the engine's lab
measurements, the strategy layers that carried no target names
handled unfamiliar targets consistently — the shape is the unit of
knowledge, the vocabulary is the unit of execution.

## 5. Vocabulary is an escalation ladder, not a pile

Wordlist files are ordered: row 1 is the cheapest detection, each
subsequent row escalates. Fire in file order, one row per attempt,
recording the ledger entry. When a row produces a transition, the
family is promoted and the ladder continues from the next row in the
same channel. Ladder order encodes the engine's hard-won priority:
detection before extraction, cheap probes before expensive payloads,
and the file's order is the escalation priority — respect it.

## 6. Evidence discipline

- Save the full request/response pair for every claim. No pair, no
  finding.
- Re-issue the successful request before reporting (replay
  verification); report honestly when it does not reproduce.
- **Evidence hygiene.** Stored exchanges may contain credentials,
  session tokens, or personal data captured from the target. Mask
  authentication headers, cookies, and credential fields in stored
  evidence unless the raw bytes are required to verify the claim;
  keep evidence in the engagement's evidence store, visible to the
  operator only; retain it for the engagement's lifetime and purge
  with the engagement.
- The honest report includes the attempt ledger summary: what was
  tried, what was closed, and what remains open — not only the wins.
  Unverified leads are labeled as leads.

Findings are reported in exactly three states — **verified** (effect
reproduced on replay), **unverified** (effect observed once; replay
failed or not run), **lead** (readout evidence only). The wording is
fixed; do not blur the tiers.

## 7. Honesty about the receipt

The engine's core honesty rule, carried over verbatim in spirit: the
engine never asserts target knowledge it did not observe. A payload
row that happens to render is not a breach; a secret that appears in
observed bytes is a receipt. Claims live and die by observed bytes,
never by what a payload *should* have done.
