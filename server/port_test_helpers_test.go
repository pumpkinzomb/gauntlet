package server

import "github.com/Autumn-27/artex/agent"

// leadsOfKind filters passive-signal summaries by their Kind.
//
// Ported verbatim from upstream server/passive_signals_round_test.go (commit
// cdd12782). That upstream file also carries tests for the recorded-facts/leads
// subsystem this fork has not ported, so only this self-contained helper is
// lifted here — it depends on nothing but agent.PassiveSignalSummary.Kind,
// which the fork already defines.
func leadsOfKind(leads []agent.PassiveSignalSummary, kind string) []agent.PassiveSignalSummary {
	var out []agent.PassiveSignalSummary
	for _, l := range leads {
		if l.Kind == kind {
			out = append(out, l)
		}
	}
	return out
}
