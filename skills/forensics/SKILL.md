---
name: forensics
description: "Invoke this skill when the task is authorized digital-forensics analysis of provided artifacts: packet captures (Wireshark / tshark, stream follow, file and credential extraction), memory images (Volatility3: pslist, netscan, procdump), disk and filesystem timelines, file carving (binwalk, foremost, scalpel), super-timelines (Plaso / log2timeline), string and secret hunting, known-file hashing, and artifact triage. Offline analysis of evidence the operator provided or that is in task scope."
---

# Digital forensics (artifact analysis)

Under an **authorized** engagement, extract facts from provided evidence — pcaps, memory images, disk images, logs. **Offline, read-only** analysis of the evidence; no live-target interaction. Proof is the extracted artifact and the command that produced it.

---

## Boundaries and prohibitions (read before acting · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Inputs** | Only evidence files provided or in task scope | Pulling external data; treating a host seen in a pcap as in-scope to attack |
| **Method** | Offline parsing, carving, timeline building on a working copy | Modifying the original evidence; network exfiltration of extracted data |
| **Claims** | A finding only when the artifact is actually extracted and located | Claims from a tool “indicating” something without the concrete artifact |

---

## Process

### Phase 1 — Identify & preserve
Identify each artifact's type (`file`, headers) and work on a **copy**; note hashes so the original stays intact.

### Phase 2 — Pick the lane
Route by evidence type: pcap → traffic analysis; memory → Volatility3; disk → filesystem + carving + timeline; logs → super-timeline.

### Phase 3 — Extract
Pull the target fact: a transferred file, a credential, a process/connection, a deleted file, an event sequence. Carve embedded/deleted data where needed.

### Phase 4 — Correlate & report
Build a timeline where the question is “what happened”; report the extracted artifact with its exact location and the command path.

---

## Technique families

| Evidence | Techniques |
|---|---|
| **Network (pcap)** | `tshark`/Wireshark filters, follow TCP/HTTP streams, `--export-objects` file carve, credential & token extraction, TLS keylog decrypt |
| **Memory** | Volatility3 `pslist`/`pstree`/`netscan`/`cmdline`/`filescan`/`dumpfiles`/`windows.hashdump`, string hunting |
| **Disk / FS** | image mount (ro), MFT/inode timeline, `binwalk`/`foremost`/`scalpel` carving, deleted-file recovery |
| **Logs / timeline** | Plaso / log2timeline super-timeline, Windows event (EVTX) triage, auth/web log correlation |
| **Cross-cutting** | known-file hashing, `strings`/entropy, magic-byte repair |

Order: **identify/preserve → route by type → extract → correlate/report**. Record each tool run.

---

## Evidence & claims
Follow the `finding-evidence` discipline: a finding is the **extracted** artifact with its location and the producing command. A tool hit without the concrete artifact is a **lead**. Never fabricate artifacts or hashes.

---

## Attribution
Technique set adapted from the Apache-2.0 `mukul975/Anthropic-Cybersecurity-Skills` forensics skills (Volatility3 / Plaso workflows) and the MIT `briiirussell/cybersecurity-skills` disk-forensics outline, trimmed to CTF/triage essentials. Adapted text only; no code imported. Authorization and chain-of-custody / evidence guardrails are GAUNTLET house discipline.
