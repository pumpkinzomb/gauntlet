package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/artex/egress"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/internal/proxyguard"
	"github.com/Autumn-27/artex/sandbox"
	"github.com/Autumn-27/artex/traffic"
	"github.com/Autumn-27/artex/wire"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// ScopedFetch sends one HTTP(S) request that the task's sandbox egress proxy
// makes itself, instead of tunnelling it. The panel cannot make this request in
// its own process under the same rules: ARTEX_NEVER_CIDRS (the runner's Docker
// or cluster networks included), the audit log and ARTEX_EGRESS_FINGERPRINT
// exist only in the proxy. So the tool runs a fixed curl command in the worker
// that hands the proxy the absolute URL, and the proxy checks, resolves, pins,
// dials, verifies the certificate and logs as for any other request. The panel's
// own gates run before each hop.
const (
	scopedFetchTool = intercept.ScopedFetchTool

	scopedFetchDefaultBody = 64 << 10
	scopedFetchMaxBody     = 512 << 10
	// scopedFetchHeadRoom is what the head of the answer may add to its body.
	// Both together, in base64, stay below sandbox.MaxOutputBytes.
	scopedFetchHeadRoom    = 64 << 10
	scopedFetchMaxRequest  = 64 << 10 // one argv entry holds the body
	scopedFetchMaxRedirect = 5
	scopedFetchTimeoutMS   = 30_000
	scopedFetchMaxTimeout  = 120_000

	scopedFetchNoProxy = 97
)

// scopedFetchScript is constant: everything the model chose is a positional
// argument. -q keeps a .curlrc of the worker's home out, --noproxy an exempt host.
// Without a proxy it fails; it never connects to a target itself. base64 carries
// a binary answer through the runner's JSON.
const scopedFetchScript = `limit=$1; shift
[ -n "${HTTP_PROXY:-}" ] || exit 97
/usr/bin/curl -q -sS -g --http1.1 --raw --max-redirs 0 --proxy "$HTTP_PROXY" --noproxy '' "$@" | /usr/bin/head -c "$limit" | /usr/bin/base64
exit "${PIPESTATUS[0]}"`

type scopedFetchInput struct {
	Method          string        `json:"method"`
	URL             string        `json:"url"`
	Headers         []wire.Header `json:"headers"`
	Body            string        `json:"body"`
	FollowRedirects bool          `json:"follow_redirects"`
	MaxBytes        int           `json:"max_bytes"`
	TimeoutMS       int           `json:"timeout_ms"`
}

type scopedFetchHop struct {
	URL      string `json:"url"`
	Status   int    `json:"status"`
	Location string `json:"location"`
}

type scopedFetchOutput struct {
	URL        string           `json:"url"`
	Status     int              `json:"status"`
	Headers    []string         `json:"headers"`
	Body       string           `json:"body,omitempty"`
	BodyBytes  int              `json:"body_bytes"`
	BodySHA256 string           `json:"body_sha256,omitempty"` // instead of a binary body
	Truncated  bool             `json:"truncated,omitempty"`
	DurationMS int64            `json:"duration_ms"`
	Redirects  []scopedFetchHop `json:"redirects,omitempty"`
	NotFollow  string           `json:"redirect_not_followed,omitempty"`
}

// withScopedFetch adds ScopedFetch where its proxy exists: in a task sandbox.
func withScopedFetch(ctx context.Context, tsx *ToolSet, tools []actool.CoreTool) []actool.CoreTool {
	if !SandboxRequired() || SandboxContextMissing(ctx) {
		return tools
	}
	return append(tools, tsx.scopedFetchTool())
}

func (t *ToolSet) scopedFetchTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: scopedFetchTool,
		Description: "Send one HTTP(S) request to an in-scope target through the task's egress proxy, which makes the TLS connection itself. " +
			"Use it when a target answers curl or WebFetch differently from a browser: when the operator turned a browser TLS fingerprint on, it applies to https requests of this tool, and never to curl https://…, whose TLS is curl's own. " +
			"It opens no target that other tools cannot reach: task scope, block rules and address checks are the same, and a refusal is final. The certificate is verified. " +
			"Headers are sent as given, so set User-Agent yourself when it matters. Redirects are followed only with follow_redirects, at most " + strconv.Itoa(scopedFetchMaxRedirect) +
			", each checked like a new request; credentials and other custom headers do not go to another origin. " +
			"An https answer is not in the recorded traffic and has no exchange id: reproduce what you want to report with curl, RawHTTP or WebFetch.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"method": map[string]any{"type": "string", "description": "default GET"},
				"url":    map[string]any{"type": "string", "description": "absolute http:// or https:// URL, percent-encoded"},
				"headers": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{
					"name": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"},
				}, "required": []any{"name", "value"}}, "description": "Host, framing and proxy headers are refused: use RawHTTP for those"},
				"body":             map[string]any{"type": "string", "description": "request body as text, at most 64 KiB; set Content-Type yourself"},
				"follow_redirects": map[string]any{"type": "boolean", "description": "default false"},
				"max_bytes":        map[string]any{"type": "integer", "description": "bytes of the answer's body to read (default 65536, at most 524288)"},
				"timeout_ms":       map[string]any{"type": "integer", "description": "per request (default 30000, at most 120000)"},
			},
			"required": []any{"url"},
		},
		ReadOnly: func(json.RawMessage) bool { return false },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var in scopedFetchInput
			if err := json.Unmarshal(input, &in); err != nil {
				return actool.Errorf(scopedFetchTool + ": invalid input: " + err.Error()), nil
			}
			defer intercept.StartStatefulHeartbeat(ctx)()
			out, err := runScopedFetch(ctx, in)
			if err != nil {
				return actool.Errorf(scopedFetchTool + ": " + err.Error()), nil
			}
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			if err := enc.Encode(out); err != nil {
				return actool.Errorf(scopedFetchTool + ": the result could not be encoded"), nil
			}
			env := newDataEnvelope()
			return actool.Text(env.intro() + "\n\n" + env.wrap(scopedFetchTool, strings.TrimSpace(b.String()))), nil
		},
	})
}

// scopedFetchRequest is one hop, checked for shape.
type scopedFetchRequest struct {
	method    string
	url       *url.URL
	headers   []wire.Header
	body      string
	maxBytes  int
	timeoutMS int
}

func newScopedFetchRequest(in scopedFetchInput) (scopedFetchRequest, error) {
	r := scopedFetchRequest{method: strings.ToUpper(strings.TrimSpace(in.Method)), headers: in.Headers, body: in.Body, maxBytes: in.MaxBytes, timeoutMS: in.TimeoutMS}
	if r.method == "" {
		r.method = http.MethodGet
	}
	if r.method == http.MethodConnect || proxyguard.EchoMethod(r.method) {
		return r, fmt.Errorf("method %s is not sent by this tool", r.method)
	}
	if r.maxBytes == 0 {
		r.maxBytes = scopedFetchDefaultBody
	}
	if r.maxBytes < 1 || r.maxBytes > scopedFetchMaxBody {
		return r, fmt.Errorf("max_bytes has to be 1 to %d", scopedFetchMaxBody)
	}
	if r.timeoutMS == 0 {
		r.timeoutMS = scopedFetchTimeoutMS
	}
	if r.timeoutMS < 1 || r.timeoutMS > scopedFetchMaxTimeout {
		return r, fmt.Errorf("timeout_ms has to be 1 to %d", scopedFetchMaxTimeout)
	}
	if len(r.body) > scopedFetchMaxRequest {
		return r, fmt.Errorf("the body is longer than %d bytes", scopedFetchMaxRequest)
	}
	if strings.ContainsRune(r.body, 0) {
		return r, errors.New("the body has a NUL byte: use RawHTTP")
	}
	size := 0
	r.headers = slices.Clone(r.headers)
	for i, h := range r.headers {
		h.Name = strings.TrimSpace(h.Name)
		r.headers[i] = h
		size += len(h.Name) + len(h.Value)
		// Names are compared as a server that maps them to variables reads them.
		name := proxyguard.PlainName(h.Name)
		switch name {
		case "host", "content-length", "transfer-encoding", "connection", "keep-alive", "te", "trailer", "upgrade", "expect":
			return r, fmt.Errorf("header %s is not sent by this tool: use RawHTTP", h.Name)
		}
		if strings.HasPrefix(name, "proxy-") {
			return r, fmt.Errorf("header %s belongs to the proxy connection", h.Name)
		}
		if strings.ContainsRune(h.Value, 0) {
			return r, fmt.Errorf("header %s has a NUL byte", h.Name)
		}
	}
	if size > scopedFetchMaxRequest {
		return r, fmt.Errorf("the headers are longer than %d bytes", scopedFetchMaxRequest)
	}
	u, err := scopedFetchURL(in.URL)
	if err != nil {
		return r, err
	}
	r.url = u
	// The method, the header names and the line breaks are checked by BuildRequest.
	if _, _, _, err := r.wire().BuildRequest(); err != nil {
		return r, err
	}
	return r, nil
}

func scopedFetchURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.New("the URL cannot be parsed")
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https", u.Hostname() == "":
		return nil, errors.New("the URL has to be absolute, with http or https")
	case u.User != nil:
		return nil, errors.New("the URL has a user name: use an Authorization header")
	}
	// The spelling clients send and the proxy checks.
	host := sandbox.ScopeDomainASCII(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		host += ":" + port
	}
	u.Host, u.Fragment, u.RawFragment = host, "", ""
	if u.Path == "" {
		u.Path = "/"
	}
	// The URL becomes a request line.
	if strings.IndexFunc(u.String(), func(c rune) bool { return c <= ' ' || c >= 0x7f }) >= 0 {
		return nil, errors.New("the URL has a character that must be percent-encoded")
	}
	return u, nil
}

// wire is the request as the panel's gates read it.
func (r scopedFetchRequest) wire() wire.RawHTTPRequest {
	req := wire.RawHTTPRequest{Method: r.method, URL: r.url.String(), Headers: slices.Clone(r.headers), Body: []byte(r.body)}
	if r.body != "" {
		req.Headers = append(req.Headers, wire.Header{Name: "Content-Length", Value: strconv.Itoa(len(r.body))})
	}
	return req
}

// argv is the command in the worker. curl speaks plain HTTP to the proxy: the
// URL it is given only names the Host, and the request line carries the target.
func (r scopedFetchRequest) argv() []string {
	args := []string{"/bin/bash", "-c", scopedFetchScript, scopedFetchTool, strconv.Itoa(r.maxBytes + scopedFetchHeadRoom),
		"--max-time", strconv.FormatFloat(float64(r.timeoutMS)/1000, 'f', 3, 64),
		"--request-target", r.url.String(), "--header", "Host: " + r.url.Host}
	if r.method == http.MethodHead {
		args = append(args, "--head")
	} else {
		args = append(args, "--include", "--request", r.method)
	}
	hasType := false
	for _, h := range r.headers {
		hasType = hasType || strings.EqualFold(h.Name, "Content-Type")
		if strings.TrimSpace(h.Value) == "" {
			args = append(args, "--header", h.Name+";") // curl's form of an empty header
			continue
		}
		args = append(args, "--header", h.Name+": "+h.Value)
	}
	if r.body != "" {
		if !hasType {
			args = append(args, "--header", "Content-Type:") // curl would name a form
		}
		args = append(args, "--data-raw", r.body)
	}
	return append(args, "--url", "http://"+r.url.Host+"/")
}

type scopedFetchAnswer struct {
	status    int
	head      []byte
	header    http.Header
	body      []byte
	truncated bool
	ms        int64
}

func runScopedFetch(ctx context.Context, in scopedFetchInput) (*scopedFetchOutput, error) {
	if !SandboxRequired() || SandboxContextMissing(ctx) {
		return nil, errors.New("it needs a task sandbox: its egress proxy sends the request")
	}
	r, err := newScopedFetchRequest(in)
	if err != nil {
		return nil, err
	}
	out := &scopedFetchOutput{}
	for {
		a, err := r.send(ctx)
		if err != nil {
			if len(out.Redirects) > 0 {
				err = fmt.Errorf("redirect %d to %s: %w", len(out.Redirects), r.url, err)
			}
			return nil, err
		}
		out.DurationMS += a.ms
		if in.FollowRedirects {
			next, location, why := r.redirect(a)
			if next != nil && len(out.Redirects) == scopedFetchMaxRedirect {
				next, why = nil, fmt.Sprintf("more than %d redirects", scopedFetchMaxRedirect)
			}
			if next != nil {
				out.Redirects = append(out.Redirects, scopedFetchHop{r.url.String(), a.status, location})
				r = *next
				continue
			}
			out.NotFollow = why
		}
		out.URL, out.Status, out.Headers = r.url.String(), a.status, scopedFetchHeaders(a.header)
		out.BodyBytes, out.Truncated = len(a.body), a.truncated
		if text := trimPartialRune(a.body, a.truncated); utf8.Valid(text) && !bytes.ContainsRune(text, 0) {
			out.Body = string(text)
		} else {
			sum := sha256.Sum256(a.body)
			out.BodySHA256 = hex.EncodeToString(sum[:])
		}
		return out, nil
	}
}

// trimPartialRune drops a character that the size limit cut in two.
func trimPartialRune(b []byte, truncated bool) []byte {
	if !truncated {
		return b
	}
	for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
		if c := b[len(b)-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-i:]) {
				return b[:len(b)-i]
			}
			break
		}
	}
	return b
}

func scopedFetchHeaders(h http.Header) []string {
	out := []string{}
	for name, values := range h {
		for _, v := range values {
			out = append(out, name+": "+v)
		}
	}
	slices.SortStableFunc(out, func(a, b string) int {
		an, _, _ := strings.Cut(a, ":")
		bn, _, _ := strings.Cut(b, ":")
		return strings.Compare(an, bn)
	})
	return out
}

// redirect returns the request that follows a, or why there is none. The caller
// sends it like a first request, so every gate decides on it again.
func (r scopedFetchRequest) redirect(a scopedFetchAnswer) (next *scopedFetchRequest, location, why string) {
	switch a.status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return nil, "", ""
	}
	if location = a.header.Get("Location"); location == "" {
		return nil, "", ""
	}
	ref, err := url.Parse(location)
	if err != nil {
		return nil, "", "the Location cannot be parsed"
	}
	u, err := scopedFetchURL(r.url.ResolveReference(ref).String())
	if err != nil {
		return nil, "", err.Error()
	}
	n := r
	n.url = u
	keeps := a.status == http.StatusTemporaryRedirect || a.status == http.StatusPermanentRedirect
	if !keeps && r.method != http.MethodGet && r.method != http.MethodHead {
		n.method, n.body = http.MethodGet, ""
		n.headers = slices.DeleteFunc(slices.Clone(n.headers), func(h wire.Header) bool {
			return strings.HasPrefix(proxyguard.PlainName(h.Name), "content-")
		})
	}
	if traffic.AccessOrigin(r.url.String()) != traffic.AccessOrigin(u.String()) {
		if n.body != "" {
			return nil, "", "it would send the body to another origin"
		}
		// Any other header may be a credential of the first origin.
		n.headers = slices.DeleteFunc(slices.Clone(n.headers), func(h wire.Header) bool {
			switch strings.ToLower(h.Name) {
			case "accept", "accept-language", "accept-encoding", "user-agent":
				return false
			}
			return true
		})
	}
	return &n, location, ""
}

// scopedFetchObserver is implemented by recorders that let the login guard and
// the target health tracker learn from an answer that is not recorded.
type scopedFetchObserver interface {
	ObserveUnrecorded(traffic.WireExchange)
}

// send passes one hop through the panel's gates and then to the egress proxy.
func (r scopedFetchRequest) send(ctx context.Context) (scopedFetchAnswer, error) {
	if err := ctx.Err(); err != nil { // the task was paused or the run ended
		return scopedFetchAnswer{}, context.Cause(ctx)
	}
	req := r.wire()
	if err := validateWireRequests(ctx, scopedFetchTool, []wire.RawHTTPRequest{req}); err != nil {
		return scopedFetchAnswer{}, err
	}
	// The recording proxy sees a plain-HTTP request and guards, paces and observes
	// it. It does not see an https one.
	https := r.url.Scheme == "https"
	if https {
		release, err := reserveWireLogins(ctx, scopedFetchTool, 1, req)
		if err != nil {
			return scopedFetchAnswer{}, err
		}
		defer release()
	}
	if err := intercept.CheckStatefulTool(ctx, scopedFetchTool, nil, req.URL, r.method); err != nil {
		return scopedFetchAnswer{}, err
	}
	if !https {
		return r.exec(ctx)
	}
	a, err := egress.Do(egressGovernor(), ctx, r.url, func() (scopedFetchAnswer, error) { return r.exec(ctx) })
	if err != nil {
		return a, err
	}
	if obs, ok := WireRecorderFrom(ctx).(scopedFetchObserver); ok {
		head, body, _, _ := req.BuildRequest()
		obs.ObserveUnrecorded(traffic.WireExchange{TaskID: wireTaskID(ctx), IntentID: RunInfoFrom(ctx).IntentID, Method: r.method, URL: req.URL,
			Status: a.status, RequestHead: head, RequestBody: body, ResponseHead: a.head, ResponseBody: a.body, DurationMS: a.ms})
	}
	return a, nil
}

func (r scopedFetchRequest) exec(ctx context.Context) (scopedFetchAnswer, error) {
	start := time.Now()
	resp, err := ExecInSandbox(ctx, r.argv(), "", r.timeoutMS+15_000, nil)
	if err != nil {
		return scopedFetchAnswer{}, err
	}
	a := scopedFetchAnswer{ms: time.Since(start).Milliseconds()}
	fail := func(what string) error {
		if detail := strings.TrimSpace(resp.Stderr); detail != "" {
			what += ": " + clipRunes(detail, 300)
		}
		return errors.New(what)
	}
	if resp.ExitCode == scopedFetchNoProxy {
		return a, errors.New("the worker has no egress proxy")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(resp.Stdout), ""))
	if err != nil || resp.Truncated {
		return a, fail("the answer of the worker cannot be read")
	}
	cut := len(raw) >= r.maxBytes+scopedFetchHeadRoom
	if !cut && (resp.TimedOut || resp.ExitCode != 0) {
		return a, fail(fmt.Sprintf("no complete answer (curl exit %d)", resp.ExitCode))
	}
	br := bufio.NewReader(bytes.NewReader(raw))
	res, err := http.ReadResponse(br, &http.Request{Method: r.method})
	if err != nil {
		return a, fail("the answer is not HTTP")
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, int64(r.maxBytes)+1))
	if len(body) > r.maxBytes {
		body, cut = body[:r.maxBytes], true
	} else if err != nil && !cut {
		return a, fail("the answer is incomplete")
	}
	if refusal := res.Header.Get(sandbox.EgressRefusalHeader); refusal != "" {
		// Only the proxy sets this header: it removes one that a target sent.
		msg := clipRunes(strings.TrimSpace(string(body)), 500)
		if refusal == sandbox.EgressRefusalDenied {
			return a, fmt.Errorf("refused by the task egress proxy, nothing was sent: %s", msg)
		}
		return a, fmt.Errorf("the egress proxy got no answer from the target: %s", msg)
	}
	a.status, a.header, a.body, a.truncated = res.StatusCode, res.Header, body, cut
	if head, _, ok := bytes.Cut(raw, []byte("\r\n\r\n")); ok {
		a.head = append(bytes.Clone(head), "\r\n\r\n"...)
	}
	return a, nil
}
