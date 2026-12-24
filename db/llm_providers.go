package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// ---------- LLM providers ----------

// LLMProvider is one connection to a model service, shared by any number of
// profiles.
type LLMProvider struct {
	ID            int64
	Name          string
	Format        string
	BaseURL       string
	Proxy         string // http/https/socks5; empty = use environment variables
	APIKey        string `json:"-"` // never serialized
	APIKeyHint    string
	CustomHeaders string `json:"-"` // never serialized
	// CustomHeadersSet reports stored headers on reads that do not open them.
	CustomHeadersSet   bool
	ClearCustomHeaders bool `json:"-"`
	UserAgent          string
	// ProfileCount is filled by ListProviders and ProviderByID.
	ProfileCount int
	// ClearExtraBody, on update, empties extra_body on the provider's profiles:
	// the caller sets it when the route they were saved for changes.
	ClearExtraBody bool `json:"-"`
	// Expected, on update, is the provider the caller validated against; the save
	// is refused if the stored one differs.
	Expected *LLMProvider `json:"-"`
}

var (
	ErrLLMProviderNotFound     = errors.New("LLM provider not found")
	ErrLLMProviderNameConflict = errors.New("LLM provider name already exists")
	ErrLLMProviderInUse        = errors.New("LLM provider is still used by profiles")
	ErrLLMProviderIncompatible = errors.New("LLM profiles of this provider do not support the new format")
	ErrLLMProviderRequired     = errors.New("provider_id is required (or send format with the connection fields)")
	ErrLLMProviderChanged      = errors.New("LLM provider changed while saving; reload and retry")
)

// llmProviderLockKey serializes provider writers, so two saves of the same
// inline connection cannot both create a provider. 7337741001-004 are taken.
const llmProviderLockKey int64 = 7337741005

const providerBedrock = "bedrock-gateway"

func providerNameKey(name string) string { return companyNKey(name) }

func lockProviderWrites(tx *sql.Tx) error {
	_, err := tx.Exec(`SELECT pg_advisory_xact_lock($1)`, llmProviderLockKey)
	return err
}

func isMissingProvider(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == "llm_profiles_provider_id_fkey"
}

func keyHint(key, fallback string) string {
	if len(key) >= 4 {
		return "…" + key[len(key)-4:]
	}
	return fallback
}

// providerRow is a provider with its secrets opened, keeping the stored bytes so
// an unchanged secret is written back as it was.
type providerRow struct {
	LLMProvider
	sealedKey, sealedProxy, sealedHeaders string
}

const providerCols = `pr.id,pr.name,pr.format,pr.base_url,pr.proxy,pr.api_key,pr.api_key_hint,pr.custom_headers,pr.user_agent`

func scanProviderRow(sc interface{ Scan(...any) error }) (*providerRow, error) {
	var r providerRow
	err := sc.Scan(&r.ID, &r.Name, &r.Format, &r.BaseURL, &r.sealedProxy, &r.sealedKey, &r.APIKeyHint, &r.sealedHeaders, &r.UserAgent)
	if err != nil {
		return nil, err
	}
	if r.Proxy, err = openSecret(colLLMProxy, r.sealedProxy); err != nil {
		return nil, err
	}
	if r.APIKey, err = openSecret(colLLMKey, r.sealedKey); err != nil {
		return nil, err
	}
	if r.CustomHeaders, err = openSecret(colLLMHeaders, r.sealedHeaders); err != nil {
		return nil, err
	}
	r.CustomHeadersSet = r.CustomHeaders != ""
	return &r, nil
}

// sameStoredRoute is the condition for keeping a stored key or header without it
// being sent again. It compares the stored spelling; callers that accept
// equivalent URLs pass the stored one back.
func sameStoredRoute(a, b *LLMProvider) bool {
	return a.Format == b.Format && a.BaseURL == b.BaseURL && strings.TrimSpace(a.Proxy) == strings.TrimSpace(b.Proxy)
}

// sameConnection compares the six values that make up a connection.
func sameConnection(a, b *LLMProvider) bool {
	return a.Format == b.Format && a.BaseURL == b.BaseURL && a.Proxy == b.Proxy &&
		a.APIKey == b.APIKey && a.CustomHeaders == b.CustomHeaders && a.UserAgent == b.UserAgent
}

// writeProvider inserts (row == nil) or updates the provider row with want.
func writeProvider(tx *sql.Tx, row *providerRow, want *LLMProvider) (int64, error) {
	seal := func(col secretColumn, plain, old, sealed string) (string, error) {
		if row != nil && plain == old {
			return sealed, nil
		}
		return sealSecret(col, plain)
	}
	var old providerRow
	if row != nil {
		old = *row
	}
	key, err := seal(colLLMKey, want.APIKey, old.APIKey, old.sealedKey)
	if err != nil {
		return 0, err
	}
	proxy, err := seal(colLLMProxy, want.Proxy, old.Proxy, old.sealedProxy)
	if err != nil {
		return 0, err
	}
	headers, err := seal(colLLMHeaders, want.CustomHeaders, old.CustomHeaders, old.sealedHeaders)
	if err != nil {
		return 0, err
	}
	var id int64
	if row == nil {
		err = tx.QueryRow(`INSERT INTO llm_providers(name,nkey,format,base_url,proxy,api_key,api_key_hint,custom_headers,user_agent)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`,
			want.Name, providerNameKey(want.Name), want.Format, want.BaseURL, proxy, key, want.APIKeyHint, headers, want.UserAgent).Scan(&id)
	} else {
		id = row.ID
		_, err = tx.Exec(`UPDATE llm_providers SET name=$1,nkey=$2,format=$3,base_url=$4,proxy=$5,api_key=$6,api_key_hint=$7,custom_headers=$8,user_agent=$9 WHERE id=$10`,
			want.Name, providerNameKey(want.Name), want.Format, want.BaseURL, proxy, key, want.APIKeyHint, headers, want.UserAgent, id)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "llm_providers_nkey_key" {
		return 0, ErrLLMProviderNameConflict
	}
	return id, err
}

// freeProviderName returns base, or base with the first free " (n)" suffix. The
// caller holds the provider write lock.
func freeProviderName(tx *sql.Tx, base string) (string, error) {
	name := base
	for n := 2; ; n++ {
		var taken bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM llm_providers WHERE nkey=$1)`, providerNameKey(name)).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return name, nil
		}
		name = fmt.Sprintf("%s (%d)", base, n)
	}
}

// findProvider returns the oldest provider with exactly want's connection, or 0.
// Sealed values are randomized, so secrets are compared after opening.
func findProvider(tx *sql.Tx, want *LLMProvider) (int64, error) {
	rows, err := tx.Query(`SELECT `+providerCols+` FROM llm_providers pr WHERE pr.format=$1 AND pr.base_url=$2 AND pr.user_agent=$3 ORDER BY pr.id`,
		want.Format, want.BaseURL, want.UserAgent)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		row, err := scanProviderRow(rows)
		if err != nil {
			return 0, err
		}
		if sameConnection(&row.LLMProvider, want) {
			return row.ID, nil
		}
	}
	return 0, rows.Err()
}

// checkExpectedProvider refuses a profile save whose connection changed after
// the caller validated it (LLMProfile.Expected). The caller holds the provider
// write lock.
func checkExpectedProvider(tx *sql.Tx, p *LLMProfile) error {
	want := p.Expected
	if p.ID != 0 && (p.ProviderID == 0 || p.KeepProvider) {
		var on int64
		err := tx.QueryRow(`SELECT provider_id FROM llm_profiles WHERE id=$1 FOR NO KEY UPDATE`, p.ID).Scan(&on)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrLLMProfileNotFound
		}
		if err != nil {
			return err
		}
		if on != want.ID {
			return ErrLLMProviderChanged
		}
	}
	row, err := scanProviderRow(tx.QueryRow(`SELECT `+providerCols+` FROM llm_providers pr WHERE pr.id=$1`, want.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrLLMProviderNotFound
	}
	if err != nil {
		return err
	}
	// The name does not affect what a profile runs with.
	if !sameConnection(&row.LLMProvider, want) {
		return ErrLLMProviderChanged
	}
	return nil
}

// providerForInline resolves the provider of a profile saved with inline
// connection fields, the shape used before providers existed. A blank key or
// header keeps the profile's current one only on the same route. The profile's
// current provider is kept when nothing changed; otherwise an identical provider
// is reused, the current one is edited when no other profile uses it, and a new
// one is created when it is shared. The caller holds the provider write lock.
func providerForInline(tx *sql.Tx, p *LLMProfile) (int64, error) {
	var current *providerRow
	if p.ID != 0 {
		// Two statements, for the reason given at lockedProfile.
		var locked int64
		err := tx.QueryRow(`SELECT id FROM llm_profiles WHERE id=$1 FOR NO KEY UPDATE`, p.ID).Scan(&locked)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrLLMProfileNotFound
		}
		if err != nil {
			return 0, err
		}
		// FOR UPDATE on the provider holds off another profile attaching to it
		// (a foreign-key KEY SHARE), so "used by no other profile" stays true.
		current, err = scanProviderRow(tx.QueryRow(`SELECT `+providerCols+profileFrom+` WHERE p.id=$1 FOR UPDATE OF pr`, p.ID))
		if err != nil {
			return 0, err
		}
	}
	// Pasted keys can carry surrounding whitespace; store the trimmed form or the
	// raw value leaks into paths that assign it directly (the llm/test fallback).
	apiKey := strings.TrimSpace(p.APIKey)
	if p.Format == "" {
		if current == nil || p.BaseURL != "" || p.Proxy != "" || apiKey != "" || p.CustomHeaders != "" || p.UserAgent != "" || p.ClearCustomHeaders {
			return 0, ErrLLMProviderRequired
		}
		return current.ID, nil
	}
	want := LLMProvider{Format: p.Format, BaseURL: p.BaseURL, Proxy: p.Proxy, APIKey: apiKey, UserAgent: p.UserAgent}
	sameRoute := current != nil && sameStoredRoute(&want, &current.LLMProvider)
	want.APIKeyHint = keyHint(apiKey, p.APIKeyHint)
	// A stored key stays with the route it was saved for.
	if apiKey == "" && sameRoute {
		want.APIKey, want.APIKeyHint = current.APIKey, current.APIKeyHint
	}
	// Only the Bedrock gateway has custom headers, and they stay with its route.
	switch {
	case want.Format != providerBedrock:
	case p.CustomHeaders != "" || p.ClearCustomHeaders:
		want.CustomHeaders = p.CustomHeaders
	case sameRoute:
		want.CustomHeaders = current.CustomHeaders
	}
	if current != nil && sameConnection(&current.LLMProvider, &want) {
		return current.ID, nil
	}
	if id, err := findProvider(tx, &want); err != nil || id != 0 {
		return id, err
	}
	if current != nil {
		var others bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM llm_profiles WHERE provider_id=$1 AND id<>$2)`, current.ID, p.ID).Scan(&others); err != nil {
			return 0, err
		}
		if !others {
			want.Name = current.Name
			return writeProvider(tx, current, &want)
		}
	}
	name, err := freeProviderName(tx, p.Name)
	if err != nil {
		return 0, err
	}
	want.Name = name
	return writeProvider(tx, nil, &want)
}

const providerProfileCount = `(SELECT count(*) FROM llm_profiles p WHERE p.provider_id=pr.id)`

// ListProviders returns every provider without its key or headers.
func (d *DB) ListProviders() ([]*LLMProvider, error) {
	rows, err := d.Query(`SELECT pr.id,pr.name,pr.format,pr.base_url,pr.proxy,pr.api_key_hint,pr.custom_headers<>'',pr.user_agent,` +
		providerProfileCount + ` FROM llm_providers pr ORDER BY pr.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*LLMProvider
	for rows.Next() {
		var p LLMProvider
		if err := rows.Scan(&p.ID, &p.Name, &p.Format, &p.BaseURL, &p.Proxy, &p.APIKeyHint, &p.CustomHeadersSet, &p.UserAgent, &p.ProfileCount); err != nil {
			return nil, err
		}
		if p.Proxy, err = openSecret(colLLMProxy, p.Proxy); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// ProviderByID returns one provider with its secrets, or nil if not found.
func (d *DB) ProviderByID(id int64) (*LLMProvider, error) {
	row, err := scanProviderRow(d.QueryRow(`SELECT `+providerCols+` FROM llm_providers pr WHERE pr.id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := d.QueryRow(`SELECT count(*) FROM llm_profiles WHERE provider_id=$1`, id).Scan(&row.ProfileCount); err != nil {
		return nil, err
	}
	return &row.LLMProvider, nil
}

// SaveProvider inserts (id==0) or updates a provider. On update a blank key or
// header keeps the stored one on the same route and is dropped on a new one. It
// returns the names of the profiles whose extra_body it cleared.
func (d *DB) SaveProvider(p *LLMProvider) (id int64, clearedExtraBody []string, err error) {
	want := *p
	want.Name = strings.TrimSpace(want.Name)
	want.APIKey = strings.TrimSpace(want.APIKey)
	if want.Name == "" {
		return 0, nil, errors.New("provider name is required")
	}
	if want.Format != providerBedrock {
		want.CustomHeaders = ""
	}
	tx, err := d.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockProviderWrites(tx); err != nil {
		return 0, nil, err
	}
	if p.ID == 0 {
		want.APIKeyHint = keyHint(want.APIKey, "")
		if id, err = writeProvider(tx, nil, &want); err != nil {
			return 0, nil, err
		}
		return id, nil, tx.Commit()
	}
	// Profiles first, then the provider: the order the FOR SHARE readers take.
	if _, err := tx.Exec(`SELECT id FROM llm_profiles WHERE provider_id=$1 ORDER BY id FOR NO KEY UPDATE`, p.ID); err != nil {
		return 0, nil, err
	}
	current, err := scanProviderRow(tx.QueryRow(`SELECT `+providerCols+` FROM llm_providers pr WHERE pr.id=$1 FOR UPDATE`, p.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, ErrLLMProviderNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	if e := p.Expected; e != nil && (e.Name != current.Name || !sameConnection(e, &current.LLMProvider)) {
		return 0, nil, ErrLLMProviderChanged
	}
	sameRoute := sameStoredRoute(&want, &current.LLMProvider)
	switch {
	case want.APIKey != "":
		want.APIKeyHint = keyHint(want.APIKey, "")
	case sameRoute:
		want.APIKey, want.APIKeyHint = current.APIKey, current.APIKeyHint
	default:
		want.APIKeyHint = ""
	}
	if want.Format == providerBedrock && want.CustomHeaders == "" && !p.ClearCustomHeaders && sameRoute {
		want.CustomHeaders = current.CustomHeaders
	}
	if want.Format != current.Format {
		if err := checkProfilesSupport(tx, p.ID, want.Format, p.ClearExtraBody); err != nil {
			return 0, nil, err
		}
	}
	if _, err := writeProvider(tx, current, &want); err != nil {
		return 0, nil, err
	}
	if p.ClearExtraBody {
		if clearedExtraBody, err = queryNames(tx, `UPDATE llm_profiles SET extra_body='{}' WHERE provider_id=$1 AND extra_body NOT IN ('','{}') RETURNING name`, p.ID); err != nil {
			return 0, nil, err
		}
	}
	// The output-cap field name is an OpenAI Chat Completions setting.
	if want.Format != "openai" {
		if _, err := tx.Exec(`UPDATE llm_profiles SET max_tokens_field='' WHERE provider_id=$1 AND max_tokens_field<>''`, p.ID); err != nil {
			return 0, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return p.ID, clearedExtraBody, nil
}

// checkProfilesSupport refuses a format change that would leave a profile with a
// setting the new format rejects.
func checkProfilesSupport(tx *sql.Tx, providerID int64, format string, clearingExtraBody bool) error {
	if format != "openai" && format != "openai-responses" && format != "ollama" {
		names, err := queryNames(tx, `SELECT name FROM llm_profiles WHERE provider_id=$1 AND prompt_cache_key_mode='session' ORDER BY id`, providerID)
		if err != nil {
			return err
		}
		if len(names) > 0 {
			return fmt.Errorf("%w: prompt_cache_key requires Chat Completions or Responses (profiles: %s)", ErrLLMProviderIncompatible, strings.Join(names, ", "))
		}
	}
	if format != "openai-responses" && !clearingExtraBody {
		names, err := queryNames(tx, `SELECT name FROM llm_profiles WHERE provider_id=$1 AND extra_body NOT IN ('','{}') ORDER BY id`, providerID)
		if err != nil {
			return err
		}
		if len(names) > 0 {
			return fmt.Errorf("%w: extra arguments require the OpenAI Responses format (profiles: %s)", ErrLLMProviderIncompatible, strings.Join(names, ", "))
		}
	}
	return nil
}

func queryNames(tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// DeleteProvider removes a provider that no profile uses.
func (d *DB) DeleteProvider(id int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := lockProviderWrites(tx); err != nil {
		return err
	}
	// FOR UPDATE also holds off a profile being attached until commit.
	var locked int64
	if err := tx.QueryRow(`SELECT id FROM llm_providers WHERE id=$1 FOR UPDATE`, id).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrLLMProviderNotFound
		}
		return err
	}
	names, err := queryNames(tx, `SELECT name FROM llm_profiles WHERE provider_id=$1 ORDER BY id`, id)
	if err != nil {
		return err
	}
	if len(names) > 0 {
		return fmt.Errorf("%w: %s", ErrLLMProviderInUse, strings.Join(names, ", "))
	}
	if _, err := tx.Exec(`DELETE FROM llm_providers WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}
