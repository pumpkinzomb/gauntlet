package traffic

import (
	"database/sql"
	"strings"
)

// Backport shims for the API-protocol-verifier / CDP-harvester port.
//
// Upstream defines these two small helpers in traffic/signal_rows.go and
// traffic/signals.go, both of which belong to the upstream "signals-refactor"
// split (parseSignalRow/foldSignalRows/signalJSTail/rowStream/decoyRow/...).
// This fork never took that refactor: our signals.go still scans exchanges
// inline via analyzeDeception/access.observe. Porting signal_rows.go wholesale
// would drag in that entire absent subsystem, so we lift only the two leaf
// helpers that the ported browser_routes.go / script_leads.go actually need
// and keep them here with their original semantics.

// signalURLPort returns the port implied by a raw URL: an explicit port if
// present, otherwise the scheme default for http/https/ws/wss, otherwise "".
// Lifted verbatim from upstream traffic/signal_rows.go.
func signalURLPort(rawURL string) string {
	scheme, rest, ok := strings.Cut(rawURL, "://")
	if !ok {
		return ""
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	rest = rest[strings.LastIndexByte(rest, '@')+1:]
	if i := strings.LastIndexByte(rest, ':'); i > strings.LastIndexByte(rest, ']') {
		return strings.Clone(rest[i+1:])
	}
	switch strings.ToLower(scheme) {
	case "http", "ws":
		return "80"
	case "https", "wss":
		return "443"
	}
	return ""
}

// isSignalScript reports whether a recorded response looks like a script, by
// MIME type or by a .js template/path suffix. Lifted verbatim from upstream
// traffic/signals.go. Our detectSourceMaps inlines the same javascript check.
func isSignalScript(mime, tmpl string) bool {
	return strings.Contains(mime, "javascript") || strings.HasSuffix(strings.ToLower(tmpl), ".js")
}

// DecodedResponse returns a recorded answer with its stored head, decoding any
// Content-Encoding, in the assembleRaw layout so a caller can strip the head.
// ok is false when the body is binary or cannot be decoded; a decoded body that
// reaches the 4 MiB decode cap is marked "[truncated]", matching upstream so a
// caller that tests for that suffix treats an over-large answer as incomplete.
//
// Backported from upstream commit cdd12782 (traffic/traffic.go:2063) to satisfy
// agent.openAPIExchangeStore, whose type assertion in openapi_ingest_tool.go
// would otherwise never match this fork's store. Upstream wraps decodedResponseFull
// (reads limit+1 to learn completeness); this fork has only the unexported
// decodedResponse (decodes up to maxIndexBody via decodeBody's io.LimitReader),
// so we infer truncation from the body reaching that cap.
func (t *Traffic) DecodedResponse(id string) (raw string, ok bool) {
	head, body, ok := t.decodedResponse(id)
	if !ok {
		return "", false
	}
	raw = assembleRaw(head, body, sql.NullString{}, 0)
	if len(body) >= maxIndexBody {
		raw += "\n…[truncated]"
	}
	return raw, true
}
