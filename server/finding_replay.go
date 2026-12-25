package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/egress"
	"github.com/Autumn-27/artex/evidence"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/internal/managementnet"
	"github.com/Autumn-27/artex/sandbox"
	"github.com/Autumn-27/artex/traffic"
)

// Stage 2 of finding verification (agent/verification_engine.go): the server
// side that loads the captured request and owns every byte the oracle sends.
// The model picks neither the target nor the payload, but it did pick the
// captured exchange, so each request passes these gates:
//
//  1. the task is loaded and, at each send, not paused;
//  2. it is a GET, or a POST an operator opted in to (replayPostRefusal), and
//     carries no method override;
//  3. the host is in the task's operator-approved scope (the same domains and
//     CIDRs the egress proxy gets as ARTEX_SCOPE_CIDRS) with no block rule on it;
//  4. no deny or ask intercept rule matches it (replayRuleSubjects);
//  5. the target gate (GateRenderedURL, then the pinned dialer) and, in
//     ARTEX_SANDBOX=required, the task's egress policy;
//  6. the host has not banned this client (target_ban.go), when the request is
//     checked and again when it leaves;
//  7. the stateful target guard, then the egress governor, as for any tool.
//
// Redirects are not followed. Any refusal leaves the replay inconclusive; it
// never widens scope and never asks the model-facing judge to allow it.

const (
	replayToolName           = "verification_replay"
	replayPostEnv            = "ARTEX_VERIFY_REPLAY_POST"
	replayRefutedPrefix      = "replay refuted the finding: "
	replayNotRunPrefix       = "replay confirmation not run: "
	replayInconclusivePrefix = "replay confirmation inconclusive: "
	replayMaxExchanges       = 2
	replayMaxRequests        = 32 // per finding, for the life of the process
	replayTotalTimeout       = 30 * time.Second
	replayRequestTimeout     = 8 * time.Second
	replayRequestBodyCap     = 256 << 10
)

// replayMemo is what the server remembers about one finding's replays.
type replayMemo struct {
	mu   sync.Mutex // one replay of a finding at a time
	sent int        // requests that left, against replayMaxRequests
	// decided holds the confirmed and refuted verdicts by replayKey. An
	// inconclusive one is never kept: what stopped the replay can change.
	decided map[string]*agent.ConfirmVerdict
}

// replayKey names one replay: the evidence version and the proof exchanges the
// quotes selected from it.
func replayKey(version int64, proofs []db.FindingTrafficBinding) string {
	ids := make([]string, len(proofs))
	for i, proof := range proofs {
		ids[i] = proof.SnapshotID
	}
	slices.Sort(ids)
	return strconv.FormatInt(version, 10) + " " + strings.Join(ids, " ")
}

// replayConfirmation runs the oracle for finding's class over its quoted proof
// exchanges; a decided verdict is reused for the same proofs of the same
// evidence version. A nil verdict means the class has no oracle. ran reports
// whether any request was sent for the verdict.
func (s *Server) replayConfirmation(ctx context.Context, finding *db.DBFinding, version int64, store *evidence.Store, proofs []db.FindingTrafficBinding) (verdict *agent.ConfirmVerdict, ran bool) {
	client := &gatedReplayClient{s: s}
	engine := agent.VerificationEngineFor(finding.VulnClass, client)
	if engine == nil {
		return nil, false
	}
	var taskID string
	if finding.TaskID != nil {
		taskID = strconv.FormatInt(*finding.TaskID, 10)
	}
	value, _ := s.replayMemos.LoadOrStore(finding.ID, &replayMemo{})
	memo := value.(*replayMemo)
	memo.mu.Lock()
	defer memo.mu.Unlock()
	key := replayKey(version, proofs)
	if verdict = memo.decided[key]; verdict != nil {
		return verdict, true
	}
	client.memo = memo
	verdict = s.runReplay(ctx, finding, taskID, engine, client, store, proofs)
	if !verdict.Inconclusive && ctx.Err() == nil {
		if memo.decided == nil {
			memo.decided = map[string]*agent.ConfirmVerdict{}
		}
		memo.decided[key] = verdict
	}
	return verdict, client.sent > 0
}

// runReplay replays the proofs. One confirmed exchange confirms. Refuting takes
// all of them: each has to be tested and come back negative.
func (s *Server) runReplay(ctx context.Context, finding *db.DBFinding, taskID string, engine agent.VerificationEngine, client *gatedReplayClient, store *evidence.Store, proofs []db.FindingTrafficBinding) *agent.ConfirmVerdict {
	inconclusive := func(rationale string) *agent.ConfirmVerdict {
		return &agent.ConfirmVerdict{Inconclusive: true, Rationale: rationale}
	}
	var candidates []agent.BoundRequest
	var untested string // why something was left undecided; "" = nothing was
	for _, proof := range proofs {
		bound, err := boundReplayRequest(store, proof.Snapshot)
		if err != nil {
			untested = "captured request unreadable: " + err.Error()
			continue
		}
		if !engine.Applicable(bound) {
			if untested == "" {
				untested = "a quoted exchange has no replayable template expression in its request"
			}
			continue
		}
		if err := replayOverrideRefusal(bound.URL, bound.Header, bound.Body); err != nil {
			untested = err.Error()
			continue
		}
		if bound.Method == http.MethodPost {
			if err := replayPostRefusal(ctx, taskID); err != nil {
				untested = err.Error()
				continue
			}
		}
		candidates = append(candidates, bound)
	}
	if len(candidates) == 0 {
		if untested == "" {
			untested = "no quoted exchange to replay"
		}
		return inconclusive(untested)
	}
	if taskID == "" || s.engine == nil {
		return inconclusive("the finding's task is not loaded")
	}
	task, ok := s.m.Task(taskID)
	if !ok {
		return inconclusive("the finding's task is not loaded")
	}
	if err := client.open(task); err != nil {
		return inconclusive(err.Error())
	}
	defer client.close()
	if client.paused() {
		return inconclusive("the finding's task is paused")
	}

	ctx, cancel := context.WithTimeout(ctx, replayTotalTimeout)
	defer cancel()
	if len(candidates) > replayMaxExchanges {
		candidates = candidates[:replayMaxExchanges]
		untested = "more replayable exchanges than the replay tests"
	}
	var refuted *agent.ConfirmVerdict
	for _, bound := range candidates {
		verdict, err := engine.Confirm(ctx, finding, bound)
		switch {
		case err != nil:
			untested = err.Error()
		case verdict.Confirmed:
			return &verdict
		case verdict.Inconclusive:
			untested = verdict.Rationale
		default:
			refuted = &verdict
		}
	}
	if refuted != nil && untested == "" {
		return refuted
	}
	return inconclusive(untested)
}

// replayPostRefusal says why ctx's caller may not have a POST replayed. The
// operator opts in with ARTEX_VERIFY_REPLAY_POST. CheckStatefulTool does nothing
// without an intent, so unless the operator turned the guard off, the caller
// also has to be an intent of the task that can hold the mutation lease.
func replayPostRefusal(ctx context.Context, taskID string) error {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(replayPostEnv))) {
	case "1", "true", "on", "yes":
	default:
		return errors.New("POST replay is off; an operator enables it with " + replayPostEnv + "=1")
	}
	if !intercept.StatefulGuardEnabled() {
		return nil
	}
	actor, ok := intercept.StatefulActorFromContext(ctx)
	if !ok || actor.TaskID != taskID || actor.IntentID <= 0 || intercept.StatefulGuardFromContext(ctx) == nil {
		return errors.New("POST replay needs an intent of the task to hold the mutation lease")
	}
	return nil
}

// replayOverrideRefusal refuses a request that asks the server to treat it as
// another method, in a header, the query or the body: a GET or POST could run as
// a DELETE.
func replayOverrideRefusal(rawURL string, header http.Header, body []byte) error {
	refused := errors.New("the request carries a method override")
	for name := range header {
		if methodOverrideName(name) {
			return refused
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return errors.New("the request URL does not parse")
	}
	if pairsOverrideMethod(u.RawQuery) || bodyOverridesMethod(header.Get("Content-Type"), body) {
		return refused
	}
	return nil
}

// methodOverrideName matches the header and parameter names frameworks read a
// method from. PHP reads "." and " " in a name as "_", CGI reads "-" so.
func methodOverrideName(name string) bool {
	name = strings.NewReplacer("-", "_", ".", "_", " ", "_").Replace(strings.ToLower(strings.TrimSpace(name)))
	switch name {
	case "_method", "_httpmethod", "x_method", "x_http_method":
		return true
	}
	return strings.Contains(name, "method_override")
}

func pairsOverrideMethod(raw string) bool {
	for _, pair := range strings.FieldsFunc(raw, func(r rune) bool { return r == '&' || r == ';' }) {
		key, _, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(key); err == nil {
			key = decoded
		}
		key, _, _ = strings.Cut(key, "[")
		if methodOverrideName(key) {
			return true
		}
	}
	return false
}

func bodyOverridesMethod(contentType string, body []byte) bool {
	if len(body) == 0 {
		return false
	}
	// For a body that cannot be read by its type, any mention refuses.
	mentioned := func() bool {
		lower := strings.ToLower(string(body))
		return slices.ContainsFunc([]string{"_method", "_httpmethod", "method-override", "method_override"},
			func(name string) bool { return strings.Contains(lower, name) })
	}
	mediaType, params, _ := mime.ParseMediaType(contentType)
	switch {
	case mediaType == "application/x-www-form-urlencoded":
		return pairsOverrideMethod(string(body))
	case strings.HasPrefix(mediaType, "multipart/"):
		parts := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for {
			part, err := parts.NextPart()
			if err == io.EOF {
				return false
			}
			if err != nil {
				return mentioned()
			}
			if methodOverrideName(part.FormName()) {
				return true
			}
		}
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		var doc any
		if json.Unmarshal(body, &doc) != nil {
			return mentioned()
		}
		return jsonOverridesMethod(doc)
	}
	return mentioned()
}

func jsonOverridesMethod(node any) bool {
	switch node := node.(type) {
	case map[string]any:
		for key, value := range node {
			if methodOverrideName(key) || jsonOverridesMethod(value) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(node, jsonOverridesMethod)
	}
	return false
}

// boundReplayRequest reads the request side of a bound snapshot.
func boundReplayRequest(store *evidence.Store, snap db.TrafficEvidenceSnapshot) (agent.BoundRequest, error) {
	bound := agent.BoundRequest{
		Method: strings.ToUpper(snap.Method),
		URL:    snap.URL,
		Status: db.ResponseStatus(snap.Status, snap.RespHead),
		Header: http.Header{},
	}
	// A head without a header block (start line only) replays without headers.
	if strings.ContainsAny(strings.TrimRight(snap.ReqHead, "\r\n"), "\r\n") {
		header, err := db.ParseStoredHeaders(snap.ReqHead)
		if err != nil {
			return bound, err
		}
		bound.Header = header
	}
	if snap.ReqLen == 0 {
		return bound, nil
	}
	if snap.ReqLen > replayRequestBodyCap {
		return bound, errors.New("request body is over the replay limit")
	}
	f, _, err := store.OpenBody(snap, "request")
	if err != nil {
		return bound, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, replayRequestBodyCap))
	if err != nil {
		return bound, err
	}
	// A compressed body cannot be read for a method override or probed, and
	// sending the request without it would be a different request.
	if bound.Header.Get("Content-Encoding") != "" {
		return bound, errors.New("request body is compressed")
	}
	bound.Body = body
	return bound, nil
}

// gatedReplayClient is the agent.ReplayClient of one finding's task. It sends
// nothing until open succeeded.
type gatedReplayClient struct {
	s      *Server
	task   *Task
	client *http.Client
	policy *sandbox.EgressPolicy // ARTEX_SANDBOX=required only
	close  func()
	memo   *replayMemo // of the finding; its lock is held
	sent   int         // requests of this replay
}

// bind sets the task whose gates apply.
func (c *gatedReplayClient) bind(task *Task) error {
	c.task = task
	if agent.SandboxRequired() {
		ctx := agent.WithSandboxRunInfo(context.Background(), taskSandboxRunInfo(c.s.m.pg, c.s.m.dir, task.ID))
		if c.policy = agent.SandboxEgressPolicy(ctx); c.policy == nil {
			return errors.New("missing task egress policy")
		}
	}
	return nil
}

func (c *gatedReplayClient) open(task *Task) error {
	if err := c.bind(task); err != nil {
		return err
	}
	transport := c.s.targetTransport(replayToolName, task.ID, c.policy, false)
	c.close = transport.CloseIdleConnections
	c.client = &http.Client{
		Transport:     transport,
		Timeout:       replayRequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return nil
}

// banned refuses a host that banned this client. The engine only holds back new
// intents during a ban, so without this a replay would still reach the host.
// After a resume the ban stands until its one light request was answered.
func (c *gatedReplayClient) banned(u *url.URL) error {
	if c.s.m.stagnation == nil {
		return nil
	}
	host := jepaHost(u)
	bans, _ := c.s.m.stagnation.health.Bans(c.task.ID)
	if slices.ContainsFunc(bans, func(b traffic.TargetBan) bool { return b.Host == host }) {
		return fmt.Errorf("%s banned this client; report the finding again once the ban has ended", host)
	}
	return nil
}

func (c *gatedReplayClient) paused() bool {
	return c.task.lifecycleSnapshot().Paused || c.s.engine.IsPaused(c.task.ID)
}

// replaySender is under the egress governor, so it sees every request that
// leaves, the governor's retries included: each one stops at a paused task and
// counts against the finding's cap.
type replaySender struct {
	c    *gatedReplayClient
	base http.RoundTripper
}

func (s replaySender) RoundTrip(req *http.Request) (*http.Response, error) {
	var refused error
	switch {
	case s.c.paused():
		refused = errors.New("refused: the finding's task is paused")
	case s.c.memo.sent >= replayMaxRequests:
		refused = errors.New("refused: the replay requests of this finding are used up")
	default:
		if err := s.c.banned(req.URL); err != nil {
			refused = fmt.Errorf("refused: %w", err)
		}
	}
	if refused != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, refused
	}
	s.c.memo.sent++
	s.c.sent++
	return s.base.RoundTrip(req)
}

// Do sends req when the task's gates allow it now: scope and rules are read
// again for every request.
func (c *gatedReplayClient) Do(req *http.Request) (*http.Response, error) {
	if c.client == nil {
		return nil, errors.New("replay client is not open")
	}
	ctx := intercept.WithTaskContext(req.Context(), c.task.ID, "verifier", nil)
	// Wait bound 0: an uncovered target fails at once instead of waiting.
	ctx = intercept.WithTargetScope(ctx, c.task.targetScope(0))
	if err := c.allow(ctx, req); err != nil {
		return nil, fmt.Errorf("refused: %w", err)
	}
	// The governor is resolved per request, so a changed noise profile applies.
	client := *c.client
	client.Transport = egress.Current().Transport(replayToolName, replaySender{c, c.client.Transport})
	return client.Do(req.WithContext(ctx))
}

// allow applies gates 2 to 7 to one request as it is about to be sent.
func (c *gatedReplayClient) allow(ctx context.Context, req *http.Request) error {
	var body []byte
	if req.GetBody != nil {
		r, err := req.GetBody()
		if err != nil {
			return err
		}
		defer r.Close()
		if body, err = io.ReadAll(r); err != nil {
			return err
		}
	} else if req.Body != nil && req.Body != http.NoBody {
		return errors.New("the request body cannot be inspected")
	}
	switch req.Method {
	case http.MethodGet:
	case http.MethodPost:
		if err := replayPostRefusal(ctx, c.task.ID); err != nil {
			return err
		}
	default:
		return fmt.Errorf("method %s is not replayed", req.Method)
	}
	rawURL := req.URL.String()
	if err := replayOverrideRefusal(rawURL, req.Header, body); err != nil {
		return err
	}
	if err := c.authorize(ctx, req.URL); err != nil {
		return err
	}
	if err := c.banned(req.URL); err != nil {
		return err
	}
	if ic := c.s.m.interceptor; ic != nil {
		for _, subject := range replayRuleSubjects(req.Method, rawURL, req.Header, body) {
			if dec, matched := ic.Match(subject.tool, subject.input); matched && dec.Action != "allow" {
				return errors.New("an intercept rule covers this request")
			}
		}
	}
	// Last, so a request refused above takes no mutation lease.
	return intercept.CheckStatefulTool(ctx, replayToolName, nil, rawURL, req.Method)
}

type replayRuleSubject struct {
	tool  string
	input []byte
}

// replayRuleSubjects writes one request the ways intercept rules are written:
// as a WebFetch call, as the curl command an agent would run (command and method
// patterns), and as the replay itself with everything it sends.
func replayRuleSubjects(method, rawURL string, header http.Header, body []byte) []replayRuleSubject {
	quote := func(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }
	command := "curl -X " + method + " " + quote(rawURL)
	headers := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(header)) {
		for _, value := range header[name] {
			command += " -H " + quote(name+": "+value)
		}
		headers[name] = strings.Join(header[name], ", ")
	}
	if len(body) > 0 {
		command += " --data-raw " + quote(string(body))
	}
	encode := func(tool string, v any) replayRuleSubject {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false) // rules see "&" and "<" as a model writes them
		_ = enc.Encode(v)        // strings only
		return replayRuleSubject{tool, bytes.TrimSpace(buf.Bytes())}
	}
	return []replayRuleSubject{
		encode("WebFetch", map[string]string{"url": rawURL, "method": method}),
		encode("Bash", map[string]string{"command": command}),
		encode(replayToolName, map[string]any{"url": rawURL, "method": method, "headers": headers, "body": string(body)}),
	}
}

// authorize applies the scope, block rules, target gate and sandbox policy to
// one URL. With the target gate on or in required mode the dialer decides again
// on the address it connects to; with both off it resolves the name again, as
// the agent's own HTTP tools do.
func (c *gatedReplayClient) authorize(ctx context.Context, u *url.URL) error {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if (u.Scheme != "http" && u.Scheme != "https") || host == "" || u.User != nil {
		return errors.New("not a plain http(s) URL")
	}
	info := taskSandboxRunInfo(c.s.m.pg, c.s.m.dir, c.task.ID)
	scope, err := sandbox.NewEgressPolicy(c.task.ID, info.ScopeDomains, info.ScopeCIDRs, nil)
	if err != nil {
		return errors.New("the task scope is invalid")
	}
	if err := scope.SetDeny(info.DenyRules); err != nil {
		return errors.New("a block rule cannot be read")
	}
	if !scope.HostInScope(host) {
		return fmt.Errorf("%s is not in the task's approved scope", host)
	}
	if info.NetworkAccessRules == nil {
		return errors.New("block rules are unavailable")
	}
	rules, err := info.NetworkAccessRules(ctx)
	if err != nil {
		return errors.New("block rules cannot be read")
	}
	var domains []string
	var addrs []netip.Addr
	if addr, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{addr}
	} else {
		domains = []string{host}
		if addrs, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host); err != nil {
			return fmt.Errorf("%s does not resolve", host)
		}
	}
	ips := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		addr = addr.Unmap().WithZone("")
		if managementnet.Contains(addr) || managementnet.IsMetadata(addr) || addr.IsLinkLocalUnicast() {
			return fmt.Errorf("%s resolves to a protected address", host)
		}
		// As in the egress policy: a service bound to 0.0.0.0 answers on every
		// address of this host, so a name in scope does not open one.
		if managementnet.IsLocalInterface(addr) && !scope.HostInScope(addr.String()) {
			return fmt.Errorf("%s resolves to an address of the host GAUNTLET runs on", host)
		}
		ips = append(ips, addr.String())
	}
	if _, _, hit := db.MatchAssetInterceptRules(rules, domains, ips, []string{u.String()}); hit {
		return fmt.Errorf("%s is blocked by an asset rule", host)
	}
	if res := intercept.GateRenderedURL(ctx, replayToolName, u.String()); res.Code != "" {
		return fmt.Errorf("target gate: %s", res.Code)
	}
	if c.policy != nil {
		if err := c.policy.CheckURL(ctx, u.String()); err != nil {
			return err
		}
	}
	return nil
}
