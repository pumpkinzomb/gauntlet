package sandbox

import (
	"strings"
	"sync"
)

// builtinToolInfraHosts holds exact hostnames that shipped, read-only built-in
// tools fetch from as FIXED platform infrastructure (never a target-controlled
// value). Such a host is reachable by its tool even in the required sandbox,
// independent of task scope — the same code-owned, auditable exemption class as
// the LLM API endpoint. It never widens target/attack egress: block rules
// (denyDomains/denyIPs/denyCIDRs), the Never list, management/metadata networks
// and the resolved-IP public checks in ResolveAndCheck all still apply. The set
// is process-static (populated from tool init(), not from any task or agent).
var (
	builtinToolInfraMu    sync.RWMutex
	builtinToolInfraHosts = map[string]struct{}{}
)

// RegisterBuiltinToolInfraHost registers one exact infrastructure hostname for a
// built-in tool. Call it from the tool's init(). Idempotent.
func RegisterBuiltinToolInfraHost(host string) {
	h := normalizeInfraHost(host)
	if h == "" {
		return
	}
	builtinToolInfraMu.Lock()
	builtinToolInfraHosts[h] = struct{}{}
	builtinToolInfraMu.Unlock()
}

// isBuiltinToolInfraHost reports whether host is a registered built-in-tool
// infrastructure host. Exact match only (no subdomain widening).
func isBuiltinToolInfraHost(host string) bool {
	h := normalizeInfraHost(host)
	if h == "" {
		return false
	}
	builtinToolInfraMu.RLock()
	_, ok := builtinToolInfraHosts[h]
	builtinToolInfraMu.RUnlock()
	return ok
}

func normalizeInfraHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	return strings.TrimSuffix(h, ".")
}
