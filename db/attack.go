package db

import (
	"sort"
	"strings"
)

// MITRE ATT&CK technique tagging for RSI lessons.
//
// ATT&CK is an adversary-behaviour taxonomy, not a web-vulnerability taxonomy
// (that is CWE), so the mapping below is a deliberately coarse, defensible
// bridge from the vulnerability-class / technology keywords a lesson's cue and
// action carry to the Enterprise ATT&CK technique that best describes how an
// adversary would use that class. It is purely lexical and deterministic: the
// same lesson text always yields the same ordered id set, there is no model
// call (so no hallucinated id and no cost), and unknown text simply yields no
// tags. That makes tagging fully fail-safe — a lesson is never blocked, delayed,
// or altered by it; at worst it stays untagged.
//
// The ids are validated against attackTechniqueKnown by the lesson linter
// (LintAttackTechniques) before any write, so a future non-deterministic tag
// source (e.g. an LLM distiller) cannot persist a malformed or invented id.

// attackMaxTechniques bounds how many distinct techniques one lesson is tagged
// with. A single lesson describes one method; this is a runaway guard so a
// keyword-dense action cannot bloat the array.
const attackMaxTechniques = 6

// attackKeywordTechnique maps a lowercase vulnerability-class / technology
// keyword to its Enterprise ATT&CK technique id. Multiple keywords intentionally
// share a technique (every server-side injection class is Exploit Public-Facing
// Application, T1190). Keep the keywords lowercase; matching is case-insensitive
// substring over the lesson's cue+action. Keep this list conservative: a wrong
// tag is low-harm (metadata only), but a noisy tag is still noise.
var attackKeywordTechnique = []struct{ keyword, technique string }{
	// T1190 Exploit Public-Facing Application — server-side injection / exec.
	{"sql injection", "T1190"}, {"sqli", "T1190"}, {"nosql injection", "T1190"},
	{"command injection", "T1190"}, {"os command", "T1190"},
	{"remote code execution", "T1190"}, {"rce", "T1190"},
	{"ssrf", "T1190"}, {"server-side request forgery", "T1190"},
	{"xxe", "T1190"}, {"xml external entity", "T1190"},
	{"ssti", "T1190"}, {"template injection", "T1190"},
	{"deserialization", "T1190"}, {"insecure deserialization", "T1190"},
	{"path traversal", "T1190"}, {"directory traversal", "T1190"},
	{"lfi", "T1190"}, {"local file inclusion", "T1190"},
	{"rfi", "T1190"}, {"remote file inclusion", "T1190"},
	{"file upload", "T1190"}, {"arbitrary file", "T1190"},
	{"injection", "T1190"},
	// T1189 Drive-by Compromise — client-side execution in the victim browser.
	{"xss", "T1189"}, {"cross-site scripting", "T1189"},
	{"clickjacking", "T1189"}, {"dom clobbering", "T1189"},
	// T1078 Valid Accounts — authz/authn boundary abuse that rides an account.
	{"idor", "T1078"}, {"insecure direct object", "T1078"},
	{"broken access control", "T1078"}, {"broken authentication", "T1078"},
	{"authentication bypass", "T1078"}, {"auth bypass", "T1078"},
	{"authorization bypass", "T1078"}, {"default credential", "T1078"},
	{"default cred", "T1078"},
	// T1068 Exploitation for Privilege Escalation.
	{"privilege escalation", "T1068"}, {"privesc", "T1068"},
	// T1110 Brute Force.
	{"brute force", "T1110"}, {"bruteforce", "T1110"},
	{"password spray", "T1110"}, {"credential stuffing", "T1110"},
	// T1528 Steal Application Access Token — token/SSO material abuse.
	{"jwt", "T1528"}, {"json web token", "T1528"},
	{"oauth", "T1528"}, {"saml", "T1528"},
	{"access token", "T1528"}, {"session token", "T1528"},
	{"session fixation", "T1528"},
	// T1552 Unsecured Credentials — exposed secrets / keys at rest or in config.
	{"exposed secret", "T1552"}, {"hardcoded credential", "T1552"},
	{"hardcoded secret", "T1552"}, {"credentials in", "T1552"},
	{"api key", "T1552"}, {"exposed credential", "T1552"},
	// T1210 Exploitation of Remote Services.
	{"exploitation of remote service", "T1210"}, {"smb exploit", "T1210"},
	// T1539 Steal Web Session Cookie.
	{"session hijack", "T1539"}, {"cookie theft", "T1539"}, {"steal cookie", "T1539"},
	// T1562 Impair Defenses — security-control / header weaknesses.
	{"cors misconfiguration", "T1562"}, {"security header", "T1562"},
	// T1071 Application Layer Protocol — request smuggling / desync.
	{"request smuggling", "T1071"}, {"http desync", "T1071"},
	// T1557 Adversary-in-the-Middle.
	{"open redirect", "T1557"}, {"host header injection", "T1557"},
}

// attackTechniqueKnown is the set of ids the mapping can emit; the linter uses it
// to reject any id (from any source) that is not one we recognise. Built from
// attackKeywordTechnique so the two can never drift apart.
var attackTechniqueKnown = func() map[string]bool {
	m := make(map[string]bool)
	for _, kt := range attackKeywordTechnique {
		m[kt.technique] = true
	}
	return m
}()

// MapAttackTechniques returns the sorted, de-duplicated set of Enterprise ATT&CK
// technique ids whose keywords appear in text (a lesson's cue+action). It is
// deterministic and allocation-light, never errors, and returns nil for empty or
// unrecognised text so the caller can treat "no tags" as the normal case.
func MapAttackTechniques(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	low := strings.ToLower(text)
	seen := make(map[string]bool)
	var out []string
	for _, kt := range attackKeywordTechnique {
		if seen[kt.technique] {
			continue
		}
		if strings.Contains(low, kt.keyword) {
			seen[kt.technique] = true
			out = append(out, kt.technique)
		}
	}
	sort.Strings(out)
	if len(out) > attackMaxTechniques {
		out = out[:attackMaxTechniques]
	}
	return out
}
