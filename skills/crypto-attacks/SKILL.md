---
name: crypto-attacks
description: "Invoke this skill when the task is authorized cryptographic attack analysis of in-scope artifacts or oracles: CBC padding-oracle decryption, RSA attacks (low-exponent / Hastad broadcast, common-modulus, Wiener small-d, partial-key / Coppersmith), ECB cut-and-paste and CBC bit-flipping, hash length-extension, ECDSA/DSA nonce (k) reuse, weak-PRNG (Mersenne Twister) prediction, and AES-CTR / stream-cipher keystream reuse. Offline mathematical analysis of provided ciphertext, keys, or an in-scope oracle; no brute force of strong modern keys."
---

# Cryptographic attacks

Under an **authorized** engagement, recover plaintext, forge tokens, or predict values by exploiting a **flawed construction or protocol use** — not by brute-forcing sound cryptography. Proof is the recovered secret / forged artifact verified against the target.

---

## Boundaries and prohibitions (read before acting · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Targets** | Provided artifacts and in-scope oracles only | Any key/ciphertext outside the task scope |
| **Method** | Exploiting structural weakness (bad padding, reused nonce, small d) with offline math | Brute-forcing a well-chosen modern key; treating strong crypto as breakable by compute |
| **Oracle use** | Bounded, measured queries to an in-scope padding/timing oracle | Flooding a live oracle (DoS); hammering a production endpoint |
| **Claims** | A finding only when the secret is recovered / a forgery verifies | Claims that a scheme is “probably weak” without a working recovery |

---

## Process

### Phase 1 — Identify the construction
Name the primitive, mode and how it is used: block mode (ECB/CBC/CTR), RSA parameters (e, n, shared modulus?), signature scheme, token format, any oracle behaviour (distinct error on bad padding, timing).

### Phase 2 — Match the attack
Map the flaw to a known attack (table below). Prefer the attack that needs the fewest oracle queries.

### Phase 3 — Execute & verify
Run the recovery offline (sage / pycryptodome / sympy as self-authored scripts). Verify the recovered plaintext/forgery against the target or a known check value.

---

## Technique families

| Class | Attacks |
|---|---|
| **Block modes** | CBC padding oracle (decrypt/encrypt), ECB cut-and-paste, CBC bit-flipping, AES-CTR keystream reuse |
| **RSA** | Low-exponent / Hastad broadcast, common-modulus, Wiener small-d, partial-key / Coppersmith, Fermat close-primes |
| **Signatures/PRNG** | ECDSA/DSA nonce (k) reuse → key recovery, Mersenne Twister state recovery & prediction, LCG prediction |
| **Hashing** | Length-extension (hashpump-style) on `H(secret‖msg)` MACs |

Order: **identify construction → match attack → minimal-query recovery → verify**. Record each oracle-query budget used.

---

## Evidence & claims
Follow the `finding-evidence` discipline: report a finding only with the recovered secret or a verifying forgery, bound to the artifact/oracle interaction. A suspected weakness without recovery is a **lead**. Never fabricate recovered values.

---

## Attribution
Attack taxonomy is standard public cryptanalysis (CTF crypto canon, CryptoHack / PortSwigger-style references). No public SKILL.md source existed — authored fresh. Helper scripts are self-authored with pycryptodome/sage. Authorization and evidence guardrails are GAUNTLET house discipline.
