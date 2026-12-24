package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const llmProvidersMigration = "0050_llm_providers.sql"

// migrationsBefore returns the embedded migrations that precede name.
func migrationsBefore(t *testing.T, name string) fstest.MapFS {
	t.Helper()
	all, err := loadMigrations(migrationsFS())
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, m := range all {
		if m.name >= name {
			continue
		}
		content, err := fs.ReadFile(migrationsFS(), m.name)
		if err != nil {
			t.Fatal(err)
		}
		out[m.name] = &fstest.MapFile{Data: content}
	}
	return out
}

// Migration 0050 moves the connection columns to llm_providers. Sealed bytes
// must arrive unchanged and every profile must resolve to the same connection.
func TestLLMProvidersMigrationKeepsSealedConnections(t *testing.T) {
	box, err := newSecretBox(testSecretKey)
	if err != nil {
		t.Fatal(err)
	}
	activeSecretBox.Store(box)
	// Seal with the additional data the rows carry before the migration.
	seal := func(column, plain string) string {
		t.Helper()
		v, err := box.encrypt("llm_profiles."+column, plain)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	dsn := scratchDSN(t, "llm_providers")
	d, err := openWithMigrations(dsn, migrationsBefore(t, llmProvidersMigration))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	sharedKey, proxy := seal("api_key", "sk-shared-1111"), seal("proxy", "http://u:p@proxy.example:3128")
	bedrockKey, headers := seal("api_key", "token-2222"), seal("custom_headers", "X-Route: demo")
	// The same key sealed separately has different bytes.
	separateKey := seal("api_key", "sk-shared-1111")
	type row struct {
		name, format, model           string
		baseURL, proxy, key, hint     any
		headers, userAgent            string
		provider                      string // expected provider name
		wantBase, wantProxy, wantKey  string
		wantHeaders                   string
		priority, contextK, maxTokens int
	}
	rows := []row{
		{name: "Router A", format: "openai", model: "vendor/a", baseURL: "https://openrouter.ai/api/v1", proxy: proxy, key: sharedKey, hint: "…1111", userAgent: "ua/1",
			provider: "Router A", wantBase: "https://openrouter.ai/api/v1", wantProxy: "http://u:p@proxy.example:3128", wantKey: "sk-shared-1111", priority: 3, contextK: 128, maxTokens: 4096},
		{name: "Router B", format: "openai", model: "vendor/b", baseURL: "https://openrouter.ai/api/v1", proxy: proxy, key: sharedKey, hint: "…1111", userAgent: "ua/1",
			provider: "Router A", wantBase: "https://openrouter.ai/api/v1", wantProxy: "http://u:p@proxy.example:3128", wantKey: "sk-shared-1111"},
		{name: "Router C", format: "openai", model: "vendor/c", baseURL: "https://openrouter.ai/api/v1", proxy: proxy, key: separateKey, hint: "…1111", userAgent: "ua/1",
			provider: "Router C", wantBase: "https://openrouter.ai/api/v1", wantProxy: "http://u:p@proxy.example:3128", wantKey: "sk-shared-1111"},
		{name: "Gateway", format: "bedrock-gateway", model: "m", baseURL: "https://gw.example.com/bedrock", key: bedrockKey, hint: "…2222", headers: headers,
			provider: "Gateway", wantBase: "https://gw.example.com/bedrock", wantKey: "token-2222", wantHeaders: "X-Route: demo"},
		// NULL and empty columns are the same connection.
		{name: "local", format: "ollama", model: "llama", provider: "local"},
		{name: "local two", format: "ollama", model: "qwen", baseURL: "", proxy: "", key: "", hint: "", provider: "local"},
		// Profile names differ only in case; provider names may not.
		{name: "LOCAL", format: "ollama", model: "phi", baseURL: "http://other.example/v1", provider: "LOCAL (2)", wantBase: "http://other.example/v1"},
	}
	ids := map[string]int64{}
	for _, r := range rows {
		var id int64
		if err := d.QueryRow(`INSERT INTO llm_profiles(name,format,model,base_url,proxy,api_key,api_key_hint,custom_headers,user_agent,priority,context_window_k,max_tokens,is_default,price_input_per_m)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,1.5) RETURNING id`,
			r.name, r.format, r.model, r.baseURL, r.proxy, r.key, r.hint, r.headers, r.userAgent, r.priority, r.contextK, r.maxTokens, r.name == "Router A").Scan(&id); err != nil {
			t.Fatalf("%s: %v", r.name, err)
		}
		ids[r.name] = id
	}
	d.Close()

	check := func(d *DB) {
		t.Helper()
		var columns int
		if err := d.QueryRow(`SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='llm_profiles'
AND column_name IN ('format','base_url','proxy','api_key','api_key_hint','custom_headers','user_agent')`).Scan(&columns); err != nil || columns != 0 {
			t.Fatalf("llm_profiles still has %d connection columns (%v)", columns, err)
		}
		providers, err := d.ListProviders()
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, p := range providers {
			names = append(names, p.Name)
		}
		if want := []string{"Router A", "Router C", "Gateway", "local", "LOCAL (2)"}; !slices.Equal(names, want) {
			t.Fatalf("providers = %q, want %q", names, want)
		}
		for _, r := range rows {
			var provider, key, storedProxy, storedHeaders, hint string
			if err := d.QueryRow(`SELECT pr.name,pr.api_key,pr.proxy,pr.custom_headers,pr.api_key_hint FROM llm_profiles p JOIN llm_providers pr ON pr.id=p.provider_id WHERE p.id=$1`,
				ids[r.name]).Scan(&provider, &key, &storedProxy, &storedHeaders, &hint); err != nil {
				t.Fatalf("%s: %v", r.name, err)
			}
			if provider != r.provider {
				t.Errorf("%s: provider %q, want %q", r.name, provider, r.provider)
			}
			str := func(v any) string { s, _ := v.(string); return s }
			if key != str(r.key) || storedProxy != str(r.proxy) || storedHeaders != r.headers || hint != str(r.hint) {
				t.Errorf("%s: stored bytes changed", r.name)
			}
			p, err := d.ProfileByID(ids[r.name])
			if err != nil || p == nil {
				t.Fatalf("%s: ProfileByID: %v", r.name, err)
			}
			if p.Format != r.format || p.Model != r.model || p.BaseURL != r.wantBase || p.Proxy != r.wantProxy || p.APIKey != r.wantKey ||
				p.CustomHeaders != r.wantHeaders || p.UserAgent != r.userAgent || p.Priority != r.priority || p.ContextWindowK != r.contextK ||
				p.MaxTokens != r.maxTokens || p.PriceInputPerM != 1.5 || p.IsDefault != (r.name == "Router A") {
				t.Errorf("%s: resolved profile changed: %+v", r.name, *p)
			}
		}
		pool, err := d.PoolProfiles()
		if err != nil {
			t.Fatal(err)
		}
		if len(pool) != len(rows) || pool[0].Name != "Router A" {
			t.Fatalf("pool has %d profiles, want %d with Router A first", len(pool), len(rows))
		}
	}

	d, err = Open(dsn)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	check(d)
	d.Close()
	// schema.sql runs on every start and must not bring the old columns back,
	// and replaying the migration must not touch the moved data.
	d, err = Open(dsn)
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	defer d.Close()
	check(d)
	// The ledger is append-only, so later rows go with it.
	if _, err := d.Exec(`DELETE FROM schema_migrations WHERE version>=50`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(dsn)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	check(d)
	// With the whole ledger lost, the migrations written for the old columns
	// replay against a schema that no longer has them.
	if _, err := d.Exec(`DROP TABLE schema_migrations`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(dsn)
	if err != nil {
		t.Fatalf("replay from scratch: %v", err)
	}
	defer d.Close()
	check(d)
	assertEmbeddedApplied(t, d)
}

// Cost accounting reads prices only, so a proxy that cannot be decrypted does
// not stop it.
func TestListProfilePricesOpensNoSecret(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	name := fmt.Sprintf("priced-%d", time.Now().UnixNano())
	id, err := d.SaveProfile(&LLMProfile{Name: name, Format: "openai", BaseURL: "https://" + name + ".example/v1", APIKey: "sk-price", Model: "m",
		Proxy: "http://127.0.0.1:8080", PriceInputPerM: 3, PriceOutputPerM: 15})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.Exec(`DELETE FROM llm_profiles WHERE id=$1`, id)
		deleteUnusedTestProviders(t, d)
	})
	var sealed string
	if err := d.QueryRow(`SELECT pr.proxy FROM llm_providers pr JOIN llm_profiles p ON p.provider_id=pr.id WHERE p.id=$1`, id).Scan(&sealed); err != nil || sealed == "" {
		t.Fatalf("stored proxy %q: %v", sealed, err)
	}
	if _, err := d.Exec(`UPDATE llm_providers SET proxy=$2 WHERE id=(SELECT provider_id FROM llm_profiles WHERE id=$1)`, id, sealed[:len(sealed)-8]+"AAAAAAAA"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ListProfiles(); err == nil {
		t.Fatal("the proxy still opens; the test needs one that does not")
	}
	prices, err := d.ListProfilePrices()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range prices {
		if p.Name == name && p.PriceInputPerM == 3 && p.PriceOutputPerM == 15 {
			return
		}
	}
	t.Fatalf("%s not priced", name)
}

func TestLLMProviderSharingAndInlineSaves(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	suffix := fmt.Sprint(time.Now().UnixNano())
	base := "https://llm-" + suffix + ".example/v1"
	t.Cleanup(func() {
		d.Exec(`DELETE FROM llm_profiles WHERE name LIKE '%' || $1`, suffix)
		deleteUnusedTestProviders(t, d)
	})
	save := func(p LLMProfile) *LLMProfile {
		t.Helper()
		id, err := d.SaveProfile(&p)
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.ProfileByID(id)
		if err != nil || got == nil {
			t.Fatalf("ProfileByID: %v", err)
		}
		return got
	}
	sealedKey := func(providerID int64) string {
		t.Helper()
		var v string
		if err := d.QueryRow(`SELECT api_key FROM llm_providers WHERE id=$1`, providerID).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	// Identical inline connections share one provider, named after the first.
	one := save(LLMProfile{Name: "one-" + suffix, Format: "openai", BaseURL: base, APIKey: "sk-first", Model: "a"})
	two := save(LLMProfile{Name: "two-" + suffix, Format: "openai", BaseURL: base, APIKey: "sk-first", Model: "b"})
	if one.ProviderID != two.ProviderID {
		t.Fatalf("identical connections got providers %d and %d", one.ProviderID, two.ProviderID)
	}
	before := sealedKey(one.ProviderID)

	// An inline save that changes nothing about the connection writes no provider.
	save(LLMProfile{ID: two.ID, Name: two.Name, Format: "openai", BaseURL: base, Model: "b2"})
	// Nor does a save that names the provider, whatever its connection fields say.
	two = save(LLMProfile{ID: two.ID, Name: two.Name, ProviderID: one.ProviderID, Format: "anthropic", APIKey: "ignored", Model: "b3"})
	if two.ProviderID != one.ProviderID || two.Format != "openai" || two.APIKey != "sk-first" || two.Model != "b3" || sealedKey(one.ProviderID) != before {
		t.Fatalf("model-only save changed the connection: %+v", *two)
	}

	// Rotating the key of one profile must not reach the others sharing it.
	two = save(LLMProfile{ID: two.ID, Name: two.Name, Format: "openai", BaseURL: base, APIKey: "sk-second", Model: "b3"})
	if two.ProviderID == one.ProviderID {
		t.Fatal("a shared provider was edited by one profile's inline save")
	}
	if got, err := d.ProfileByID(one.ID); err != nil || got.APIKey != "sk-first" || sealedKey(one.ProviderID) != before {
		t.Fatalf("the other profile's key changed: %v", err)
	}
	// An unshared provider is edited in place.
	moved := save(LLMProfile{ID: two.ID, Name: two.Name, Format: "openai", BaseURL: base, APIKey: "sk-third", Model: "b3"})
	if moved.ProviderID != two.ProviderID || moved.APIKey != "sk-third" {
		t.Fatalf("unshared provider was not edited in place: %+v", *moved)
	}
	// Nor does an inline save carry the key to another format, URL or proxy.
	for _, change := range []LLMProfile{
		{Format: "ollama", BaseURL: base},
		{Format: "openai", BaseURL: "https://other-" + suffix + ".example/v1"},
		{Format: "openai", BaseURL: base, Proxy: "http://proxy.example:3128"},
	} {
		solo := save(LLMProfile{Name: "solo-" + suffix, Format: "openai", BaseURL: base, APIKey: "sk-solo", Model: "m"})
		change.ID, change.Name, change.Model = solo.ID, solo.Name, "m"
		if got := save(change); got.APIKey != "" {
			t.Fatalf("%s %s proxy=%q kept the key", change.Format, change.BaseURL, change.Proxy)
		}
		if err := d.DeleteProfile(solo.ID); err != nil {
			t.Fatal(err)
		}
	}
	// Going back to the shared connection reuses it.
	back := save(LLMProfile{ID: two.ID, Name: two.Name, Format: "openai", BaseURL: base, APIKey: "sk-first", Model: "b3"})
	if back.ProviderID != one.ProviderID {
		t.Fatalf("matching provider not reused: %d, want %d", back.ProviderID, one.ProviderID)
	}

	if _, err := d.SaveProfile(&LLMProfile{Name: "none-" + suffix, Model: "m"}); !errors.Is(err, ErrLLMProviderRequired) {
		t.Fatalf("profile without a connection: %v", err)
	}
	if _, err := d.SaveProfile(&LLMProfile{Name: "gone-" + suffix, Model: "m", ProviderID: 1 << 40}); !errors.Is(err, ErrLLMProviderNotFound) {
		t.Fatalf("unknown provider_id: %v", err)
	}
}

func TestLLMProviderSaveAndDelete(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	suffix := fmt.Sprint(time.Now().UnixNano())
	t.Cleanup(func() {
		d.Exec(`DELETE FROM llm_profiles WHERE name LIKE '%' || $1`, suffix)
		deleteUnusedTestProviders(t, d)
	})

	id, _, err := d.SaveProvider(&LLMProvider{Name: "Acme Cloud " + suffix, Format: "openai-responses", BaseURL: "https://a.example/v1", APIKey: " sk-acme-9876 "})
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.ProviderByID(id)
	if err != nil || p.APIKey != "sk-acme-9876" || p.APIKeyHint != "…9876" {
		t.Fatalf("stored provider: %+v %v", p, err)
	}
	if _, _, err := d.SaveProvider(&LLMProvider{Name: "  acme   CLOUD " + suffix, Format: "openai"}); !errors.Is(err, ErrLLMProviderNameConflict) {
		t.Fatalf("duplicate name: %v", err)
	}
	listed, err := d.ListProviders()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range listed {
		if l.APIKey != "" || l.CustomHeaders != "" {
			t.Fatal("provider list carries secrets")
		}
	}

	profileID, err := d.SaveProfile(&LLMProfile{Name: "model-" + suffix, ProviderID: id, Model: "m", ExtraBody: `{"tier":"x"}`, MaxTokensField: ""})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteProvider(id); !errors.Is(err, ErrLLMProviderInUse) || !strings.Contains(err.Error(), "model-"+suffix) {
		t.Fatalf("delete of a used provider: %v", err)
	}

	// A format the profile's settings need cannot be dropped on the same route.
	p.Format, p.APIKey = "openai", ""
	if _, _, err := d.SaveProvider(p); !errors.Is(err, ErrLLMProviderIncompatible) {
		t.Fatalf("format change with extra arguments: %v", err)
	}
	// An edit validated against values that are no longer stored is refused.
	stale := *p
	stale.APIKey = "sk-rotated-away"
	p.Expected = &stale
	p.Format = "openai-responses"
	if _, _, err := d.SaveProvider(p); !errors.Is(err, ErrLLMProviderChanged) {
		t.Fatalf("stale edit: %v", err)
	}
	p.Expected = nil
	// A route change clears them.
	p.Format, p.APIKey = "openai", "sk-acme-9876"
	p.BaseURL, p.ClearExtraBody = "https://b.example/v1", true
	_, cleared, err := d.SaveProvider(p)
	if err != nil || !slices.Equal(cleared, []string{"model-" + suffix}) {
		t.Fatalf("route change: cleared=%v err=%v", cleared, err)
	}
	got, err := d.ProfileByID(profileID)
	if err != nil || got.Format != "openai" || got.BaseURL != "https://b.example/v1" || got.APIKey != "sk-acme-9876" || got.ExtraBody != "{}" {
		t.Fatalf("profile after provider edit: %+v %v", got, err)
	}

	// A stored key does not follow a blank one to another route.
	p.BaseURL, p.APIKey = "https://c.example/v1", ""
	if _, _, err := d.SaveProvider(p); err != nil {
		t.Fatal(err)
	}
	if got, err := d.ProviderByID(id); err != nil || got.APIKey != "" || got.APIKeyHint != "" {
		t.Fatalf("key followed the route: %+v %v", got, err)
	}

	if err := d.DeleteProfile(profileID); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteProvider(id); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteProvider(id); !errors.Is(err, ErrLLMProviderNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

// waitForLockWaiter returns once another backend is blocked on a row lock.
func waitForLockWaiter(t *testing.T, d *DB) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
	}
	t.Fatal("no backend waited on a lock")
}

func TestLLMProfileLocks(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	suffix := fmt.Sprint(time.Now().UnixNano())
	previous, err := d.ActiveProfile()
	if err != nil {
		t.Fatal(err)
	}
	var profiles []*LLMProfile
	for _, name := range []string{"low", "high"} {
		id, err := d.SaveProfile(&LLMProfile{Name: name + "-" + suffix, Format: "openai", BaseURL: "https://" + name + "-" + suffix + ".example/v1", APIKey: "sk-" + name, Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		p, err := d.ProfileByID(id)
		if err != nil {
			t.Fatal(err)
		}
		profiles = append(profiles, p)
	}
	low, high := profiles[0], profiles[1]
	t.Cleanup(func() {
		if previous != nil {
			_ = d.SetActiveProfile(previous.ID)
		}
		for _, p := range profiles {
			_, _ = d.Exec(`DELETE FROM llm_profiles WHERE id=$1`, p.ID)
		}
		for _, p := range profiles {
			_, _ = d.Exec(`DELETE FROM llm_providers WHERE id=$1`, p.ProviderID)
		}
	})

	// A locking read that waits for a provider change still finds the profile.
	mover, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer mover.Rollback()
	if _, err := mover.Exec(`UPDATE llm_profiles SET provider_id=$2 WHERE id=$1`, low.ID, high.ProviderID); err != nil {
		t.Fatal(err)
	}
	type read struct {
		p   *LLMProfile
		err error
	}
	done := make(chan read, 1)
	go func() {
		tx, err := d.Begin()
		if err != nil {
			done <- read{err: err}
			return
		}
		defer tx.Rollback()
		p, err := d.ProfileByIDForShareTx(context.Background(), tx, low.ID)
		done <- read{p, err}
	}()
	waitForLockWaiter(t, d)
	if err := mover.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := <-done; got.err != nil || got.p == nil || got.p.ProviderID != high.ProviderID || got.p.APIKey != "sk-high" {
		t.Fatalf("read across a provider change: %+v %v", got.p, got.err)
	}
	if _, err := d.Exec(`UPDATE llm_profiles SET provider_id=$2 WHERE id=$1`, low.ID, low.ProviderID); err != nil {
		t.Fatal(err)
	}

	// Activation takes its two rows in id order, as a provider save does.
	if err := d.SetActiveProfile(high.ID); err != nil {
		t.Fatal(err)
	}
	holder, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	if _, err := holder.Exec(`SELECT 1 FROM llm_profiles WHERE id=$1 FOR NO KEY UPDATE`, low.ID); err != nil {
		t.Fatal(err)
	}
	activated := make(chan error, 1)
	go func() { activated <- d.SetActiveProfile(low.ID) }()
	waitForLockWaiter(t, d)
	if _, err := holder.Exec(`SELECT 1 FROM llm_profiles WHERE id=$1 FOR NO KEY UPDATE NOWAIT`, high.ID); err != nil {
		t.Fatalf("activation locked the higher id first: %v", err)
	}
	if err := holder.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-activated; err != nil {
		t.Fatal(err)
	}
}

// A save that validated against a provider must wait for an edit in flight and
// then compare with what it committed, not with the row as it was before.
func TestProfileSaveWaitsForProviderEdit(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	name := fmt.Sprintf("save-wait-%d", time.Now().UnixNano())
	id, err := d.SaveProfile(&LLMProfile{Name: name, Format: "openai", BaseURL: "https://wait.example/v1", APIKey: "sk-wait", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.ProfileByID(id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.Exec(`DELETE FROM llm_profiles WHERE id=$1`, id)
		d.Exec(`DELETE FROM llm_providers WHERE id=$1`, p.ProviderID)
	})

	edit, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer edit.Rollback() //nolint:errcheck
	if err := lockProviderWrites(edit); err != nil {
		t.Fatal(err)
	}
	if _, err := edit.Exec(`UPDATE llm_providers SET user_agent='edited' WHERE id=$1`, p.ProviderID); err != nil {
		t.Fatal(err)
	}

	saved := make(chan error, 1)
	go func() {
		_, err := d.SaveProfile(&LLMProfile{ID: id, Name: name, ProviderID: p.ProviderID, Model: "m2", Expected: p.Connection()})
		saved <- err
	}()
	select {
	case err := <-saved:
		t.Fatalf("save did not wait for the provider edit: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := edit.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-saved; !errors.Is(err, ErrLLMProviderChanged) {
		t.Fatalf("want ErrLLMProviderChanged, got %v", err)
	}
}
