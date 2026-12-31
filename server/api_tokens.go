package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
)

// apiTokenPrefix marks a long-lived API token in Authorization: Bearer. Session
// JWTs start with "eyJ"; a value with this prefix is looked up in api_tokens
// (by SHA-256 hash) instead of verified as a JWT.
const apiTokenPrefix = "artex_pat_"

// hashAPIToken is the stored form of a token: hex(SHA-256(plaintext)).
func hashAPIToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// principalForAPIToken resolves a long-lived API token to its principal. It is
// independent of the password version (a password reset does not revoke it).
// A missing/revoked/expired token is errInvalidSession (401); a store outage is
// errNoSessionStore (503).
func (s *Server) principalForAPIToken(token string) (Principal, error) {
	if s.m == nil || s.m.pg == nil {
		return Principal{}, errNoSessionStore
	}
	pr, err := s.m.pg.ActiveAPITokenByHash(hashAPIToken(token))
	if err != nil {
		if errors.Is(err, db.ErrAPITokenNotFound) {
			return Principal{}, errInvalidSession
		}
		return Principal{}, err
	}
	return Principal{
		UserID:   pr.UserID,
		Username: pr.Username,
		Method:   AuthAPIToken,
		IssuedAt: time.Now(),
	}, nil
}

// POST /api/tokens — mint a long-lived API token for automation. Body:
// {name, expires_in_days?}. The plaintext token is returned ONCE.
func (s *Server) apiTokensCreate(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, 500, "engine unavailable")
		return
	}
	pr, ok := requestPrincipal(r)
	if !ok {
		writeErr(w, 401, "Unauthorized")
		return
	}
	var req struct {
		Name          string `json:"name"`
		ExpiresInDays *int   `json:"expires_in_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeErr(w, 400, "name is required")
		return
	}
	if len(req.Name) > 128 {
		writeErr(w, 400, "name must be at most 128 characters")
		return
	}
	var expires *time.Time
	if req.ExpiresInDays != nil {
		if *req.ExpiresInDays <= 0 || *req.ExpiresInDays > 3650 {
			writeErr(w, 400, "expires_in_days must be between 1 and 3650")
			return
		}
		t := time.Now().AddDate(0, 0, *req.ExpiresInDays)
		expires = &t
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		writeErr(w, 500, "token generation failed")
		return
	}
	token := apiTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	tok, err := s.m.pg.CreateAPIToken(req.Name, hashAPIToken(token), pr.UserID, expires)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{
		"id":         tok.ID,
		"name":       tok.Name,
		"token":      token,
		"expires_at": tok.ExpiresAt,
		"note":       "store this token now; it is shown only once",
	})
}

// GET /api/tokens — list API tokens (never the token or its hash).
func (s *Server) apiTokensList(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, 500, "engine unavailable")
		return
	}
	toks, err := s.m.pg.ListAPITokens()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(toks))
	for _, t := range toks {
		out = append(out, map[string]any{
			"id":           t.ID,
			"name":         t.Name,
			"created_at":   t.CreatedAt,
			"last_used_at": t.LastUsedAt,
			"expires_at":   t.ExpiresAt,
			"revoked_at":   t.RevokedAt,
		})
	}
	writeJSON(w, 200, map[string]any{"tokens": out})
}

// DELETE /api/tokens/{id} — revoke an API token.
func (s *Server) apiTokensRevoke(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, 500, "engine unavailable")
		return
	}
	idn, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || idn <= 0 {
		writeErr(w, 400, "invalid token id")
		return
	}
	if err := s.m.pg.RevokeAPIToken(idn); err != nil {
		if errors.Is(err, db.ErrAPITokenNotFound) {
			writeErr(w, 404, "token not found")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"id": idn, "revoked": true})
}
