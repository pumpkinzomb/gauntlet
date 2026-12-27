package server

import (
	"os"
	"reflect"
	"testing"
)

// setEgressEnv sets (or, with ok=false, unsets) ARTEX_EGRESS_ALLOWLIST and
// restores the prior state when the test ends.
func setEgressEnv(t *testing.T, val string, present bool) {
	t.Helper()
	const k = "ARTEX_EGRESS_ALLOWLIST"
	orig, had := os.LookupEnv(k)
	if present {
		os.Setenv(k, val)
	} else {
		os.Unsetenv(k)
	}
	t.Cleanup(func() {
		if had {
			os.Setenv(k, orig)
		} else {
			os.Unsetenv(k)
		}
	})
}

func TestConfiguredEgressAutoAllow_EmptyWhenUnset(t *testing.T) {
	setEgressEnv(t, "", false)
	if got := configuredEgressAutoAllow(); len(got) != 0 {
		t.Fatalf("unset env must leave auto-allow empty (deny-by-default), got %v", got)
	}
}

func TestConfiguredEgressAutoAllow_CustomOverride(t *testing.T) {
	setEgressEnv(t, " Foo.Test, bar.test\tbaz.test ", true)
	got := configuredEgressAutoAllow()
	want := []string{"foo.test", "bar.test", "baz.test"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("custom override parse: want %v, got %v", want, got)
	}
}

func TestConfiguredEgressAutoAllow_EmptyDisables(t *testing.T) {
	setEgressEnv(t, "", true)
	if got := configuredEgressAutoAllow(); len(got) != 0 {
		t.Fatalf("empty env should disable auto-allow, got %v", got)
	}
}

func TestConfiguredEgressAutoAllow_DefaultHasNoGithub(t *testing.T) {
	// "low-risk" default must not auto-allow PoC code hosts; those stay prompt-gated.
	for _, h := range recommendedEgressAutoAllow {
		if h == "github.com" || h == "api.github.com" || h == "raw.githubusercontent.com" {
			t.Fatalf("github host %q must not be in the low-risk default", h)
		}
	}
}
