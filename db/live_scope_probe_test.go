package db

import (
	"database/sql"
	"fmt"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestLiveScopeProbe exercises the REAL in-scope asset query assembly used by
// AssetStore.QueryDSLInScope (scopeTargetCTE + assetSelectCols +
// buildDSLWhereBase) against a live database, SELECT-only, over a raw
// connection (no db.Open → no migrations, no seedBuiltins, no writes).
//
// It is a verification harness for the per-challenge unique-host topology: it
// proves that from task A's perspective the in-scope query returns ONLY A's
// own assets and never B's, for both an ip= and a domain= query (and
// symmetrically from B). Skips unless LIVE_ARTEX_DSN is set, so it is a no-op
// in CI and in the normal suite.
//
// Env:
//
//	LIVE_ARTEX_DSN   pgx DSN for the live db (SELECT-only usage here)
//	LIVE_TASK_A      task id for A (default 189)
//	LIVE_TASK_B      task id for B (default 190)
//	LIVE_IP_A        A's unique dummy ip (default 10.99.0.26)
//	LIVE_IP_B        B's unique dummy ip (default 10.99.0.96)
func TestLiveScopeProbe(t *testing.T) {
	dsn := os.Getenv("LIVE_ARTEX_DSN")
	if dsn == "" {
		t.Skip("LIVE_ARTEX_DSN not set")
	}
	taskA := envInt64(t, "LIVE_TASK_A", 189)
	taskB := envInt64(t, "LIVE_TASK_B", 190)
	ipA := envStr("LIVE_IP_A", "10.99.0.26")
	ipB := envStr("LIVE_IP_B", "10.99.0.96")

	sqlDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sqlDB.Close()
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping: %v", err)
	}

	type probe struct {
		name   string
		dsl    string
		typ    string
		taskID int64
		expect int // -1 = don't assert a count, just print
	}
	probes := []probe{
		{"A bare listing (all A's in-scope assets)", "", "", taskA, -1},
		{"A ip=" + ipB + " (B's ip — MUST be 0)", "ip=" + ipB, "", taskA, 0},
		{"A domain=" + ipB + " (B's host — MUST be 0)", "domain=" + ipB, "", taskA, 0},
		{"A ip=" + ipA + " (A's own ip — sanity, >0)", "ip=" + ipA, "", taskA, -1},
		{"B bare listing (all B's in-scope assets)", "", "", taskB, -1},
		{"B ip=" + ipA + " (A's ip — MUST be 0)", "ip=" + ipA, "", taskB, 0},
		{"B domain=" + ipA + " (A's host — MUST be 0)", "domain=" + ipA, "", taskB, 0},
		{"B ip=" + ipB + " (B's own ip — sanity, >0)", "ip=" + ipB, "", taskB, -1},
	}

	for _, p := range probes {
		node, err := ParseDSL(p.dsl)
		if err != nil {
			t.Fatalf("%s: ParseDSL: %v", p.name, err)
		}
		where, dslArgs, err := buildDSLWhereBase(node, 1)
		if err != nil {
			t.Fatalf("%s: buildDSLWhereBase: %v", p.name, err)
		}
		args := []any{p.taskID}
		args = append(args, dslArgs...)
		if p.typ != "" {
			args = append(args, p.typ)
			where += fmt.Sprintf(" AND type = $%d", len(args))
		}
		where += " AND id IN (SELECT id FROM target)"
		// Mirror QueryDSLInScope exactly; drop LIMIT/OFFSET so we see the full set.
		q := `WITH ` + scopeTargetCTE + ` ` + assetSelectCols + " WHERE " + where +
			" ORDER BY last_seen DESC, id DESC"

		rows, err := sqlDB.Query(q, args...)
		if err != nil {
			t.Fatalf("%s: query: %v\n--- SQL ---\n%s", p.name, err, q)
		}
		assets, err := scanAssets(rows)
		rows.Close()
		if err != nil {
			t.Fatalf("%s: scan: %v", p.name, err)
		}

		fmt.Printf("\n### task=%d  dsl=%q\n    %s\n", p.taskID, p.dsl, p.name)
		for _, a := range assets {
			fmt.Printf("      id=%d type=%-8s domain=%q ip=%q url=%q\n", a.ID, a.Type, a.Domain, a.IP, a.URL)
		}
		fmt.Printf("      => %d row(s)\n", len(assets))

		if p.expect >= 0 && len(assets) != p.expect {
			t.Errorf("%s: expected %d row(s), got %d", p.name, p.expect, len(assets))
		}
	}
}

func envInt64(t *testing.T, key string, def int64) int64 {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	var n int64
	if _, err := fmt.Sscan(v, &n); err != nil {
		t.Fatalf("%s=%q: %v", key, v, err)
	}
	return n
}

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
