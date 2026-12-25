package sandbox

import (
	"context"
	"testing"
)

// The proxy container gets the variable only when the operator turned the
// feature on: with it off the environment is the one of before.
func TestDockerProxyFingerprintEnv(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	for configured, want := range map[string]string{"": "", FingerprintOff: "", FingerprintStandard: FingerprintStandard, FingerprintChrome: FingerprintChrome} {
		b, f := newFakeProxyDocker(t)
		b.cfg.EgressFingerprint = configured
		if _, err := b.Exec(context.Background(), "n1", ExecRequest{Argv: []string{"true"}, TimeoutMS: 1000}); err != nil {
			t.Fatalf("Exec: %v", err)
		}
		if got := f.envValue(EnvEgressFingerprint); got != want {
			t.Errorf("configured %q: %s = %q, want %q", configured, EnvEgressFingerprint, got, want)
		}
		if f.envValue("ARTEX_NEVER_CIDRS") == "" {
			t.Errorf("configured %q: no never-list", configured)
		}
	}
}
