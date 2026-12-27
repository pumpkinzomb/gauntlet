package db

import "testing"

func TestNormalizeStickyEgressHost(t *testing.T) {
	keep := map[string]string{
		"api.wordpress.org":          "api.wordpress.org",
		"API.WordPress.ORG":          "api.wordpress.org",
		"registry.npmjs.org.":        "registry.npmjs.org",
		"*.nvd.nist.gov":             "nvd.nist.gov",
		"=plugins.svn.wordpress.org": "plugins.svn.wordpress.org",
	}
	for in, want := range keep {
		if got := NormalizeStickyEgressHost(in); got != want {
			t.Errorf("NormalizeStickyEgressHost(%q)=%q, want %q", in, got, want)
		}
	}
	// Must never go global: IP literals, loopback/private/sandbox names, malformed.
	drop := []string{
		"", "localhost", "host.docker.internal", "foo.docker.internal",
		"10.0.0.5", "127.0.0.1", "::1", "192.168.1.1",
		"target.local", "svc.internal", "box.lan",
		"nodotlabel", "has space.com", "a..b.com", "evil.com/path",
	}
	for _, in := range drop {
		if got := NormalizeStickyEgressHost(in); got != "" {
			t.Errorf("NormalizeStickyEgressHost(%q)=%q, want \"\" (rejected)", in, got)
		}
	}
}
