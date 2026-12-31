package agent

import "encoding/base64"

// testJWT builds a compact JWT string from an algorithm, a claims payload, and
// a (base64url, already-encoded) signature segment. The header and claims are
// base64url-encoded; the signature is appended verbatim.
//
// Ported verbatim from upstream agent/impact_judges_test.go (commit cdd12782).
// The verifier tests (probe_jwt_test.go, probe_oidc_test.go) need it, but this
// fork never took impact_judges_test.go (its judgeJWT lives in the absent
// impact_judges.go split), so the helper is lifted here on its own.
func testJWT(alg, claims, signature string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"`+alg+`","typ":"JWT"}`)) + "." + enc([]byte(claims)) + "." + signature
}
