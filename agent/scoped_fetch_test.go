package agent

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/internal/egressfp"
	"github.com/Autumn-27/artex/sandbox"
	"github.com/Autumn-27/artex/traffic"
	actool "github.com/Autumn-27/norma/tool"
)

var fetchProfiles = []string{sandbox.FingerprintOff, sandbox.FingerprintStandard, sandbox.FingerprintChrome}

// fetchRig runs the real command of ScopedFetch against a real egress proxy with
// the real policy and fetcher. Every dial of the proxy is recorded and lands on
// one local target.
type fetchRig struct {
	t      *testing.T
	ctx    context.Context
	proxy  *httptest.Server
	policy *sandbox.EgressPolicy

	mu     sync.Mutex
	audit  bytes.Buffer
	dials  []string
	hits   []*http.Request
	bodies []string
	execs  int
	onExec func()
}

func (f *fetchRig) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.audit.Write(p)
}

func (f *fetchRig) Exec(ctx context.Context, _ string, req sandbox.ExecRequest) (sandbox.ExecResponse, error) {
	f.mu.Lock()
	f.execs++
	f.mu.Unlock()
	if err := sandbox.ValidateExecRequest(&req); err != nil {
		return sandbox.ExecResponse{}, err
	}
	cmd := exec.CommandContext(ctx, req.Argv[0], req.Argv[1:]...)
	cmd.Env = []string{"HTTP_PROXY=" + f.proxy.URL, "NO_PROXY=*", "HOME=" + f.t.TempDir()}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return sandbox.ExecResponse{}, err
	}
	if f.onExec != nil {
		f.onExec()
	}
	return sandbox.ExecResponse{ExitCode: cmd.ProcessState.ExitCode(), Stdout: stdout.String(), Stderr: stderr.String()}, nil
}

func (f *fetchRig) CancelExec(context.Context, string, string) error { return nil }

func newFetchRig(t *testing.T, profile string) *fetchRig {
	t.Helper()
	if _, err := os.Stat("/usr/bin/curl"); err != nil {
		t.Skip("needs /usr/bin/curl, as the worker image has it")
	}
	f := &fetchRig{t: t}
	resolve := func(_ context.Context, host string) ([]netip.Addr, error) {
		addr := map[string]string{
			"never.example.com": "203.0.114.9", "loop.example.com": "127.0.0.1", "meta.example.com": "169.254.169.254",
			"blocked.example.com": "198.41.0.4",
		}[strings.TrimSuffix(host, ".")]
		if addr == "" {
			addr = "93.184.216.34"
		}
		return []netip.Addr{netip.MustParseAddr(addr)}, nil
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body bytes.Buffer
		_, _ = body.ReadFrom(r.Body)
		f.mu.Lock()
		f.hits, f.bodies = append(f.hits, r), append(f.bodies, body.String())
		f.mu.Unlock()
		if to := r.URL.Query().Get("to"); to != "" {
			status := http.StatusFound
			if r.URL.Path == "/keep" {
				status = http.StatusTemporaryRedirect
			}
			http.Redirect(w, r, to, status)
			return
		}
		switch r.URL.Path {
		case "/big":
			for range 300 {
				fmt.Fprint(w, strings.Repeat("é", 2048))
			}
		case "/binary":
			_, _ = w.Write([]byte{0xff, 0, 1})
		case "/forbidden":
			w.Header().Set(sandbox.EgressRefusalHeader, sandbox.EgressRefusalDenied)
			http.Error(w, "the target says no", http.StatusForbidden)
		default:
			fmt.Fprint(w, r.Proto)
		}
	})
	secure := httptest.NewUnstartedServer(handler)
	secure.EnableHTTP2 = true
	secure.StartTLS()
	t.Cleanup(secure.Close)
	plain := httptest.NewServer(handler)
	t.Cleanup(plain.Close)

	domains, cidrs := []string{"example.com", "*.example.com"}, []string{"203.0.114.0/24", "169.254.0.0/16"}
	deny := []sandbox.DenyRule{{Kind: "exact_domain", Pattern: "denied.example.com"}, {Kind: "exact_ip", Pattern: "198.41.0.4"}}
	pol, err := sandbox.NewEgressPolicy("7", domains, cidrs, sandbox.NewEgressLogger("7", "", f))
	if err != nil {
		t.Fatal(err)
	}
	if err := pol.SetDeny(deny); err != nil {
		t.Fatal(err)
	}
	pol.Never = []netip.Prefix{netip.MustParsePrefix("203.0.114.0/24"), netip.MustParsePrefix("169.254.0.0/16")}
	pol.Resolver = resolve
	pol.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		f.mu.Lock()
		f.dials = append(f.dials, addr)
		f.mu.Unlock()
		to := plain.Listener.Addr().String()
		if strings.HasSuffix(addr, ":443") {
			to = secure.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, to)
	}
	f.policy = pol
	proxy := sandbox.NewEgressProxy(pol)
	if profile != sandbox.FingerprintOff {
		c, err := egressfp.New(profile)
		if err != nil {
			t.Fatal(err)
		}
		c.RootCAs = x509.NewCertPool()
		c.RootCAs.AddCert(secure.Certificate())
		proxy.Fetch = func(req *http.Request, conn net.Conn) (*http.Response, string, error) {
			resp, fp, err := c.Fetch(req, conn)
			return resp, fp.String(), err
		}
	}
	f.proxy = httptest.NewServer(proxy)
	t.Cleanup(f.proxy.Close)

	SetSandboxExecutor(&SandboxExecutor{Mode: sandbox.ModeRequired, Runner: f})
	t.Cleanup(func() { SetSandboxExecutor(nil) })
	f.ctx = WithSandboxRunInfo(sandbox.WithResolver(t.Context(), resolve),
		SandboxRunInfo{TaskID: "7", ScopeDomains: domains, ScopeCIDRs: cidrs, DenyRules: deny})
	return f
}

func (f *fetchRig) call(input map[string]any) (string, bool) {
	f.t.Helper()
	raw, _ := json.Marshal(input)
	res, err := NewToolSet(nil, "worker").scopedFetchTool().Call(f.ctx, raw, &actool.ToolContext{})
	if err != nil {
		f.t.Fatal(err)
	}
	return res.Flatten(), res.IsError
}

// entries waits for n audit entries: that of an allowed request is written after
// its last byte.
func (f *fetchRig) entries(n int) (out []sandbox.EgressLogEntry) {
	f.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		out = nil
		f.mu.Lock()
		text := f.audit.String()
		f.mu.Unlock()
		for line := range strings.Lines(text) {
			var e sandbox.EgressLogEntry
			if err := json.Unmarshal([]byte(line), &e); err != nil {
				f.t.Fatal(err)
			}
			out = append(out, e)
		}
		if len(out) >= n {
			return out
		}
	}
	f.t.Fatalf("%d audit entries, want %d", len(out), n)
	return nil
}

var fetchDenials = map[string]string{
	"out of scope name":           "https://evil.test/",
	"out of scope address":        "https://93.184.216.34/",
	"never CIDR in the scope":     "https://203.0.114.9/",
	"scope name in a never CIDR":  "https://never.example.com/",
	"scope name on loopback":      "https://loop.example.com/",
	"metadata in the scope":       "https://169.254.169.254/latest/meta-data/",
	"scope name on metadata":      "https://meta.example.com/",
	"plain http to metadata":      "http://169.254.169.254/latest/meta-data/",
	"plain http never CIDR":       "http://203.0.114.9/",
	"denied name":                 "https://denied.example.com/",
	"denied address":              "https://blocked.example.com/",
	"plain http, denied name":     "http://denied.example.com/",
	"plain http, outside a scope": "http://evil.test/",
}

func TestScopedFetchDenials(t *testing.T) {
	for _, profile := range fetchProfiles {
		for name, url := range fetchDenials {
			t.Run(profile+"/"+name, func(t *testing.T) {
				f := newFetchRig(t, profile)
				if out, failed := f.call(map[string]any{"url": url}); !failed {
					t.Errorf("not refused: %s", out)
				}
				if len(f.dials) != 0 || len(f.hits) != 0 {
					t.Errorf("dialled %v, %d requests arrived", f.dials, len(f.hits))
				}
			})
		}
	}
}

// The proxy refuses the same targets when nothing in the panel does, and says so
// in the audit log.
func TestScopedFetchDenialsOfTheProxy(t *testing.T) {
	for _, profile := range fetchProfiles {
		for name, url := range fetchDenials {
			t.Run(profile+"/"+name, func(t *testing.T) {
				f := newFetchRig(t, profile)
				r, err := newScopedFetchRequest(scopedFetchInput{URL: url})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := r.exec(f.ctx); err == nil || !strings.Contains(err.Error(), "refused by the task egress proxy") {
					t.Errorf("err = %v", err)
				}
				if len(f.dials) != 0 || len(f.hits) != 0 {
					t.Errorf("dialled %v, %d requests arrived", f.dials, len(f.hits))
				}
				if e := f.entries(1)[0]; !strings.HasPrefix(e.Decision, "deny") || e.Fingerprint != "" {
					t.Errorf("audit entry %+v", e)
				}
			})
		}
	}
}

func TestScopedFetchUsesTheFingerprint(t *testing.T) {
	for profile, want := range map[string]struct{ proto, fingerprint string }{
		sandbox.FingerprintStandard: {"HTTP/1.1", "standard:go/h1"},
		sandbox.FingerprintChrome:   {"HTTP/2.0", "chrome:chrome-133/h2"},
	} {
		f := newFetchRig(t, profile)
		out, failed := f.call(map[string]any{"method": "post", "url": "https://example.com/a?b=%20c", "body": "@/etc/passwd",
			"headers": []any{map[string]any{"name": "User-Agent", "value": "ua/1"}, map[string]any{"name": "X-Empty", "value": ""}}})
		if failed || !strings.Contains(out, want.proto) {
			t.Fatalf("%s: %s", profile, out)
		}
		r := f.hits[0]
		if r.Method != http.MethodPost || r.RequestURI != "/a?b=%20c" || r.Host != "example.com" || f.bodies[0] != "@/etc/passwd" ||
			r.Header.Get("User-Agent") != "ua/1" || !slices.Equal(r.Header["X-Empty"], []string{""}) || r.Header.Get("Content-Type") != "" {
			t.Errorf("%s: target got %s %s %v %q", profile, r.Method, r.RequestURI, r.Header, f.bodies[0])
		}
		if e := f.entries(1)[0]; e.Decision != "allow" || e.Protocol != "http" || e.ResolvedIP != "93.184.216.34" || e.Port != 443 || e.Fingerprint != want.fingerprint {
			t.Errorf("%s: audit entry %+v", profile, e)
		}
	}
}

// Go's client with the system roots, as before: the test certificate is refused
// and no fingerprint is logged. A plain-HTTP request has none with any value.
func TestScopedFetchDefaultIsOff(t *testing.T) {
	profile, err := sandbox.ParseEgressFingerprint("")
	if err != nil || profile != sandbox.FingerprintOff {
		t.Fatalf("default %q, %v", profile, err)
	}
	f := newFetchRig(t, profile)
	if out, failed := f.call(map[string]any{"url": "https://example.com/"}); !failed || !strings.Contains(out, "certificate") || len(f.hits) != 0 {
		t.Errorf("untrusted certificate: %s", out)
	}
	if out, failed := f.call(map[string]any{"url": "http://example.com/"}); failed || !strings.Contains(out, "HTTP/1.1") {
		t.Errorf("plain http: %s", out)
	}
	for _, e := range f.entries(2) {
		if e.Fingerprint != "" {
			t.Errorf("audit entry %+v", e)
		}
	}
}

func TestScopedFetchVerifiesCertificates(t *testing.T) {
	for _, profile := range []string{sandbox.FingerprintStandard, sandbox.FingerprintChrome} {
		f := newFetchRig(t, profile)
		// The certificate names example.com and *.example.com only.
		if out, failed := f.call(map[string]any{"url": "https://a.b.example.com/"}); !failed || len(f.hits) != 0 {
			t.Errorf("%s: %s", profile, out)
		}
	}
}

func TestScopedFetchChecksEachRedirect(t *testing.T) {
	for _, profile := range []string{sandbox.FingerprintStandard, sandbox.FingerprintChrome} {
		for name, to := range fetchDenials {
			f := newFetchRig(t, profile)
			out, failed := f.call(map[string]any{"url": "https://example.com/?to=" + to, "follow_redirects": true})
			if !failed || len(f.hits) != 1 || len(f.dials) != 1 {
				t.Errorf("%s to %s: dials %v, %s", profile, name, f.dials, out)
			}
		}
	}
	f := newFetchRig(t, sandbox.FingerprintChrome)
	if out, failed := f.call(map[string]any{"url": "https://example.com/?to=/next"}); failed || len(f.hits) != 1 || !strings.Contains(out, `"status":302`) {
		t.Errorf("followed without follow_redirects: %s", out)
	}
	f = newFetchRig(t, sandbox.FingerprintChrome)
	if out, failed := f.call(map[string]any{"url": "https://example.com/?to=/%3Fto%3D%2F", "follow_redirects": true}); failed || len(f.hits) != 3 || !strings.Contains(out, `"status":200`) {
		t.Errorf("%d hits: %s", len(f.hits), out)
	}
	f = newFetchRig(t, sandbox.FingerprintChrome)
	f.call(map[string]any{"url": "https://example.com/?to=%3Fto%3D%253Fto%253D%25253Fto%25253D%2525253Fto%2525253D%252525253Fto%252525253D%25252525253Fto%25252525253Dx", "follow_redirects": true})
	if len(f.hits) != scopedFetchMaxRedirect+1 {
		t.Errorf("%d requests for an endless redirect", len(f.hits))
	}
}

func TestScopedFetchRedirectKeepsSecretsAtHome(t *testing.T) {
	headers := []any{map[string]any{"name": "Authorization", "value": "Bearer s"}, map[string]any{"name": "X-Api-Key", "value": "s"}, map[string]any{"name": "User-Agent", "value": "ua/1"}}
	f := newFetchRig(t, sandbox.FingerprintChrome)
	f.call(map[string]any{"method": "POST", "body": "secret", "url": "https://example.com/?to=https://www.example.com/", "headers": headers, "follow_redirects": true})
	if len(f.hits) != 2 {
		t.Fatalf("%d requests", len(f.hits))
	}
	if r := f.hits[1]; r.Method != http.MethodGet || f.bodies[1] != "" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "" || r.Header.Get("User-Agent") != "ua/1" {
		t.Errorf("other origin got %s %v %q", r.Method, r.Header, f.bodies[1])
	}
	f = newFetchRig(t, sandbox.FingerprintChrome)
	if out, _ := f.call(map[string]any{"method": "POST", "body": "secret", "url": "https://example.com/keep?to=https://www.example.com/", "follow_redirects": true}); len(f.hits) != 1 || !strings.Contains(out, "redirect_not_followed") {
		t.Errorf("%d requests: %s", len(f.hits), out)
	}
}

func TestScopedFetchStopsWithTheRun(t *testing.T) {
	f := newFetchRig(t, sandbox.FingerprintChrome)
	ctx, cancel := context.WithCancelCause(f.ctx)
	f.ctx = ctx
	f.onExec = func() { cancel(errors.New("task paused")) } // between two hops
	if out, failed := f.call(map[string]any{"url": "https://example.com/?to=/next", "follow_redirects": true}); !failed || f.execs != 1 || !strings.Contains(out, "task paused") {
		t.Errorf("%d requests after a pause: %s", f.execs, out)
	}
}

func TestScopedFetchAnswers(t *testing.T) {
	f := newFetchRig(t, sandbox.FingerprintChrome)
	if out, failed := f.call(map[string]any{"url": "https://example.com/big", "max_bytes": 1001}); failed || !strings.Contains(out, `"body_bytes":1001`) || !strings.Contains(out, `"truncated":true`) || strings.Contains(out, "sha256") {
		t.Errorf("big: %.300s", out)
	}
	if out, failed := f.call(map[string]any{"url": "https://example.com/big", "max_bytes": scopedFetchMaxBody}); failed || !strings.Contains(out, fmt.Sprintf(`"body_bytes":%d`, scopedFetchMaxBody)) {
		t.Errorf("biggest: %.300s", out)
	}
	if out, failed := f.call(map[string]any{"url": "https://example.com/binary"}); failed || !strings.Contains(out, "body_sha256") {
		t.Errorf("binary: %s", out)
	}
	if out, failed := f.call(map[string]any{"url": "https://example.com/binary", "method": "HEAD"}); failed || !strings.Contains(out, `"status":200`) {
		t.Errorf("HEAD: %s", out)
	}
	// The target cannot pass its 403 off as the proxy's.
	if out, failed := f.call(map[string]any{"url": "https://example.com/forbidden"}); failed || !strings.Contains(out, "the target says no") || strings.Contains(out, sandbox.EgressRefusalHeader) {
		t.Errorf("403: %s", out)
	}
}

func TestScopedFetchRefusesOddRequests(t *testing.T) {
	f := newFetchRig(t, sandbox.FingerprintOff)
	header := func(name, value string) map[string]any {
		return map[string]any{"url": "https://example.com/", "headers": []any{map[string]any{"name": name, "value": value}}}
	}
	for name, in := range map[string]map[string]any{
		"scheme": {"url": "file:///etc/passwd"}, "no host": {"url": "https:///x"}, "user": {"url": "https://a:b@example.com/"},
		"space": {"url": "https://example.com/?a=b c"}, "trace": {"url": "https://example.com/", "method": "TRACE"},
		"connect": {"url": "https://example.com/", "method": "CONNECT"}, "method": {"url": "https://example.com/", "method": "GET /"},
		"size": {"url": "https://example.com/", "max_bytes": scopedFetchMaxBody + 1}, "body": {"url": "https://example.com/", "body": strings.Repeat("a", scopedFetchMaxRequest+1)},
		"host": header("Host", "evil.test"), "framing": header("Transfer_Encoding", "chunked"), "proxy": header("Proxy-Authorization", "x"),
		"file": header("@/etc/passwd", "x"), "line": header("X", "a\r\nHost: evil.test"),
	} {
		if out, failed := f.call(in); !failed || f.execs != 0 {
			t.Errorf("%s: %s", name, out)
		}
	}
}

type fetchObserver struct {
	WireRecorder
	held bool
	seen []traffic.WireExchange
}

func (o *fetchObserver) ObserveUnrecorded(w traffic.WireExchange) { o.seen = append(o.seen, w) }
func (o *fetchObserver) CheckWireLogins([]traffic.WireExchange, int) (func(), error) {
	if o.held {
		return nil, errors.New("login held")
	}
	return func() {}, nil
}

func TestScopedFetchFeedsTheGuards(t *testing.T) {
	f := newFetchRig(t, sandbox.FingerprintChrome)
	o := &fetchObserver{}
	f.ctx = WithWireRecorder(f.ctx, o)
	f.call(map[string]any{"url": "https://example.com/forbidden"})
	f.call(map[string]any{"url": "http://example.com/"}) // the recording proxy sees this one
	if len(o.seen) != 1 || o.seen[0].Status != http.StatusForbidden || o.seen[0].TaskID != "7" || !bytes.HasPrefix(o.seen[0].ResponseHead, []byte("HTTP/1.1 403")) {
		t.Errorf("observed %+v", o.seen)
	}
	o.held = true
	if out, failed := f.call(map[string]any{"url": "https://example.com/"}); !failed || !strings.Contains(out, "login held") || f.execs != 2 {
		t.Errorf("held login: %s", out)
	}
}

func TestScopedFetchNeedsATaskSandbox(t *testing.T) {
	has := func(ctx context.Context) bool {
		return slices.ContainsFunc(withScopedFetch(ctx, NewToolSet(nil, "worker"), nil), func(c actool.CoreTool) bool { return c.Name() == scopedFetchTool })
	}
	if has(t.Context()) {
		t.Error("offered without a sandbox")
	}
	f := newFetchRig(t, sandbox.FingerprintOff)
	if has(t.Context()) || !has(f.ctx) {
		t.Error("offered without a task, or missing in one")
	}
	if !isReporterForbiddenTool("reporter", scopedFetchTool) {
		t.Error("the reporter may send requests")
	}
}
