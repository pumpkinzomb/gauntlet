package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

// A profile save validates against the provider it read, then resolves the
// endpoint's address, then writes. Each case makes another request change the
// connection during that lookup: the save must be refused and leave the other
// request's result in place.
func TestLLMProfileSaveRefusesConcurrentProviderChange(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	var during func()
	s.modelLookupIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if f := during; f != nil {
			during = nil
			f()
		}
		return publicLookup(ctx, host)
	}
	suffix := fmt.Sprint(time.Now().UnixNano())
	oldURL := "https://old-" + suffix + ".example/v1"
	newURL := "https://new-" + suffix + ".example/v1"
	t.Cleanup(func() {
		pg.Exec(`DELETE FROM llm_profiles WHERE name LIKE '%' || $1`, suffix)
		pg.Exec(`DELETE FROM llm_providers pr WHERE NOT EXISTS (SELECT 1 FROM llm_profiles p WHERE p.provider_id=pr.id)`)
	})

	// send posts body and, when edit is set, runs it between check and write.
	send := func(t *testing.T, path string, body map[string]any, edit func(), want int) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		during = edit
		resp := request("POST", path, string(raw))
		if edit != nil && during != nil {
			during = nil
			t.Fatalf("%s never looked the endpoint up: %d %s", path, resp.Code, resp.Body.String())
		}
		if resp.Code != want {
			t.Fatalf("%s %s: want HTTP %d, got %d %s", path, raw, want, resp.Code, resp.Body.String())
		}
	}
	profile := func(t *testing.T, id int64) *db.LLMProfile {
		t.Helper()
		p, err := pg.ProfileByID(id)
		if err != nil || p == nil {
			t.Fatalf("profile %d: %v %v", id, p, err)
		}
		return p
	}
	create := func(t *testing.T, name, format, extraBody string) *db.LLMProfile {
		t.Helper()
		id, err := pg.SaveProfile(&db.LLMProfile{Name: name + "-" + suffix, Format: format, BaseURL: oldURL,
			APIKey: "sk-old-" + name + suffix, ExtraBody: extraBody, Model: "model-before"})
		if err != nil {
			t.Fatal(err)
		}
		return profile(t, id)
	}
	providers := func(t *testing.T) (n int) {
		t.Helper()
		if err := pg.QueryRow(`SELECT count(*) FROM llm_providers`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	editProvider := func(t *testing.T, id int64, change map[string]any) func() {
		return func() {
			t.Helper()
			send(t, fmt.Sprintf("/api/llm/providers/%d", id), change, nil, http.StatusOK)
		}
	}
	// unchanged checks the refused save wrote nothing over the other request.
	unchanged := func(t *testing.T, id int64, after *db.LLMProfile, count int) {
		t.Helper()
		got := profile(t, id)
		if got.ProviderID != after.ProviderID || got.BaseURL != after.BaseURL || got.Format != after.Format ||
			got.APIKey != after.APIKey || got.ExtraBody != after.ExtraBody || got.Model != after.Model {
			t.Fatalf("refused save changed the profile:\n got provider=%d %s %s key=%q extra=%s model=%s\nwant provider=%d %s %s key=%q extra=%s model=%s",
				got.ProviderID, got.Format, got.BaseURL, got.APIKey, got.ExtraBody, got.Model,
				after.ProviderID, after.Format, after.BaseURL, after.APIKey, after.ExtraBody, after.Model)
		}
		if n := providers(t); n != count {
			t.Fatalf("refused save changed the provider count: %d, want %d", n, count)
		}
	}
	inline := func(p *db.LLMProfile) map[string]any {
		return map[string]any{"id": p.ID, "name": p.Name, "format": p.Format, "base_url": p.BaseURL, "model": "model-after"}
	}
	// expect is the profile as the concurrent provider edit alone leaves it.
	expect := func(p *db.LLMProfile, baseURL, key string) *db.LLMProfile {
		after := *p
		after.BaseURL, after.APIKey = baseURL, key
		return &after
	}

	t.Run("inline save across a key rotation and endpoint move", func(t *testing.T) {
		p := create(t, "moved", "openai", "")
		count := providers(t)
		send(t, "/api/llm/profiles", inline(p),
			editProvider(t, p.ProviderID, map[string]any{"base_url": newURL, "api_key": "sk-rotated"}), http.StatusConflict)
		unchanged(t, p.ID, expect(p, newURL, "sk-rotated"), count)
		// Sent again it is judged against the new route, and needs the key.
		send(t, "/api/llm/profiles", inline(p), nil, http.StatusBadRequest)
	})

	t.Run("inline save on a shared provider", func(t *testing.T) {
		p := create(t, "shared", "openai", "")
		send(t, "/api/llm/profiles", map[string]any{"name": "sibling-" + suffix, "provider_id": p.ProviderID, "model": "m"}, nil, http.StatusOK)
		count := providers(t)
		send(t, "/api/llm/profiles", inline(p),
			editProvider(t, p.ProviderID, map[string]any{"base_url": newURL, "api_key": "sk-rotated"}), http.StatusConflict)
		unchanged(t, p.ID, expect(p, newURL, "sk-rotated"), count)
	})

	t.Run("inline save across a key rotation", func(t *testing.T) {
		p := create(t, "rotated", "openai", "")
		count := providers(t)
		send(t, "/api/llm/profiles", inline(p),
			editProvider(t, p.ProviderID, map[string]any{"api_key": "sk-rotated"}), http.StatusConflict)
		unchanged(t, p.ID, expect(p, oldURL, "sk-rotated"), count)
		send(t, "/api/llm/profiles", inline(p), nil, http.StatusOK)
		if got := profile(t, p.ID); got.APIKey != "sk-rotated" || got.Model != "model-after" {
			t.Fatalf("retry: key=%q model=%s", got.APIKey, got.Model)
		}
	})

	for name, change := range map[string]map[string]any{
		"format change": {"format": "openai", "api_key": "sk-rotated"},
		"endpoint move": {"base_url": newURL, "api_key": "sk-rotated"},
	} {
		t.Run("provider_id save across a "+name, func(t *testing.T) {
			p := create(t, "extra "+name, "openai-responses", `{"service_tier":"flex"}`)
			count := providers(t)
			body := map[string]any{"id": p.ID, "name": p.Name, "provider_id": p.ProviderID, "model": "model-after", "extra_body": p.ExtraBody}
			send(t, "/api/llm/profiles", body, editProvider(t, p.ProviderID, change), http.StatusConflict)
			// The edit cleared the extra arguments; the save must not bring them back.
			after := expect(p, oldURL, "sk-rotated")
			after.ExtraBody = "{}"
			if v, ok := change["format"]; ok {
				after.Format = v.(string)
			} else {
				after.BaseURL = newURL
			}
			unchanged(t, p.ID, after, count)
		})
	}

	t.Run("new profile with provider_id", func(t *testing.T) {
		p := create(t, "attach", "openai-responses", "")
		name := "attached-" + suffix
		send(t, "/api/llm/profiles", map[string]any{"name": name, "provider_id": p.ProviderID, "model": "m", "extra_body": `{"service_tier":"flex"}`},
			editProvider(t, p.ProviderID, map[string]any{"format": "openai", "api_key": "sk-rotated"}), http.StatusConflict)
		var n int
		if err := pg.QueryRow(`SELECT count(*) FROM llm_profiles WHERE name=$1`, name).Scan(&n); err != nil || n != 0 {
			t.Fatalf("unrunnable profile stored: %d %v", n, err)
		}
	})

	t.Run("model-only save across a move to another provider", func(t *testing.T) {
		p := create(t, "repointed", "openai", "")
		other := create(t, "target", "anthropic", "")
		count := providers(t)
		send(t, "/api/llm/profiles", map[string]any{"id": p.ID, "name": p.Name, "model": "model-after"}, func() {
			send(t, "/api/llm/profiles", map[string]any{"id": p.ID, "name": p.Name, "provider_id": other.ProviderID, "model": p.Model}, nil, http.StatusOK)
		}, http.StatusConflict)
		after := *other
		after.Model = p.Model
		unchanged(t, p.ID, &after, count)
	})

	t.Run("legacy POST /api/llm", func(t *testing.T) {
		const name = "default"
		var id int64
		if err := pg.QueryRow(`SELECT COALESCE((SELECT id FROM llm_profiles WHERE name=$1),0)`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		created := id == 0
		id, err := pg.SaveProfile(&db.LLMProfile{ID: id, Name: name, Format: "openai", BaseURL: oldURL, APIKey: "sk-old-default", Model: "model-before"})
		if err != nil {
			t.Fatal(err)
		}
		if created {
			t.Cleanup(func() { pg.Exec(`DELETE FROM llm_profiles WHERE id=$1`, id) })
		}
		p := profile(t, id)
		// The key left out of the request is borrowed from the running configuration.
		s.cfgMu.Lock()
		s.llmCfg = agent.ConfigFrom("openai", "model-before", oldURL, "sk-old-default", "")
		s.cfgMu.Unlock()
		count := providers(t)
		send(t, "/api/llm", map[string]any{"provider": "openai", "model": "model-after", "base_url": oldURL},
			editProvider(t, p.ProviderID, map[string]any{"api_key": "sk-rotated"}), http.StatusConflict)
		unchanged(t, id, expect(p, oldURL, "sk-rotated"), count)
	})

	// The running configuration is reloaded after a provider edit commits, and
	// stays behind if that reload fails. The legacy endpoint must not write what
	// it holds back over the edit.
	t.Run("legacy POST /api/llm behind a provider edit", func(t *testing.T) {
		var previous int64
		if err := pg.QueryRow(`SELECT COALESCE((SELECT id FROM llm_profiles WHERE is_default),0)`).Scan(&previous); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if previous != 0 {
				pg.SetActiveProfile(previous)
			}
		})
		var id int64
		if err := pg.QueryRow(`SELECT COALESCE((SELECT id FROM llm_profiles WHERE name='default'),0)`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		created := id == 0
		// reset puts "default" back on its own route with its own key.
		reset := func(baseURL, key string) *db.LLMProfile {
			t.Helper()
			saved, err := pg.SaveProfile(&db.LLMProfile{ID: id, Name: "default", Format: "openai", BaseURL: baseURL, APIKey: key, Model: "model-before"})
			if err != nil {
				t.Fatal(err)
			}
			id = saved
			return profile(t, id)
		}
		p := reset(oldURL, "sk-rotated-default")
		if created {
			t.Cleanup(func() { pg.Exec(`DELETE FROM llm_profiles WHERE id=$1`, id) })
		}
		running := func(baseURL, key string) {
			s.cfgMu.Lock()
			s.llmCfg = agent.ConfigFrom("openai", "model-before", baseURL, key, "")
			s.cfgMu.Unlock()
		}
		post := func(baseURL string) map[string]any {
			return map[string]any{"provider": "openai", "model": "model-after", "base_url": baseURL}
		}

		running(oldURL, "sk-stale")
		send(t, "/api/llm", post(oldURL), nil, http.StatusOK)
		if got := profile(t, id); got.APIKey != "sk-rotated-default" || got.ProviderID != p.ProviderID {
			t.Fatalf("stale key written back: provider=%d key=%q", got.ProviderID, got.APIKey)
		}

		// The endpoint moved: the old route has no key to borrow any more.
		p = reset(newURL, "sk-moved-default")
		running(oldURL, "sk-stale")
		count := providers(t)
		send(t, "/api/llm", post(oldURL), nil, http.StatusBadRequest)
		unchanged(t, id, p, count)

		// Another profile active on the same route does not lend "default" its key.
		other := create(t, "active", "openai", "")
		if err := pg.SetActiveProfile(other.ID); err != nil {
			t.Fatal(err)
		}
		p = reset(oldURL, "sk-own-default")
		running(oldURL, other.APIKey)
		send(t, "/api/llm", post(oldURL), nil, http.StatusOK)
		if got := profile(t, id); got.APIKey != "sk-own-default" || got.ProviderID != p.ProviderID {
			t.Fatalf("active profile's key written to default: provider=%d key=%q", got.ProviderID, got.APIKey)
		}

		// With "default" on another route, the active profile's key is the one to use.
		reset(newURL, "sk-moved-default")
		if err := pg.SetActiveProfile(other.ID); err != nil {
			t.Fatal(err)
		}
		running(oldURL, "sk-stale")
		send(t, "/api/llm", post(oldURL), nil, http.StatusOK)
		if got := profile(t, id); got.APIKey != other.APIKey || got.BaseURL != oldURL {
			t.Fatalf("active profile's connection not borrowed: %s key=%q", got.BaseURL, got.APIKey)
		}
	})
}
