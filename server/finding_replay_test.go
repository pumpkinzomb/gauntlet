package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/traffic"
)

type replayFixture struct {
	s      *Server
	f      *db.RecordedFinding
	taskID int64
	hits   *atomic.Int64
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
	s, f, req := trafficEvidenceServer(t)
	// The fixture's recording proxy is not listening; replay goes direct.
	// TestReplayThroughRecordingProxy covers the captured route.
	s.m.trafficOn = false
	taskID := findingTaskID(t, s, f.FindingID)
	if _, err := s.m.pg.Exec(`UPDATE findings SET vulnclass=$2 WHERE id=$1`, f.FindingID, vulnClass); err != nil {
		t.Fatal(err)
	}
	full := targetURL + "?name=" + url.QueryEscape("{{7*7}}")
	u, err := url.Parse(full)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("Hello rendered 49")
	if _, err := s.m.traffic.DB().Exec(`INSERT INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path,task_id) VALUES('replay',1,?,'GET',?,?,?,'text/plain',0,?,'',?)`,
		u.Host, u.Path, full, status, len(body), strconv.FormatInt(taskID, 10)); err != nil {
		t.Fatal(err)
	}
	head := "GET " + u.RequestURI() + " HTTP/1.1\nUser-Agent: test\nCookie: session=abc\n"
	if _, err := s.m.traffic.DB().Exec(`INSERT INTO exchange_bodies(id,req_head,resp_head,req_body,resp_body) VALUES('replay',?,'HTTP/1.1 200 OK',?,?)`, head, []byte{}, body); err != nil {
		t.Fatal(err)
	}
	w := req("POST", fmt.Sprintf("/api/exploration/findings/%d/traffic", f.FindingID), `{"traffic_refs":[{"traffic_id":"replay","role":"proof"}]}`)
	if w.Code != 200 {
		t.Fatalf("bind: %d %s", w.Code, w.Body)
	}
	return replayFixture{s: s, f: f, taskID: taskID, hits: hits}
}

func (x replayFixture) allow(t *testing.T) {
	t.Helper()
	if _, err := x.s.m.Assets().AddOperatorScope(x.taskID, "ip", "127.0.0.1", "test target"); err != nil {
		t.Fatal(err)
	}
}

// verify reports the finding and returns what was stored.
func (x replayFixture) verify(t *testing.T) (status, note, method string) {
	t.Helper()
	msg, isErr := updateReport(t, x.s, x.f.NodeID, `,"poe_level":3,"evidence_quotes":["Hello rendered 49"]`)
	if isErr {
		t.Fatal(msg)
	}
	if err := x.s.m.pg.QueryRow(`SELECT verification_status, verification_note, confirmation_method FROM findings WHERE id=$1`, x.f.FindingID).
		Scan(&status, &note, &method); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "verification: "+status) {
		t.Fatalf("tool result %q disagrees with stored %s", msg, status)
	}
	return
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

// Every gate refusal sends nothing and leaves the stage 1 result.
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
			if status != db.VerificationVerified || method != db.ConfirmationQuote || hits.Load() != 0 ||
				!strings.HasPrefix(note, "replay confirmation not run: ") || !strings.Contains(note, tc.want) {
				t.Fatalf("status=%s note=%q method=%s hits=%d", status, note, method, hits.Load())
			}
		})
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
	status, _, method := x.verify(t)
	if status != db.VerificationVerified || method != db.ConfirmationQuote || hits.Load() == 0 || otherHits.Load() != 0 {
		t.Fatalf("status=%s method=%s hits=%d redirected=%d", status, method, hits.Load(), otherHits.Load())
	}
}
