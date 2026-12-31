package sandbox

import (
	"context"
	"testing"
)

// A registered built-in-tool infra host is reachable even when it is not in
// task scope, but the exemption never widens past a public destination: block
// rules, private ranges, and cloud metadata still deny, and an unregistered
// out-of-scope host stays denied even when it resolves to a public address.
func TestBuiltinToolInfraHostEgress(t *testing.T) {
	RegisterBuiltinToolInfraHost("cvedb.infra.test")
	RegisterBuiltinToolInfraHost("priv.infra.test")
	RegisterBuiltinToolInfraHost("meta.infra.test")

	p, err := NewEgressPolicy("tool-infra", []string{"allowed.example"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Resolver = tableResolver(map[string][]string{
		"cvedb.infra.test":    {"93.184.216.34"},
		"priv.infra.test":     {"10.0.0.7"},
		"meta.infra.test":     {"169.254.169.254"},
		"other.notinfra.test": {"93.184.216.34"},
	})
	ctx := context.Background()

	if _, err := p.ResolveAndCheck(ctx, "cvedb.infra.test"); err != nil {
		t.Fatalf("registered infra host denied: %v", err)
	}
	if _, err := p.ResolveAndCheck(ctx, "other.notinfra.test"); err == nil {
		t.Fatal("unregistered out-of-scope host was allowed")
	}
	if _, err := p.ResolveAndCheck(ctx, "priv.infra.test"); err == nil {
		t.Fatal("infra host resolving to a private IP was allowed")
	}
	if _, err := p.ResolveAndCheck(ctx, "meta.infra.test"); err == nil {
		t.Fatal("infra host resolving to metadata was allowed")
	}
	if !isBuiltinToolInfraHost("CVEDB.Infra.Test.") {
		t.Fatal("normalization mismatch for registered host")
	}
}
