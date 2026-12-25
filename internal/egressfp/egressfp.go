// Package egressfp is the TLS client of the egress proxy's own HTTPS fetches
// when ARTEX_EGRESS_FINGERPRINT asks for one. The "chrome" profile sends the
// ClientHello of a Chrome release instead of Go's, so a target that serves
// browsers and Go programs differently answers the way it answers a browser.
//
// # What this package is not
//
// It is not a way around the task scope, and not an evasion tool. It decides
// nothing about destinations and cannot reach one: it has no dialer, no
// resolver and no policy, and it follows no redirect. The caller passes one
// request and one connection the egress policy has already allowed, resolved,
// pinned, dialled and will log (sandbox.EgressPolicy.DialPinned). Certificates
// are verified as before. It holds no WAF signatures, does not retry with
// another profile when a target refuses, and does not touch the headers the
// client wrote.
//
// # What pure Go can and cannot do
//
// crypto/tls cannot do this: it exposes neither the extension list nor its
// order, and has no GREASE. uTLS (github.com/refraction-networking/utls,
// BSD-3-Clause, no cgo) can, and is what "chrome" uses. The known differences
// from a real Chrome are:
//
//   - The hello is Chrome 133's, the newest uTLS ships. Newer releases may
//     differ, and a hello from uTLS has to be updated with uTLS.
//   - HTTP/2 is golang.org/x/net/http2 with Chrome's SETTINGS values. The order
//     of the SETTINGS, the extra MAX_FRAME_SIZE, the order of the pseudo-headers
//     and of the headers are Go's and not configurable, so an HTTP/2
//     fingerprint still says Go.
//   - No HTTP/3, no session resumption, one request per connection.
//
// Closing the HTTP/2 gap takes a fork of net/http or another HTTP stack. That
// is the reason to move this behind a separate service one day; Fetcher is the
// boundary to do it at.
package egressfp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	utls "github.com/refraction-networking/utls"
	"golang.org/x/net/http2"
	"golang.org/x/net/idna"
)

// The profiles New accepts.
const (
	// Standard is Go's own TLS client over HTTP/1.1, what the proxy uses with
	// the feature off. It is the control to compare Chrome with.
	Standard = "standard"
	// Chrome is the uTLS hello of Chrome 133.
	Chrome = "chrome"
)

const handshakeTimeout = 15 * time.Second

// Values Chrome sends in its HTTP/2 preface.
const (
	chromeH2HeaderTable  = 65536
	chromeH2StreamWindow = 6291456
	chromeH2ConnWindow   = 15663105
	chromeH2HeaderList   = 262144
)

// Fingerprint says what the target saw, for the audit log.
type Fingerprint struct {
	Profile string // Standard or Chrome
	TLS     string // the ClientHello: "go" or "chrome-133"
	HTTP    string // "h1" or "h2"; empty when no protocol was agreed on
}

func (f Fingerprint) String() string {
	s := f.Profile + ":" + f.TLS
	if f.HTTP != "" {
		s += "/" + f.HTTP
	}
	return s
}

// Fetcher sends one https request on conn, an open connection to the target
// the caller has authorized. The caller owns conn and closes it after the
// response body. The fingerprint is valid with an error too.
type Fetcher interface {
	Fetch(req *http.Request, conn net.Conn) (*http.Response, Fingerprint, error)
}

// Client is the in-process Fetcher.
type Client struct {
	profile string
	// RootCAs overrides the system roots.
	RootCAs *x509.CertPool
}

// New returns the Client of a profile.
func New(profile string) (*Client, error) {
	switch profile {
	case Standard, Chrome:
		return &Client{profile: profile}, nil
	}
	return nil, fmt.Errorf("unknown egress fingerprint profile %q", profile)
}

// Fetch implements Fetcher. A failed handshake is an error, never a retry with
// another profile.
func (c *Client) Fetch(req *http.Request, conn net.Conn) (*http.Response, Fingerprint, error) {
	fp := Fingerprint{Profile: c.profile, TLS: "go"}
	if c.profile == Chrome {
		fp.TLS = "chrome-133"
	}
	if req.URL == nil || req.URL.Scheme != "https" {
		return nil, fp, errors.New("egressfp: only https requests have a TLS fingerprint")
	}
	if c.profile == Standard {
		fp.HTTP = "h1"
		tr := &http.Transport{
			DialContext:         func(context.Context, string, string) (net.Conn, error) { return conn, nil },
			TLSClientConfig:     &tls.Config{RootCAs: c.RootCAs},
			TLSHandshakeTimeout: handshakeTimeout,
			DisableKeepAlives:   true,
			DisableCompression:  true,
		}
		resp, err := tr.RoundTrip(req)
		return resp, fp, err
	}

	// net/http does this conversion itself; uTLS sends the name as given.
	host := req.URL.Hostname()
	if ascii, err := idna.Lookup.ToASCII(host); err == nil {
		host = ascii
	}
	uc := utls.UClient(conn, &utls.Config{ServerName: host, RootCAs: c.RootCAs}, utls.HelloChrome_133)
	ctx, cancel := context.WithTimeout(req.Context(), handshakeTimeout)
	defer cancel()
	if err := uc.HandshakeContext(ctx); err != nil {
		return nil, fp, fmt.Errorf("tls handshake: %w", err)
	}
	if uc.ConnectionState().NegotiatedProtocol == http2.NextProtoTLS {
		fp.HTTP = "h2"
		resp, err := roundTripH2(req, uc)
		return resp, fp, err
	}
	fp.HTTP = "h1"
	// Keep-alives stay on so that no "Connection: close", which Chrome does not
	// send, is added; the caller closes the connection.
	tr := &http.Transport{
		DialTLSContext:     func(context.Context, string, string) (net.Conn, error) { return uc, nil },
		DisableCompression: true,
	}
	resp, err := tr.RoundTrip(req)
	return resp, fp, err
}

func roundTripH2(req *http.Request, conn net.Conn) (*http.Response, error) {
	t1 := &http.Transport{
		DisableCompression: true,
		HTTP2: &http.HTTP2Config{
			MaxDecoderHeaderTableSize:     chromeH2HeaderTable,
			MaxReceiveBufferPerStream:     chromeH2StreamWindow,
			MaxReceiveBufferPerConnection: chromeH2ConnWindow,
		},
	}
	t2, err := http2.ConfigureTransports(t1)
	if err != nil {
		return nil, err
	}
	t2.MaxHeaderListSize = chromeH2HeaderList
	cc, err := t2.NewClientConn(conn)
	if err != nil {
		return nil, err
	}
	// HTTP/2 has no Connection header. An Upgrade cannot be carried and stays,
	// so that the transport refuses it instead of sending a plain GET.
	if req.Header.Get("Upgrade") == "" && req.Header.Get("Connection") != "" {
		req = req.Clone(req.Context())
		req.Header.Del("Connection")
	}
	return cc.RoundTrip(req)
}
