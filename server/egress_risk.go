package server

import (
	"net"
	"strings"
)

// Egress approval risk tiers surfaced to the operator on a scope-approval
// request. They are advisory hints only: deny-by-default and the operator's
// decision are unchanged, and the sandbox deny/Never/hard-deny guards still
// apply regardless of tier.
const (
	EgressRiskSafe    = "safe"    // recognized low-risk read-only recon/registry/vuln-db host
	EgressRiskCaution = "caution" // unrecognized host or raw IP: review before approving
	EgressRiskDanger  = "danger"  // matches an out-of-band / exfil / anonymizer pattern
)

// safeEgressSuffixes are domains whose traffic is read-only public recon,
// package-registry or vulnerability-database metadata. A host matches when it
// equals the suffix or is a sub-domain of it.
var safeEgressSuffixes = []string{
	// package registries / language ecosystems
	"npmjs.org", "nodejs.org", "pypi.org", "pythonhosted.org", "rubygems.org",
	"packagist.org", "crates.io", "go.dev", "golang.org", "maven.org",
	"maven.apache.org", "nuget.org", "metacpan.org",
	// cms / plugin ecosystems
	"wordpress.org",
	// vulnerability / weakness knowledge bases
	"nist.gov", "cve.org", "mitre.org", "first.org", "exploit-db.com",
	"cisa.gov", "snyk.io", "github.io",
}

// dangerEgressSubstrings flag hosts commonly used for out-of-band interaction,
// data exfiltration, link obfuscation or ad-hoc tunnels. A substring match is
// deliberate so look-alikes and sub-labels are caught.
var dangerEgressSubstrings = []string{
	"ngrok", "trycloudflare.com", "workers.dev", "serveo.net", "localtunnel", "loca.lt",
	"interact.sh", "oast.", "burpcollaborator", "webhook.site", "requestbin",
	"pipedream", "canarytokens", "dnslog", "requestrepo",
	"pastebin", "ghostbin", "termbin", "transfer.sh", "0x0.st", "anonfiles",
	"file.io", "gofile.io",
	"bit.ly", "tinyurl", "is.gd", "cutt.ly", "grabify", "iplogger",
}

// ClassifyScopeEgressRisk returns an advisory risk tier and a short reason for
// approving egress to host. It never blocks anything; the UI shows it so the
// operator can weigh an approval before clicking.
func ClassifyScopeEgressRisk(host string) (tier string, reason string) {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(h, "=")
	h = strings.TrimPrefix(h, "*.")
	h = strings.TrimPrefix(h, ".")
	h = strings.TrimSuffix(h, ".")
	if h == "" {
		return EgressRiskCaution, "empty or unparseable host"
	}
	for _, d := range dangerEgressSubstrings {
		if strings.Contains(h, d) {
			return EgressRiskDanger, "matches an out-of-band / exfil / anonymizer pattern (" + d + ")"
		}
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			return EgressRiskCaution, "raw internal IP (often the task target) — confirm it is in scope"
		}
		return EgressRiskCaution, "raw public IP address — review before approving"
	}
	for _, s := range safeEgressSuffixes {
		if h == s || strings.HasSuffix(h, "."+s) {
			return EgressRiskSafe, "recognized low-risk recon / registry / vuln-db host"
		}
	}
	for _, s := range recommendedEgressAutoAllow {
		if h == s {
			return EgressRiskSafe, "on the recommended low-risk auto-allow list"
		}
	}
	return EgressRiskCaution, "unrecognized host — review before approving"
}
