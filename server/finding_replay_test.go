package server

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/egress"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/traffic"
)

type replayFixture struct {
	s      *Server
	f      *db.RecordedFinding
	taskID int64
	hits   *atomic.Int64
	req    func(string, string, string) *httptest.ResponseRecorder
}

// replayTarget renders ?name= as the path says: /ssti evaluates {{a*b}}, /echo
// reflects it, /away redirects to other.
func replayTarget(t *testing.T, other string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	templated := regexp.MustCompile(`\{\{(\d+)\*(\d+)\}\}`)
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		name := r.URL.Query().Get("name")
		switch r.URL.Path {
		case "/ssti":
			name = templated.ReplaceAllStringFunc(name, func(m string) string {
				g := templated.FindStringSubmatch(m)
				a, _ := strconv.Atoi(g[1])
				b, _ := strconv.Atoi(g[2])
				return strconv.Itoa(a * b)
			})
		case "/static": // ignores its input
			name = "49"
		case "/away":
			http.Redirect(w, r, other+"/ssti?"+r.URL.RawQuery, http.StatusFound)
			return
		}
		fmt.Fprintf(w, "Hello rendered %s", name)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// newReplayFixture binds one captured {{7*7}} exchange with targetURL to a
// finding of vulnClass. The host is not in the task's scope yet.
func newReplayFixture(t *testing.T, vulnClass, targetURL string, hits *atomic.Int64, status int) replayFixture {
	t.Helper()
	x := newUnboundReplayFixture(t, vulnClass)
	x.hits = hits
	x.bind(t, capture{id: "replay", method: "GET", url: templated(targetURL), status: status, head: "User-Agent: test\nCookie: session=abc\n"})
	return x
}

func newUnboundReplayFixture(t *testing.T, vulnClass string) replayFixture {
	t.Helper()
	s, f, req := trafficEvidenceServer(t)
	// The fixture's recording proxy is not listening; replay goes direct.
	// TestReplayThroughRecordingProxy covers the captured route.
	s.m.trafficOn = false
	// NewManager sets the link. It has no audit loop here, which would take the
	// ban checks that the tests ask for.
	s.m.stagnation = &stagnationLink{m: s.m, tracker: traffic.NewStagnationTracker(1000), health: traffic.NewTargetHealthTracker(),
		wake: make(chan struct{}, 1), sem: make(chan struct{}, 4), done: make(chan struct{}), auditStop: make(chan struct{})}
	go s.m.stagnation.run()
	t.Cleanup(s.m.stagnation.stop)
	if _, err := s.m.pg.Exec(`UPDATE findings SET vulnclass=$2 WHERE id=$1`, f.FindingID, vulnClass); err != nil {
		t.Fatal(err)
	}
	return replayFixture{s: s, f: f, taskID: findingTaskID(t, s, f.FindingID), req: req}
}

func templated(targetURL string) string { return targetURL + "?name=" + url.QueryEscape("{{7*7}}") }

// capture is one exchange to put in the capture store and bind as proof. Its
// response is "Hello rendered 49", or resp when a quote has to select it.
type capture struct {
	id, method, url, head, body, resp string
	status                            int
}

func (x replayFixture) bind(t *testing.T, c capture) {
	t.Helper()
	u, err := url.Parse(c.url)
	if err != nil {
		t.Fatal(err)
	}
	if c.status == 0 {
		c.status = 200
	}
	if c.resp == "" {
		c.resp = "Hello rendered 49"
	}
	body := []byte(c.resp)
	if _, err := x.s.m.traffic.DB().Exec(`INSERT INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path,task_id) VALUES(?,1,?,?,?,?,?,'text/plain',?,?,'',?)`,
		c.id, u.Host, c.method, u.Path, c.url, c.status, len(c.body), len(body), strconv.FormatInt(x.taskID, 10)); err != nil {
		t.Fatal(err)
	}
	head := c.method + " " + u.RequestURI() + " HTTP/1.1\n" + c.head
	if _, err := x.s.m.traffic.DB().Exec(`INSERT INTO exchange_bodies(id,req_head,resp_head,req_body,resp_body) VALUES(?,?,'HTTP/1.1 200 OK',?,?)`, c.id, head, []byte(c.body), body); err != nil {
		t.Fatal(err)
	}
	w := x.req("POST", fmt.Sprintf("/api/exploration/findings/%d/traffic", x.f.FindingID), fmt.Sprintf(`{"traffic_refs":[{"traffic_id":%q,"role":"proof"}]}`, c.id))
	if w.Code != 200 {
		t.Fatalf("bind: %d %s", w.Code, w.Body)
	}
}

func (x replayFixture) allow(t *testing.T) {
	t.Helper()
	if _, err := x.s.m.Assets().AddOperatorScope(x.taskID, "ip", "127.0.0.1", "test target"); err != nil {
		t.Fatal(err)
	}
}

// verify reports the finding as the reporter agent does (no intent) and returns
// what was stored.
func (x replayFixture) verify(t *testing.T) (status, note, method string) {
	t.Helper()
	return x.verifyAs(t, findingTaskContext(t, x.s, x.f.NodeID))
}

func (x replayFixture) verifyAs(t *testing.T, ctx context.Context) (status, note, method string) {
	t.Helper()
	res := x.report(t, ctx, "Hello rendered 49")
	if res.IsError {
		t.Fatal(res.Flatten())
	}
	status, note, method = x.stored(t)
	if msg := res.Flatten(); !strings.Contains(msg, "verification: "+status) {
		t.Fatalf("tool result %q disagrees with stored %s", msg, status)
	}
	return
}

// report calls update_finding_report with one quote.
func (x replayFixture) report(t *testing.T, ctx context.Context, quote string) actool.Result {
	t.Helper()
	in := fmt.Sprintf(`{"finding_id":%d,"report":"# report","evidence_version":null,"poe_level":3,"evidence_quotes":[%q]}`, x.f.NodeID, quote)
	res, err := x.s.toolUpdateFindingReport().Call(ctx, json.RawMessage(in), &actool.ToolContext{})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (x replayFixture) stored(t *testing.T) (status, note, method string) {
	t.Helper()
	if err := x.s.m.pg.QueryRow(`SELECT verification_status, verification_note, confirmation_method FROM findings WHERE id=$1`, x.f.FindingID).
		Scan(&status, &note, &method); err != nil {
		t.Fatal(err)
	}
	return
}

// intent is the context of a worker intent that reports its own finding.
func (x replayFixture) intent(t *testing.T, guard *intercept.StatefulTargetGuard, intentID int64) context.Context {
	t.Helper()
	ctx := intercept.WithStatefulGuard(findingTaskContext(t, x.s, x.f.NodeID), guard)
	return intercept.WithStatefulActor(ctx, strconv.FormatInt(x.taskID, 10), intentID)
}

func TestReplayConfirmsRealSSTI(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", hits, 200)
	x.allow(t)
	status, note, method := x.verify(t)
	if status != db.VerificationVerified || note != "" || method != db.ConfirmationReplay || hits.Load() != 2 {
		t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
	}
}

// The quote is real captured bytes, but the endpoint only reflects its input.
func TestReplayRefutesReflectedInput(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newReplayFixture(t, "Server-Side Template Injection", srv.URL+"/echo", hits, 200)
	x.allow(t)
	status, note, method := x.verify(t)
	if status != db.VerificationUnverified || !strings.HasPrefix(note, "replay refuted the finding: ") || method != db.ConfirmationQuote || hits.Load() == 0 {
		t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
	}
}

// A class without an oracle verifies exactly as before and sends nothing.
func TestReplaySkipsClassWithoutOracle(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newReplayFixture(t, "sqli", srv.URL+"/echo", hits, 200)
	x.allow(t)
	status, note, method := x.verify(t)
	if status != db.VerificationVerified || note != "" || method != db.ConfirmationQuote || hits.Load() != 0 {
		t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
	}
}

// Every gate refusal sends nothing, and a class with an oracle is not verified
// on its quote alone.
func TestReplayStaysInsideTaskScope(t *testing.T) {
	cases := map[string]struct {
		prepare func(t *testing.T, x replayFixture)
		want    string
	}{
		"host not in scope": {func(t *testing.T, x replayFixture) {}, "not in the task's approved scope"},
		"agent-added scope": {func(t *testing.T, x replayFixture) {
			if _, err := x.s.m.Assets().AddAgentScope(x.taskID, "ip", "127.0.0.1", "agent wants it", "agent"); err != nil {
				t.Fatal(err)
			}
		}, "not in the task's approved scope"},
		"block rule": {func(t *testing.T, x replayFixture) {
			x.allow(t)
			rule, err := x.s.m.pg.CreateAssetInterceptRule("exact_ip", "127.0.0.1", "test", true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = x.s.m.pg.Exec(`DELETE FROM asset_intercept_rules WHERE id=$1`, rule.ID) })
		}, "approved scope"},
		"paused task": {func(t *testing.T, x replayFixture) {
			x.allow(t)
			x.s.engine.Pause(strconv.FormatInt(x.taskID, 10), context.Canceled)
		}, "paused"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv, hits := replayTarget(t, "")
			x := newReplayFixture(t, "ssti", srv.URL+"/echo", hits, 200)
			tc.prepare(t, x)
			status, note, method := x.verify(t)
			if status != db.VerificationNotAssessed || method != db.ConfirmationQuote || hits.Load() != 0 ||
				!strings.HasPrefix(note, replayNotRunPrefix) || !strings.Contains(note, tc.want) {
				t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
			}
		})
	}
}

// A name in scope does not open the addresses of GAUNTLET's own host, with the
// sandbox off too; a scope entry for the address does. localhost stands for a
// name that a target points here.
func TestReplayRefusesOwnHostBehindScopedName(t *testing.T) {
	for _, named := range []bool{false, true} {
		t.Run(fmt.Sprintf("address in scope %v", named), func(t *testing.T) {
			srv, hits := replayTarget(t, "")
			x := newReplayFixture(t, "ssti", strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)+"/ssti", hits, 200)
			scopes := [][2]string{{"exact_host", "localhost"}}
			if named {
				scopes = append(scopes, [2]string{"ip", "127.0.0.1"}, [2]string{"ip", "::1"})
			}
			for _, sc := range scopes {
				if _, err := x.s.m.Assets().AddOperatorScope(x.taskID, sc[0], sc[1], "test target"); err != nil {
					t.Fatal(err)
				}
			}
			status, note, method := x.verify(t)
			if named {
				if status != db.VerificationVerified || method != db.ConfirmationReplay || hits.Load() != 2 {
					t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
				}
				return
			}
			if status != db.VerificationNotAssessed || method != db.ConfirmationQuote || hits.Load() != 0 ||
				!strings.HasPrefix(note, replayNotRunPrefix) || !strings.Contains(note, "address of the host GAUNTLET runs on") {
				t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
			}
		})
	}
}

// A decoy can evaluate a template too. A replay that confirms the behaviour
// leaves the exchange marked, and the mark is what prove_goal refuses on
// (agent/decoy_evidence.go).
func TestReplayDoesNotClearDecoyMark(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newUnboundReplayFixture(t, "ssti")
	x.hits = hits
	x.allow(t)
	record := func(path, headers, body string) string {
		t.Helper()
		id, err := x.s.m.traffic.RecordWireExchange(traffic.WireExchange{TaskID: strconv.FormatInt(x.taskID, 10), Method: http.MethodGet, URL: srv.URL + path, Status: 200,
			RequestHead:  []byte("GET " + path + " HTTP/1.1\r\nHost: " + strings.TrimPrefix(srv.URL, "http://") + "\r\n\r\n"),
			ResponseHead: []byte("HTTP/1.1 200 OK\r\n" + headers + "\r\n"), ResponseBody: []byte(body)})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	const app = "Content-Type: text/html\r\nServer: Apache\r\nX-Powered-By: PHP\r\n"
	record("/", app, `<a href="/a">a</a><a href="/b">b</a><a href="/c">c</a><a href="/d">d</a>`)
	for _, p := range []string{"/a", "/b", "/c", "/d"} {
		record(p, app, "<p>"+p+"</p>")
	}
	decoy := record("/ssti?name="+url.QueryEscape("{{7*7}}"), "Content-Type: application/json\r\n", "Hello rendered 49")
	if w := x.req("POST", fmt.Sprintf("/api/exploration/findings/%d/traffic", x.f.FindingID), fmt.Sprintf(`{"traffic_refs":[{"traffic_id":%q,"role":"proof"}]}`, decoy)); w.Code != 200 {
		t.Fatalf("bind: %d %s", w.Code, w.Body)
	}
	marked := func(when string) {
		t.Helper()
		got, err := x.s.evidenceStore().SuspectedDecoys(context.Background(), x.taskID, []string{decoy})
		if err != nil || got[decoy] == "" {
			t.Fatalf("%s the replay the exchange is not marked: %v, %v", when, got, err)
		}
	}
	marked("before")
	if status, note, method := x.verify(t); status != db.VerificationVerified || method != db.ConfirmationReplay || hits.Load() != 2 {
		t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
	}
	marked("after")
}

// banTarget makes the task see host (host:port) ban this client: two pages that
// opened before answer 429 with a long Retry-After.
func (x replayFixture) banTarget(t *testing.T, host string) {
	t.Helper()
	for _, status := range []int{200, 429} {
		for _, page := range []string{"/", "/login"} {
			x.s.m.stagnation.health.Observe(traffic.TargetHealthSample{TaskID: strconv.FormatInt(x.taskID, 10), Host: host, Method: "GET",
				Path: page, Template: page, StatusCode: status, Header: http.Header{"Retry-After": {"2400"}}, At: time.Now()})
		}
	}
	if bans, _ := x.s.m.stagnation.health.Bans(strconv.FormatInt(x.taskID, 10)); len(bans) == 0 {
		t.Fatalf("%s is not banned", host)
	}
}

// A host that banned this client gets no replay until the ban is over, also when
// the operator resumed the task and the check of the ban is still due.
func TestReplayWaitsForHostBan(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", hits, 200)
	x.allow(t)
	host, health := strings.TrimPrefix(srv.URL, "http://"), x.s.m.stagnation.health
	x.banTarget(t, host)
	for _, when := range []string{"during the ban", "after a resume"} {
		status, note, method := x.verify(t)
		if status != db.VerificationNotAssessed || method != db.ConfirmationQuote || hits.Load() != 0 ||
			!strings.HasPrefix(note, replayNotRunPrefix) || !strings.Contains(note, "banned this client") {
			t.Fatalf("%s: status=%s note=%q method=%s hits=%d", when, status, note, method, hits.Load())
		}
		health.RecheckBans(strconv.FormatInt(x.taskID, 10))
	}
	due := health.DueBanChecks(strconv.FormatInt(x.taskID, 10))
	if len(due) != 1 {
		t.Fatalf("ban checks due: %+v", due)
	}
	if _, ok := health.FinishBanCheck(due[0], traffic.BanCheck{Status: 200}); !ok {
		t.Fatal("the ban did not end")
	}
	if status, note, method := x.verify(t); status != db.VerificationVerified || method != db.ConfirmationReplay || hits.Load() != 2 {
		t.Fatalf("after the ban: status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
	}
}

// Another port of the host is another target, and a ban that starts between two
// requests of a replay stops the second one.
func TestReplayStopsWhenHostBansMidway(t *testing.T) {
	var x replayFixture
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			x.banTarget(t, r.Host)
		}
		fmt.Fprintf(w, "Hello rendered %s", r.URL.Query().Get("name"))
	}))
	t.Cleanup(srv.Close)
	x = newReplayFixture(t, "ssti", srv.URL+"/echo", &hits, 200)
	x.allow(t)
	x.banTarget(t, "127.0.0.1:1")
	status, note, method := x.verify(t)
	if status != db.VerificationNotAssessed || method != db.ConfirmationQuote || hits.Load() != 1 || !strings.Contains(note, "banned this client") {
		t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
	}
}

// With capture on, the replay leaves through the recording proxy like the
// agent's traffic, and its pinned upstream leg is gated too.
func TestReplayThroughRecordingProxy(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", hits, 200)
	x.allow(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	recorder, err := traffic.Open(filepath.Join(t.TempDir(), "recorder"), addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = recorder.Close() })
	go func() { _ = recorder.Start() }()
	for range 100 {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	evidence := x.s.m.traffic
	x.s.m.traffic, x.s.m.trafficOn = recorder, true
	t.Cleanup(func() { x.s.m.traffic = evidence })

	// The evidence was bound above, so the report no longer reads the capture store.
	status, note, method := x.verify(t)
	if status != db.VerificationVerified || method != db.ConfirmationReplay || hits.Load() != 2 {
		t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
	}
	var captured int
	if err := recorder.DB().QueryRow(`SELECT count(*) FROM exchanges WHERE task_id=?`, strconv.FormatInt(x.taskID, 10)).Scan(&captured); err != nil || captured != 2 {
		t.Fatalf("recorded %d replay exchanges for the task: %v", captured, err)
	}
}

// The target gate applies to a replay as it does to the agent's own calls.
func TestReplayPassesTargetGate(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", hits, 200)
	x.allow(t)
	task, ok := x.s.m.Task(strconv.FormatInt(x.taskID, 10))
	if !ok {
		t.Fatal("task not loaded")
	}
	task.targetGate.Store(true)
	status, note, method := x.verify(t)
	// Approved scope covers the target, so the gated dial goes through.
	if status != db.VerificationVerified || method != db.ConfirmationReplay || hits.Load() != 2 {
		t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
	}
}

func TestReplayDoesNotFollowRedirects(t *testing.T) {
	other, otherHits := replayTarget(t, "")
	srv, hits := replayTarget(t, other.URL)
	x := newReplayFixture(t, "ssti", srv.URL+"/away", hits, 200)
	x.allow(t)
	status, note, method := x.verify(t)
	if status != db.VerificationNotAssessed || !strings.HasPrefix(note, replayInconclusivePrefix) ||
		method != db.ConfirmationQuote || hits.Load() == 0 || otherHits.Load() != 0 {
		t.Fatalf("status=%s note=%q method=%s hits=%d redirected=%d", status, note, method, hits.Load(), otherHits.Load())
	}
}

// Binding an exchange that cannot decide never gets a refuted finding verified:
// it stays unassessed, as the undecided exchange does on its own.
func TestReplayUndecidedExchangeNeverVerifies(t *testing.T) {
	for name, order := range map[string][]string{"refuting first": {"/echo", "/static"}, "undecided first": {"/static", "/echo"}} {
		t.Run(name, func(t *testing.T) {
			srv, _ := replayTarget(t, "")
			x := newUnboundReplayFixture(t, "ssti")
			x.allow(t)
			for _, path := range order {
				x.bind(t, capture{id: path, method: "GET", url: templated(srv.URL + path)})
			}
			status, note, _ := x.verify(t)
			if status != db.VerificationNotAssessed || !strings.HasPrefix(note, replayInconclusivePrefix) {
				t.Fatalf("status=%s note=%q", status, note)
			}
		})
	}
	t.Run("undecided alone", func(t *testing.T) {
		srv, hits := replayTarget(t, "")
		x := newReplayFixture(t, "ssti", srv.URL+"/static", nil, 200)
		x.allow(t)
		status, note, method := x.verify(t)
		if status != db.VerificationNotAssessed || !strings.HasPrefix(note, replayInconclusivePrefix) || method != db.ConfirmationQuote || hits.Load() == 0 {
			t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
		}
	})
}

// Reporting an unchanged finding again sends nothing, and new evidence versions
// share one request budget.
func TestReplayOncePerEvidenceVersion(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newReplayFixture(t, "ssti", srv.URL+"/echo", nil, 200)
	x.allow(t)
	for range 3 {
		if status, note, _ := x.verify(t); status != db.VerificationUnverified || !strings.HasPrefix(note, replayRefutedPrefix) {
			t.Fatalf("status=%s note=%q", status, note)
		}
	}
	if hits.Load() != 8 {
		t.Fatalf("three reports of one finding sent %d requests", hits.Load())
	}
	var status, note string
	for i := range 6 {
		x.bind(t, capture{id: fmt.Sprintf("more%d", i), method: "GET", url: templated(srv.URL + "/echo")})
		status, note, _ = x.verify(t)
	}
	if hits.Load() != replayMaxRequests || status != db.VerificationNotAssessed || !strings.Contains(note, "used up") {
		t.Fatalf("status=%s note=%q hits=%d", status, note, hits.Load())
	}
}

// A replay that sent nothing is not remembered: it runs once the scope allows.
func TestReplayRetriesAfterRefusal(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", nil, 200)
	if status, _, _ := x.verify(t); status != db.VerificationNotAssessed {
		t.Fatalf("status=%s", status)
	}
	x.allow(t)
	if status, note, method := x.verify(t); status != db.VerificationVerified || method != db.ConfirmationReplay || hits.Load() != 2 {
		t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
	}
}

// methodTarget evaluates a posted {{a*b}} and counts the method a framework
// would act on.
func methodTarget(t *testing.T) (*httptest.Server, func() map[string]int) {
	t.Helper()
	expr := regexp.MustCompile(`\{\{(\d+)\*(\d+)\}\}`)
	var mu sync.Mutex
	seen := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.Method
		if o := r.Header.Get("X-HTTP-Method-Override"); o != "" {
			method = o
		}
		if o := r.FormValue("_method"); o != "" {
			method = o
		}
		mu.Lock()
		seen[method]++
		mu.Unlock()
		name := expr.ReplaceAllStringFunc(r.FormValue("name"), func(m string) string {
			g := expr.FindStringSubmatch(m)
			a, _ := strconv.Atoi(g[1])
			b, _ := strconv.Atoi(g[2])
			return strconv.Itoa(a * b)
		})
		fmt.Fprintf(w, "Hello rendered %s", name)
	}))
	t.Cleanup(srv.Close)
	return srv, func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		return maps.Clone(seen)
	}
}

const formHead = "Content-Type: application/x-www-form-urlencoded\n"

// A POST is replayed only when the operator opted in and the caller is an intent
// that passes the stateful guard.
func TestReplayPostNeedsOptInAndLease(t *testing.T) {
	cases := map[string]struct {
		optIn    string
		reporter bool
		prepare  func(guard *intercept.StatefulTargetGuard, taskID string)
		want     string // "" means the POST is replayed
	}{
		"off by default":           {want: "POST replay is off"},
		"caller without an intent": {optIn: "1", reporter: true, want: "needs an intent"},
		"no baseline":              {optIn: "1", want: "baseline required"},
		"lease held": {optIn: "1", want: "mutation lease", prepare: func(g *intercept.StatefulTargetGuard, taskID string) {
			g.RecordBaseline(taskID, "127.0.0.1")
			g.AcquireMutationLease(taskID, "127.0.0.1", 99)
		}},
		"opted in": {optIn: "1", prepare: func(g *intercept.StatefulTargetGuard, taskID string) {
			g.RecordBaseline(taskID, "127.0.0.1")
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv(replayPostEnv, tc.optIn)
			srv, seen := methodTarget(t)
			x := newUnboundReplayFixture(t, "ssti")
			x.allow(t)
			x.bind(t, capture{id: "post", method: "POST", url: srv.URL + "/render", head: formHead, body: "name=%7B%7B7*7%7D%7D"})
			guard := intercept.NewStatefulTargetGuard()
			if tc.prepare != nil {
				tc.prepare(guard, strconv.FormatInt(x.taskID, 10))
			}
			ctx := x.intent(t, guard, 7)
			if tc.reporter {
				ctx = findingTaskContext(t, x.s, x.f.NodeID)
			}
			status, note, method := x.verifyAs(t, ctx)
			if tc.want == "" {
				if status != db.VerificationVerified || method != db.ConfirmationReplay || seen()["POST"] != 2 {
					t.Fatalf("status=%s note=%q method=%s seen=%v", status, note, method, seen())
				}
				return
			}
			if status != db.VerificationNotAssessed || !strings.HasPrefix(note, replayNotRunPrefix) || !strings.Contains(note, tc.want) || len(seen()) != 0 {
				t.Fatalf("status=%s note=%q seen=%v", status, note, seen())
			}
		})
	}
}

// Opted in and holding the lease, a POST that would act as a DELETE is still
// never sent.
func TestReplayRefusesMethodOverride(t *testing.T) {
	t.Setenv(replayPostEnv, "1")
	const probe = "name=%7B%7B7*7%7D%7D"
	for name, c := range map[string]capture{
		"header":     {method: "POST", head: formHead + "X-HTTP-Method-Override: DELETE\n", body: probe},
		"form field": {method: "POST", head: formHead, body: "_method=DELETE&" + probe},
		"json field": {method: "POST", head: "Content-Type: application/json\n", body: `{"_method":"DELETE","name":"{{7*7}}"}`},
		"query":      {method: "GET", url: "?_method=DELETE&" + probe},
		"compressed": {method: "POST", head: formHead + "Content-Encoding: gzip\n", body: probe},
	} {
		t.Run(name, func(t *testing.T) {
			srv, seen := methodTarget(t)
			x := newUnboundReplayFixture(t, "ssti")
			x.allow(t)
			c.id, c.url = "override", srv.URL+"/items/1"+c.url
			x.bind(t, c)
			guard := intercept.NewStatefulTargetGuard()
			guard.RecordBaseline(strconv.FormatInt(x.taskID, 10), "127.0.0.1")
			status, note, _ := x.verifyAs(t, x.intent(t, guard, 7))
			if status != db.VerificationNotAssessed || !strings.HasPrefix(note, replayNotRunPrefix) || len(seen()) != 0 {
				t.Fatalf("status=%s note=%q seen=%v", status, note, seen())
			}
		})
	}
}

func TestReplayOverrideRefusal(t *testing.T) {
	multipartBody := "--b\r\nContent-Disposition: form-data; name=\"_method\"\r\n\r\nDELETE\r\n--b--\r\n"
	for name, tc := range map[string]struct {
		url, contentType, header, body string
		refused                        bool
	}{
		"plain":              {url: "http://a/?payment_method=card", contentType: "application/x-www-form-urlencoded", body: "shipping_method=air"},
		"plain json":         {contentType: "application/json", body: `{"method":"card","note":"_method"}`},
		"x-http-method":      {header: "X-Http-Method", refused: true},
		"x-method-override":  {header: "X-Method-Override", refused: true},
		"underscored header": {header: "X_HTTP_Method_Override", refused: true},
		"encoded query key":  {url: "http://a/?%5Fmethod=DELETE", refused: true},
		"php dotted key":     {url: "http://a/?.method=DELETE", refused: true},
		"multipart":          {contentType: "multipart/form-data; boundary=b", body: multipartBody, refused: true},
		"nested json":        {contentType: "application/json", body: `[{"_METHOD":"DELETE"}]`, refused: true},
		"broken json":        {contentType: "application/json", body: `{"_method":"DELETE"`, refused: true},
		"no content type":    {body: `{"_method":"DELETE"}`, refused: true},
	} {
		header := http.Header{}
		if tc.contentType != "" {
			header.Set("Content-Type", tc.contentType)
		}
		if tc.header != "" {
			header[tc.header] = []string{"DELETE"}
		}
		target := tc.url
		if target == "" {
			target = "http://a/"
		}
		if err := replayOverrideRefusal(target, header, []byte(tc.body)); (err != nil) != tc.refused {
			t.Errorf("%s: refused=%v, want %v", name, err != nil, tc.refused)
		}
	}
}

// Rules written for commands or methods apply to a replay, not only URL rules.
func TestReplayAppliesInterceptRules(t *testing.T) {
	for name, rule := range map[string]struct{ matchType, pattern, action string }{
		"command regex": {"regex", `\bcurl\b.*session=abc`, "deny"},
		"command argv":  {"argv", `curl`, "ask"},
		"method":        {"regex", `"method":"GET"`, "ask"},
	} {
		t.Run(name, func(t *testing.T) {
			srv, hits := replayTarget(t, "")
			x := newReplayFixture(t, "ssti", srv.URL+"/ssti", nil, 200)
			x.allow(t)
			r, err := x.s.m.pg.CreateInterceptRule("replay test "+name, "tool_input", rule.matchType, rule.pattern, rule.action, "test", 500, true, false, 60, "deny")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = x.s.m.pg.DeleteInterceptRule(r.ID) })
			x.s.m.interceptor.Invalidate()
			status, note, _ := x.verify(t)
			if status != db.VerificationNotAssessed || !strings.Contains(note, "intercept rule") || hits.Load() != 0 {
				t.Fatalf("status=%s note=%q hits=%d", status, note, hits.Load())
			}
		})
	}
}

func TestReplayIsPacedByEgressGovernor(t *testing.T) {
	srv, _ := replayTarget(t, "")
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", nil, 200)
	x.allow(t)
	// After the fixture: a new server publishes the profile of its settings.
	egress.SetProfile(egress.Profiles["aggressive"])
	t.Cleanup(func() { egress.SetProfile(egress.ProfileFromEnv()) })
	if status, note, method := x.verify(t); status != db.VerificationVerified || method != db.ConfirmationReplay {
		t.Fatalf("status=%s note=%q method=%s", status, note, method)
	}
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var sent int
	for _, h := range egress.Current().Snapshot() {
		if h.Host == egress.HostKey(u) {
			sent = h.RPM
		}
	}
	if sent != 2 {
		t.Fatalf("the governor counted %d replay requests", sent)
	}
}

// A reader of the API can tell a replay-confirmed finding from a quoted one.
func TestConfirmationMethodIsReadable(t *testing.T) {
	srv, hits := replayTarget(t, "")
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", hits, 200)
	x.allow(t)
	x.verify(t)
	stored, err := x.s.m.pg.GetFinding(x.f.FindingID)
	if err != nil || stored.ConfirmationMethod != db.ConfirmationReplay {
		t.Fatalf("GetFinding: %+v %v", stored, err)
	}
	w := x.req("GET", fmt.Sprintf("/api/exploration/findings/%d", x.f.FindingID), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"confirmation_method":"replay"`) {
		t.Fatalf("detail: %d %s", w.Code, w.Body)
	}
}

// The quotes pick the proof, so another pick is another replay.
func TestReplayVerdictFollowsQuotedProof(t *testing.T) {
	srv, _ := replayTarget(t, "")
	x := newUnboundReplayFixture(t, "ssti")
	x.allow(t)
	x.bind(t, capture{id: "echo", method: "GET", url: templated(srv.URL + "/echo"), resp: "Hello rendered 49 by echo"})
	x.bind(t, capture{id: "real", method: "GET", url: templated(srv.URL + "/ssti"), resp: "Hello rendered 49 by ssti"})
	ctx := findingTaskContext(t, x.s, x.f.NodeID)
	x.report(t, ctx, "rendered 49 by echo")
	if status, note, _ := x.stored(t); status != db.VerificationUnverified {
		t.Fatalf("echo proof: status=%s note=%q", status, note)
	}
	x.report(t, ctx, "rendered 49 by ssti")
	if status, note, method := x.stored(t); status != db.VerificationVerified || method != db.ConfirmationReplay {
		t.Fatalf("real proof: status=%s note=%q method=%s", status, note, method)
	}
}

// flaky serves the SSTI target after answering the first request with 503.
func flaky(t *testing.T, first func(w http.ResponseWriter)) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	target, _ := replayTarget(t, "")
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			first(w)
		}
		target.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestReplayRetriesAfterTransientFailure(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	target, _ := replayTarget(t, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		target.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", nil, 200)
	x.allow(t)
	if status, _, _ := x.verify(t); status != db.VerificationNotAssessed {
		t.Fatalf("status=%s", status)
	}
	fail.Store(false)
	if status, note, method := x.verify(t); status != db.VerificationVerified || method != db.ConfirmationReplay {
		t.Fatalf("after recovery: status=%s note=%q method=%s", status, note, method)
	}
}

// A replay refutes only when it tested everything there was to test.
func TestReplayNeverRefutesUntestedInput(t *testing.T) {
	expr := regexp.MustCompile(`\{\{(\d+)\*(\d+)\}\}`)
	// Parameter c is evaluated; everything else is reflected.
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		c := expr.ReplaceAllStringFunc(q.Get("c"), func(m string) string {
			g := expr.FindStringSubmatch(m)
			a, _ := strconv.Atoi(g[1])
			b, _ := strconv.Atoi(g[2])
			return strconv.Itoa(a * b)
		})
		fmt.Fprintf(w, "Hello rendered %s %s %s", q.Get("a"), q.Get("b"), c)
	}))
	t.Cleanup(target.Close)
	tpl := url.QueryEscape("{{7*7}}")
	echo := target.URL + "/?a=" + tpl
	for name, captures := range map[string][]capture{
		"third parameter":   {{url: echo + "&b=" + tpl + "&c=" + tpl}},
		"third exchange":    {{url: echo}, {url: target.URL + "/?b=" + tpl}, {url: target.URL + "/?c=" + tpl}},
		"cookie":            {{url: echo, head: "Cookie: pref={{7*7}}\n"}},
		"multipart":         {{url: echo, head: "Content-Type: multipart/form-data; boundary=b\n", body: "--b\r\nContent-Disposition: form-data; name=\"c\"\r\n\r\n{{7*7}}\r\n--b--\r\n"}},
		"parameter name":    {{url: echo + "&" + tpl + "=1"}},
		"unreplayed method": {{url: echo}, {method: "PUT", url: target.URL + "/?c=" + tpl}},
		"no template":       {{url: echo}, {url: target.URL + "/?c=stored"}},
		"undecided":         {{url: echo}, {url: target.URL + "/?z=" + tpl}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(replayPostEnv, "")
			x := newUnboundReplayFixture(t, "ssti")
			x.allow(t)
			for i, c := range captures {
				c.id = fmt.Sprintf("c%d", i)
				if c.method == "" {
					c.method = "GET"
				}
				x.bind(t, c)
			}
			if status, note, _ := x.verify(t); status != db.VerificationNotAssessed {
				t.Fatalf("status=%s note=%q", status, note)
			}
		})
	}
}

func TestReplayStopsWhenTaskIsPaused(t *testing.T) {
	var x replayFixture
	srv, hits := flaky(t, func(http.ResponseWriter) {
		x.s.engine.Pause(strconv.FormatInt(x.taskID, 10), context.Canceled)
	})
	x = newReplayFixture(t, "ssti", srv.URL+"/echo", nil, 200)
	x.allow(t)
	status, note, _ := x.verify(t)
	if status != db.VerificationNotAssessed || !strings.Contains(note, "paused") || hits.Load() != 1 {
		t.Fatalf("status=%s note=%q hits=%d", status, note, hits.Load())
	}
}

func TestReplayCancelledKeepsStoredVerification(t *testing.T) {
	var cancel atomic.Value
	srv, hits := flaky(t, func(http.ResponseWriter) { cancel.Load().(context.CancelFunc)() })
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", nil, 200)
	x.allow(t)
	if err := x.s.m.pg.SetFindingVerification(x.f.FindingID, db.VerificationVerified, 3, "", db.ConfirmationReplay); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(findingTaskContext(t, x.s, x.f.NodeID))
	defer stop()
	cancel.Store(stop)
	res := x.report(t, ctx, "Hello rendered 49")
	if status, note, method := x.stored(t); !res.IsError || hits.Load() == 0 || status != db.VerificationVerified || method != db.ConfirmationReplay {
		t.Fatalf("error=%v hits=%d status=%s note=%q method=%s: %s", res.IsError, hits.Load(), status, note, method, res.Flatten())
	}
}

// The proof unbound while it is replayed leaves nothing to store a verdict for.
func TestReplayDoesNotStoreVerdictOfChangedEvidence(t *testing.T) {
	var x replayFixture
	srv, _ := flaky(t, func(http.ResponseWriter) {
		tr, err := x.s.m.pg.GetFindingTraffic(context.Background(), x.f.FindingID)
		if err == nil {
			err = x.s.m.pg.EditFindingTraffic(context.Background(), x.f.FindingID, tr.Bindings[0].ID, tr.Version, nil, nil, true, nil)
		}
		if err != nil {
			t.Error(err)
		}
	})
	x = newReplayFixture(t, "ssti", srv.URL+"/ssti", nil, 200)
	x.allow(t)
	res := x.report(t, findingTaskContext(t, x.s, x.f.NodeID), "Hello rendered 49")
	if status, note, _ := x.stored(t); !res.IsError || status == db.VerificationVerified {
		t.Fatalf("error=%v status=%s note=%q: %s", res.IsError, status, note, res.Flatten())
	}
}

// The governor's retries are requests too.
func TestReplayCapCountsGovernorRetries(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	x := newReplayFixture(t, "ssti", srv.URL+"/ssti", nil, 200)
	x.allow(t)
	egress.SetProfile(egress.Profile{Name: "test", RPS: 1000, Burst: 1000, MaxPerHost: 1, MaxGlobal: 8, MaxRetries: 3, BaseDelay: time.Millisecond, MaxDelay: 5 * time.Millisecond})
	t.Cleanup(func() { egress.SetProfile(egress.ProfileFromEnv()) })
	for range 12 {
		x.verify(t)
	}
	if hits.Load() != replayMaxRequests {
		t.Fatalf("%d requests left for one finding", hits.Load())
	}
}
