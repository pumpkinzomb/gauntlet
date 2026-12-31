package db

import (
	"database/sql"
	"errors"
	"time"
)

// ErrAPITokenNotFound is returned when no matching (active, for lookups) api_tokens row exists.
var ErrAPITokenNotFound = errors.New("api token not found")

// APIToken is one row of api_tokens. The token plaintext and its hash are never
// returned by listing APIs.
type APIToken struct {
	ID         int64
	Name       string
	UserID     int64
	CreatedAt  time.Time
	LastUsedAt *time.Time
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
}

// APITokenPrincipal is the active-token lookup result used to build a request
// principal: the owning user's id and username.
type APITokenPrincipal struct {
	TokenID  int64
	UserID   int64
	Username string
}

// CreateAPIToken stores a new token by its SHA-256 hash (hex) for an existing
// user. expiresAt nil means no expiry.
func (d *DB) CreateAPIToken(name, tokenHash string, userID int64, expiresAt *time.Time) (*APIToken, error) {
	var t APIToken
	err := d.QueryRow(
		`INSERT INTO api_tokens (name, token_hash, user_id, expires_at)
		      VALUES ($1, $2, $3, $4)
		   RETURNING id, name, user_id, created_at, last_used_at, expires_at, revoked_at`,
		name, tokenHash, userID, expiresAt,
	).Scan(&t.ID, &t.Name, &t.UserID, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt, &t.RevokedAt)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ActiveAPITokenByHash returns the principal for a token hash when the token is
// not revoked, not expired, and its user is enabled; it also records last_used_at.
// Returns ErrAPITokenNotFound when no active token matches.
func (d *DB) ActiveAPITokenByHash(tokenHash string) (*APITokenPrincipal, error) {
	var p APITokenPrincipal
	err := d.QueryRow(
		`UPDATE api_tokens t
		     SET last_used_at = now()
		    FROM users u
		   WHERE t.token_hash = $1
		     AND t.user_id = u.id
		     AND t.revoked_at IS NULL
		     AND (t.expires_at IS NULL OR t.expires_at > now())
		     AND u.disabled_at IS NULL
		  RETURNING t.id, t.user_id, u.username`,
		tokenHash,
	).Scan(&p.TokenID, &p.UserID, &p.Username)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAPITokenNotFound
		}
		return nil, err
	}
	return &p, nil
}

// ListAPITokens returns all tokens (never the hash), newest first.
func (d *DB) ListAPITokens() ([]APIToken, error) {
	rows, err := d.Query(
		`SELECT id, name, user_id, created_at, last_used_at, expires_at, revoked_at
		   FROM api_tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APIToken
	for rows.Next() {
		var t APIToken
		if err := rows.Scan(&t.ID, &t.Name, &t.UserID, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt, &t.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeAPIToken marks a not-yet-revoked token revoked. Returns ErrAPITokenNotFound
// when no such active token exists.
func (d *DB) RevokeAPIToken(id int64) error {
	res, err := d.Exec(`UPDATE api_tokens SET revoked_at=now() WHERE id=$1 AND revoked_at IS NULL`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrAPITokenNotFound
	}
	return nil
}
