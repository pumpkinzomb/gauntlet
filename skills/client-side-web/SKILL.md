---
name: client-side-web
mcps: browser
description: "Invoke this skill when the task is authorized testing of client-side / browser-trust web vulnerabilities on an in-scope target: DOM-based XSS and sanitizer / Trusted-Types bypass, Content-Security-Policy bypass, prototype pollution (client-side gadgets and server-side pollution), postMessage abuse, CORS misconfiguration, and clickjacking. Work source-to-sink, enumerate the page's defenses before crafting payloads, and prove execution in a real browser context rather than from a reflected string."
---

# Client-side web (browser-trust vulnerabilities)

Under an **authorized** engagement, find and prove vulnerabilities that live in the **browser trust model** — code and data the page runs or trusts on the client. These do not show up as a server-side effect, so the proof is **execution or a crossed trust boundary observed in a real browser context** (use the `playwright-cli` skill to drive one), not a payload appearing in a response.

If `mcp__browser__*` tools are available, use them; otherwise playwright-cli.

---

## Boundaries and prohibitions (read before acting · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Targets** | Only origins inside the task's authorized scope | Any origin outside scope; using a found XSS to pivot to a third-party site or a real user's session |
| **Payloads** | Self-targeted proof (your own browser/session), benign markers (e.g. a controlled callback, `document.title` change) | Payloads that exfiltrate real users' data, deface, or persist in storage served to others |
| **Techniques** | One source→sink ladder at a time, defenses enumerated first | Destructive stored-XSS left in place; mass automated fuzzing of a live form |
| **Claims** | A finding only when **execution or a trust crossing is observed** (script runs, a cross-origin read succeeds, a prototype gadget fires) | Claims from reflection alone, or from a payload string in the DOM without execution |

---

## Process

### Phase 1 — Map sources and sinks
Enumerate client-controllable **sources** (`location.*`, `document.referrer`, `postMessage` data, `name`, storage, URL params) and dangerous **sinks** (`innerHTML`, `document.write`, `eval`, `setAttribute` on URL attrs, framework template sinks in React/Vue/Angular). A client-side bug is a source reaching a sink without safe handling.

### Phase 2 — Enumerate defenses **before** crafting
Read the real defenses first: CSP (`script-src`, `object-src`, `base-uri`, `nonce`, `strict-dynamic`), Trusted Types / DOMPurify, `X-Frame-Options` / `frame-ancestors`, CORS headers (`Access-Control-Allow-Origin` + `-Credentials`). Crafting a payload before knowing the policy wastes attempts and misreports impact.

### Phase 3 — Classify the sink context & craft
Match the payload to the sink context (HTML / attribute / URL / JS / CSS). Pick the minimal vector that proves execution, chaining a defense bypass only when a defense is actually present.

### Phase 4 — Validate execution & document
Confirm in a real browser (headless via `playwright-cli`): script executed, or the cross-origin read / gadget / frame action succeeded. Capture the repro steps and the observed effect; add the concrete remediation (contextual encoding, CSP tightening, origin checks).

---

## Technique families

| Class | Key vectors |
|---|---|
| **DOM XSS** | source→sink chains, `javascript:` / data URL schemes, framework sink gadgets, sanitizer (DOMPurify) and Trusted-Types bypass |
| **CSP bypass** | `unsafe-inline`, missing `object-src`/`base-uri`, JSONP & allowlisted-host gadgets, weak `nonce` reuse, `strict-dynamic` abuse |
| **Prototype pollution** | client-side gadget chains (`__proto__`/`constructor.prototype`), server-side pollution, property-injection to a sink |
| **postMessage** | missing/loose `origin` checks on receivers, insecure data handling, cross-window message injection |
| **CORS** | reflected arbitrary `Origin`, `null` origin trust, wildcard **with** credentials, pre-flight gaps |
| **Clickjacking** | framing without `frame-ancestors`/XFO, drag-and-drop & multi-step UI redress |

Within a class: **map → enumerate defenses → craft for the sink context → validate execution in a browser**. Run one ladder to conclusion before switching; record each attempt so an already-answered payload is not re-sent.

---

## Evidence & claims
Follow the `finding-evidence` discipline: report a finding **only** on observed execution / trust crossing, bound to the repro (captured request/response and, where relevant, a browser-observed effect). A reflected payload with no execution is a **lead**, not a finding. Never fabricate traffic ids, quotes, or browser output. Keep third-party technique notes separate from verified evidence.

---

## Attribution
Technique taxonomy adapted from the MIT-licensed `transilienceai/communitytools` client-side skill, extended with CSP-bypass, postMessage and Trusted-Types coverage from public PortSwigger Web Security Academy research. Adapted text only; no code was imported. The authorization, self-targeting and evidence guardrails above are GAUNTLET house discipline and are mandatory regardless of source.
