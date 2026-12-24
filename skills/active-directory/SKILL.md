---
name: active-directory
description: "Invoke this skill when the task is authorized attack-path analysis or exploitation of an Active Directory environment: Kerberoasting, AS-REP roasting, DCSync, ADCS ESC1-ESC8 (and beyond) certificate abuse, delegation attacks (unconstrained, constrained, RBCD), NTLM relay, authentication coercion (PetitPotam-style), LAPS abuse, and BloodHound-driven attack-path analysis. For a read-only audit of domain settings, signing, shares and segmentation, use ad-network-audit instead."
---

# Active Directory Attack Methodology

Active Directory engagements chain small misconfigurations — an over-delegated ACL, a forgotten template flag, a service account with a weak password — into domain compromise. BloodHound is the map; everything else in this skill is a way of turning one edge on that map into a proven, reproducible finding. The standing finding-quality gates and the adversarial gate in your system prompt apply throughout; nothing here overrides scope, authorization, or the `intercept`/`guard` approval layer.

Attribution: adapted from the `ad` skill of [BitterSecurity/Decepticon](https://github.com/BitterSecurity/Decepticon) (Apache-2.0 License).

## Boundaries (read first)

- Authorized engagement scope only: a written Rules of Engagement, test contract, or program scope statement that names the domain and the techniques in bounds. Nothing here may touch a domain, forest, or trust you were not told to touch.
- **GAUNTLET's environment reality**: GAUNTLET tasks run in a Linux container. Every technique in this skill needs an authorized Windows/AD lab or an engagement target reachable from the task environment — a domain controller to query, a Kerberos path to port 88, LDAP/LDAPS reachability. If no AD target is provisioned or reachable, say so and stop. Never simulate a Kerberos exchange, an LDAP response, or a cracked hash you did not actually produce.
- **DCSync is a privileged, high-impact action.** Pulling `krbtgt` or `Administrator` secrets from a DC is equivalent to full domain compromise and (for `krbtgt`) enables Golden Ticket persistence that survives most remediation short of a double krbtgt reset. Treat any DCSync run as requiring explicit authorization beyond general engagement scope — confirm the RoE covers replication-rights abuse before running `secretsdump.py -just-dc`, not after.
- Destructive or state-changing actions — DCSync against `krbtgt`, forging a Golden/Silver ticket, writing or editing a GPO, resetting a password, modifying `msDS-AllowedToActOnBehalfOfOtherIdentity` or a certificate template's ACL, adding a principal to a privileged group — only against objects created for the test or explicitly named in scope. Never against a real production account, group, or GPO even when the ACL would let you.
- Coercion (PetitPotam/PrinterBug/DFSCoerce/ShadowCoerce) and relay chains force a machine account to authenticate outward. Scope the target machine the same way you would scope any other action — a DC in scope is fair game, a file server that wasn't mentioned is not.
- LAPS and gMSA password reads disclose live local-admin credentials. Reading one is low-impact recon; *using* it to log into a host is a state-changing action against that host and needs the same scope check as any other lateral move.

### Evidence discipline

Every AD finding needs a replayable artifact, exactly as in [finding-evidence](../finding-evidence/SKILL.md): the exact command, the exact output — a captured Kerberos ticket hash, a DCSync-replicated secret, a minted certificate, an LDAP query result. Never fabricate or simulate output you did not actually produce.

AD artifacts are rarely HTTP traffic, so they don't bind through `traffic_search`/`bind_finding_traffic`. Record them as `record_fact` with `source=tool_output` and a verbatim `evidence` quote from the actual command output, then prove the goal from a verified `tool_output` fact with a recorded `tool_result` — not from `target_response` alone, which `finding-evidence` explicitly treats as insufficient to prove a goal.

Privilege-escalation and impersonation findings need a second, distinguishable identity where applicable. "This low-priv service account can DCSync" or "ESC1 lets any domain user mint a cert as Domain Admin" is a claim about what a low-privileged principal can do — prove it by authenticating as that actual low-priv account and running the attack from it, not by asserting the capability from a BloodHound edge or a template's ACL listing. A BloodHound path or a certipy ACL dump is a lead, not a finding, until you've exercised it from the actual low-priv identity.

## Phase checklists

### Phase 0: BloodHound — the orienting tool throughout

BloodHound describes topology and potential permissions; it does not prove a path is usable. Use it to generate candidates at every phase below, then independently validate each candidate before treating it as a finding.

- [ ] Collect: `bloodhound-python -u <user> -p <pass> -d <domain> -ns <dc_ip> -c all --zip -o bloodhound/` from Linux, or `SharpHound.exe -c All` from a Windows foothold. `-c DCOnly` is the lower-noise collection when host-level enumeration isn't in scope.
- [ ] Ingest into BloodHound CE and confirm the import actually completed — a discovered hostname or an opened GUI does not populate the graph by itself.
- [ ] Check data quality/coverage before interpreting an absent edge as "not present" rather than "not collected."
- [ ] Run targeted queries per phase below (SPNs, `dontreqpreauth`, `GetChanges`/`GetChangesAll`, delegation flags, `ReadLAPSPassword`) rather than eyeballing the whole graph.
- [ ] Re-run collection after any credential escalation — a new identity sees new edges.

### Phase 1: enumeration

- [ ] SPN-bound (Kerberoastable) accounts: `(u:User {hasspn:true})` in BloodHound, or direct LDAP (below).
- [ ] AS-REP-roastable accounts: `(u:User {dontreqpreauth:true})`.
- [ ] ADCS templates and CAs: `certipy find -u <user>@<domain> -p <pass> -dc-ip <dc_ip> -vulnerable -stdout`.
- [ ] Delegation configuration: unconstrained (`trustedfordelegation`/`unconstraineddelegation` on a computer), constrained (`AllowedToDelegate` edges / `msDS-AllowedToDelegateTo`), RBCD (`AllowedToAct` edges / `msDS-AllowedToActOnBehalfOfOtherIdentity`). `impacket-findDelegation` works without BloodHound.
- [ ] Replication-rights holders (DCSync candidates): `(n)-[:GetChanges|GetChangesAll]->(d:Domain)`.
- [ ] LAPS deployment and over-delegated readers: schema check for `ms-Mcs-AdmPwd` / `msLAPS-Password`, then `(n)-[:ReadLAPSPassword]->(c:Computer)`.
- [ ] Direct LDAP, when BloodHound access isn't available or you need to cross-check:
  ```bash
  ldapsearch -x -H ldap://<dc_ip> -D '<user>@<domain>' -w '<pass>' -b 'DC=corp,DC=local' \
    '(&(samAccountType=805306368)(servicePrincipalName=*)(!(userAccountControl:1.2.840.113556.1.4.803:=2)))' \
    sAMAccountName servicePrincipalName
  ```

### Phase 2: Kerberoasting (T1558.003)

Prerequisite: any valid domain account. No special privileges.

- [ ] Request TGS tickets for every SPN-bound account: `GetUserSPNs.py <domain>/<user>:<pass> -dc-ip <dc_ip> -request -outputfile kerb.hashes` (Impacket), or `Rubeus.exe kerberoast /outfile:k.txt /nowrap` from a Windows beachhead.
- [ ] Confirm hash format: `$krb5tgs$23$*user$domain$spn*$<ciphertext>` for RC4 (hashcat `-m 13100`), `$krb5tgs$18$*...` for AES256 (`-m 19700`) on a Win2012+ forest. RC4 is far cheaper to crack; AES-only output is a weaker finding even when the account is roastable.
- [ ] Crack offline with hashcat, or hand the hash file to the password-cracking skill's workflow if this GAUNTLET deployment has one; otherwise crack directly (`hashcat -m 13100 -a 0 kerb.hashes rockyou.txt --rules-file best64.rule`).
- [ ] Note that 4769 events with `Ticket Encryption Type=0x17` (RC4) on a forest that supports AES are the detection signature — don't request every SPN in one burst on a monitored engagement without checking the impact budget.
- [ ] A cracked service-account password is a finding only once cracked; "roastable but no crack in the engagement window" is informational, not a vulnerability.

### Phase 3: AS-REP roasting (T1558.004)

Prerequisite: none. Network reachability to a DC on TCP/UDP 88 and a username list are enough — this is a stronger pre-auth primitive than Kerberoasting because it needs no credential at all.

- [ ] Enumerate `DONT_REQ_PREAUTH` accounts via BloodHound or LDAP (Phase 1).
- [ ] Request AS-REP: `GetNPUsers.py <domain>/ -dc-ip <dc_ip> -usersfile users.txt -format hashcat -no-pass -outputfile asrep.hashes` (zero-auth path), or with creds for a more reliable enumeration pass.
- [ ] Hash format: `$krb5asrep$23$user@domain:<ciphertext>`. Crack with `hashcat -m 18200`.
- [ ] Detection signature: 4768 with `Pre-Authentication Type=0`. A username-enumeration sweep (e.g. kerbrute) generates its own 4768 spam distinct from the roast itself — budget for that noise separately if the engagement cares about it.

### Phase 4: DCSync (T1003.006) — privileged, high-impact, explicit authorization required

DCSync is not a vulnerability by itself — it's the legitimate replication mechanism DCs use. The finding is a non-DC principal holding `DS-Replication-Get-Changes` + `DS-Replication-Get-Changes-All` (GUIDs `1131f6aa-...` / `1131f6ad-...`).

- [ ] Confirm the holder from Phase 1 is not an expected DC/Domain Admin/Exchange Trusted Subsystem principal — those hold replication rights legitimately.
- [ ] Re-confirm written authorization for replication-rights abuse specifically (see Boundaries) before running the command.
- [ ] Execute from the actual low-priv identity that holds the rights, not from an already-privileged account — that's what proves the misconfiguration rather than just post-compromise activity:
  ```bash
  secretsdump.py '<domain>/<user>:<pass>@<dc_ip>' -just-dc-user krbtgt   # scope to one account first
  secretsdump.py '<domain>/<user>:<pass>@<dc_ip>' -just-dc              # full dump, only if scope allows
  ```
- [ ] Prefer `-just-dc-user` over `-just-dc` when proving the capability is the goal — smaller footprint, same proof.
- [ ] Detection signature: event 4662 on the DC with `Properties` referencing the replication GUIDs, `SubjectUserName` not a `$` computer account. This is one of the few reliably high-signal DCSync detections — expect it to fire.
- [ ] Golden Ticket forging (`ticketer.py -nthash <krbtgt_nt> -domain-sid <sid> -domain <domain> Administrator`) is a valid next step to demonstrate persistence impact, but it is itself a destructive, long-lived credential — only mint one against a test-created domain/account, record it as evidence, and don't leave it active past the engagement.

### Phase 5: ADCS ESC1-ESC8 (and beyond)

Enumerate first: `certipy find -u <user>@<domain> -p <pass> -dc-ip <dc_ip> -vulnerable -text -stdout`. Each ESC below is a distinct, checkable template or CA misconfiguration — don't report "ADCS is vulnerable," report which ESC and which template/CA.

- [ ] **ESC1** — template has `CT_FLAG_ENROLLEE_SUPPLIES_SUBJECT` set, a Client Authentication / Smart Card Logon / Any Purpose EKU, enrollment rights open to a low-priv group (Domain Users is the common case), manager approval disabled, and zero authorized signatures required. Request with `-upn administrator@<domain>` — the CA issues a cert for that UPN because the requester, not the CA, supplies the subject.
- [ ] **ESC2** — template grants the Any Purpose EKU (or no EKU restriction at all) to a low-priv enrollee. Functionally close to ESC1; the cert is usable for client auth the same way, plus whatever else Any Purpose permits.
- [ ] **ESC3** — template carries the Certificate Request Agent EKU and is enrollable by a low-priv principal. A cert from this template lets its holder act as an enrollment agent, requesting certs *on behalf of* another user — chain with a second template that accepts agent-signed requests.
- [ ] **ESC4** — the template object's ACL (not its flags) grants `WriteDacl`/`WriteOwner`/`WriteProperty`/`GenericAll` to a low-priv principal. Rewrite the template's flags into an ESC1 shape, then exploit it as ESC1.
- [ ] **ESC5** — the same class of vulnerable ACL, but on a PKI object other than the template itself: the CA's computer object, `NTAuthCertificates`, or the `Certificate Templates`/`Enrollment Services` containers. Edit the upstream object to enable a later ESC rather than editing the template directly.
- [ ] **ESC6** — the CA has `EDITF_ATTRIBUTESUBJECTALTNAME2` set. This flag makes *every* template on that CA behave like ESC1 regardless of the per-template flags — any authenticated requester can set an arbitrary SAN. Patched to require an explicit CA-side re-enable since the May 2022 updates; still worth checking, since it's sometimes turned back on for a legacy workflow.
- [ ] **ESC7** — a low-priv principal holds `ManageCA` or `ManageCertificates` on the CA itself. `ManageCA` can flip CA-wide flags (including re-enabling ESC6) or add enrollment agents; `ManageCertificates` can approve a previously denied/pending request — issue yourself an ESC1-shaped cert that a manager-approval gate would otherwise have blocked.
- [ ] **ESC8** — the CA exposes HTTP(S) web enrollment (`/certsrv/certfnsh.asp`). This has no template prerequisite: it's an NTLM relay target. Coerce a privileged machine account (commonly `DC$`) to authenticate outward, relay the authentication into the web enrollment endpoint, and receive a certificate for that machine's identity. See Phase 7 for the coercion half of this chain.
- [ ] Beyond ESC8 (ESC9-ESC15 exist and are worth a scan pass even though this skill doesn't walk each one): `certipy find -vulnerable` labels them directly. `reference.md` in this skill has the one-line misconfiguration for each.
- [ ] Authenticate with any minted cert via PKINIT: `certipy auth -pfx <cert>.pfx -dc-ip <dc_ip>` returns both a cached TGT and (for legacy compatibility) the target's NT hash — either is usable for follow-on access (pass-the-hash, DCSync, `psexec.py -k -no-pass`).
- [ ] Detection signature: event 4886 (cert requested) and 4887 (cert issued) on the CA; 4768 on the DC with certificate fields populated when `certipy auth` runs PKINIT. Loud by design — budget for it the same way as any other noisy-but-authorized step.

### Phase 6: delegation attacks (unconstrained, constrained, RBCD)

- [ ] **Unconstrained delegation** — a computer account has `TrustedForDelegation` set. Any user who authenticates *to* that computer (for any service) has their TGT cached in that computer's LSASS. Compromise the computer, then coerce a privileged account to authenticate to it (PrinterBug or similar) to capture its TGT. Flag DCs with this set as expected — the finding is a *non-DC* computer carrying it, usually a forgotten legacy app server.
- [ ] **Constrained delegation** — `msDS-AllowedToDelegateTo` lists specific SPNs an account may delegate to. Compromise that account, then chain S4U2Self (impersonate any user to yourself — no credential of theirs required) with S4U2Proxy (trade that self-ticket for a service ticket to the allowed SPN, as the impersonated user):
  ```bash
  getST.py '<domain>/<compromised_account>:<pass>' -spn '<target_spn>' -impersonate administrator -dc-ip <dc_ip>
  ```
  If protocol transition is disabled on the account, S4U2Self is unavailable and you need the impersonated user's own TGT first — rare, check `msDS-AllowedToDelegateTo` alongside the `TRUSTED_TO_AUTH_FOR_DELEGATION` UAC flag before assuming S4U2Self works.
- [ ] **Resource-based constrained delegation (RBCD)** — `msDS-AllowedToActOnBehalfOfOtherIdentity` on the *target* computer object names which principals may delegate to it; the write right lives on the target, not the delegating account. If you hold `GenericWrite`/`GenericAll` on a computer object, or can create a new computer account (`ms-DS-MachineAccountQuota` is 10 by default for any domain user), set that attribute to point at an account you control, then run the same S4U2Self + S4U2Proxy chain from your controlled account to impersonate any user against the target.
- [ ] Each of the three needs a different prerequisite check — don't report "delegation misconfigured" without saying which of the three it is and what ACL or flag you verified.

### Phase 7: coercion and relay chains

- [ ] Coercion vectors, in rough order of reliability: **PetitPotam** (MS-EFSR, `EfsRpcOpenFileRaw`, unauthenticated against unpatched targets), **PrinterBug** (MS-RPRN, needs Print Spooler running on the target and a credential), **DFSCoerce** (MS-DFSNM), **ShadowCoerce** (MS-FSRVP, patched by KB5015527).
- [ ] Stand up the relay listener before coercing: `ntlmrelayx.py -t ldap://<dc> --escalate-user <lowpriv>` or `-t http://<ca>/certsrv/certfnsh.asp --adcs --template DomainController` for the ESC8 chain, then trigger the coercion against the target machine (commonly the DC, to capture `DC$`).
- [ ] SMB signing is the gate for SMB-targeted relay: DCs require signing by default (can't relay SMB to a DC), domain workstations usually don't (`crackmapexec`/`netexec` `--gen-relay-list` finds them). LDAP/LDAPS and ADCS HTTP enrollment don't have this constraint the same way, which is why they're the common relay targets against a DC.
- [ ] The canonical high-value chain: coerce `DC$` → relay to ADCS web enrollment (ESC8) → cert for `DC$` → `certipy auth` → DCSync with the resulting TGT/hash. Record each hop's artifact separately (the coercion trigger, the relay log showing the cert issuance, the `certipy auth` output, the DCSync output) — a chain finding needs the whole chain's evidence, not just the final hash.
- [ ] Detection signature: inbound NTLM authentication from a DC to a non-domain-controller host is a strong anomaly signal (Defender for Identity flags it); LDAP relay produces 4662/5136 on the DC when the relayed session modifies its own attributes.

### Phase 8: LAPS abuse (T1555)

- [ ] Detect deployment: legacy schema attribute `ms-Mcs-AdmPwd`, or Windows LAPS (2023+) `msLAPS-Password` (plaintext JSON, requires decrypt-on-read be disabled) / `msLAPS-EncryptedPassword` (DPAPI-wrapped, needs the reader's own DPAPI master key or a configured recovery key to decrypt — a blob alone is not a usable credential).
- [ ] Find over-delegated readers via BloodHound's `ReadLAPSPassword` edge — common real-world pattern is a helpdesk or IT-ops group granted read at a high OU and inherited everywhere beneath it.
- [ ] Read as the actual holder of the right: direct LDAP, `GetLAPSPassword.py`, or `netexec`'s LAPS module.
- [ ] A read password is recon; using it to authenticate to the target host (SMB/WinRM/RDP) is a state-changing lateral move — scope-check it the same as any other access, and note that LAPS rotates (default 30 days), so demonstrate use promptly if the finding needs that extra proof step.

## Tools

| Tool | Use | Notes |
|---|---|---|
| Impacket (`GetUserSPNs.py`, `GetNPUsers.py`, `secretsdump.py`, `getST.py`, `ticketer.py`, `findDelegation.py`) | Kerberoast, AS-REP roast, DCSync, S4U delegation abuse, Golden Ticket forging | Linux-side, most reliable path for all of the above; pip-installable |
| Rubeus | Same Kerberos primitives from a Windows beachhead (`kerberoast`, `asreproast`, `s4u`, `asktgt`) | Only when a Windows foothold exists to run it from |
| BloodHound CE + SharpHound / `bloodhound-python` | Collection and attack-path analysis — the orienting tool for every phase above | Check which BloodHound runtime this GAUNTLET deployment exposes before assuming a specific tool name; a discovered host is not a populated graph |
| Certipy (ly4k) | ADCS enumeration (`find -vulnerable`) and exploitation (`req`, `auth`, `account update`) for ESC1-ESC15 | The canonical ADCS tool; verify the installed version actually labels the ESC you're chasing |
| PetitPotam / Coercer.py / dfscoerce.py / printerbug.py | Authentication coercion | `Coercer.py` is the meta-tool that tries every vector; individual scripts when you need one specific RPC call |
| Impacket `ntlmrelayx.py` | NTLM relay to LDAP/LDAPS, ADCS HTTP enrollment, SMB, MSSQL | SMB-signing status on the target gates whether SMB relay is possible |
| netexec (`nxc`, formerly CrackMapExec) | Protocol auth sweeps, built-in BloodHound collection, Kerberoast/AS-REP modules, ADCS ESC scan, LAPS read, `--gen-relay-list` | One CLI across SMB/LDAP/WinRM/MSSQL/RDP; good first move once any valid cred exists |
| hashcat | Offline cracking of Kerberoast (`-m 13100` RC4, `-m 19700` AES256), AS-REP (`-m 18200`), NetNTLMv2 (`-m 5600`) hashes | If this GAUNTLET deployment has a dedicated password-cracking skill, hand hashes off to it instead of duplicating wordlist/rule strategy here; otherwise crack directly |

`reference.md` alongside this file has the full ESC1-ESC15 misconfiguration table, hash-format quick reference, and detection event-ID table for deeper lookups.

## Completion self-check

- [ ] every phase actually run against a reachable, authorized target produced a recorded artifact (command + verbatim output) — nothing in the report is asserted from documentation or general knowledge of how the technique "should" work.
- [ ] every privilege-escalation or impersonation claim was exercised from the actual low-privileged identity it describes, not inferred from a BloodHound edge or a template ACL alone.
- [ ] DCSync, Golden Ticket forging, GPO edits, password resets, and RBCD/ACL writes ran only against objects created for the test or explicitly named in scope — none against real production principals.
- [ ] if no AD target was reachable from the task environment, that gap was reported, not worked around with a simulated result.
- [ ] each finding's evidence is a `tool_output` fact with a verbatim quote, proven via `prove_goal` from that fact rather than from an unverified `target_response`.
