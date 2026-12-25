package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/internal/egressfp"
	"github.com/Autumn-27/artex/sandbox"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// fixture is an egress proxy with the real policy and the real fetcher. Every
// dial it makes is recorded and lands on one local HTTPS target.
type fixture struct {
	addr   string
	pool   *x509.CertPool
	audit  syncBuffer
	mu     sync.Mutex
	dials  []string
	hits   int
	answer map[string][]string // DNS
}

func newFixture(t *testing.T, profile string) *fixture {
	t.Helper()
	f := &fixture{answer: map[string][]string{
		"example.com":         {"93.184.216.34"},
		"never.example.com":   {"203.0.114.9"},
		"loop.example.com":    {"127.0.0.1"},
		"denied.example.com":  {"93.184.216.34"},
		"blocked.example.com": {"198.41.0.4"},
		"evil.test":           {"93.184.216.34"},
	}}
	target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits++
		f.mu.Unlock()
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://evil.test/", http.StatusFound)
			return
		}
		fmt.Fprint(w, r.Proto)
	}))
	target.EnableHTTP2 = true
	target.StartTLS()
	t.Cleanup(target.Close)
	f.pool = x509.NewCertPool()
	f.pool.AddCert(target.Certificate())

	pol, err := sandbox.NewEgressPolicy("fp", []string{"example.com", "*.example.com"},
		[]string{"203.0.114.0/24", "10.9.0.0/16"}, sandbox.NewEgressLogger("fp", "", &f.audit))
	if err != nil {
		t.Fatal(err)
	}
	pol.Never = []netip.Prefix{netip.MustParsePrefix("203.0.114.0/24"), netip.MustParsePrefix("10.9.0.0/16")}
	if err := pol.SetDeny([]sandbox.DenyRule{{Kind: "exact_domain", Pattern: "denied.example.com"}, {Kind: "exact_ip", Pattern: "198.41.0.4"}}); err != nil {
		t.Fatal(err)
	}
	pol.Resolver = func(_ context.Context, host string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, a := range f.answer[strings.TrimSuffix(host, ".")] {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	}
	pol.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		f.mu.Lock()
		f.dials = append(f.dials, addr)
		f.mu.Unlock()
		return (&net.Dialer{}).DialContext(ctx, network, target.Listener.Addr().String())
	}
	proxy := sandbox.NewEgressProxy(pol)
	if profile != sandbox.FingerprintOff {
		c, err := egressfp.New(profile)
		if err != nil {
			t.Fatal(err)
		}
		c.RootCAs = f.pool
		proxy.Fetch = fetchWith(c)
	}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	f.addr = srv.Listener.Addr().String()
	return f
}

// get sends the proxy an absolute-form request.
func (f *fixture) get(t *testing.T, url string) (int, http.Header, string) {
	t.Helper()
	c, err := net.Dial("tcp", f.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: ignored.test\r\nConnection: close\r\n\r\n", url)
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(body)
}

func (f *fixture) lastAudit(t *testing.T) sandbox.EgressLogEntry {
	t.Helper()
	var e sandbox.EgressLogEntry
	// The entry of an allowed request is written after its last body byte.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if lines := strings.Split(strings.TrimSpace(f.audit.String()), "\n"); lines[0] != "" {
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &e); err != nil {
				t.Fatal(err)
			}
			return e
		}
	}
	t.Fatal("no audit entry")
	return e
}

func TestFingerprintKeepsEveryDenial(t *testing.T) {
	for _, profile := range []string{sandbox.FingerprintOff, sandbox.FingerprintStandard, sandbox.FingerprintChrome} {
		for name, url := range map[string]string{
			"out of scope name":              "https://evil.test/",
			"out of scope address":           "https://93.184.216.34/",
			"never CIDR inside the scope":    "https://203.0.114.9/",
			"private never CIDR in scope":    "https://10.9.0.5/",
			"scope name in a never CIDR":     "https://never.example.com/",
			"scope name rebound to loopback": "https://loop.example.com/",
			"metadata address":               "https://169.254.169.254/latest/meta-data/",
			"denied name":                    "https://denied.example.com/",
			"denied address":                 "https://blocked.example.com/",
		} {
			t.Run(profile+"/"+name, func(t *testing.T) {
				f := newFixture(t, profile)
				if status, _, body := f.get(t, url); status != http.StatusForbidden {
					t.Errorf("status %d (%s), want 403", status, body)
				}
				if len(f.dials) != 0 || f.hits != 0 {
					t.Errorf("dialled %v, %d requests reached a target", f.dials, f.hits)
				}
				if e := f.lastAudit(t); !strings.HasPrefix(e.Decision, "deny") || e.Protocol != "http" || e.Fingerprint != "" {
					t.Errorf("audit entry %+v", e)
				}
			})
		}
	}
}

func TestFingerprintAllowedFetch(t *testing.T) {
	for profile, want := range map[string]struct{ proto, fingerprint string }{
		sandbox.FingerprintStandard: {"HTTP/1.1", "standard:go/h1"},
		sandbox.FingerprintChrome:   {"HTTP/2.0", "chrome:chrome-133/h2"},
	} {
		t.Run(profile, func(t *testing.T) {
			f := newFixture(t, profile)
			status, _, body := f.get(t, "https://example.com/")
			if status != http.StatusOK || body != want.proto {
				t.Fatalf("status %d, target saw %q, want %q", status, body, want.proto)
			}
			if len(f.dials) != 1 || f.dials[0] != "93.184.216.34:443" {
				t.Errorf("dials %v, want the pinned address once", f.dials)
			}
			e := f.lastAudit(t)
			if e.Decision != "allow" || e.Host != "example.com" || e.Port != 443 || e.ResolvedIP != "93.184.216.34" ||
				e.Protocol != "http" || e.Bytes != int64(len(body)) || e.Fingerprint != want.fingerprint {
				t.Errorf("audit entry %+v", e)
			}
		})
	}
}

// The policy skips a forbidden address in a mixed DNS answer. The fetch gets the
// connection to the address the policy pinned, with the feature on or off.
func TestFingerprintUsesOnlyThePinnedAddress(t *testing.T) {
	for _, profile := range []string{sandbox.FingerprintOff, sandbox.FingerprintStandard, sandbox.FingerprintChrome} {
		f := newFixture(t, profile)
		f.answer["mixed.example.com"] = []string{"169.254.169.254", "203.0.114.9", "93.184.216.34"}
		f.get(t, "https://mixed.example.com/")
		if len(f.dials) != 1 || f.dials[0] != "93.184.216.34:443" {
			t.Errorf("%s: dials %v, want the allowed address once", profile, f.dials)
		}
	}
}

func TestFingerprintDoesNotFollowRedirects(t *testing.T) {
	f := newFixture(t, sandbox.FingerprintChrome)
	status, h, _ := f.get(t, "https://example.com/redirect")
	if status != http.StatusFound || h.Get("Location") != "https://evil.test/" || len(f.dials) != 1 {
		t.Errorf("status %d, location %q, dials %v", status, h.Get("Location"), f.dials)
	}
}

func TestFingerprintFailedHandshakeIsAudited(t *testing.T) {
	f := newFixture(t, sandbox.FingerprintChrome)
	// In the scope, not in the target's certificate (example.com, *.example.com).
	f.answer["a.other.example.com"] = []string{"93.184.216.34"}
	if status, _, _ := f.get(t, "https://a.other.example.com/"); status != http.StatusBadGateway || f.hits != 0 {
		t.Errorf("status %d, hits %d", status, f.hits)
	}
	if e := f.lastAudit(t); e.Decision != sandbox.EgressDecisionError || e.Fingerprint != "chrome:chrome-133" || e.ResolvedIP != "93.184.216.34" {
		t.Errorf("audit entry %+v", e)
	}
}

// A CONNECT tunnel carries the client's own TLS session, with the feature on too.
func TestFingerprintLeavesTunnelsAlone(t *testing.T) {
	f := newFixture(t, sandbox.FingerprintChrome)
	c, err := net.Dial("tcp", f.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	fmt.Fprint(c, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%v, %v", resp, err)
	}
	tc := tls.Client(c, &tls.Config{ServerName: "example.com", RootCAs: f.pool})
	if err := tc.Handshake(); err != nil {
		t.Fatal(err)
	}
	tc.Close()
	c.Close()
	if e := f.lastAudit(t); e.Protocol != "https-connect" || e.Decision != "allow" || e.Fingerprint != "" {
		t.Errorf("audit entry %+v", e)
	}
	if strings.Contains(f.audit.String(), `"fingerprint"`) {
		t.Error("a tunnel's audit entry has a fingerprint field")
	}
}

func TestEveryFingerprintValueHasAFetcher(t *testing.T) {
	for raw, want := range map[string]string{"": "off", " OFF ": "off", "Standard": "standard", "chrome": "chrome"} {
		got, err := sandbox.ParseEgressFingerprint(raw)
		if err != nil || got != want {
			t.Errorf("ParseEgressFingerprint(%q) = %q, %v", raw, got, err)
		}
		if got != sandbox.FingerprintOff {
			if _, err := egressfp.New(got); err != nil {
				t.Error(err)
			}
		}
	}
	if got, err := sandbox.ParseEgressFingerprint("firefox"); err == nil || got != sandbox.FingerprintOff {
		t.Errorf("an unknown value reads as %q, %v", got, err)
	}
}
