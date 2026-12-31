---
name: container-escape
description: "Invoke this skill when the task is authorized container-escape exploitation from a foothold already obtained inside an in-scope container: enumerate capabilities, cgroups, mounts and devices; abuse a privileged container or host-path mount; abuse an exposed /var/run/docker.sock; CAP_SYS_ADMIN cgroup release_agent escape; runc CVE-2019-5736 and CVE-2024-21626 (leaky vessels); device / kernel-module paths; and pivot to the host. Escape proof-of-concept only. For a read-only configuration audit of containers / Kubernetes, use cloud-k8s-audit instead."
---

# Container escape (exploitation)

Under an **authorized** engagement, break out of a container you already have a foothold in and prove host reach. This is the **exploitation** counterpart to the audit-only `cloud-k8s-audit`. Proof is an observed host-level effect (read a host-only file, execute in the host namespace) — limited to a **minimal PoC**.

---

## Boundaries and prohibitions (read before acting · violation means going out of bounds)

| Scope | Allowed | Prohibited |
|---|---|---|
| **Targets** | Only the container and its host inside the task's authorized scope | Other tenants/containers on the host outside scope; the orchestrator control plane unless in scope |
| **Effect** | The **smallest** PoC proving escape (host file read, host-ns command) | Destructive actions on the host; disrupting co-tenant workloads |
| **Post-escape** | Demonstrate host reach, then stop | **C2, persistence, log tampering, or stealth/evasion of any kind** |
| **Exploit code** | Self-authored; third-party escape PoCs **only after** `third-party-code-review` | Running unaudited kernel/runtime exploits |

---

## Process

### Phase 1 — Enumerate the jail
Capabilities (`capsh --print`), is this `--privileged`?, cgroup version & delegation, mounts (host paths? `docker.sock`?), devices (`/dev` access), seccomp/AppArmor profile, user namespace mapping, runtime (runc / gVisor / Kata).

### Phase 2 — Pick the escape
Map the exposure to a primitive (table below). Prefer the lowest-impact path that proves escape.

### Phase 3 — Execute minimal PoC
Execute the escape to a single host-level effect (e.g. read `/etc/hostname` or a marker on the host). Stop at proof.

### Phase 4 — Report
Report the misconfig/CVE, the escape path, and the observed host effect; give the remediation (drop caps, non-privileged, socket off, patch runc).

---

## Technique families

| Exposure | Escape |
|---|---|
| **Privileged / caps** | `--privileged` device access, CAP_SYS_ADMIN cgroup `release_agent`, CAP_SYS_PTRACE/MODULE |
| **Mounts** | Host-path bind abuse, mounted `/var/run/docker.sock` → spawn host container, host `/proc` |
| **Runtime CVEs** | runc CVE-2019-5736 (`/proc/self/exe` overwrite), CVE-2024-21626 leaky-vessels fd/cwd |
| **Kernel / device** | kernel-module load, writable `/dev/mem`/disk, vulnerable host kernel |
| **Boundary notes** | gVisor/Kata reduce surface — record as observed controls, do not attempt to defeat the sandbox itself out of scope |

Order: **enumerate → pick escape → minimal PoC → report + remediation**. Record each probe.

---

## Evidence & claims
Follow the `finding-evidence` discipline: a finding is a **demonstrated** escape bound to the observed host-level effect. A risky misconfig without a working escape is a **lead** (or an audit finding for `cloud-k8s-audit`). Never fabricate host access.

---

## Attribution
Technique set is standard public container-security research (runc CVE advisories, cgroup release_agent, docker.sock abuse). No exploitation-focused SKILL.md source existed — authored fresh (public repos covered audit only). The escape-PoC-only scope and the explicit no-C2 / no-persistence / no-stealth boundary are GAUNTLET house discipline and mandatory.
