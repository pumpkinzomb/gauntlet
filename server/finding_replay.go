package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/evidence"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/internal/managementnet"
	"github.com/Autumn-27/artex/sandbox"
)

// Stage 2 of finding verification (agent/verification_engine.go): the server
// side that loads the captured request and owns every byte the oracle sends.
// The model picks neither the target nor the payload, but it did pick the
// captured exchange, so each request passes the finding task's own gates:
//
//  1. the task is loaded and not paused;
//  2. the host is in the task's operator-approved scope (the same domains and
//     CIDRs the egress proxy gets as ARTEX_SCOPE_CIDRS) with no block rule on it;
//  3. no deny or ask intercept rule matches the URL;
//  4. the target gate (GateRenderedURL, then the pinned dialer) and, in
//     ARTEX_SANDBOX=required, the task's egress policy.
//
// Redirects are not followed. Any refusal leaves the replay inconclusive; it
// never widens scope and never asks the model-facing judge to allow it.

const (
	replayToolName       = "verification_replay"
	replayRefutedPrefix  = "replay refuted the finding: "
	replayMaxExchanges   = 2
	replayTotalTimeout   = 30 * time.Second
	replayRequestTimeout = 8 * time.Second
	replayRequestBodyCap = 256 << 10
)

// replayConfirmation runs the oracle for finding's class over its quoted proof
// exchanges. nil means the class has no oracle.
func (s *Server) replayConfirmation(ctx context.Context, finding *db.DBFinding, store *evidence.Store, proofs []db.FindingTrafficBinding) *agent.ConfirmVerdict {
	client := &gatedReplayClient{s: s}
	engine := agent.VerificationEngineFor(finding.VulnClass, client)
	if engine == nil {
		return nil
	}
	inconclusive := func(rationale string) *agent.ConfirmVerdict {
		return &agent.ConfirmVerdict{Inconclusive: true, Rationale: rationale}
	}
	var candidates []agent.BoundRequest
	for _, proof := range proofs {
		bound, err := boundReplayRequest(store, proof.Snapshot)
		if err != nil {
			return inconclusive("captured request unreadable: " + err.Error())
		}
		if engine.Applicable(bound) {
			candidates = append(candidates, bound)
		}
	}
	if len(candidates) == 0 {
		return inconclusive("no quoted exchange has a replayable template expression in its request")
	}
	if finding.TaskID == nil || s.engine == nil {
		return inconclusive("the finding's task is not loaded")
	}
	id := strconv.FormatInt(*finding.TaskID, 10)
	task, ok := s.m.Task(id)
	if !ok {
		return inconclusive("the finding's task is not loaded")
	}
	if task.lifecycleSnapshot().Paused || s.engine.IsPaused(id) {
		return inconclusive("the finding's task is paused")
	}
	if err := client.open(task); err != nil {
		return inconclusive(err.Error())
	}
	defer client.close()

	ctx, cancel := context.WithTimeout(ctx, replayTotalTimeout)
	defer cancel()
	truncated := len(candidates) > replayMaxExchanges
	if truncated {
		candidates = candidates[:replayMaxExchanges]
	}
	var refuted, undecided *agent.ConfirmVerdict
	for _, bound := range candidates {
		verdict, err := engine.Confirm(ctx, finding, bound)
		switch {
		case err != nil:
			undecided = inconclusive(err.Error())
		case verdict.Confirmed:
			return &verdict
		case verdict.Inconclusive:
			undecided = &verdict
		default:
			refuted = &verdict
		}
	}
	switch {
	case undecided != nil:
		return undecided
	case truncated:
		return inconclusive("more replayable exchanges than the replay tests")
	}
	return refuted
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
	// A compressed request body cannot be probed, and is left as no body.
	if bound.Header.Get("Content-Encoding") == "" {
		bound.Body = body
	}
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
}

func (c *gatedReplayClient) open(task *Task) error {
	c.task = task
	if agent.SandboxRequired() {
		ctx := agent.WithSandboxRunInfo(context.Background(), taskSandboxRunInfo(c.s.m.pg, c.s.m.dir, task.ID))
		if c.policy = agent.SandboxEgressPolicy(ctx); c.policy == nil {
			return errors.New("missing task egress policy")
		}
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

// Do sends req when the task's gates allow it now: scope and rules are read
// again for every request.
func (c *gatedReplayClient) Do(req *http.Request) (*http.Response, error) {
	if c.client == nil {
		return nil, errors.New("replay client is not open")
	}
	ctx := intercept.WithTaskContext(req.Context(), c.task.ID, "verifier", nil)
	// Wait bound 0: an uncovered target fails at once instead of waiting.
	ctx = intercept.WithTargetScope(ctx, c.task.targetScope(0))
	if err := c.authorize(ctx, req.URL); err != nil {
		return nil, fmt.Errorf("refused: %w", err)
	}
	return c.client.Do(req.WithContext(ctx))
}

// authorize applies gates 2 to 4 to one URL. With the target gate on or in
// required mode the dialer decides again on the address it connects to; with
// both off it resolves the name again, as the agent's own HTTP tools do.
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
		ips = append(ips, addr.String())
	}
	if _, _, hit := db.MatchAssetInterceptRules(rules, domains, ips, []string{u.String()}); hit {
		return fmt.Errorf("%s is blocked by an asset rule", host)
	}
	if ic := c.s.m.interceptor; ic != nil {
		input, _ := json.Marshal(map[string]string{"url": u.String()})
		if dec, matched := ic.Match("WebFetch", input); matched && dec.Action != "allow" {
			return errors.New("an intercept rule covers this URL")
		}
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
