---
name: password-cracking
description: "Invoke this skill when a hash, Kerberos ticket, NetNTLM challenge-response, or WPA handshake/PMKID has been captured within an authorized engagement and needs identification and offline cracking: hashcat/John the Ripper attack-mode selection, wordlist and rule strategy, mask attacks, and GPU vs CPU tradeoffs."
---

# Password & Hash Cracking

This is a cross-cutting handoff skill. It does not capture anything itself —
another skill harvests a hash, ticket, or handshake and hands it here to
crack. In this repo that is `active-directory` for Kerberoasting
(`$krb5tgs$`) and AS-REP (`$krb5asrep$`) tickets; any skill that dumps
NTLM/NetNTLM hashes from a compromised host hands those off the same way.
No post-exploitation or wireless skill exists in this repo yet — if one is
added later that captures WPA handshakes or Windows/Linux hashes, it should
hand off here rather than reimplementing cracking methodology.

This skill is strictly **offline** cracking — a captured hash or handshake,
attacked at local compute speed with no target interaction. Rate-limited
guessing against a live login endpoint is a different concern: see
`api-security`'s Phase 8 (rate-limit trust confusion) for that boundary.
Don't duplicate online brute-force material here.

Attribution: adapted from the hash-cracking methodology scattered across the
credential-access, ad (kerberoasting, asrep-roasting, netexec), and wireless
(wpa2-psk, wpa3-sae, wpa-enterprise-eap) skills of
[BitterSecurity/Decepticon](https://github.com/BitterSecurity/Decepticon)
(Apache-2.0 License).

## Boundaries

- Crack only hashes/handshakes captured from systems in the engagement's
  written scope. A hash handed to you by another skill is only in scope if
  that skill's own capture was in scope — this skill does not re-check
  authorization, it inherits it.
- A cracked plaintext password is sensitive evidence. Handle it like any
  other secret: don't log it broadly, don't paste it into chat history or
  intermediate scratch files beyond what the finding needs, and redact it in
  reports beyond the minimum required to prove the crack.
- GPU time costs money and cloud GPU cracking rigs cost more. Agree the
  compute budget (hours, instance type, spend ceiling) with the engagement
  owner before spinning up a paid cloud GPU instance. Don't default to cloud
  cracking because a local CPU/GPU attempt is slow.
- Never reuse a cracked credential beyond the proof needed for the
  originating finding (e.g. one authenticated request showing access).
  Testing that password against other accounts or systems is password-reuse
  testing and needs its own explicit authorization — it is not implied by
  authorization to crack the hash.

## Phase checklists

### Phase 1: hash identification

- [ ] Identify format before picking a tool — run `hashid` or
  `hash-identifier` on an unknown string, but confirm against the table
  below since auto-identifiers guess from shape alone and collide on
  several formats (e.g. generic 32-hex could be NTLM or MD5).
- [ ] Confirm the capturing skill's own documented format first — it's
  usually already named (Impacket and Rubeus print `$krb5tgs$`/`$krb5asrep$`
  headers; Responder writes NetNTLMv2 in `user::domain:challenge:ntproofstr:response`
  shape; `hcxpcapngtool` always emits hashcat mode 22000).

| Format | hashcat `-m` | John `--format` | Typical source |
|---|---|---|---|
| NTLM | `1000` | `nt` | SAM dump, secretsdump, DCSync |
| NetNTLMv2 | `5600` | `netntlmv2` | Responder capture, rogue EAP MSCHAPv2 |
| NetNTLMv1 † | `5500` | `netntlm` | Legacy Responder capture |
| Kerberoast TGS, RC4 (etype 23) | `13100` | `krb5tgs` | GetUserSPNs.py, Rubeus |
| Kerberoast TGS, AES256 (etype 18) | `19700` | `krb5tgs` | GetUserSPNs.py on AES-only domains |
| AS-REP Roast (etype 23) | `18200` | `krb5asrep` | GetNPUsers.py |
| LM | `3000` | `lm` | Legacy systems |
| Domain Cached Credentials | `1100` | `mscache` | SECURITY hive |
| Domain Cached Credentials 2 | `2100` | `mscache2` | SECURITY hive, modern Windows |
| bcrypt † | `3200` | `bcrypt` | App-layer password stores |
| sha256crypt † | `7400` | `sha256crypt` | `/etc/shadow` (Linux) |
| sha512crypt † | `1800` | `sha512crypt` | `/etc/shadow` (Linux, common default) |
| WPA/WPA2 PMKID + 4-way handshake | `22000` | — | `hcxpcapngtool` output (`.hc22000`) |

† Not present in the Decepticon source material this skill was adapted from —
supplied from general hashcat/John knowledge. Verify against
`hashcat --help | grep -i <name>` before relying on it for a report.

### Phase 2: wordlist strategy

- [ ] Check what's actually available before assuming a base list exists.
  GAUNTLET's bundled `wordlists/` (`api.txt`, `common.txt`, `params.txt`,
  `subdomains.txt`, see `wordlists/README.md`) are web-content discovery
  lists for `ffuf` — they are the wrong category for password cracking and
  contain no password material. A rockyou-class base list and hashcat rule
  files (`best64.rule`, `OneRuleToRuleThemAll.rule`, `d3ad0ne.rule`) are
  **not bundled** in this repo. If the task environment doesn't already have
  them mounted (check `/usr/share/wordlists/` and
  `/usr/share/hashcat/rules/`, the standard Kali paths), tell the operator
  what's missing and let them fetch or mount a cracking-specific wordlist
  set — this is a separate operator step, the same way `api-security`'s
  larger tiers need `wordlists/fetch-seclists.sh` run first.
- [ ] Start with the base dictionary (rockyou.txt or equivalent) before any
  custom list — it is the highest-yield first attempt for consumer and
  reused passwords.
- [ ] Build a targeted/custom wordlist from OSINT when the base list misses:
  company name, product names, season + year patterns, and default
  install passwords are the dominant pattern for service-account and
  Kerberoastable passwords (`SQLSvc2024!`, `IISWinter25`-style). Seed
  usernames for zero-auth scenarios (AS-REP roasting without LDAP access)
  from LinkedIn-derived name patterns, GitHub commit emails, and HIBP/leak
  data only where the engagement authorizes third-party breach lookups.
- [ ] Apply rule-based mangling on top of the base list before trying a
  bigger raw list — `best64.rule` for a fast pass, `OneRuleToRuleThemAll.rule`
  for a thorough one, `d3ad0ne.rule` when the password is expected to follow
  a numeric/date pattern.
- [ ] Use mask attacks (`-a 3`) when the target's password policy is known
  (e.g. `?u?l?l?l?l?l?d?d?d?d?s` for Capitalized + 4 digits + symbol) instead
  of brute-forcing the full keyspace blind.
- [ ] Use hybrid attacks (`-a 6` dict+mask, `-a 7` mask+dict) to append or
  prepend a small mask onto every dictionary word — effective against
  "word + year" or "word + digits" policies without the cost of a full mask.

### Phase 3: attack execution

- [ ] Escalate in this order and stop at the first one that cracks it:
  dictionary → rule-mangled dictionary → targeted/OSINT wordlist → mask →
  full brute-force. Each step is strictly more expensive than the last;
  running brute-force first wastes the compute budget on a search a cheap
  dictionary pass would have won.
- [ ] Pick the tool for the format, not by default: hashcat for anything
  GPU-accelerable (NTLM, NetNTLM, Kerberos, WPA) — GPU throughput beats CPU
  by one to three orders of magnitude on these. John the Ripper for formats
  hashcat doesn't cover well or where a CPU-only box is all that's
  available; its `--format` table maps to the same hash types.
- [ ] Time-budget every attempt before starting it. Agree a wall-clock or
  cost ceiling per hash (minutes for a dictionary+rules pass, hours for a
  mask attack) with the engagement owner. When the ceiling is hit without a
  crack, report it as inconclusive — not as a negative finding that the
  password is strong.

### Phase 4: results handling

- [ ] A crack is confirmed only when hashcat/John reports the plaintext
  that actually re-hashes to the input hash (`--show` after a run, or the
  live `Cracked` line) — not a plausible-looking guess.
- [ ] Watch for hash collisions on weak/legacy formats (LM, raw MD5-class):
  a cracked value that doesn't correspond to a real-looking password is a
  false positive, not a crack. Discard it and keep searching.
- [ ] This skill produces a cracked-credential artifact, not a finding. The
  privilege/access finding belongs to whichever skill identified the attack
  surface (e.g. `active-directory` reports the Kerberoastable-SPN finding;
  this skill only supplies the plaintext that proves impact). Hand the
  plaintext back to the originating skill's evidence flow — see
  `finding-evidence` for how that evidence gets bound to a reproducible
  report.

## EVIDENCE DISCIPLINE

Report a cracked password only when the full chain is reproducible: the
exact hash (or a redacted-but-matching copy), the exact hashcat/John
invocation (mode or format, wordlist/rule file or mask used), and the exact
cracked output line from the tool. Never claim a crack succeeded without
that actual tool output in hand.

Distinguish three outcomes and don't blur them:

- **Cracked** — plaintext recovered, reproducible with the invocation above.
- **Not yet cracked** — the agreed time/compute budget ran out with no hit.
  This is inconclusive, not a finding that the password is strong.
- **Out of scope to attempt** — cracking would need compute spend (cloud
  GPU hours) beyond what's authorized, or the hash type isn't in scope.
  Say so and stop; don't spend unauthorized budget to find out.

## Tools

| Tool | Use | Notes |
|---|---|---|
| hashcat | GPU-accelerated cracking, primary tool for NTLM/NetNTLM/Kerberos/WPA | `-m` selects mode (see table above), `-a` selects attack mode (`0` dict, `3` mask, `6`/`7` hybrid), `-r` adds a rule file, `--show` lists already-cracked hashes |
| John the Ripper | CPU cracking, formats/platforms hashcat doesn't cover, legacy boxes | `--format=<name>` (see table above), `--wordlist=`, `--rules` |
| hashid / hash-identifier | format recognition for an unknown hash string | confirm its guess against the table above — shape-based guessing collides on same-length formats |
| hcxtools (`hcxpcapngtool`) | converts a captured `.pcapng`/`.cap` WPA handshake or PMKID to hashcat mode 22000 | run before any WPA hashcat attempt; the capture itself comes from whichever skill ran the wireless capture |

## Completion self-check

- [ ] the hash/handshake format was confirmed against the table above, not
  assumed from the capturing tool's default output alone.
- [ ] the wordlist/rule/mask actually used is named in the report, not a
  generic "dictionary attack" description.
- [ ] every reported crack has the exact invocation and exact tool output
  attached; every non-crack is marked inconclusive or out-of-scope, not
  silently dropped.
- [ ] any cloud GPU spend was agreed with the engagement owner before it
  was incurred.
- [ ] the plaintext was handed back to the originating skill's finding, not
  reported as a finding of this skill.
