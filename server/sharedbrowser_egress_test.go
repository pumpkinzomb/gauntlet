package server

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/sandbox"
	"github.com/Autumn-27/artex/traffic"
)

func requireSandbox(t *testing.T) {
	t.Helper()
	prev := agent.CurrentSandboxExecutor()
	agent.SetSandboxExecutor(&agent.SandboxExecutor{Mode: sandbox.ModeRequired})
	t.Cleanup(func() { agent.SetSandboxExecutor(prev) })
}

// In required mode an agent run never gets a browser without the task proxy.
// The operator's Start (empty holder) and sandbox-off runs still reach the
// launch, which fails here only because the executable does not exist.
func TestSharedBrowserEnsureTaskRequiresTaskProxyInSandbox(t *testing.T) {
	noProxy := func(string) (*traffic.BrowserProxy, error) { return nil, nil }
	cases := []struct {
		name    string
		factory func(string) (*traffic.BrowserProxy, error)
		taskID  string
	}{
		{"no task id", noProxy, ""},
		{"no factory", nil, "7"},
		{"capture off", noProxy, "7"},
	}
	ensure := func(t *testing.T, factory func(string) (*traffic.BrowserProxy, error), holder, taskID string) error {
		t.Helper()
		b := newSharedBrowser(context.Background(), sharedBrowserConfig{
			ProfileDir: t.TempDir(), Executable: filepath.Join(t.TempDir(), "missing-chromium"), TaskProxy: factory,
		})
		err := b.EnsureTask(context.Background(), "task-7", "", "", holder, taskID)
		if err == nil {
			t.Fatal("EnsureTask succeeded without a browser executable")
		}
		return err
	}
	for _, tc := range cases {
		t.Run("sandbox off/"+tc.name, func(t *testing.T) {
			if err := ensure(t, tc.factory, "t7/i1", tc.taskID); errors.Is(err, errSharedBrowserNoTaskProxy) {
				t.Fatalf("sandbox-off run refused: %v", err)
			}
		})
	}
	requireSandbox(t)
	for _, tc := range cases {
		t.Run("required/"+tc.name, func(t *testing.T) {
			if err := ensure(t, tc.factory, "t7/i1", tc.taskID); !errors.Is(err, errSharedBrowserNoTaskProxy) {
				t.Fatalf("agent run: %v, want errSharedBrowserNoTaskProxy", err)
			}
			if err := ensure(t, tc.factory, "", tc.taskID); errors.Is(err, errSharedBrowserNoTaskProxy) {
				t.Fatalf("operator start refused: %v", err)
			}
		})
	}
}

// The early URL check applies the task's block rules, reads them again on every
// call, and refuses everything when they cannot be read.
func TestSandboxCheckBrowserInputAppliesBlockRules(t *testing.T) {
	requireSandbox(t)
	var rules []sandbox.DenyRule
	var rulesErr error
	ctx := agent.WithSandboxRunInfo(context.Background(), agent.SandboxRunInfo{
		TaskID: "7", ScopeCIDRs: []string{"203.0.113.0/24"},
		ResolveDeny: func(context.Context) ([]sandbox.DenyRule, error) { return rules, rulesErr },
	})
	check := func(ctx context.Context, url string) error {
		return sandboxCheckBrowserInput(ctx, "mcp__browser__browser_navigate", json.RawMessage(`{"url":"`+url+`"}`))
	}
	if err := check(ctx, "http://203.0.113.7/"); err != nil {
		t.Fatalf("in-scope target refused: %v", err)
	}
	rules = []sandbox.DenyRule{{Kind: "exact_ip", Pattern: "203.0.113.7"}}
	if err := check(ctx, "http://203.0.113.7/"); err == nil || !strings.Contains(err.Error(), "block") {
		t.Fatalf("blocked target: %v, want a block rule refusal", err)
	}
	if err := check(ctx, "http://203.0.113.8/"); err != nil {
		t.Fatalf("target beside the block rule refused: %v", err)
	}
	if err := check(ctx, "http://198.51.100.1/"); err == nil {
		t.Fatal("out-of-scope target allowed")
	}
	rulesErr = errors.New("database down")
	if err := check(ctx, "http://203.0.113.8/"); err == nil {
		t.Fatal("target allowed although the block rules could not be read")
	}
	if err := check(context.Background(), "http://203.0.113.8/"); err == nil {
		t.Fatal("target allowed without a task sandbox context")
	}
}
