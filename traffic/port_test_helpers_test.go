package traffic

import (
	"fmt"
	"strings"
	"testing"
)

// This file ports a few small test helpers from the upstream feature branch
// (feat/api-protocol-verifiers-and-cdp-harvester, commit cdd12782) so that the
// browser-routes and script-leads tests ported alongside the feature can
// compile against this fork.
//
// Upstream defines leadRow/insertRow in traffic/observer_state_test.go and
// cleanPassiveSignal in traffic/signal_rows.go. Both of those upstream files
// belong to subsystems this fork does not carry (the recorded-facts/leads
// store and the signals-refactor split). Rather than port those subsystems
// wholesale, we lift only the self-contained helpers below, which depend only
// on primitives this fork already has: the exchanges/exchange_bodies schema
// for insertRow, and the sanitizeSignalTemplate/cleanSignalDetail/
// redactSignalText trio for cleanPassiveSignal.

// leadRow is a single recorded exchange, described compactly for tests.
// Ported verbatim from upstream traffic/observer_state_test.go.
type leadRow struct {
	id, task, host, method, path string
	port                         string // with its colon
	ts                           int64
	status                       int
	reqHead, reqBody             string
	respHead, respBody           string
	ms                           int64
}

// insertRow records exchanges directly, with timestamps and ids of their own.
// Ported verbatim from upstream traffic/observer_state_test.go. The INSERT
// statements target the exchanges/exchange_bodies schema, which this fork
// shares with upstream.
func insertRow(t testing.TB, tr *Traffic, rows ...leadRow) {
	t.Helper()
	tr.wmu.Lock()
	defer tr.wmu.Unlock()
	tx, err := tr.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op once committed
	for _, r := range rows {
		if r.method == "" {
			r.method = "GET"
		}
		if r.status == 0 {
			r.status = 200
		}
		if r.respHead == "" {
			r.respHead = "Content-Type: application/json\n"
		}
		path, _, _ := strings.Cut(r.path, "?")
		if _, err := tx.Exec(`INSERT OR REPLACE INTO exchanges(id,ts,host,method,url_template,url,status,task_id,duration_ms) VALUES(?,?,?,?,?,?,?,?,?)`,
			r.id, r.ts, r.host, r.method, path, "https://"+r.host+r.port+r.path, r.status, r.task, r.ms); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO exchange_bodies(id,req_head,req_body,resp_head,resp_body) VALUES(?,?,?,?,?)`,
			r.id, r.method+" "+r.path+" HTTP/1.1\nHost: "+r.host+"\n"+r.reqHead, []byte(r.reqBody), fmt.Sprintf("HTTP %d\n%s", r.status, r.respHead), []byte(r.respBody)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// cleanPassiveSignal redacts what a detector took from the traffic.
// Ported verbatim from upstream traffic/signal_rows.go; it mirrors the
// cleaning this fork's signals.go record closure applies to every emitted
// signal (sanitizeSignalTemplate on the template, cleanSignalDetail over
// redactSignalText on the detail).
func cleanPassiveSignal(sig PassiveSignal) PassiveSignal {
	sig.Template = sanitizeSignalTemplate(sig.Template)
	sig.Detail = cleanSignalDetail(redactSignalText(sig.Detail))
	return sig
}
