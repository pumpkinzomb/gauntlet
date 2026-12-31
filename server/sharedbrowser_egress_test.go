package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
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

// A run gets a token only for the browser started for its own profile and task.
// Each case is the state a run finds when another one replaced the browser
// between its EnsureTask and its IssueMCPEndpoint.
func TestSharedBrowserTokenIsBoundToTask(t *testing.T) {
	for _, tc := range []struct {
		name               string
		scope, bound       string // the running browser
		askScope, askTask  string // what the run asks for
		sandboxed, unboxed bool   // token expected with the sandbox required / off
	}{
		{"own browser", "task-1", "1", "task-1", "1", true, true},
		{"browser of another task", "task-2", "2", "task-1", "1", false, false},
		{"own profile behind another task's proxy", "task-1", "2", "task-1", "1", false, false},
		{"another profile behind the own proxy", "session-a", "1", "task-1", "1", false, false},
		{"own profile behind no task proxy", "task-1", "", "task-1", "1", false, true},
		{"operator browser", "operator", "", "task-1", "1", false, false},
		{"no task", "session-a", "", "session-a", "", false, true},
	} {
		for _, required := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "/sandbox off", true: "/required"}[required], func(t *testing.T) {
				want := tc.unboxed
				if required {
					requireSandbox(t)
					want = tc.sandboxed
				}
				b := fakeRunning()
				b.profileScope, b.boundTask = tc.scope, tc.bound
				// The proxy bookkeeping still names the asking task: it is
				// updated only after a launch and must not decide this.
				b.taskProxyTask = tc.askTask
				ep, revoke, err := b.IssueMCPEndpoint("t1/i1", tc.askScope, tc.askTask)
				t.Cleanup(func() { b.cdpProxy.Close() })
				if want {
					if err != nil || ep == "" || revoke == nil {
						t.Fatalf("own browser refused: %q, %v", ep, err)
					}
					return
				}
				if !errors.Is(err, errSharedBrowserOtherTask) || ep != "" || revoke != nil {
					t.Fatalf("got endpoint %q, err %v; want errSharedBrowserOtherTask", ep, err)
				}
				if b.cdpProxy != nil && len(b.cdpProxy.tokens) != 0 {
					t.Fatal("a refused run left a token behind")
				}
			})
		}
	}
}

// A token of a replaced browser does not reach the browser that followed, even
// before its proxy has been closed.
func TestSharedBrowserTokenDoesNotOutliveItsBrowser(t *testing.T) {
	b := fakeRunning()
	ep, _, err := b.IssueMCPEndpoint("t1/i1", "task-1", "1")
	if err != nil {
		t.Fatal(err)
	}
	old := b.cdpProxy
	t.Cleanup(old.Close)
	get := func() int {
		resp, err := http.Get(strings.Replace(strings.TrimSuffix(ep, "/devtools/browser"), "ws://", "http://", 1) + "/json/version")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(); code != http.StatusOK {
		t.Fatalf("own browser: %d", code)
	}
	b.mu.Lock()
	b.cdpProxy, b.profileScope, b.boundTask = nil, "task-2", "2"
	b.mu.Unlock()
	if code := get(); code != http.StatusServiceUnavailable {
		t.Fatalf("token of the replaced browser: %d, want 503", code)
	}
}

// The command line a start really uses: only a sandboxed task's browser is
// confined to its proxy. With the sandbox off, and for an operator's own browser,
// localhost keeps its direct route with capture on, as before.
func TestSharedBrowserConfinesOnlySandboxedTasks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the browser")
	}
	recorder, err := traffic.Open(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { recorder.Close() })
	start := func(t *testing.T, holder, taskID string) string {
		t.Helper()
		dir := t.TempDir()
		argsFile, exe := filepath.Join(dir, "args"), filepath.Join(dir, "chromium")
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\n"
		if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		b := newSharedBrowser(context.Background(), sharedBrowserConfig{
			ProfileDir: filepath.Join(dir, "profiles"), Executable: exe,
			TaskProxy: func(id string) (*traffic.BrowserProxy, error) {
				return traffic.StartBrowserProxy(traffic.BrowserProxyConfig{Traffic: recorder, TaskID: id, AllowUnauthenticated: true})
			},
		})
		if err := b.EnsureTask(context.Background(), "scope", "http://127.0.0.1:8788", "", holder, taskID); err == nil {
			t.Fatal("the fake browser started")
		}
		raw, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("the browser was not launched: %v", err)
		}
		if !strings.Contains(string(raw), "--proxy-server=http://127.0.0.1:") {
			t.Fatalf("no proxy: %s", raw)
		}
		return string(raw)
	}
	check := func(name, args string, want bool) {
		t.Helper()
		for _, flag := range []string{"--proxy-bypass-list=<-loopback>", "--webrtc-ip-handling-policy=disable_non_proxied_udp"} {
			if strings.Contains(args, flag) != want {
				t.Errorf("%s: %s present=%v, want %v", name, flag, !want, want)
			}
		}
	}
	check("sandbox off, agent run", start(t, "t7/i1", "7"), false)
	check("sandbox off, operator start for a task", start(t, "", "7"), false)
	requireSandbox(t)
	check("required, agent run", start(t, "t7/i1", "7"), true)
	// The agent run that follows reuses this browser, so it has to be confined.
	check("required, operator start for a task", start(t, "", "7"), true)
	check("required, operator's own browser", start(t, "", ""), false)
}
