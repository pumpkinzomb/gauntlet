package db

import (
	"errors"
	"testing"
	"time"
)

func TestAPITokenLifecycle(t *testing.T) {
	// A scratch database: the fixed token hashes and the list length below
	// assume no tokens are left over from another run.
	_, d := openScratch(t, "api_tokens")
	u := mustBreakGlass(t, d) // ARTEX is seeded by migration 0029

	tok, err := d.CreateAPIToken("bench", "hash_abc123", u.ID, nil)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	if tok.ID == 0 || tok.Name != "bench" || tok.UserID != u.ID {
		t.Fatalf("unexpected token row: %+v", tok)
	}

	pr, err := d.ActiveAPITokenByHash("hash_abc123")
	if err != nil {
		t.Fatalf("active lookup: %v", err)
	}
	if pr.UserID != u.ID || pr.Username != "ARTEX" || pr.TokenID != tok.ID {
		t.Fatalf("unexpected principal: %+v", pr)
	}

	if _, err := d.ActiveAPITokenByHash("nope"); !errors.Is(err, ErrAPITokenNotFound) {
		t.Fatalf("unknown hash: want ErrAPITokenNotFound, got %v", err)
	}

	list, err := d.ListAPITokens()
	if err != nil || len(list) != 1 || list[0].ID != tok.ID {
		t.Fatalf("list: err=%v list=%+v", err, list)
	}

	if err := d.RevokeAPIToken(tok.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := d.ActiveAPITokenByHash("hash_abc123"); !errors.Is(err, ErrAPITokenNotFound) {
		t.Fatalf("revoked token should not be active, got %v", err)
	}
	if err := d.RevokeAPIToken(tok.ID); !errors.Is(err, ErrAPITokenNotFound) {
		t.Fatalf("double revoke: want ErrAPITokenNotFound, got %v", err)
	}

	past := time.Now().Add(-time.Hour)
	if _, err := d.CreateAPIToken("expired", "hash_exp", u.ID, &past); err != nil {
		t.Fatalf("create expired: %v", err)
	}
	if _, err := d.ActiveAPITokenByHash("hash_exp"); !errors.Is(err, ErrAPITokenNotFound) {
		t.Fatalf("expired token should not be active, got %v", err)
	}
}
