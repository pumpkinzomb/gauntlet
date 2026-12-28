---
name: http-desync
description: "Invoke this skill when the task is authorized testing of HTTP request smuggling / desync and HTTP-caching attacks against an in-scope target: CL.TE, TE.CL, TE.TE and CL.0 desync, HTTP/2 downgrade desync (H2.CL, H2.TE) and h2c upgrade smuggling, request tunnelling / connection-pool poisoning, web cache poisoning, web cache deception, and host-header attacks (password-reset poisoning, routing-based SSRF). Detect with differential-response and timing probes, confirm with a reproducible effect, and never poison infrastructure shared with real users."
---

# HTTP desync & caching attacks

Under an **authorized** engagement, find and prove request-smuggling / desync and HTTP-cache flaws on a front-end + back-end (or CDN + origin) chain. A smuggled or poisoned request can affect **other users of shared infrastructure**, so this family is held to a stricter discipline than ordinary injection: detect non-destructively first, confirm with the smallest reproducible effect, and never leave a shared cache or request queue in a poisoned state.

---

## Boundaries and prohibitions (read before acting · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Targets** | Only the front-end/back-end or CDN/origin chain inside the task's authorized scope | Any host outside scope; pivoting through a shared proxy to third-party origins behind it |
| **Shared infra** | Detection on an isolated/authorized target; poisoning a cache key or socket only when the effect is self-targeted and reversible | Poisoning a production cache or request queue that serves **real users**; persistent response-splitting on a live edge |
| **Techniques** | Timing/differential detection, one desync primitive at a time, self-captured smuggled request | Mass request flooding, socket exhaustion, DoS, brute force |
| **Claims** | A finding only when a **crossed boundary is observed** (your smuggled prefix is answered on another request, a poisoned response is served back, an SSRF reaches an internal host) | Claims from a timing delay alone, or from a payload “looking” accepted without a confirmed differential |

---

## Process

### Phase 1 — Map the processing chain
Identify that there **are** at least two HTTP processors (front-end + back-end, or CDN + origin): look at `Via`, `X-Cache`, `Server`, `Age`, hop latency, and behaviour differences between HTTP/1.1 and HTTP/2. Desync needs a disagreement between two parsers; caching needs a cache in front.

### Phase 2 — Non-destructive detection
Prefer **timing probes** (a deliberately malformed length makes the back-end wait) and **differential confirmation** (a follow-up request gets a response that only a desync explains). Record every probe. Do not escalate to a captured request until a differential is reproducible.

### Phase 3 — Confirm with the smallest effect
Capture **one** smuggled prefix that is answered on a request you control (self-targeted), or demonstrate one unkeyed input reflected into a cached response under a cache key you own. Stop at proof; do not widen the blast radius.

### Phase 4 — Impact & cleanup
State the realistic impact (front-end control bypass, request capture, cache poisoning reach) from the observed effect, not from theory. If any shared cache entry was created, note it and let it expire / request purge; never leave a live edge poisoned.

---

## Technique families

| Class | Key vectors |
|---|---|
| **Classic desync** | CL.TE, TE.CL, TE.TE (Transfer-Encoding obfuscation), CL.0 |
| **HTTP/2 desync** | H2.CL and H2.TE downgrade, h2c upgrade smuggling, HTTP/2 request tunnelling |
| **Connection-level** | Request tunnelling, connection-pool / keep-alive poisoning, client-side desync |
| **Cache poisoning** | Unkeyed headers/params, fat GET, cache-key normalization gaps, response splitting into the cache |
| **Cache deception** | Path-confusion, static-extension tricks, origin↔cache path-normalization mismatch |
| **Host-header** | Password-reset poisoning, routing-based SSRF, cache-key host injection |

Detection order within a class: **indicator → differential confirmation → bypass of normalizers/guards → minimal impact PoC**. Run one primitive to conclusion before switching classes; record each attempt so the same malformed request is not re-sent blindly.

---

## Evidence & claims
Follow the `finding-evidence` discipline: report a finding **only** when a boundary crossing is observed, and bind it to the exact captured request/response pair that shows the effect. A timing delay or an accepted-looking payload is a **lead**, not a finding. Never fabricate traffic ids or quotes. Keep any third-party technique notes separate from your own verified evidence.

---

## Attribution
Technique taxonomy adapted (with additions for HTTP/2 downgrade, cache deception and host-header depth) from the MIT-licensed `transilienceai/communitytools` skill set and public PortSwigger Web Security Academy research. Adapted text only; no code was imported. The authorization, shared-infrastructure and evidence guardrails above are GAUNTLET house discipline and are mandatory regardless of source.
