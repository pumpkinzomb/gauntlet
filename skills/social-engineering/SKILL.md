---
name: social-engineering
description: "Invoke this skill when planning or executing an authorized phishing or social-engineering assessment: pretext and campaign design, lookalike-domain and credential-harvest infrastructure patterns, MFA-fatigue/push-bombing, quishing, HTML-smuggling and PDF lure concepts, device-code phishing, and the deconfliction required before any send."
---

# Social Engineering (phishing-campaign methodology)

This skill documents how an authorized phishing or social-engineering engagement is planned and run: pretext design, campaign structure, lookalike-domain and infrastructure patterns, credential-harvest landing-page concepts, and the lure classes a written engagement might call for. It is methodology, not a phishing kit — GAUNTLET agents do not stand up live phishing infrastructure or send mail to real people. The output of this skill is a plan, a set of artifacts described at the concept level, and the deconfliction and reporting discipline around them.

This skill never targets a real, named individual or organization. Every example here uses placeholders (`{target_org}`, `{employee_name}`, `{lure_domain}`). Using this skill against anyone requires a specific, written, signed authorization that names the social-engineering vector explicitly. A pentest SOW that authorizes network or application testing does not, by default, authorize phishing — many SOWs exclude it on purpose. Don't infer social-engineering scope from the presence of other scope.

Attribution: adapted from the `phisher` skill of [BitterSecurity/Decepticon](https://github.com/BitterSecurity/Decepticon) (Apache-2.0 License).

## Boundaries

- No step in this skill runs against a real person without a written, signed authorization that names the social-engineering vector explicitly. "We're testing their network" does not cover phishing their staff.
- Target lists are limited to the population the engagement scope statement actually lists. No scope creep to "similar" organizations, to departments not named, or to employees' personal or family accounts.
- Deconfliction with the client's security/IR team happens before launch, every time: the blue team or IR contact acknowledges the campaign's metadata (target population, send window, pretext class, lure domain) in writing before the first message goes out. Agree a kill switch and a stop condition before launch, not during an incident.
- No real individual's or organization's name appears anywhere in this document, in planning notes, or in generated artifacts used as examples. Use placeholders.
- Credentials or tokens harvested during a simulation are sensitive data. Handle them like any other sensitive finding: report susceptibility in aggregate to the client, never retain or reuse them beyond proving the susceptibility, and purge them on the engagement's agreed schedule.
- If a real user falls for the lure during an authorized engagement, the engagement's responsible-disclosure/debrief process governs what happens next — not the tester taking the harvested credential further. Post-click actions (logging into the account, pivoting with a captured session) require the SOW to say so explicitly.
- Never launch a campaign against a target that isn't explicitly listed in the engagement scope statement, even if it looks like an obvious extension of what's already in scope.

## Phase checklists

### Campaign planning

- [ ] pretext grounded in a business process the target population actually experiences (an in-progress SSO migration, open enrollment, a vendor-tool rollout, a real event from OSINT) — not a generic template
- [ ] sender persona checked against the RoE: internal-employee impersonation only if the written scope allows it
- [ ] target list pulled from the authorized population only, first wave kept small (1-3 recipients) to validate deliverability and the detection window before scaling
- [ ] VIP exclusions and any `out_of_scope` list cross-checked against the target list
- [ ] send window and timeline set, and nothing proceeds to infrastructure setup until deconfliction sign-off is in hand

### Infrastructure setup

- [ ] lookalike domain chosen as a combosquat (`{target_org}-portal.example`) over a raw typo where possible — more plausible to a human skim; Unicode/punycode homographs only when the written RoE allows them, since they carry a materially higher chance of being confused with unrelated third-party brands
- [ ] domain aged and categorized before use: a same-day registration gets flagged by reputation and URL-categorization systems that an aged, categorized domain sails past — stand the domain up with enough lead time for this to matter, and record the registration date for the deconfliction handoff
- [ ] mail-sending infrastructure has SPF, DKIM, and DMARC configured and verified with a test send to a controlled mailbox before any real send — misaligned auth gets the mail dropped or landed in spam, which just burns the campaign without testing anything
- [ ] landing-page hosting stood up with credential capture off by default, turned on only for the specific objective, and a redirect to the real login page after submission
- [ ] kill-switch path tested end to end: repoint the domain, disable the landing page, or pause the campaign, within the window promised to the client

### Lure construction

Describe and build each lure class as a concept demonstrating a specific bypass or a specific human behavior — not a live exploit kit. No step here produces a dropper or a working malware payload.

- [ ] **HTML smuggling** — the concept: a payload is reconstructed client-side from a JavaScript blob rather than transiting the wire as a file type, so MIME-based email-gateway inspection sees only `text/html`. What it tests: attachment-type gateway coverage, not the payload itself.
- [ ] **PDF lure** — the concept: a link-only PDF (no macro, no embedded script) passes most sandbox detonation because the document itself is benign. What it tests: whether a user clicks an embedded link inside a document styled as a business notification, not exploit resistance.
- [ ] **QR-code phishing (quishing)** — the concept: the destination URL never appears as scannable text, so URL-scanning gateways that parse hyperlinks have nothing to parse; the click also moves to the target's personal mobile device, outside the corporate network and its controls. What it tests: gateway coverage of image-embedded links and off-network click behavior.
- [ ] **Device-code phishing (social angle only)** — the concept: the target is talked into entering an attacker-obtained device code at the real identity provider's login page, so from the target's perspective they authenticated somewhere legitimate. What it tests: whether "the URL in the address bar is real" training is enough, since here it is — the gap is verification-code hygiene, not domain-spotting.
- [ ] **MFA-fatigue / push-bombing (social angle only)** — the concept: a user who already holds compromised credentials is pushed repeated MFA prompts, often paired with a vished call posing as IT support, until fatigue or social pressure produces an approval. What it tests: whether users treat an MFA prompt as something to verify rather than something to dismiss, and whether the help desk's identity-verification process would catch an impersonation call. This is a social-engineering test of human behavior and process, not an automated credential-stuffing or account-lockout exercise — and it still requires valid credentials obtained through an already-authorized step.
- [ ] every constructed artifact (email template, PDF, QR image, landing page) uses placeholder branding and names until the client supplies and signs off on their actual assets
- [ ] nothing built in this phase embeds a live payload — the deliverable is a demonstration of the social or technical bypass, not a working dropper

### Execution and tracking

- [ ] send rate matches the pace the engagement agreed (a stealth engagement sends far slower than a standard one)
- [ ] telemetry captured for every message: sent, opened, clicked, credential-submitted, with timestamps
- [ ] stop conditions watched during the send: a SOC inquiry, a help-desk ticket spike, or a direct request from the target org to pause
- [ ] on any stop condition, the kill switch executes within the window promised at deconfliction — no "let it run a bit longer to see what happens"

### Debrief and reporting

- [ ] susceptibility metrics (click rate, report rate, credential-submission rate) reported in aggregate only
- [ ] no individual named as having clicked or submitted credentials, unless the SOW explicitly calls for per-person follow-up (for example, mandatory remedial training) and the client has consented to that reporting granularity
- [ ] training recommendations tied to what the telemetry actually showed (a high click rate on an urgency-themed pretext points at a specific awareness gap, not a generic "be careful" note)
- [ ] any credentials or tokens harvested during the simulation purged after report delivery, per the engagement's data-handling terms

## Evidence discipline

Carry the same no-fabrication discipline into campaign reporting that GAUNTLET requires for technical findings, adapted to this domain:

- Every susceptibility number in the final report traces to actual campaign telemetry — a send-log entry, a click-log entry, a credential-submission-log entry — never an estimated or assumed rate.
- A rendered lure is not a delivered message, and a delivery event is not a human interaction. Correlate campaign, message, recipient, and event IDs with timestamps before attributing a click to a person: link scanners and mail-gateway preview bots generate opens and clicks with no human involved.
- A form submission can contain synthetic test data, and a captured token can already be expired or invalid. Check before reporting "the user fell for it" — don't count a scanner artifact as a human susceptibility event.
- Aggregate numbers only, as above — identifying which specific individual clicked is out of bounds unless the SOW explicitly calls for per-person reporting and the client has consented to that granularity.

## Tools

| Tool | Use | Notes |
|---|---|---|
| Gophish | campaign build and tracking — groups, email templates, landing pages, send/open/click/submission telemetry | the reference implementation for the execution-and-tracking phase |
| dnstwist | lookalike-domain candidate generation and scoring | generates candidates only; registration and the scope-fit decision stay with the tester, cross-checked against the authorized target brand and never a third party |
| Evilginx2 | a known class of reverse-proxy credential-and-session harvester that survives MFA by proxying the real login flow | name it as a technique class, not a default. A live deployment is meaningfully more invasive than a static landing page — it captures live session tokens, not just a password — and needs its own explicit line in the engagement's infrastructure authorization; don't assume it's in scope because a static-page campaign is |
| swaks (or equivalent mail-test tooling) | verify SPF/DKIM/DMARC alignment against a controlled mailbox before the real send | |
| exiftool | strip metadata from generated PDF or document lures before use | |

## Completion self-check

- [ ] written authorization naming the social-engineering vector explicitly is on file, and the client's security/IR contact has acknowledged this campaign's metadata (target population, send window, pretext class, lure domain) before anything was sent
- [ ] every target in the campaign came from the engagement's listed authorized population — no lookalike organization, no employee's personal or family accounts
- [ ] a kill switch and stop condition were agreed and tested before launch
- [ ] every example, domain, and name used while working this engagement is a placeholder, never a real org or person
- [ ] every susceptibility number in the final report traces to actual telemetry, never an assumed rate
- [ ] harvested credentials and tokens were handled as sensitive data, reported in aggregate, and purged per the engagement's data-handling terms
