---
name: http-desync
description: "Invoke this skill when the task is authorized testing of HTTP request smuggling / desync and HTTP-caching attacks against an in-scope target: CL.TE, TE.CL, TE.TE and CL.0 desync, HTTP/2 downgrade desync (H2.CL, H2.TE) and h2c upgrade smuggling, request tunnelling / connection-pool poisoning, web cache poisoning, web cache deception, and host-header attacks (password-reset poisoning, routing-based SSRF). Detect with differential-response and timing probes, confirm with a reproducible effect, and never poison infrastructure shared with real users."
---

# HTTP desync & caching attacks

Under an **authorized** engagement, find and prove request-smuggling / desync and HTTP-cache flaws on a front-end + back-end (or CDN + origin) chain. Because a smuggled or poisoned request can reach **other users of shared infrastructure**, this family carries stricter discipline than ordinary injection: detect non-destructively first, confirm with the smallest reproducible effect, and never leave a shared cache or request queue poisoned.

**Prerequisites — both required before any probe with a persistent effect:** (1) explicit authorization for the target, and (2) confidence the target is **isolated** from real users (a dedicated/test instance, or a cache key / connection you solely control). If either is missing, limit yourself to read-only, non-persistent observation.

---

## Boundaries and prohibitions (read before acting · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Targets** | Only the front-end/back-end or CDN/origin chain inside the task's authorized scope | Any host outside scope; pivoting through a shared proxy to third-party origins behind it |
| **Shared infra** | Detection on an isolated/authorized target; poisoning a cache key or socket only when the effect is self-targeted and reversible | Poisoning a production cache or request queue that serves **real users**; persistent response-splitting on a live edge |
| **Techniques** | Timing/differential detection, one desync primitive at a time, self-captured smuggled request | Mass request flooding, socket exhaustion, DoS, brute force |
| **Claims** | A **finding** only when a trust-boundary crossing is observed on a separate request/session | Claims from a timing delay alone, or from a payload that merely looks accepted |

---

## Process

### Phase 1 — Map the chain and fingerprint the front-end
Confirm there are at least two HTTP processors (front-end + back-end, or CDN + origin) via `Via`, `X-Cache`, `Server`, `Age`, hop latency, and HTTP/1.1-vs-HTTP/2 behaviour: desync needs two parsers that disagree, caching needs a cache in front. Then fingerprint the front-end product and version — reverse-proxy / load-balancer / CDN products have documented, version-specific parsing and desync advisories, so once you identify the product + version, test the **matching** primitive rather than generic probes alone. Treat any "product X is immune" claim as a hypothesis to test, not a fact.

### Phase 2 — Non-destructive detection (timing-first, ordered)
Run timing probes before anything persistent, and run the **CL.TE probe before the TE.CL probe** — a TE.CL test can disrupt real users on a site that is actually CL.TE. A stall on one probe but not the other is an **indicator**, not a finding; record every probe so the same malformed request is not re-sent blindly.

```
# CL.TE — back-end treats the body as chunked and waits for the next chunk -> delay
POST / HTTP/1.1
Host: <target>
Content-Length: 4
Transfer-Encoding: chunked

1
A
X
```

```
# TE.CL — back-end treats the body as fixed-length and waits for more bytes -> delay
POST / HTTP/1.1
Host: <target>
Content-Length: 6
Transfer-Encoding: chunked

0

X
```

If a plain `Transfer-Encoding: chunked` is normalized away, vary it **one mutation at a time**: whitespace/tab around the name or colon, a duplicate obfuscated TE header, `identity, chunked`, case changes, or a single control byte (`0x09 0x0b 0x0c 0x7f 0xa0 0xff`) at the name / value / CRLF boundaries — front and back parsers disagree on different mutations. If the front-end speaks **HTTP/2**, also test downgrade desync (H2.CL / H2.TE) and h2c upgrade; for **CL.0**, target endpoints that ignore the body (static handlers, some redirects).

### Phase 3 — Confirm with a differential, on separate connections
Confirm with **differential responses, not timing alone**: send the attack request on one connection and a normal follow-up on a **separate** connection, and look for an effect on the follow-up that only a leaked prefix explains. Reusing one connection proves nothing. Keep the path and parameters identical to a valid request, send the follow-up immediately, and retry — a load balancer may route the two requests to different back-ends.

### Phase 4 — Prove the smallest confirmed effect
Once a differential reproduces, prefix the smuggled request onto a benign one on a dedicated connection and reach a restricted route **only as far as needed to prove reach** (self-targeted); for a cache flaw, show one unkeyed input reflected under a cache key **you own**. Stop at proof. A desync or poisoning **finding** requires the effect to cross into **another request or session** — an effect visible only on your own connection is an indicator, not a finding.

**Bounded effort.** Work one primitive to a stop condition — a confirmed finding, exhaustion of the mutation set and connection-reuse conditions, or a budget limit — then record the outcome; an **inconclusive** result (no reproducible differential) is a legitimate conclusion. Do not abandon a desync line for an unrelated bug found along the way before reaching its stop condition, and do not keep re-sending beyond it.

### Phase 5 — Impact & cleanup
State impact from the **observed** effect, not theory, and distinguish observed reach from inferred reach. If a probe created a shared cache entry or left a socket poisoned, **verify restoration** (the entry expired, or a purge succeeded); if restoration cannot be confirmed, stop and flag it in the report rather than leaving a live edge poisoned.

---

## Technique families

| Class | Key vectors |
|---|---|
| **Classic desync** | CL.TE, TE.CL, TE.TE (Transfer-Encoding obfuscation), CL.0 |
| **HTTP/2 desync** | H2.CL and H2.TE downgrade, h2c upgrade smuggling, HTTP/2 request tunnelling |
| **Connection-level** | Request tunnelling, connection-pool / keep-alive poisoning, client-side desync |
| **Cache poisoning** | Unkeyed headers/params, fat GET, cache-key normalization gaps, response splitting into the cache |
| **Cache deception** | Path-confusion, static-extension tricks, origin<->cache path-normalization mismatch |
| **Host-header** | Password-reset poisoning, routing-based SSRF, cache-key host injection |

Detection order within a class: **indicator -> differential confirmation (separate connections) -> bypass of normalizers/guards -> minimal-impact proof**. Run one primitive to its stop condition before switching classes.

---

## Evidence & claims
Follow the `finding-evidence` discipline: report a **finding** only when a trust-boundary crossing is observed, bound to the exact captured request/response pair that shows it; a timing delay or an accepted-looking payload is an **indicator**. Record the provenance of each captured artifact, redact sensitive data from quoted traffic, and never fabricate traffic ids or quotes. Keep third-party technique notes separate from your own verified evidence.

---

## Attribution
- Detection ordering (CL.TE before TE.CL) and the differential-confirmation procedure: adapted from public **PortSwigger Web Security Academy** request-smuggling research.
- The TE-obfuscation mutation set: adapted from the MIT-licensed **defparam/smuggler**.
- The phase/checklist structure and the "fingerprint first, then commit to the matching primitive" and "effect must cross a session to count" heuristics: adapted from the MIT-licensed **SnailSploit/Claude-Red** and **elementalsouls/Claude-BugHunter** skill sets.
- The family taxonomy: adapted from the MIT-licensed **transilienceai/communitytools**.

Adapted methodology only; no code was imported, and nothing here is specific to any particular target. The authorization, isolation, shared-infrastructure and evidence guardrails above are GAUNTLET house discipline and are mandatory regardless of source.
