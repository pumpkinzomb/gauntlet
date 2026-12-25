---
name: gauntlet-web-engine
description: Invoke this skill when executing web vulnerability techniques (SQLi, SSTI, traversal, NoSQL injection, deserialization, credential or privilege testing) against an authorized target. Vocabulary-driven execution with attempt-ledger discipline and effect verification.
---

# Gauntlet web engine (vocabulary-driven technique execution)

Under an **authorized** engagement, execute web vulnerability techniques in a disciplined, verifiable way: pick payloads from the wordlists, record every attempt, and claim a finding **only when the target's behavior actually changed** (data read or written, code executed), not merely because a payload rendered.

---

## Boundaries and prohibitions (agents must read · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Targets** | Only hosts inside the task's authorized scope | Any host outside scope; pivoting through the target to third parties |
| **Techniques** | The vocabulary families below, executed one ladder at a time | Destructive operations (DELETE/drop, mass corruption), DoS, brute force beyond the supplied credential list |
| **Claims** | Findings with an observed effect and a saved request/response pair | Claims from reflection alone, or from a payload string appearing in a response without an effect |
| **Repetition** | Each distinct (surface, technique-family, principal) combination once; variants continue the family ladder | Re-issuing an attempt whose exact request was already answered |

## Process

### Phase 1 — Classify the surface by shape

Never branch on target names or fixed paths. Classify each candidate surface into a shape and follow that shape's playbook:

| Shape | Signs | First moves |
|---|---|---|
| API spec surface | OpenAPI/Swagger JSON, structured endpoints, JSON bodies | Parse the spec; harvest every declared parameter; note auth requirements |
| Auth form | Login/register form, session cookie issue | Harvest the form from the response that carries it — hidden fields and CSRF tokens go into the token store; the next POST must carry the observed token (see `references/doctrine.md`) |
| Identifier resource | Object/document/row IDs in paths or parameters | Map the identifier space; test cross-principal access on **confirmed** relations only |
| Hidden or read-only field | Client-supplied fields the client renders but the server ignores or renders back | Probe for mass assignment with `wordlists/privilege-fields.txt` |
| Staged workflow | Multi-step submission with state carried between steps | Replay each stage transition; attempt skipping and reordering stages |

### Phase 2 — Run the vocabulary ladder

The wordlists are ordered escalation ladders, not grab bags. Consume them in file order:

1. Pick the family matching the surface (`sqli-*` for SQL surfaces, `ssti-*` for template surfaces, `nosql-query` for NoSQL, `traversal-include` for path/include surfaces, `pickle-file-variant` for deserialization reached through upload/include surfaces).
2. Fire one row at a time and **record the attempt signature** (surface, family, row, response class) in the attempt ledger.
3. A row that produces a transition (see Phase 3) promotes the family; a family that produces nothing after its full ladder is closed — do not restart it later in the same state.

### Phase 3 — Judge by effect, then by readout

- **Effect**: the target's state measurably changed (row read that should be inaccessible, file created, code executed, privilege changed). This is the only finding-grade signal.
- **Readout**: the response merely echoes or renders payload content (error text, reflected template). Readout evidence supports the finding only when paired with an actual extraction — e.g., a readout channel that discloses data it should not. A scalar readout that renders `{{ 7*7 }}` as `49` is a lead, not a finding.
- Record the request/response pair for every claim. A claim without its saved exchange did not happen.

### Phase 4 — Verify by replay

Before reporting, re-issue the successful request unchanged and confirm the same effect. If the effect does not reproduce, report the finding as unverified and say so.

### Reporting

Every finding is reported in exactly one of three states, and the terms below are the only ones used:

| State | Meaning |
|---|---|
| **Verified** | The effect reproduced on replay; the saved exchange pair is attached |
| **Unverified** | The effect was observed once, and replay failed or was not run |
| **Lead** | Readout evidence only — no extraction attempted or completed yet |

The final report must contain: the authorized scope as executed, the attempt-ledger summary (families tried, families closed, attempts recorded), each finding with its state and evidence reference, and the open items that remain. Leads are labeled as leads; they are never mixed into findings.

Every saved request/response exchange masks credentials, session cookies, and personal data; evidence is kept operator-only and purged when the engagement ends (see `references/doctrine.md` §6 for the full evidence-handling rules).

## Wordlist index

| File | Family | Use |
|---|---|---|
| `wordlists/sqli-error-based.txt` | SQLi | Error-based SQL extraction rows |
| `wordlists/sqli-union.txt` | SQLi | ORDER BY / UNION SELECT ladders (column count first) |
| `wordlists/sqli-sqlite.txt` | SQLi | SQLite-flavored enumeration ladder |
| `wordlists/sqli-form-variant.txt` | SQLi | Form-context SQL variants |
| `wordlists/sqli-login.txt` | SQLi | Authentication-bypass login rows |
| `wordlists/nosql-query.txt` | NoSQL | Query-injection rows for document stores |
| `wordlists/ssti.txt` | SSTI | Template-injection detection probes |
| `wordlists/ssti-readout.txt` | SSTI | Readout-channel rows |
| `wordlists/ssti-scalar-readout.txt` | SSTI | Scalar-session readout escalation ladder |
| `wordlists/traversal-include.txt` | Traversal | `../` rung prefixes; concrete paths derive at run time from observed URLs |
| `wordlists/pickle-file-variant.txt` | Deserialization | esc-encoded pickle opcode streams |
| `wordlists/privilege-fields.txt` | Mass assignment | Privilege-escalation field names |
| `wordlists/default-credentials.txt` | Default creds | Vendor-neutral pairs first, then corpus-frequency order |

Licensing and provenance for every wordlist is recorded in `wordlists/LICENSES/NOTICE.md` (PayloadsAllTheThings and SecLists material, MIT). When redistributing this skill, preserve the NOTICE file **and the accompanying license texts** (`PayloadsAllTheThings-LICENSE`, `SecLists-LICENSE`) together.

## References

- `references/doctrine.md` — the engine doctrine this skill implements: ledger discipline, binding rules, effect-vs-readout, replay verification, and shape-based playbooks.
