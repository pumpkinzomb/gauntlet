package db

import (
	"net"
	"strings"
)

// ListEgressAllowlist returns the operator-configured sticky egress hosts that
// are auto-added to every task's sandbox egress allowlist.
func (d *DB) ListEgressAllowlist() ([]string, error) {
	rows, err := d.Query(`SELECT host FROM egress_allowlist ORDER BY host`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hosts []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		if h = strings.TrimSpace(h); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts, rows.Err()
}

// AddEgressAllowlistHost records a host in the sticky allowlist. It is a no-op
// when the host is not an eligible public DNS name or is already present.
// source is one of "seed", "operator", "import".
func (d *DB) AddEgressAllowlistHost(host, source, reason string) error {
	host = NormalizeStickyEgressHost(host)
	if host == "" {
		return nil
	}
	if source == "" {
		source = "operator"
	}
	_, err := d.Exec(`INSERT INTO egress_allowlist(host, source, reason) VALUES ($1,$2,$3) ON CONFLICT (host) DO NOTHING`, host, source, reason)
	return err
}

// NormalizeStickyEgressHost lower-cases and trims a hostname and returns "" when
// it is not eligible for the sticky allowlist. Only public DNS hostnames are
// eligible: IP literals, loopback/private/link-local names and the sandbox host
// alias are rejected so one task's target address cannot bleed into every
// task's egress. Eligibility is necessary but not sufficient -- the egress
// policy's deny/Never/hard-deny guards still apply when the name resolves.
func NormalizeStickyEgressHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimPrefix(h, "=") // exact-host marker
	h = strings.TrimPrefix(h, "*.")
	h = strings.TrimPrefix(h, ".")
	h = strings.TrimSuffix(h, ".")
	if h == "" || strings.ContainsAny(h, " \t/*=") || strings.Contains(h, "..") {
		return ""
	}
	// Must be a dotted DNS name; reject bare labels.
	if !strings.Contains(h, ".") {
		return ""
	}
	// Reject IP literals (v4/v6, with or without a zone).
	if net.ParseIP(h) != nil {
		return ""
	}
	// Reject sandbox / non-public names that must never go global.
	switch {
	case h == "localhost" || strings.HasSuffix(h, ".localhost"):
		return ""
	case strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".lan"):
		return ""
	case h == "host.docker.internal" || strings.HasSuffix(h, ".docker.internal"):
		return ""
	}
	return h
}

// SeedEgressAllowlist inserts a recommended host list idempotently (existing
// rows are left untouched) and returns how many new rows were added. Ineligible
// hosts are skipped. Intended to run once at app startup, not from tests.
func (d *DB) SeedEgressAllowlist(hosts []string) (int, error) {
	added := 0
	for _, h := range hosts {
		n := NormalizeStickyEgressHost(h)
		if n == "" {
			continue
		}
		res, err := d.Exec(`INSERT INTO egress_allowlist(host, source, reason) VALUES ($1,'seed','recommended low-risk recon/registry host') ON CONFLICT (host) DO NOTHING`, n)
		if err != nil {
			return added, err
		}
		if aff, _ := res.RowsAffected(); aff > 0 {
			added++
		}
	}
	return added, nil
}
