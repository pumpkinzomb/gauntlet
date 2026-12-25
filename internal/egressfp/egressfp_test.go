package egressfp

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/http2"
)

// hello is what a ClientHello shows a server, GREASE values left out.
type hello struct {
	ciphers, exts, sigs []uint16
	sni, alpn           string
	tls13               bool
}

func isGREASE(v uint16) bool { return v&0x0f0f == 0x0a0a && v>>8 == v&0xff }

// readHello parses the first TLS record of r.
func readHello(t *testing.T, r io.Reader) hello {
	t.Helper()
	hdr := make([]byte, 5)
	if _, err := io.ReadFull(r, hdr); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, binary.BigEndian.Uint16(hdr[3:]))
	if _, err := io.ReadFull(r, b); err != nil {
		t.Fatal(err)
	}
	take := func(n int) []byte { v := b[:n]; b = b[n:]; return v }
	u16 := func() int { return int(binary.BigEndian.Uint16(take(2))) }
	list := func(v []byte) (out []uint16) {
		for ; len(v) >= 2; v = v[2:] {
			if x := binary.BigEndian.Uint16(v); !isGREASE(x) {
				out = append(out, x)
			}
		}
		return
	}
	var h hello
	take(4 + 2 + 32)
	take(int(take(1)[0]))
	h.ciphers = list(take(u16()))
	take(int(take(1)[0]))
	u16()
	for len(b) > 0 {
		id := uint16(u16())
		v := take(u16())
		if isGREASE(id) {
			continue
		}
		h.exts = append(h.exts, id)
		switch id {
		case 0:
			h.sni = string(v[5:])
		case 13:
			h.sigs = list(v[2:])
		case 16:
			h.alpn = string(v[3 : 3+int(v[2])])
		case 43:
			h.tls13 = slices.Contains(list(v[1:]), 0x0304)
		}
	}
	return h
}

// ja4 is the JA4 fingerprint of a TCP ClientHello (FoxIO specification).
func (h hello) ja4() string {
	hexes := func(v []uint16) string {
		s := make([]string, len(v))
		for i, x := range v {
			s[i] = fmt.Sprintf("%04x", x)
		}
		return strings.Join(s, ",")
	}
	sum := func(s string) string { d := sha256.Sum256([]byte(s)); return hex.EncodeToString(d[:])[:12] }
	ver, sni, alpn := "12", "i", "00"
	if h.tls13 {
		ver = "13"
	}
	if h.sni != "" {
		sni = "d"
	}
	if h.alpn != "" {
		alpn = h.alpn[:1] + h.alpn[len(h.alpn)-1:]
	}
	ciphers := slices.Sorted(slices.Values(h.ciphers))
	exts := slices.DeleteFunc(slices.Sorted(slices.Values(h.exts)), func(x uint16) bool { return x == 0 || x == 16 })
	return fmt.Sprintf("t%s%s%02d%02d%s_%s_%s", ver, sni, len(h.ciphers), len(h.exts), alpn,
		sum(hexes(ciphers)), sum(hexes(exts)+"_"+hexes(h.sigs)))
}

func sentHello(t *testing.T, profile, url string) hello {
	t.Helper()
	client, server := net.Pipe()
	defer server.Close()
	_ = server.SetDeadline(time.Now().Add(10 * time.Second))
	c, err := New(profile)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, _, err := c.Fetch(req, client); err == nil {
			t.Error("fetch succeeded without a server")
		}
		client.Close()
	}()
	h := readHello(t, server)
	server.Close()
	<-done
	return h
}

// chromeJA4 is the published JA4 of Chrome 133 on TCP with an h2 ALPN.
const chromeJA4 = "t13d1516h2_8daaf6152771_d8a2da3f94cd"

func TestChromeHelloIsChromes(t *testing.T) {
	a, b := sentHello(t, Chrome, "https://target.example/"), sentHello(t, Chrome, "https://target.example/")
	for _, h := range []hello{a, b} {
		if got := h.ja4(); got != chromeJA4 {
			t.Errorf("chrome JA4 = %s, want %s", got, chromeJA4)
		}
		if h.sni != "target.example" {
			t.Errorf("SNI = %q", h.sni)
		}
	}
	// Chrome permutes its extensions on every connection (JA3 is not stable).
	if slices.Equal(a.exts, b.exts) {
		t.Error("two hellos have the same extension order")
	}
	if got := sentHello(t, Standard, "https://target.example/").ja4(); got == chromeJA4 {
		t.Error("the standard profile claims to be Chrome")
	}
}

func TestHelloServerName(t *testing.T) {
	for _, profile := range []string{Standard, Chrome} {
		for url, want := range map[string]string{
			"https://192.0.2.7/":            "",
			"https://b\u00fccher.example/x": "xn--bcher-kva.example",
			"https://target.example./":      "target.example",
		} {
			if got := sentHello(t, profile, url).sni; got != want {
				t.Errorf("%s: SNI for %s = %q, want %q", profile, url, got, want)
			}
		}
	}
}

func server(t *testing.T, h2 bool, h http.HandlerFunc) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = h2
	srv.Config.ErrorLog = nil
	srv.StartTLS()
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return srv, pool
}

func fetch(t *testing.T, c *Client, srv *httptest.Server, req *http.Request) (*http.Response, Fingerprint, error) {
	t.Helper()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	return c.Fetch(req, conn)
}

func TestFetchExchange(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<16) // 1 MiB, past every initial window
	for _, tc := range []struct {
		profile string
		h2      bool
		want    string
	}{
		{Standard, true, "standard:go/h1"},
		{Chrome, true, "chrome:chrome-133/h2"},
		{Chrome, false, "chrome:chrome-133/h1"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			var got http.Header
			srv, pool := server(t, tc.h2, func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Clone()
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.Copy(w, r.Body)
			})
			c, _ := New(tc.profile)
			c.RootCAs = pool
			req, _ := http.NewRequest(http.MethodPost, "https://example.com/", bytes.NewReader(big))
			req.Header.Set("User-Agent", "client/1")
			req.Header.Set("Connection", "X-Hop")
			resp, fp, err := fetch(t, c, srv, req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil || !bytes.Equal(body, big) || resp.StatusCode != http.StatusAccepted {
				t.Errorf("status %d, %d body bytes, %v", resp.StatusCode, len(body), err)
			}
			if fp.String() != tc.want {
				t.Errorf("fingerprint %q", fp)
			}
			// Nothing is added to what the client wrote.
			if got.Get("User-Agent") != "client/1" || got.Get("Accept-Encoding") != "" {
				t.Errorf("target got headers %v", got)
			}
			if req.Header.Get("Connection") != "X-Hop" {
				t.Error("the caller's request was changed")
			}
		})
	}
}

func TestFetchVerifiesCertificates(t *testing.T) {
	srv, pool := server(t, true, func(http.ResponseWriter, *http.Request) { t.Error("request reached the target") })
	for _, profile := range []string{Standard, Chrome} {
		for name, tc := range map[string]struct {
			url  string
			pool *x509.CertPool
		}{
			"untrusted issuer": {"https://example.com/", x509.NewCertPool()},
			"wrong name":       {"https://other.test/", pool},
		} {
			c, _ := New(profile)
			c.RootCAs = tc.pool
			req, _ := http.NewRequest(http.MethodGet, tc.url, nil)
			if _, fp, err := fetch(t, c, srv, req); err == nil || fp.Profile != profile {
				t.Errorf("%s, %s: err=%v fingerprint=%q", profile, name, err, fp)
			}
		}
	}
}

func TestFetchRefusals(t *testing.T) {
	if _, err := New("firefox"); err == nil {
		t.Error("unknown profile accepted")
	}
	srv, pool := server(t, true, func(http.ResponseWriter, *http.Request) { t.Error("request reached the target") })
	c, _ := New(Chrome)
	c.RootCAs = pool
	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	if _, _, err := fetch(t, c, srv, req); err == nil {
		t.Error("plain http accepted")
	}
	// HTTP/2 cannot carry an Upgrade: an error, not a request without it.
	req, _ = http.NewRequest(http.MethodGet, "https://example.com/", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	if _, _, err := fetch(t, c, srv, req); err == nil {
		t.Error("an Upgrade request was sent over HTTP/2")
	}
}

// The preface carries Chrome's values. Their order is Go's, a documented gap.
func TestH2PrefaceValues(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	_ = server.SetDeadline(time.Now().Add(10 * time.Second))
	req, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	done := make(chan struct{})
	go func() { defer close(done); _, _ = roundTripH2(req, client) }()
	if _, err := io.ReadFull(server, make([]byte, len(http2.ClientPreface))); err != nil {
		t.Fatal(err)
	}
	fr := http2.NewFramer(io.Discard, server)
	f, err := fr.ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[http2.SettingID]uint32{
		http2.SettingHeaderTableSize: 65536, http2.SettingEnablePush: 0,
		http2.SettingInitialWindowSize: 6291456, http2.SettingMaxHeaderListSize: 262144,
	} {
		if got, ok := f.(*http2.SettingsFrame).Value(id); !ok || got != want {
			t.Errorf("%v = %d (%v), want %d", id, got, ok, want)
		}
	}
	if f, err = fr.ReadFrame(); err != nil {
		t.Fatal(err)
	}
	if got := f.(*http2.WindowUpdateFrame).Increment; got != 15663105 {
		t.Errorf("connection window increment = %d", got)
	}
	server.Close()
	client.Close()
	<-done
}
