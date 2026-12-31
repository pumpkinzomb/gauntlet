package server

import "testing"

func TestClassifyScopeEgressRisk(t *testing.T) {
	cases := []struct {
		host string
		want string
	}{
		{"api.wordpress.org", EgressRiskSafe},
		{"plugins.svn.wordpress.org", EgressRiskSafe},
		{"registry.npmjs.org", EgressRiskSafe},
		{"files.pythonhosted.org", EgressRiskSafe},
		{"services.nvd.nist.gov", EgressRiskSafe},
		{"cwe.mitre.org", EgressRiskSafe},
		{"=api.wordpress.org", EgressRiskSafe},
		{"*.npmjs.org", EgressRiskSafe},
		{"evil.example.com", EgressRiskCaution},
		{"203.0.113.9", EgressRiskCaution},
		{"127.0.0.1", EgressRiskCaution},
		{"", EgressRiskCaution},
		{"abcd.ngrok.io", EgressRiskDanger},
		{"webhook.site", EgressRiskDanger},
		{"x.oast.fun", EgressRiskDanger},
		{"pastebin.com", EgressRiskDanger},
		{"bit.ly", EgressRiskDanger},
		{"foo.trycloudflare.com", EgressRiskDanger},
	}
	for _, c := range cases {
		got, reason := ClassifyScopeEgressRisk(c.host)
		if got != c.want {
			t.Errorf("ClassifyScopeEgressRisk(%q)=%q, want %q", c.host, got, c.want)
		}
		if reason == "" {
			t.Errorf("ClassifyScopeEgressRisk(%q) returned empty reason", c.host)
		}
	}
}
