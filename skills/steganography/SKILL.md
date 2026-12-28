---
name: steganography
description: "Invoke this skill when the task is authorized steganography and hidden-data analysis of provided media files: LSB / bit-plane analysis (zsteg, stegsolve), embedded-data tools (steghide, outguess, openstego) including passphrase wordlist cracking (stegseek), EXIF / metadata (exiftool), appended data and polyglots (binwalk, strings, file magic), audio spectrogram analysis, and QR / barcode extraction. Offline, read-only analysis of files the operator provided or that are in task scope."
---

# Steganography & hidden-data analysis

Under an **authorized** engagement, recover data hidden inside provided media. This is **offline, read-only** file analysis — no network, no target interaction. Proof is the extracted hidden content.

---

## Boundaries and prohibitions (read before acting · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Inputs** | Only files the operator provided or in task scope | Pulling arbitrary external files; treating a found URL as in-scope to hit |
| **Method** | Offline extraction, local wordlist cracking of a stego passphrase | Network exfiltration; cracking unrelated credentials |
| **Claims** | A finding only when hidden data is actually extracted | Claims that a file “looks like it has” hidden data without extraction |

---

## Process

### Phase 1 — Triage the file
`file`, magic bytes, `exiftool`, `strings`, `binwalk` — identify true type, repair a wrong extension/header, and spot appended data or an embedded archive (polyglot).

### Phase 2 — Match the carrier
Pick the technique for the medium (table below). For images try bit-planes before tool-specific extraction; for audio inspect the spectrogram.

### Phase 3 — Extract (and crack if needed)
Run the matched extractor. If a passphrase gates `steghide`/`outguess`, crack it locally with a wordlist (`stegseek`). Carve embedded files with `binwalk`/`foremost`.

### Phase 4 — Report the content
Report what was recovered and how, with the exact command path.

---

## Technique families

| Carrier | Techniques |
|---|---|
| **Images** | LSB / bit-plane (`zsteg` for PNG/BMP, `stegsolve`), `steghide`/`outguess`/`openstego` extract, palette & alpha tricks |
| **Appended / polyglot** | `binwalk`/`foremost` carving, `strings`, trailing-data after EOF marker, ZIP/PNG/JPEG polyglots |
| **Metadata** | `exiftool` EXIF/XMP/comment fields, PDF object streams |
| **Audio** | Spectrogram (Sonic Visualiser), LSB in WAV, DTMF/Morse, slowed/reversed tracks |
| **Other** | QR/barcode decode, `file`/magic-byte repair, passphrase crack via `stegseek` |

Order: **triage → match carrier → extract/crack → report content**. Record each tool run.

---

## Evidence & claims
Follow the `finding-evidence` discipline: a finding is the **extracted** hidden content with the command that produced it. A suspicious-looking file is a **lead**. Never fabricate recovered data.

---

## Attribution
Technique set is the standard public CTF forensics/stego toolchain; no public SKILL.md source existed — authored fresh. All tools are mainstream offline utilities. Authorization and evidence guardrails are GAUNTLET house discipline.
