package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	actool "github.com/Autumn-27/norma/tool"
)

// The gates of a clean-room session. Nobody asks for one: the server starts it by
// itself, so it obeys the task of its finding as a replay does (finding_replay.go):
//
//   - it waits while the task is paused or a host of the finding bans this client,
//     and is stopped when that happens while it runs;
//   - it reaches hosts in the task's operator-approved scope only, past the block
//     rules, the target gate and, in ARTEX_SANDBOX=required, the egress policy;
//   - its traffic counts for the bans of the task.
//
// The tools ask before each call. The recording proxy asks again for each request,
// which also covers what a shell command or a page sends; without capture no
// session starts. RawHTTP and RaceHTTP do not use the proxy: for them the URLs of
// the call are checked.

const cleanRoomMaxWait = 24 * time.Hour // for a paused task or a ban, as traffic.BanMaxCooldown

// cleanRoomPoll is how often a waiting or running session looks at its task.
var cleanRoomPoll = 2 * time.Second

// readyCleanRoom returns the run of a retest once it may start. metaErr is set
// when it never may. It returns early when ctx ends. release gives the slot back.
func (s *Server) readyCleanRoom(ctx context.Context, retest *db.FindingRetest) (room *cleanRoomRun, release func()) {
	release = func() {}
	deadline := time.Now().Add(cleanRoomMaxWait)
	slot := false
	for {
		room = s.newCleanRoomRun(ctx, retest) // again after a wait: the finding can have changed
		if ctx.Err() != nil || room.metaErr != "" {
			return room, release
		}
		hold, passes := s.cleanRoomHold(room)
		if hold == "" && !slot {
			select {
			case cleanRoomSlots <- struct{}{}:
				slot, release = true, func() { <-cleanRoomSlots }
			case <-ctx.Done():
			}
			continue // The wait for a slot can have been long.
		}
		if hold == "" {
			for _, b := range room.proofs {
				u, err := url.Parse(b.Snapshot.URL)
				if err != nil {
					room.metaErr = "not started: the URL of the exchange does not parse"
				} else if why := s.cleanRoomRefusal(ctx, room, u); why != "" {
					room.metaErr = "not started: " + why
				}
			}
			return room, release
		}
		if !passes || time.Now().After(deadline) {
			room.metaErr = "not started: " + hold
			return room, release
		}
		if slot {
			release()
			slot, release = false, func() {}
		}
		select {
		case <-ctx.Done():
		case <-time.After(cleanRoomPoll):
		}
	}
}

// cleanRoomHold returns why no session for room may run now, and whether that can
// pass by itself.
func (s *Server) cleanRoomHold(room *cleanRoomRun) (reason string, passes bool) {
	if len(room.proofs) == 0 {
		return "there is no recorded exchange to reproduce", false
	}
	if s.m.Traffic() == nil || !s.m.TrafficEnabled() {
		return cleanRoomNeedsCapture, false
	}
	client, err := s.cleanRoomClient(room)
	if err != nil {
		return err.Error(), false
	}
	if client.paused() {
		return "the finding's task is paused", true
	}
	for _, b := range room.proofs {
		u, err := url.Parse(b.Snapshot.URL)
		if err != nil {
			continue
		}
		if err := client.banned(u); err != nil {
			// Only a task that runs asks the host whether its ban is over.
			return err.Error(), !isTerminalStatus(client.task.lifecycleSnapshot().Status)
		}
	}
	return "", false
}

// cleanRoomClient is the gate set of a replay for the task of room.
func (s *Server) cleanRoomClient(room *cleanRoomRun) (*gatedReplayClient, error) {
	if room.taskID != "" && s.engine != nil {
		if task, ok := s.m.Task(room.taskID); ok && task != nil {
			c := &gatedReplayClient{s: s}
			return c, c.bind(task)
		}
	}
	return nil, errors.New("the finding's task is not loaded")
}

// cleanRoomRefusal returns why the session of room may not send a request to u
// now, "" when it may. The gates are read again for each request.
func (s *Server) cleanRoomRefusal(ctx context.Context, room *cleanRoomRun, u *url.URL) string {
	if hold, _ := s.cleanRoomHold(room); hold != "" {
		return hold
	}
	if u == nil {
		return ""
	}
	client, err := s.cleanRoomClient(room)
	if err != nil {
		return err.Error()
	}
	if err := client.banned(u); err != nil {
		return err.Error()
	}
	ctx = intercept.WithTaskContext(ctx, room.taskID, "verifier", nil)
	// Wait bound 0: an uncovered target fails at once instead of waiting.
	ctx = intercept.WithTargetScope(ctx, client.task.targetScope(0))
	if err := client.authorize(ctx, u); err != nil {
		return err.Error()
	}
	return ""
}

func cleanRoomOwner(conversationID int64) string {
	return "retest-" + strconv.FormatInt(conversationID, 10)
}

// guardCleanRoom puts the gates around a session until the returned function is
// called: on its tools, on its requests in the recording proxy, and a watch that
// ends it when its task is paused or banned.
func (s *Server) guardCleanRoom(ctx context.Context, cancel context.CancelCauseFunc, conversationID int64, room *cleanRoomRun) func() {
	owner := cleanRoomOwner(conversationID)
	room.started = time.Now()
	room.gate = func(ctx context.Context, u *url.URL) string { return s.cleanRoomRefusal(ctx, room, u) }
	s.cleanRooms.Store(owner, room)
	if tr := s.m.Traffic(); tr != nil {
		tr.SetOwnerGate(s.cleanRoomRequestGate)
	}
	if l := s.m.stagnation; l != nil {
		l.retestTasks.Store(owner, room.taskID)
	}
	done, watched := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watched)
		tick := time.NewTicker(cleanRoomPoll)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				if hold, _ := s.cleanRoomHold(room); hold != "" {
					cancel(fmt.Errorf("the session was stopped: %s", hold))
					return
				}
			}
		}
	}()
	return func() {
		close(done)
		<-watched
		s.cleanRooms.Delete(owner)
		if l := s.m.stagnation; l != nil {
			l.retestTasks.Delete(owner)
		}
	}
}

// cleanRoomRequestGate is the traffic.SetOwnerGate callback. It has no say in the
// traffic of anything but a running clean-room session.
func (s *Server) cleanRoomRequestGate(owner string, u *url.URL) string {
	v, ok := s.cleanRooms.Load(owner)
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	if why := s.cleanRoomRefusal(ctx, v.(*cleanRoomRun), u); why != "" {
		return "not sent: " + why
	}
	return ""
}

// cleanRoomStopped returns why the context of a session ended before the session
// did, nil when the session ended by itself.
func cleanRoomStopped(ctx context.Context) error {
	cause := context.Cause(ctx)
	if cause == nil || errors.Is(cause, agent.AbortChatTurnFinished) {
		return nil
	}
	return fmt.Errorf("%w; save the report again to start another", cause)
}

// cleanRoomSendTools are the tools besides the browser that send requests.
var cleanRoomSendTools = []string{"Bash", "WebFetch", "RawHTTP", "RaceHTTP"}

// cleanRoomSendTool asks the gates before each call.
type cleanRoomSendTool struct {
	actool.CoreTool
	room *cleanRoomRun
}

func (t *cleanRoomSendTool) AcceptsRawInput() bool {
	r, ok := t.CoreTool.(interface{ AcceptsRawInput() bool })
	return ok && r.AcceptsRawInput()
}

func (t *cleanRoomSendTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	if why := t.room.refusal(ctx, in); why != "" {
		return actool.Errorf(why), nil
	}
	return t.CoreTool.Call(ctx, in, tc)
}

// refusal returns why a call may not run now. The hosts a shell command names are
// left to the recording proxy, which sees where its requests really go.
func (room *cleanRoomRun) refusal(ctx context.Context, in json.RawMessage) string {
	if room.gate == nil {
		return ""
	}
	why := room.gate(ctx, nil)
	for _, raw := range inputURLs(in) {
		if why != "" {
			break
		}
		if !strings.Contains(raw, "://") {
			raw = "https://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil {
			return "not sent: a URL of the call does not parse"
		}
		if u.Scheme == "http" || u.Scheme == "https" {
			why = room.gate(ctx, u)
		}
	}
	if why != "" {
		return "not sent: " + why
	}
	return ""
}

// inputURLs returns the values of every "url" field of a tool input, also inside
// the request lists of RawHTTP and RaceHTTP and inside JSON given as a string.
func inputURLs(in json.RawMessage) []string {
	var out []string
	var walk func(node any)
	walk = func(node any) {
		switch node := node.(type) {
		case map[string]any:
			for key, value := range node {
				if text, ok := value.(string); ok && strings.EqualFold(key, "url") {
					if text = strings.TrimSpace(text); text != "" && !slices.Contains(out, text) {
						out = append(out, text)
					}
					continue
				}
				walk(value)
			}
		case []any:
			for _, value := range node {
				walk(value)
			}
		case string:
			var nested any
			if t := strings.TrimSpace(node); strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
				if json.Unmarshal([]byte(t), &nested) == nil {
					walk(nested)
				}
			}
		}
	}
	var root any
	if json.Unmarshal(in, &root) == nil {
		walk(root)
	}
	return out
}
