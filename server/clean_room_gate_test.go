package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/traffic"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

// reproduces plays a session that sends the exchange and reports it reproduced.
// calls counts the model calls: none means that no session ran.
func reproduces(t *testing.T, f **db.RecordedFinding, calls *atomic.Int32) func(*Server, int32, llm.CompletionRequest) (string, string) {
	return func(s *Server, call int32, _ llm.CompletionRequest) (string, string) {
		calls.Add(1)
		if call == 1 {
			sendInSession(t, s, *f, "again")
			return "record_finding_retest_result", `{"verdict":"reproduced","summary":"same","evidence":"e","negative_control":"c"}`
		}
		return "", ""
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

// The server's own replay decides an SSTI finding, whichever way it goes.
func TestCleanRoomNeverTouchesAReplayVerdict(t *testing.T) {
	for path, want := range map[string]struct{ status, note, method string }{
		"/ssti":   {db.VerificationVerified, "", db.ConfirmationReplay},
		"/echo":   {db.VerificationUnverified, replayRefutedPrefix, db.ConfirmationQuote},
		"/static": {db.VerificationNotAssessed, replayInconclusivePrefix, db.ConfirmationQuote},
	} {
		t.Run(path, func(t *testing.T) {
			srv, hits := replayTarget(t, "")
			x := newReplayFixture(t, "ssti", srv.URL+path, hits, 200)
			x.allow(t)
			cleanRoomOn(t, x.s, x.f, func(*Server, int32, llm.CompletionRequest) (string, string) {
				t.Error("a session was started")
				return "", ""
			})
			x.s.m.trafficOn = false // the fixture has no listening recorder: the replay goes direct
			for range 2 {
				status, note, method := x.verify(t)
				x.s.conversationWG.Wait()
				if status != want.status || method != want.method || !strings.HasPrefix(note, want.note) || strings.Contains(note, "clean-room") {
					t.Fatalf("status=%s note=%q method=%s", status, note, method)
				}
			}
			if runs, err := x.s.m.pg.CleanRoomRuns(t.Context(), x.f.FindingID); err != nil || len(runs) != 0 {
				t.Fatalf("runs %+v %v", runs, err)
			}
		})
	}
}

func TestCleanRoomWaitsWhileItsTaskIsPausedOrBanned(t *testing.T) {
	for name, tc := range map[string]struct {
		hold, lift func(t *testing.T, x replayFixture, task *Task)
	}{
		"paused": {
			func(_ *testing.T, x replayFixture, task *Task) { x.s.engine.Pause(task.ID, context.Canceled) },
			func(_ *testing.T, x replayFixture, task *Task) { x.s.engine.paused.Delete(task.ID) },
		},
		"banned": {
			func(t *testing.T, x replayFixture, _ *Task) { x.banTarget(t, "127.0.0.1:9") },
			func(t *testing.T, x replayFixture, task *Task) {
				health := x.s.m.stagnation.health
				health.RecheckBans(task.ID)
				due := health.DueBanChecks(task.ID)
				if len(due) != 1 {
					t.Fatalf("due %+v", due)
				}
				if _, ok := health.FinishBanCheck(due[0], traffic.BanCheck{Status: 200}); !ok {
					t.Fatal("the ban did not end")
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			var f *db.RecordedFinding
			var s *Server
			s, f = cleanRoomFixture(t, reproduces(t, &f, &calls))
			x := replayFixture{s: s, f: f, taskID: findingTaskID(t, s, f.FindingID)}
			task, ok := s.m.Task(strconv.FormatInt(x.taskID, 10))
			if !ok {
				t.Fatal("no task")
			}
			tc.hold(t, x, task)
			if msg, isErr := updateReport(t, s, f.NodeID, cleanRoomReport); isErr || !strings.Contains(msg, "clean-room re-verification requested") {
				t.Fatalf("report: %q", msg)
			}
			time.Sleep(15 * cleanRoomPoll)
			if status, _, _, _ := storedVerification(t, s, f.FindingID); calls.Load() != 0 || status != db.VerificationUnverified {
				t.Fatalf("while held: %d model calls, status=%s", calls.Load(), status)
			}
			tc.lift(t, x, task)
			s.conversationWG.Wait()
			got, err := s.m.pg.GetFinding(f.FindingID)
			if err != nil || calls.Load() == 0 || got.VerificationStatus != db.VerificationVerified || got.ConfirmationMethod != db.ConfirmationCleanRoom {
				t.Fatalf("after: %d model calls, %+v %v", calls.Load(), got, err)
			}
		})
	}
}

// Nothing a cut-short session reported is stored, also when it had recorded its
// verdict before.
func TestCancelledCleanRoomStoresNoVerdict(t *testing.T) {
	for name, tc := range map[string]struct {
		stop func(t *testing.T, x replayFixture, convID int64)
		note string
	}{
		"stopped by the user": {func(_ *testing.T, x replayFixture, convID int64) {
			x.s.chatMu.Lock()
			defer x.s.chatMu.Unlock()
			x.s.chatCancel[x.s.convBusyKey(convID)](agent.AbortChatStoppedByUser)
		}, "The user clicked stop"},
		"task paused": {func(_ *testing.T, x replayFixture, _ int64) {
			x.s.engine.Pause(strconv.FormatInt(x.taskID, 10), context.Canceled)
		}, "the finding's task is paused"},
		"host banned": {func(t *testing.T, x replayFixture, _ int64) { x.banTarget(t, "127.0.0.1:9") }, "banned this client"},
	} {
		t.Run(name, func(t *testing.T) {
			var f *db.RecordedFinding
			var s *Server
			var x replayFixture
			var convID int64
			s, f = cleanRoomFixture(t, func(s *Server, call int32, _ llm.CompletionRequest) (string, string) {
				switch call {
				case 1:
					convID = sendInSession(t, s, f, "again")
					return "record_finding_retest_result", `{"verdict":"reproduced","summary":"same","evidence":"e","negative_control":"c"}`
				case 2:
					tc.stop(t, x, convID)
					time.Sleep(10 * cleanRoomPoll) // the watch sees it while the model answers
				}
				return "", ""
			})
			x = replayFixture{s: s, f: f, taskID: findingTaskID(t, s, f.FindingID)}
			if msg, isErr := updateReport(t, s, f.NodeID, cleanRoomReport); isErr || !strings.Contains(msg, "clean-room re-verification requested") {
				t.Fatalf("report: %q", msg)
			}
			s.conversationWG.Wait()
			got, err := s.m.pg.GetFinding(f.FindingID)
			if err != nil || got.VerificationStatus != db.VerificationUnverified || got.ConfirmationMethod != db.ConfirmationQuote || !strings.Contains(got.VerificationNote, tc.note) {
				t.Fatalf("stored %s %s %q %v", got.VerificationStatus, got.ConfirmationMethod, got.VerificationNote, err)
			}
			if runs, err := s.m.pg.CleanRoomRuns(t.Context(), f.FindingID); err != nil || len(runs) != 1 || runs[0].Record.Outcome == db.CleanRoomPassed || runs[0].Status != "stopped" {
				t.Fatalf("runs %+v %v", runs, err)
			}
		})
	}
}

func TestCancelledReportKeepsStoredVerificationWithCleanRoomOn(t *testing.T) {
	s, f := cleanRoomFixture(t, func(*Server, int32, llm.CompletionRequest) (string, string) {
		t.Error("a session was started")
		return "", ""
	})
	if err := s.m.pg.SetFindingVerification(f.FindingID, db.VerificationVerified, 3, "confirmed previously", db.ConfirmationQuote); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.saveReportVerification(ctx, f.FindingID, 3, []string{"user admin:  x7"}); err == nil {
		t.Fatal("a cancelled check was stored")
	}
	if status, _, note, _ := storedVerification(t, s, f.FindingID); status != db.VerificationVerified || note != "confirmed previously" {
		t.Fatalf("stored: %s %q", status, note)
	}
}

func TestCleanRoomIsNotStartedOutsideItsGates(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, x replayFixture)
		note   string
	}{
		"out of scope": {func(t *testing.T, x replayFixture) {
			if _, err := x.s.m.pg.Exec(`DELETE FROM task_scope WHERE task_id=$1`, x.taskID); err != nil {
				t.Fatal(err)
			}
		}, "is not in the task's approved scope"},
		"capture off": {func(_ *testing.T, x replayFixture) { x.s.m.trafficOn = false }, "traffic capture is off"},
	} {
		t.Run(name, func(t *testing.T) {
			s, f := cleanRoomFixture(t, func(*Server, int32, llm.CompletionRequest) (string, string) {
				t.Error("a session was started")
				return "", ""
			})
			tc.change(t, replayFixture{s: s, f: f, taskID: findingTaskID(t, s, f.FindingID)})
			if msg, isErr := updateReport(t, s, f.NodeID, cleanRoomReport); isErr || !strings.Contains(msg, "verification: unverified") {
				t.Fatalf("report: %q", msg)
			}
			s.conversationWG.Wait()
			if status, _, note, _ := storedVerification(t, s, f.FindingID); status != db.VerificationUnverified || !strings.Contains(note, tc.note) {
				t.Fatalf("stored: %s %q", status, note)
			}
		})
	}
}

// The requests of a session go through a real recording proxy here: each one is
// checked, a refused one is neither sent nor recorded, and what the target
// answers counts for the bans of the task.
func TestCleanRoomRequestsPassTheGatesInTheProxy(t *testing.T) {
	var hits atomic.Int64
	var banning atomic.Bool
	var together sync.WaitGroup // the proxy holds back what comes after the first refusal
	together.Add(2)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if banning.Load() {
			together.Done()
			together.Wait()
			w.Header().Set("Retry-After", "2400")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	t.Cleanup(target.Close)
	x := newUnboundReplayFixture(t, "idor")
	x.bind(t, capture{id: "a", method: "GET", url: target.URL + "/item", resp: verificationBody})
	x.allow(t)
	s, taskID := x.s, strconv.FormatInt(x.taskID, 10)
	live, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	s.ctx = live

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
	waitFor(t, "recorder", func() bool {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	recorder.SetObserver(s.m.stagnation.observed)
	stored := s.m.traffic
	s.m.traffic, s.m.trafficOn = recorder, true
	t.Cleanup(func() { s.m.traffic = stored })

	const conv = 987654
	owner := cleanRoomOwner(conv)
	send := func(owner, method, rawURL string) (int, string) {
		t.Helper()
		proxy, err := url.Parse(recorder.TaskProxyURL("http://"+addr, owner, false))
		if err != nil || proxy.User == nil {
			t.Fatalf("proxy URL %v %v", proxy, err)
		}
		tr := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		req, _ := http.NewRequest(method, rawURL, nil)
		resp, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	recorded := func() (n int) {
		t.Helper()
		if err := recorder.DB().QueryRow(`SELECT count(*) FROM exchanges`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	refused := func(what, method, rawURL, why string) {
		t.Helper()
		before, sent := recorded(), hits.Load()
		if code, body := send(owner, method, rawURL); code != http.StatusForbidden && !strings.Contains(body, "Forbidden") || method == "GET" && !strings.Contains(body, why) && strings.HasPrefix(rawURL, "http://") {
			t.Errorf("%s: %d %q", what, code, body)
		}
		time.Sleep(50 * time.Millisecond)
		if recorded() != before || hits.Load() != sent {
			t.Errorf("%s: recorded %d more, sent %d more", what, recorded()-before, hits.Load()-sent)
		}
	}

	room := s.newCleanRoomRun(t.Context(), &db.FindingRetest{FindingID: x.f.FindingID})
	if room.metaErr != "" || room.taskID != taskID || len(room.proofs) != 1 {
		t.Fatalf("room %+v", room)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	poll := cleanRoomPoll
	cleanRoomPoll = time.Hour // the watch is not under test here
	unguard := s.guardCleanRoom(ctx, cancel, conv, room)
	cleanRoomPoll = poll

	for _, page := range []string{"/item", "/", "/login"} {
		if code, body := send(owner, "GET", target.URL+page); code != 200 {
			t.Fatalf("%s: %d %q", page, code, body)
		}
	}
	waitFor(t, "the exchange is recorded for the session", func() bool {
		sent, err := recorder.ReplayCaptured(t.Context(), "GET", target.URL+"/item", owner, room.started)
		return err == nil && sent
	})
	refused("out of scope", "GET", "http://127.0.0.2:9/", "is not in the task's approved scope")
	refused("tunnel out of scope", "GET", "https://127.0.0.2:9/", "")
	s.engine.Pause(taskID, context.Canceled)
	refused("paused", "GET", target.URL+"/item", "task is paused")
	if code, body := send("retest-1", "GET", target.URL+"/item"); code != 200 { // Nobody else's traffic is held back.
		t.Errorf("another retest: %d %q", code, body)
	}
	s.engine.paused.Delete(taskID)

	// The tools ask before the call, for what does not use the proxy.
	called := 0
	tools := room.filterTools([]actool.CoreTool{cleanRoomTool("RawHTTP", "ok", &called), cleanRoomTool("Bash", "ok", &called)})
	call := func(tool int, in string) actool.Result {
		t.Helper()
		res, err := tools[tool].Call(t.Context(), json.RawMessage(in), nil)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := call(0, `{"url":"`+target.URL+`/"}`); res.IsError || called != 1 {
		t.Errorf("RawHTTP in scope: %s", res.Flatten())
	}
	if res := call(0, `{"requests":[{"url":"`+target.URL+`/"},{"url":"http://127.0.0.2/"}]}`); !res.IsError || called != 1 || !strings.Contains(res.Flatten(), "approved scope") {
		t.Errorf("RawHTTP out of scope: %s", res.Flatten())
	}

	banning.Store(true)
	var sending sync.WaitGroup
	for _, page := range []string{"/", "/login"} {
		sending.Go(func() { send(owner, "GET", target.URL+page) })
	}
	sending.Wait()
	waitFor(t, "the ban of the task", func() bool {
		bans, _ := s.m.stagnation.health.Bans(taskID)
		return len(bans) == 1
	})
	banning.Store(false)
	refused("banned", "GET", target.URL+"/item", "banned this client")
	if res := call(1, `{"command":"true"}`); !res.IsError || called != 1 || !strings.Contains(res.Flatten(), "banned this client") {
		t.Errorf("Bash during a ban: %s", res.Flatten())
	}
	unguard()
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(other.Close)
	s.engine.Pause(taskID, context.Canceled)
	if code, body := send(owner, "GET", other.URL); code != 200 {
		t.Errorf("after the session: %d %q", code, body)
	}
}

func TestInputURLs(t *testing.T) {
	for in, want := range map[string][]string{
		`{"url":" http://a/ "}`: {"http://a/"},
		`{"requests":[{"url":"http://a/"},{"url":"http://b/"}],"between_rounds":{"url":"http://a/"}}`: {"http://a/", "http://b/"},
		`{"requests":"[{\"url\":\"http://c/\"}]"}`:                                                    {"http://c/"},
		`{"command":"curl http://a/"}`:                                                                nil,
		`x`:                                                                                           nil,
	} {
		got := inputURLs(json.RawMessage(in))
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q", in, got)
		}
	}
}
