package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
)

// Server-side template injection oracle. It never re-sends the agent's payload:
// each template expression found in the captured request is replaced with a
// multiplication of two random numbers, which only an evaluating engine can turn
// into the product. The negative control is the same multiplication without
// template delimiters: it has to come back as written.

const (
	sstiMaxInjectionPoints = 2
	sstiRequestTimeout     = 8 * time.Second
	sstiResponseCap        = 1 << 20
)

// sstiSyntaxes wrap an arithmetic expression for the common engines: Jinja2,
// Twig, Nunjucks, Handlebars-likes / Freemarker, Mako, Velocity-likes, EL /
// ERB, EJS / Ruby interpolation, Pug / Thymeleaf selection / Razor / Smarty.
var sstiSyntaxes = []string{"{{%s}}", "${%s}", "<%%= %s %%>", "#{%s}", "*{%s}", "@(%s)", "{%s}"}

// templateExprRe finds template syntax in a parameter value. It decides where a
// probe goes, not whether anything is vulnerable.
var templateExprRe = regexp.MustCompile(`(?s)\{\{.*?\}\}|\{%.*?%\}|\$\{.*?\}|#\{.*?\}|\*\{.*?\}|<%.*?%>|@\(.*?\)|\{\s*\d+\s*\*\s*\d+\s*\}`)

// numberRe matches a whole number, grouped ("7,006,652", as Freemarker prints)
// or plain.
var numberRe = regexp.MustCompile(`\d{1,3}(?:[,.\x{00a0}\x{202f} ]\d{3})+|\d+`)

// IsSSTIFinding reports whether vulnClass names server-side template injection.
// Client-side template injection runs in the browser and has no server response
// to check.
func IsSSTIFinding(vulnClass string) bool {
	lower := strings.ToLower(vulnClass)
	if strings.Contains(lower, "client") {
		return false
	}
	tokens := strings.FieldsFunc(lower, func(r rune) bool { return r < 'a' || r > 'z' })
	for i, token := range tokens {
		if token == "ssti" || (token == "template" && i+1 < len(tokens) && tokens[i+1] == "injection") {
			return true
		}
	}
	return false
}

type sstiOracle struct{ client ReplayClient }

// injectionPoint builds the captured request with its template expression
// replaced by probe.
type injectionPoint struct {
	name  string
	build func(probe string) BoundRequest
}

func (o *sstiOracle) Applicable(bound BoundRequest) bool {
	return len(injectionPoints(bound)) > 0
}

func (o *sstiOracle) Confirm(ctx context.Context, _ *db.DBFinding, bound BoundRequest) (ConfirmVerdict, error) {
	verdict := func(confirmed, inconclusive bool, rationale string) ConfirmVerdict {
		return ConfirmVerdict{Confirmed: confirmed, Inconclusive: inconclusive, Class: "ssti", Rationale: rationale}
	}
	points := injectionPoints(bound)
	if len(points) == 0 {
		return verdict(false, true, "no replayable template expression in the captured GET/POST request"), nil
	}
	if o.client == nil {
		return verdict(false, true, "no replay client"), nil
	}
	if otherVirtualHost(bound) {
		// A replay names the host of the URL, so it would test another virtual
		// host: neither answer says anything about the captured one.
		return verdict(false, true, "the captured request named another host in its Host header than in its URL, and a replay cannot repeat that"), nil
	}
	untested := "" // why something was left undecided; "" = nothing was
	if unprobedTemplate(bound) {
		untested = "the request has template syntax where no probe is put"
	}
	if len(points) > sstiMaxInjectionPoints {
		points = points[:sstiMaxInjectionPoints]
		untested = "more template expressions in the request than the replay tests"
	}
	var refuted []string
	for _, p := range points {
		v := o.testPoint(ctx, bound.Status, p)
		switch {
		case v.Confirmed:
			return verdict(true, false, v.Rationale), nil
		case v.Inconclusive:
			untested = v.Rationale
		default:
			refuted = append(refuted, v.Rationale)
		}
	}
	// Refuting takes every expression of the request, tested and negative.
	if untested != "" {
		return verdict(false, true, untested), nil
	}
	return verdict(false, false, strings.Join(refuted, "; ")), nil
}

// otherVirtualHost reports a captured Host header that is not the authority of
// the URL, as `curl -H "Host: app.example" http://203.0.113.10/` sends it.
func otherVirtualHost(bound BoundRequest) bool {
	u, err := url.Parse(bound.URL)
	if err != nil {
		return true
	}
	authority := func(host string) string {
		v := url.URL{Host: strings.ToLower(strings.TrimSpace(host))}
		port := v.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443"}[strings.ToLower(u.Scheme)]
		}
		return strings.TrimSuffix(v.Hostname(), ".") + " " + port
	}
	for name, values := range bound.Header {
		if strings.EqualFold(name, "Host") && slices.ContainsFunc(values, func(v string) bool { return authority(v) != authority(u.Host) }) {
			return true
		}
	}
	return false
}

// unprobedTemplate reports template syntax that injectionPoints puts no probe
// on: a parameter or field name, a value it cannot decode, a credential, skipped
// or repeated header, or a body of another type.
func unprobedTemplate(bound BoundRequest) bool {
	u, err := url.Parse(bound.URL)
	if err != nil || unprobedPairs(u.RawQuery) {
		return true
	}
	for name, values := range bound.Header {
		name = http.CanonicalHeaderKey(name)
		if (len(values) != 1 || sstiSkippedHeaders[name] || sstiCredentialHeaders[name]) &&
			slices.ContainsFunc(values, templateExprRe.MatchString) {
			return true
		}
	}
	if len(bound.Body) == 0 {
		return false
	}
	mediaType, _, _ := mime.ParseMediaType(bound.Header.Get("Content-Type"))
	switch {
	case mediaType == "application/x-www-form-urlencoded" || mediaType == "":
		return unprobedPairs(string(bound.Body))
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		var doc any
		if json.Unmarshal(bound.Body, &doc) == nil {
			return templateInKey(doc)
		}
	}
	return templateExprRe.Match(bound.Body)
}

// unprobedPairs finds what formPoints leaves alone in a query or form.
func unprobedPairs(raw string) bool {
	for _, pair := range strings.Split(raw, "&") {
		key, value, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(key); err == nil {
			key = decoded
		}
		if _, err := url.QueryUnescape(value); templateExprRe.MatchString(key) || err != nil && templateExprRe.MatchString(value) {
			return true
		}
	}
	return false
}

func templateInKey(node any) bool {
	switch node := node.(type) {
	case map[string]any:
		for key, value := range node {
			if templateExprRe.MatchString(key) || templateInKey(value) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(node, templateInKey)
	}
	return false
}

func (o *sstiOracle) testPoint(ctx context.Context, capturedStatus int, p injectionPoint) ConfirmVerdict {
	inconclusive := func(format string, args ...any) ConfirmVerdict {
		return ConfirmVerdict{Inconclusive: true, Rationale: p.name + ": " + fmt.Sprintf(format, args...)}
	}
	a, b, err := sstiOperands()
	if err != nil {
		return inconclusive("no random operands: %v", err)
	}
	literal, product := fmt.Sprintf("%d*%d", a, b), strconv.FormatInt(a*b, 10)

	// Negative control first, so nothing this replay stored can reach it.
	status, body, err := o.send(ctx, p.build(literal))
	if err != nil {
		return inconclusive("replay not sent: %s", replayError(err))
	}
	if status != capturedStatus {
		return inconclusive("endpoint answered %d, the capture had %d", status, capturedStatus)
	}
	if containsNumber(body, product) {
		return ConfirmVerdict{Rationale: p.name + ": the negative control (no template delimiters) was evaluated too, so the result is not from a template"}
	}
	reflected := echoes(body, literal)

	// verbatim stays true only while every probe comes back exactly as sent.
	verbatim := true
	for _, syntax := range sstiSyntaxes {
		probe := fmt.Sprintf(syntax, literal)
		status, body, err := o.send(ctx, p.build(probe))
		if err != nil {
			return inconclusive("replay not sent: %s", replayError(err))
		}
		if status != capturedStatus {
			verbatim = false // a parse error can be the engine reading the probe
			continue
		}
		if !containsNumber(body, product) {
			verbatim = verbatim && echoes(body, probe)
			continue
		}
		if !reflected {
			return inconclusive("a probe was evaluated but the negative control was not reflected")
		}
		return ConfirmVerdict{Confirmed: true, Rationale: fmt.Sprintf("%s: %s evaluated to %s, the literal %s stayed literal",
			p.name, probe, product, literal)}
	}
	if !reflected {
		return inconclusive("the response does not reflect this input, so evaluation cannot be observed")
	}
	// Refuting needs proof of non-evaluation. An engine without arithmetic
	// (Django, Go, Handlebars) rejects or swallows a probe instead of echoing it.
	if !verbatim {
		return inconclusive("some probes were altered or rejected, so evaluation cannot be ruled out")
	}
	return ConfirmVerdict{Rationale: p.name + ": every template probe came back exactly as sent, unevaluated"}
}

// jsonUnescaper undoes the escapes JSON encoders use for HTML characters.
var jsonUnescaper = strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&")

// echoes reports whether body reflects sent, allowing for HTML or JSON escaping.
func echoes(body, sent string) bool {
	return strings.Contains(body, sent) || strings.Contains(html.UnescapeString(jsonUnescaper.Replace(body)), sent)
}

func (o *sstiOracle) send(ctx context.Context, r BoundRequest) (int, string, error) {
	ctx, cancel := context.WithTimeout(ctx, sstiRequestTimeout)
	defer cancel()
	var body io.Reader
	if len(r.Body) > 0 {
		body = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, r.URL, body)
	if err != nil {
		return 0, "", err
	}
	req.Header = r.Header
	resp, err := o.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, sstiResponseCap))
	if err != nil {
		return 0, "", err
	}
	return resp.StatusCode, string(raw), nil
}

// replayError drops the URL net/http puts into its errors: a query can carry
// session tokens and the rationale is stored on the finding.
func replayError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	msg := []rune(err.Error())
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return string(msg)
}

func sstiOperands() (a, b int64, err error) {
	var out [2]int64
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(9000))
		if err != nil {
			return 0, 0, err
		}
		out[i] = n.Int64() + 1000
	}
	return out[0], out[1], nil
}

func containsNumber(body, number string) bool {
	for _, m := range numberRe.FindAllString(body, -1) {
		digits := strings.Map(func(r rune) rune {
			if r < '0' || r > '9' {
				return -1
			}
			return r
		}, m)
		if digits == number {
			return true
		}
	}
	return false
}

// replaceTemplate swaps the span from the first to the last template expression
// of value for probe, keeping any context break-out around it.
func replaceTemplate(value string) (func(probe string) string, bool) {
	found := templateExprRe.FindAllStringIndex(value, -1)
	if len(found) == 0 {
		return nil, false
	}
	start, end := found[0][0], found[len(found)-1][1]
	return func(probe string) string { return value[:start] + probe + value[end:] }, true
}

// sstiSkippedHeaders are not copied to a replay; sstiCredentialHeaders are sent
// but never probed.
var (
	sstiSkippedHeaders = map[string]bool{
		"Host": true, "Content-Length": true, "Connection": true, "Proxy-Connection": true,
		"Proxy-Authorization": true, "Transfer-Encoding": true, "Accept-Encoding": true,
		"Keep-Alive": true, "Te": true, "Trailer": true, "Upgrade": true, "Expect": true,
		"If-None-Match": true, "If-Modified-Since": true, "Range": true,
	}
	sstiCredentialHeaders = map[string]bool{"Cookie": true, "Authorization": true}
)

// injectionPoints lists where bound carries template syntax: query parameters,
// path segments, form fields, JSON strings and plain headers. Only GET and POST
// are replayed.
func injectionPoints(bound BoundRequest) []injectionPoint {
	if bound.Method != http.MethodGet && bound.Method != http.MethodPost {
		return nil
	}
	u, err := url.Parse(bound.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil
	}
	header := http.Header{}
	for name, values := range bound.Header {
		if name = http.CanonicalHeaderKey(name); !sstiSkippedHeaders[name] {
			header[name] = values
		}
	}
	base := BoundRequest{Method: bound.Method, URL: bound.URL, Header: header, Body: bound.Body, Status: bound.Status}
	request := func() BoundRequest {
		r := base
		r.Header = base.Header.Clone()
		return r
	}
	var out []injectionPoint

	for _, f := range formPoints(u.RawQuery) {
		out = append(out, injectionPoint{"query " + f.name, func(probe string) BoundRequest {
			c := *u
			c.RawQuery = f.build(probe)
			r := request()
			r.URL = c.String()
			return r
		}})
	}

	mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	switch {
	case len(bound.Body) == 0:
	case mediaType == "application/x-www-form-urlencoded" || mediaType == "":
		for _, f := range formPoints(string(bound.Body)) {
			out = append(out, injectionPoint{"form " + f.name, func(probe string) BoundRequest {
				r := request()
				r.Body = []byte(f.build(probe))
				return r
			}})
		}
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		for _, f := range jsonPoints(bound.Body) {
			out = append(out, injectionPoint{"json " + f.name, func(probe string) BoundRequest {
				r := request()
				r.Body = []byte(f.build(probe))
				return r
			}})
		}
	}

	segments := strings.Split(u.EscapedPath(), "/")
	for i, segment := range segments {
		value, err := url.PathUnescape(segment)
		if err != nil {
			continue
		}
		swap, ok := replaceTemplate(value)
		if !ok {
			continue
		}
		out = append(out, injectionPoint{"path segment " + strconv.Itoa(i), func(probe string) BoundRequest {
			parts := slices.Clone(segments)
			parts[i] = url.PathEscape(swap(probe))
			c := *u
			c.RawPath = strings.Join(parts, "/")
			c.Path, _ = url.PathUnescape(c.RawPath)
			r := request()
			r.URL = c.String()
			return r
		}})
	}

	names := make([]string, 0, len(header))
	for name := range header {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if sstiCredentialHeaders[name] || len(header[name]) != 1 {
			continue
		}
		swap, ok := replaceTemplate(header[name][0])
		if !ok {
			continue
		}
		out = append(out, injectionPoint{"header " + name, func(probe string) BoundRequest {
			r := request()
			r.Header.Set(name, swap(probe))
			return r
		}})
	}
	return out
}

type namedPoint struct {
	name  string
	build func(probe string) string
}

// formPoints reads a query or urlencoded body, keeping the order and spelling of
// every other pair.
func formPoints(raw string) []namedPoint {
	var out []namedPoint
	pairs := strings.Split(raw, "&")
	for i, pair := range pairs {
		key, escaped, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		value, err := url.QueryUnescape(escaped)
		if err != nil {
			continue
		}
		swap, ok := replaceTemplate(value)
		if !ok {
			continue
		}
		name, err := url.QueryUnescape(key)
		if err != nil {
			name = key
		}
		out = append(out, namedPoint{name, func(probe string) string {
			copied := slices.Clone(pairs)
			copied[i] = key + "=" + url.QueryEscape(swap(probe))
			return strings.Join(copied, "&")
		}})
	}
	return out
}

// jsonPoints lists the string values of a JSON document that carry template
// syntax, in key order.
func jsonPoints(raw []byte) []namedPoint {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if dec.Decode(&doc) != nil {
		return nil
	}
	var out []namedPoint
	encode := func() string {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if enc.Encode(doc) != nil {
			return ""
		}
		return strings.TrimSuffix(buf.String(), "\n")
	}
	var walk func(node any, name string, set func(string))
	walk = func(node any, name string, set func(string)) {
		switch v := node.(type) {
		case string:
			swap, ok := replaceTemplate(v)
			if !ok || set == nil {
				return
			}
			out = append(out, namedPoint{name, func(probe string) string {
				set(swap(probe))
				defer set(v)
				return encode()
			}})
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				walk(v[k], strings.TrimPrefix(name+"."+k, "."), func(s string) { v[k] = s })
			}
		case []any:
			for i := range v {
				walk(v[i], name+"["+strconv.Itoa(i)+"]", func(s string) { v[i] = s })
			}
		}
	}
	walk(doc, "", nil)
	return out
}
