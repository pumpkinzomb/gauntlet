package agent

import (
	"context"
	"net/netip"
	"net/url"
	"testing"

	"github.com/Autumn-27/artex/sandbox"
)

// TestCVELookupHostEgressUnderRequiredSandbox proves the live fix end to end:
// cve_lookup's init() registers its fixed CVE-DB host as built-in-tool infra, so
// under a deny-by-default task egress policy that does NOT include github in scope
// (exactly the ARTEX_SANDBOX=required case that previously blocked it), the CVE
// host now resolves+passes, while an unrelated out-of-scope host is still denied.
func TestCVELookupHostEgressUnderRequiredSandbox(t *testing.T) {
	u, err := url.Parse(cveLookupBaseURL)
	if err != nil || u.Host == "" {
		t.Fatalf("parse cveLookupBaseURL: %v host=%q", err, u.Host)
	}
	cveHost := u.Host // raw.githubusercontent.com

	// Task scope contains ONLY the target; github is intentionally excluded.
	p, err := sandbox.NewEgressPolicy("cve-egress-test", []string{"target.example"}, nil, nil)
	if err != nil {
		t.Fatalf("NewEgressPolicy: %v", err)
	}
	// Inject a resolver so the test makes no real DNS/network call. Both map to
	// PUBLIC IPs so only the domain gate (not the IP check) decides the outcome.
	p.Resolver = func(ctx context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case cveHost:
			return []netip.Addr{netip.MustParseAddr("185.199.108.133")}, nil
		default:
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		}
	}
	ctx := context.Background()

	if _, err := p.ResolveAndCheck(ctx, cveHost); err != nil {
		t.Fatalf("CVE infra host %q must be allowed under required-sandbox scope, got: %v", cveHost, err)
	}
	if _, err := p.ResolveAndCheck(ctx, "evil.example"); err == nil {
		t.Fatalf("unrelated out-of-scope host must stay denied, but it was allowed")
	}
}
