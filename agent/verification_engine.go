package agent

import (
	"context"
	"net/http"

	"github.com/Autumn-27/artex/db"
)

// Stage 2 of finding verification. Stage 1 (server/finding_verification.go)
// checks that the quoted bytes exist in captured traffic. A VerificationEngine
// re-executes the captured request with its own benign probes to see whether the
// claimed effect reproduces and a negative control does not.

// ConfirmVerdict is the outcome of one replay.
type ConfirmVerdict struct {
	// Confirmed is true iff a positive probe reproduced the signal and the
	// negative control did not.
	Confirmed bool
	// Inconclusive marks a replay that could not decide: refused by scope, no
	// comparable response, sink that reflects nothing. The finding is then not
	// verified (not assessed). Confirmed and Inconclusive both false means
	// refuted: everything there was to test was tested and came back negative.
	Inconclusive bool
	Class        string
	Rationale    string
}

// BoundRequest is the request side of a captured exchange bound to a finding.
type BoundRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
	Status int // status of the captured response
}

// ReplayClient sends one replay request and does not follow redirects. It is the
// oracle's only way to reach the network: the implementation owns scope and
// egress enforcement and returns an error for a request it will not send.
type ReplayClient interface {
	Do(*http.Request) (*http.Response, error)
}

// VerificationEngine confirms findings of one vulnerability class by replay.
type VerificationEngine interface {
	// Applicable reports whether bound has a place to put a probe. It sends
	// nothing.
	Applicable(bound BoundRequest) bool
	// Confirm replays bound. An error means no verdict, like Inconclusive.
	Confirm(ctx context.Context, finding *db.DBFinding, bound BoundRequest) (ConfirmVerdict, error)
}

// VerificationEngineFor returns the oracle for a vulnerability class, nil when
// the class has none.
func VerificationEngineFor(vulnClass string, client ReplayClient) VerificationEngine {
	if IsSSTIFinding(vulnClass) {
		return &sstiOracle{client: client}
	}
	return nil
}
