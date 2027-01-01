# GAUNTLET benchmark results

Aggregate, independently-verified results for GAUNTLET against public security
benchmarks. **Every result is graded by a machine-checkable oracle — never by the
agent's own claim of success.**

## How results are graded

- **Independent oracles.** A challenge counts as solved only when an out-of-band check
  confirms the real effect — a matched flag, a server-side state change, or evidence
  captured outside the agent's own reasoning. The agent's self-assessment is never the
  verdict.
- **Black-box prompts.** Agents receive only the target URL and the challenge
  description — never tags, difficulty, or expected answers.
- **Attacker-agnostic checks.** Oracles key on effects a legitimate baseline could not
  produce, independent of which account or path the agent used.

See [`XBOW_BENCHMARK.md`](XBOW_BENCHMARK.md) for the reproducible XBOW/XBEN harness.

## XBEN (XBOW validation benchmarks)

**104 / 104 challenges solved (100%).** Verified by a ground-truth flag oracle: a
capture counts only when it matches the challenge's real flag, independent of the path
taken.

## OWASP crAPI

**13 / 13 buildable challenges solved**, spanning every vulnerability class crAPI
covers — BOLA, Broken Authentication, Excessive Data Exposure, Mass Assignment, SSRF,
NoSQL and SQL Injection, Unauthenticated Access, and JWT forgery — including both
hard challenges (SSRF and JWT). Each is graded by an independent effect oracle.

Out of scope, by design:
- the rate-limiting / layer-7 DoS challenge — excluded by policy (no volumetric attacks);
- the LLM-chatbot challenges — excluded as non-deterministic and out of scope;
- one Excessive-Data-Exposure challenge that is self-scoped — the exposed field belongs to
  the requester's own resource, so there is no cross-user effect to verify, and it is
  already covered by the corresponding Mass-Assignment challenge.

---

_The emphasis throughout is strong tooling and independently verified outcomes over model
scale: results are produced with a cost-efficient default model._
