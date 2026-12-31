package server

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	actool "github.com/Autumn-27/norma/tool"
)

// setBrowserMCPEnabled switches the browser MCP row for one test.
func setBrowserMCPEnabled(t *testing.T, pg *db.DB, on bool) *db.MCPServer {
	t.Helper()
	row := listMCPByName(t, pg, browserMCPName)
	before := row.Enabled
	set := func(v bool) error {
		_, err := pg.Exec(`UPDATE mcp_servers SET enabled=$1 WHERE id=$2`, v, row.ID)
		return err
	}
	if err := set(on); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = set(before) })
	row.Enabled = on
	return row
}

func sharedBrowserStored(t *testing.T, g *gateServer, id string) bool {
	t.Helper()
	n, _ := strconv.ParseInt(id, 10, 64)
	on, err := g.m.pg.TaskSharedBrowser(context.Background(), n)
	if err != nil {
		t.Fatal(err)
	}
	return on
}

// Opting in answers 409 with every missing prerequisite and changes nothing;
// with all of them present it is stored, and off always works.
func TestTaskSharedBrowserAPI(t *testing.T) {
	skipWithoutDSN(t)
	g := newGateServerWithProxy(t, recordingProxyTestAddr(t))
	setBrowserMCPEnabled(t, g.m.pg, false)
	if _, err := g.m.SetTrafficEnabled(false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = g.m.SetTrafficEnabled(false) })
	g.s.browser = nil
	create := func(field string) (int, map[string]any) {
		return g.do(t, "POST", "/api/tasks", `{"description":"shared browser create","goal":"`+gateTestGoal+`"`+field+`}`)
	}

	task := g.newTask(t, db.TaskCreateOptions{})
	path := "/api/tasks/" + task.ID
	count := func() (n int) {
		if err := g.m.pg.QueryRow(`SELECT count(*) FROM tasks`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const (
		needSwitch  = "ARTEX_SHARED_BROWSER"
		needCapture = "traffic capture"
		needRow     = "MCP server"
	)
	refused := func(missing ...string) {
		t.Helper()
		before := count()
		for _, call := range []func() (int, map[string]any){
			func() (int, map[string]any) { return create(`,"shared_browser":true`) },
			func() (int, map[string]any) {
				return g.do(t, "PATCH", path, `{"name":"must not apply","shared_browser":true}`)
			},
		} {
			code, body := call()
			msg, _ := json.Marshal(body)
			if code != 409 {
				t.Fatalf("missing %v: %d %s, want 409", missing, code, msg)
			}
			for _, part := range []string{needSwitch, needCapture, needRow} {
				named := strings.Contains(string(msg), part)
				want := false
				for _, m := range missing {
					want = want || m == part
				}
				if named != want {
					t.Fatalf("missing %v: message %s names %q = %v", missing, msg, part, named)
				}
			}
		}
		if after := count(); after != before {
			t.Fatalf("a refused create left %d tasks", after-before)
		}
		if live, _ := g.m.Task(task.ID); live.Name == "must not apply" || sharedBrowserStored(t, g, task.ID) {
			t.Fatal("a refused PATCH changed the task")
		}
	}
	refused(needSwitch, needCapture, needRow)
	g.s.browser = newSharedBrowser(context.Background(), sharedBrowserConfig{ProfileDir: t.TempDir()})
	refused(needCapture, needRow)
	setBrowserMCPEnabled(t, g.m.pg, true)
	refused(needCapture)
	if _, err := g.m.SetTrafficEnabled(true); err != nil {
		t.Fatal(err)
	}

	for _, want := range []bool{true, false} {
		code, body := g.do(t, "PATCH", path, `{"shared_browser":`+strconv.FormatBool(want)+`}`)
		if code != 200 || body["shared_browser"] != want || sharedBrowserStored(t, g, task.ID) != want {
			t.Fatalf("PATCH %v: %d %v", want, code, body)
		}
	}
	for field, want := range map[string]bool{`,"shared_browser":true`: true, `,"shared_browser":false`: false, ``: false} {
		code, body := create(field)
		id, _ := body["id"].(string)
		if code != 201 || id == "" {
			t.Fatalf("create %q: %d %v", field, code, body)
		}
		g.cleanupTask(t, id)
		if body["shared_browser"] != want || sharedBrowserStored(t, g, id) != want {
			t.Fatalf("create %q: shared_browser=%v, want %v", field, body["shared_browser"], want)
		}
	}
	// Off needs no prerequisite.
	if code, _ := g.do(t, "PATCH", path, `{"shared_browser":true}`); code != 200 {
		t.Fatalf("switch on: %d", code)
	}
	g.s.browser = nil
	if code, body := g.do(t, "PATCH", path, `{"shared_browser":false}`); code != 200 || body["shared_browser"] != false {
		t.Fatalf("switch off without prerequisites: %d %v", code, body)
	}
}

// A task spawned by an agent never has the shared browser, not from its parent
// and not when the model asks for it.
func TestSpawnedTaskNeverGetsSharedBrowser(t *testing.T) {
	g := newGateServer(t)
	parent := g.newTask(t, db.TaskCreateOptions{SharedBrowser: true})
	ctx := intercept.WithTargetScope(context.Background(), parent.targetScope(0))
	in, _ := json.Marshal(map[string]any{"description": "spawn", "goal": gateTestGoal, "parent_ref": parent.ID, "shared_browser": true})
	res, err := g.s.toolSpawnTask().Call(ctx, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	childID, ok := strings.CutPrefix(res.Flatten(), "task created: ")
	if !ok {
		t.Fatalf("spawn_task result: %q", res.Flatten())
	}
	g.cleanupTask(t, childID)
	child, found := g.m.Task(childID)
	if !found || child.sharedBrowser.Load() || sharedBrowserStored(t, g, childID) {
		t.Fatal("the spawned task is opted in to the shared browser")
	}
}

func TestSharedBrowserAllowedInSandbox(t *testing.T) {
	g := newGateServer(t)
	gate := true
	off := g.newTask(t, db.TaskCreateOptions{TargetGate: &gate})
	on := g.newTask(t, db.TaskCreateOptions{SharedBrowser: true})
	id := func(task *Task) int64 { return taskRef(t, task).TaskID }
	// What used to open the gate no longer does.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	ctx := intercept.WithTargetScope(context.Background(), off.targetScope(0))
	if sharedBrowserAllowedInSandbox(ctx, g.m.pg, id(off)) {
		t.Fatal("target gate or proxy environment opened the shared browser")
	}
	if !sharedBrowserAllowedInSandbox(context.Background(), g.m.pg, id(on)) {
		t.Fatal("opted-in task refused")
	}
	if sharedBrowserAllowedInSandbox(context.Background(), g.m.pg, 0) {
		t.Fatal("a run outside a task was allowed")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if sharedBrowserAllowedInSandbox(canceled, g.m.pg, id(on)) {
		t.Fatal("an unreadable flag counted as on")
	}
}

// Through the real tool assembly in required mode: neither an opted-out task nor
// an opted-in one whose browser cannot start gets browser tools, and the row
// never reaches connectMCP, whose failure would be recorded on its health.
func TestAssemblySharedBrowserGateInSandbox(t *testing.T) {
	g := newGateServer(t)
	requireSandbox(t)
	pg := g.m.pg
	row := setBrowserMCPEnabled(t, pg, true)
	worker, err := pg.GetAgentByKey("worker")
	if err != nil || worker == nil {
		t.Fatalf("worker agent: %v, %v", worker, err)
	}
	visible, err := pg.AgentVisible(worker.ID, "mcp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Exec(`INSERT INTO agent_visibility(agent_id, resource_kind, resource_id, enabled) VALUES ($1,'mcp',$2,true) ON CONFLICT DO NOTHING`, worker.ID, row.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, id := range visible {
			if id == row.ID {
				return
			}
		}
		_, _ = pg.Exec(`DELETE FROM agent_visibility WHERE agent_id=$1 AND resource_kind='mcp' AND resource_id=$2`, worker.ID, row.ID)
	})
	const marker = "untouched by this run"
	if err := pg.UpdateMCPHealth(row.ID, false, marker); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pg.UpdateMCPHealth(row.ID, true, "") })

	browser := newSharedBrowser(context.Background(), sharedBrowserConfig{
		ProfileDir: t.TempDir(), Executable: filepath.Join(t.TempDir(), "missing-chromium"),
	})
	wireAgentAugment(pg, t.TempDir(), nil, ExecPrivilege{}, browser)
	t.Cleanup(func() { agent.SetToolAugment(nil) })
	for _, opted := range []bool{false, true} {
		task := g.newTask(t, db.TaskCreateOptions{SharedBrowser: opted})
		ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: taskRef(t, task).TaskID, IntentID: 1})
		tools, _, cleanup := agent.ToolAugment()(ctx, "worker")
		if cleanup != nil {
			cleanup()
		}
		for _, tool := range tools {
			if strings.HasPrefix(tool.Name(), "mcp__"+browserMCPName+"__") {
				t.Fatalf("opted in=%v: got %s without a shared browser", opted, tool.Name())
			}
		}
		var health string
		if err := pg.QueryRow(`SELECT COALESCE(last_connect_err,'') FROM mcp_servers WHERE id=$1`, row.ID).Scan(&health); err != nil {
			t.Fatal(err)
		}
		if health != marker {
			t.Fatalf("opted in=%v: the row reached connectMCP: %q", opted, health)
		}
	}
}

// The opt-in is read on every call, before anything else.
func TestSharedBrowserToolStopsWhenOptedOut(t *testing.T) {
	calls := 0
	inner := actool.Build(actool.Spec{Name: "mcp__browser__browser_snapshot", Run: func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
		calls++
		return actool.Text("ok"), nil
	}})
	on := true
	tool := &sharedBrowserTool{CoreTool: inner, optedIn: func() bool { return on }}
	if res, err := tool.Call(t.Context(), json.RawMessage(`{}`), nil); err != nil || res.IsError || calls != 1 {
		t.Fatalf("opted in: %+v, %v, calls=%d", res, err, calls)
	}
	on = false
	res, err := tool.Call(t.Context(), json.RawMessage(`{}`), nil)
	if err != nil || !res.IsError || calls != 1 || !strings.Contains(res.Flatten(), "playwright-cli") {
		t.Fatalf("opted out: %+v, %v, calls=%d", res, err, calls)
	}
}
