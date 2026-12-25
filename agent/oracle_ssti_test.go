package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// sstiTarget renders its "name" input the way the mode says. It returns the
// server and the inputs it received.
func sstiTarget(t *testing.T, mode string) (*httptest.Server, *[]string) {
	t.Helper()
	templated := regexp.MustCompile(`\{\{(\d+)\*(\d+)\}\}`)
	dollar := regexp.MustCompile(`\$\{(\d+)\*(\d+)\}`)
	bare := regexp.MustCompile(`(\d+)\*(\d+)`)
	eval := func(re *regexp.Regexp, in string, grouped bool) string {
		return re.ReplaceAllStringFunc(in, func(m string) string {
			g := re.FindStringSubmatch(m)
			a, _ := strconv.Atoi(g[1])
			b, _ := strconv.Atoi(g[2])
			out := strconv.Itoa(a * b)
			if grouped {
				for i := len(out) - 3; i > 0; i -= 3 {
					out = out[:i] + "," + out[i:]
				}
			}
			return out
		})
	}
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in string
		switch {
		case r.Header.Get("Content-Type") == "application/json":
			var body struct {
				User struct{ Name string } `json:"user"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			in = body.User.Name
		case strings.HasPrefix(r.URL.Path, "/path/"):
			in = strings.TrimPrefix(r.URL.Path, "/path/")
		case r.Header.Get("X-Name") != "":
			in = r.Header.Get("X-Name")
		default:
			in = r.FormValue("name")
		}
		seen = append(seen, in)
		switch mode {
		case "jinja":
			in = eval(templated, in, false)
		case "freemarker":
			in = eval(dollar, in, true)
		case "no-arithmetic": // Django-like: the probe is a parse error
			if strings.Contains(in, "{{") {
				w.WriteHeader(http.StatusInternalServerError)
			}
		case "stripping": // the delimiters are filtered out
			in = strings.NewReplacer("{{", "", "}}", "").Replace(in)
		case "html-escaped":
			in = html.EscapeString(in)
		case "calculator":
			in = eval(bare, in, false)
		case "silent":
			in = "thanks"
		case "expired":
			w.WriteHeader(http.StatusUnauthorized)
		}
		fmt.Fprintf(w, "<p>Hello %s</p>", in)
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

type plainReplayClient struct{}

func (plainReplayClient) Do(r *http.Request) (*http.Response, error) {
	return http.DefaultTransport.RoundTrip(r)
}

func TestSSTIOracle(t *testing.T) {
	cases := []struct {
		mode                    string
		confirmed, inconclusive bool
	}{
		{mode: "jinja", confirmed: true},
		{mode: "freemarker", confirmed: true}, // product printed with separators
		{mode: "echo"},                        // reflected, never evaluated
		{mode: "html-escaped"},                // the same, escaped
		{mode: "no-arithmetic", inconclusive: true},
		{mode: "stripping", inconclusive: true},
		{mode: "calculator"},                  // negative control evaluates too
		{mode: "silent", inconclusive: true},  // nothing reflected
		{mode: "expired", inconclusive: true}, // endpoint no longer answers as captured
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			srv, seen := sstiTarget(t, tc.mode)
			engine := VerificationEngineFor("Server-Side Template Injection", plainReplayClient{})
			bound := BoundRequest{Method: "GET", URL: srv.URL + "/?name=%7B%7Bconfig%7D%7D&x=1", Status: 200}
			if !engine.Applicable(bound) {
				t.Fatal("not applicable")
			}
			v, err := engine.Confirm(context.Background(), nil, bound)
			if err != nil {
				t.Fatal(err)
			}
			if v.Confirmed != tc.confirmed || v.Inconclusive != tc.inconclusive || v.Class != "ssti" || v.Rationale == "" {
				t.Fatalf("verdict %+v", v)
			}
			for _, in := range *seen {
				if strings.Contains(in, "config") {
					t.Fatalf("the agent's payload was replayed: %q", in)
				}
			}
			// The negative control goes first and carries no delimiters.
			if len(*seen) == 0 || !regexp.MustCompile(`^\d{4}\*\d{4}$`).MatchString((*seen)[0]) {
				t.Fatalf("first request is not the control: %q", *seen)
			}
		})
	}
}

// The probe goes wherever the captured request carried template syntax.
func TestSSTIOracleInjectionPoints(t *testing.T) {
	srv, _ := sstiTarget(t, "jinja")
	form := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	cases := map[string]BoundRequest{
		"form":   {Method: "POST", URL: srv.URL + "/", Header: form, Body: []byte("csrf=a&name=%7B%7B7*7%7D%7D")},
		"json":   {Method: "POST", URL: srv.URL + "/", Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"id":9007199254740993,"user":{"name":"{{7*7}}"}}`)},
		"path":   {Method: "GET", URL: srv.URL + "/path/%7B%7B7*7%7D%7D"},
		"header": {Method: "GET", URL: srv.URL + "/", Header: http.Header{"X-Name": {"{{7*7}}"}}},
	}
	for name, bound := range cases {
		bound.Status = 200
		v, err := VerificationEngineFor("SSTI", plainReplayClient{}).Confirm(context.Background(), nil, bound)
		if err != nil || !v.Confirmed || !strings.HasPrefix(v.Rationale, name) {
			t.Errorf("%s: %+v %v", name, v, err)
		}
	}
	engine := VerificationEngineFor("ssti", plainReplayClient{})
	for name, bound := range map[string]BoundRequest{
		"no template":   {Method: "GET", URL: srv.URL + "/?name=bob"},
		"delete":        {Method: "DELETE", URL: srv.URL + "/?name=%7B%7B7*7%7D%7D"},
		"cookie only":   {Method: "GET", URL: srv.URL + "/", Header: http.Header{"Cookie": {"a={{7*7}}"}}},
		"not http":      {Method: "GET", URL: "file:///etc/passwd?name=%7B%7B7*7%7D%7D"},
		"url with user": {Method: "GET", URL: "http://u:p@example.test/?name=%7B%7B7*7%7D%7D"},
	} {
		if engine.Applicable(bound) {
			t.Errorf("%s: applicable", name)
		}
	}
}

func TestVerificationEngineOnlyForSSTI(t *testing.T) {
	for _, class := range []string{"SSTI", "ssti-jinja2", "Server-Side Template Injection", "server_side_template_injection", "Template Injection"} {
		if VerificationEngineFor(class, plainReplayClient{}) == nil {
			t.Errorf("%q has no oracle", class)
		}
	}
	for _, class := range []string{"", "sqli", "xss", "cors", "Client-Side Template Injection", "template", "injection"} {
		if VerificationEngineFor(class, plainReplayClient{}) != nil {
			t.Errorf("%q has an oracle", class)
		}
	}
}

// A replay cannot repeat a Host header that names another virtual host, so it
// neither refutes nor confirms such an exchange, and sends nothing.
func TestSSTIOracleDoesNotJudgeAnotherVirtualHost(t *testing.T) {
	srv, seen := sstiTarget(t, "echo")
	authority := strings.TrimPrefix(srv.URL, "http://")
	for host, other := range map[string]bool{
		"":                  false,
		authority:           false,
		"app.example.test":  true,
		"127.0.0.1":         true, // another port
		"app.example.test:": true,
	} {
		*seen = nil
		bound := BoundRequest{Method: "GET", URL: srv.URL + "/?name=" + url.QueryEscape("{{7*7}}"), Status: 200, Header: http.Header{}}
		if host != "" {
			bound.Header.Set("Host", host)
		}
		v, err := (&sstiOracle{client: plainReplayClient{}}).Confirm(t.Context(), nil, bound)
		if err != nil || other && (!v.Inconclusive || v.Confirmed || len(*seen) != 0 || !strings.Contains(v.Rationale, "Host header")) ||
			!other && (v.Inconclusive || v.Confirmed || len(*seen) == 0) {
			t.Errorf("Host %q: %+v %v, %d requests", host, v, err, len(*seen))
		}
	}
	for host, u := range map[string]string{"App.Example.test.": "http://app.example.test/", "app.example.test:443": "https://app.example.test/", "app.example.test": "http://app.example.test:80/", "[::1]:80": "http://[::1]/"} {
		if otherVirtualHost(BoundRequest{URL: u, Header: http.Header{"Host": {host}}}) {
			t.Errorf("%s is the host of %s", host, u)
		}
	}
}
