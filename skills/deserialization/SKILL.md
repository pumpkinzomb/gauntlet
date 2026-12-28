---
name: deserialization
description: "Invoke this skill when the task is authorized testing of insecure deserialization / object-injection on an in-scope target across languages: Java (ysoserial, CommonsCollections/URLDNS), .NET (ysoserial.net, ViewState/Json.NET), PHP POP chains (phpggc), Python (pickle, unsafe PyYAML), Ruby (Marshal), and Node (node-serialize, vm2 escape). Identify the sink, select or build a gadget chain, detect blind cases with an out-of-band callback, and prove code execution or a data effect. Gadget tools are third-party code under the review gate."
---

# Insecure deserialization & object injection

Under an **authorized** engagement, find and prove flaws where the target deserializes attacker-controlled data into live objects. Proof is an **observed effect** (code execution, an OOB callback that fires, a file read/write, an auth bypass) — not a serialized blob being accepted.

---

## Boundaries and prohibitions (read before acting · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Targets** | Only endpoints inside the task's authorized scope | Any host outside scope; using RCE to pivot to third parties |
| **Payloads** | Minimal gadget that proves the effect (benign command / OOB ping) | Destructive commands, data wipe, ransom, mass file corruption |
| **Gadget tools** | ysoserial / ysoserial.net / phpggc etc. **only after** the `third-party-code-review` gate approves them | Running unaudited exploit jars/scripts pulled from the internet |
| **Claims** | A finding only when the effect is observed and captured | Claims from a blob being accepted, or a payload “looking” valid |

---

## Process

### Phase 1 — Find the sink
Locate where untrusted bytes are deserialized: cookies/tokens, hidden form fields, view-state, message queues, API bodies, cache entries. Fingerprint the format (magic bytes `AC ED 00 05` / `rO0` for Java, `__VIEWSTATE`, `O:`/`a:` for PHP, pickle opcodes, `BAh` for Ruby Marshal).

### Phase 2 — Select / build a gadget chain
Map the language and available libraries to a known chain. Prefer a **detection-safe** gadget first (URLDNS / DNS-only callback) to confirm deserialization before any code-exec gadget.

### Phase 3 — Confirm (incl. blind)
For blind sinks, use an OOB listener (DNS/HTTP) you control and watch for the callback. Escalate to a single minimal command-exec gadget only after the chain is confirmed.

### Phase 4 — Impact
State realistic impact from the observed effect (RCE, SSRF via gadget, auth-object forgery). Stop at proof.

---

## Technique families

| Language | Vectors |
|---|---|
| **Java** | ysoserial chains (CommonsCollections1-7, URLDNS detection), JNDI/log4shell-style lookups, custom readObject |
| **.NET** | ysoserial.net, ViewState (MAC-off / known key), Json.NET `TypeNameHandling`, BinaryFormatter |
| **PHP** | POP chains via phpggc, `__wakeup`/`__destruct` magic methods, phar:// deserialization |
| **Python** | `pickle` / `cPickle`, `yaml.load` without SafeLoader, `jsonpickle` |
| **Ruby / Node** | Ruby `Marshal.load`, Node `node-serialize` IIFE, `vm2` sandbox escape |

Detection order: **fingerprint format → DNS/OOB detection gadget → confirm → minimal code-exec PoC**. One chain to conclusion before trying another; record each attempt.

---

## Evidence & claims
Follow the `finding-evidence` discipline: report a finding only on an observed effect, bound to the captured request and the OOB/exec proof. An accepted blob is a **lead**, not a finding. Never fabricate callbacks or traffic ids.

---

## Attribution
Gadget taxonomy synthesized from public tooling docs (ysoserial, ysoserial.net, phpggc) and PortSwigger research; technique outline cross-checked against the MIT/Apache-licensed community skill sets (mention-level only). No code imported — gadget tools are fetched and audited at run time via `third-party-code-review`. Authorization and evidence guardrails are GAUNTLET house discipline.
