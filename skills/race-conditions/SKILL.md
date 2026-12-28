---
name: race-conditions
description: "Invoke this skill when the task is authorized testing of race-condition / TOCTOU flaws on an in-scope web target: the single-packet attack (HTTP/2) and last-byte synchronization (HTTP/1 via Turbo Intruder), limit-overrun (coupon/credit/vote/balance), multi-step TOCTOU across endpoints, and session / MFA / token races. Confirm a hidden sub-state window with a reproducible double-effect; never run destructive mass-spend against live data."
---

# Race conditions & TOCTOU

Under an **authorized** engagement, find and prove race windows where concurrent requests observe a state the application assumes is serial. Proof is a **reproducible anomalous outcome** (a limit applied once is bypassed N times, two requests both win a check-then-act) — not a single fast request.

---

## Boundaries and prohibitions (read before acting · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Targets** | Only endpoints inside the task's authorized scope | Any host outside scope |
| **Effect** | The **smallest** double-effect that proves the window (e.g. redeem a test coupon twice) | Mass spend / draining real balances, vote stuffing at scale, anything irreversible on production data |
| **Volume** | A tight burst sized to hit the window (single-packet / small batch) | Sustained flooding, load testing, DoS |
| **Claims** | A finding only when the double-effect is observed and reproducible | Claims from latency alone or a one-off that will not repeat |

---

## Process

### Phase 1 — Spot candidate windows
Look for check-then-act on shared state: redeem/apply-once, balance debit, stock decrement, one-time tokens, MFA/OTP verification, account creation uniqueness, file create/move (TOCTOU).

### Phase 2 — Synchronize the burst
Use the **single-packet attack** over HTTP/2 (one TCP packet carrying many requests) or **last-byte sync** over HTTP/1 (Turbo Intruder) to deliver requests within the same sub-millisecond window. Warm the connection first.

### Phase 3 — Confirm & reproduce
Confirm the anomalous outcome and reproduce it, bounding the batch to the minimum that still triggers it. Distinguish a true race from ordinary idempotency gaps.

### Phase 4 — Impact
State realistic impact (limit bypass, double-spend, auth/OTP window) from the observed effect. Restore any test state you changed where possible.

---

## Technique families

| Class | Vectors |
|---|---|
| **Delivery** | Single-packet attack (HTTP/2), last-byte sync (HTTP/1 Turbo Intruder), connection warming |
| **Limit-overrun** | Coupon/gift-card reuse, balance/credit double-spend, stock/quota bypass, vote/like inflation |
| **TOCTOU** | Multi-step check-then-act across endpoints, file create/move/symlink windows |
| **Auth** | OTP/MFA verification race, session fixation race, uniqueness-check bypass on signup |

Order: **identify check-then-act → synchronize burst → confirm double-effect → minimal reproducible PoC**. Record each batch attempt and its outcome.

---

## Evidence & claims
Follow the `finding-evidence` discipline: report a finding only on a reproducible double-effect, bound to the captured concurrent requests and the resulting state. A single fast response is a **lead**, not a finding. Never fabricate outcomes.

---

## Attribution
Technique keyed to public PortSwigger Web Security Academy race-condition research (single-packet attack, Turbo Intruder) and cross-checked against the MIT-licensed community skill outline. Adapted text only; no code imported. Authorization, minimal-effect and evidence guardrails are GAUNTLET house discipline.
