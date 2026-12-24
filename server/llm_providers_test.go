package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

func TestLLMProviderAPI(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	s.modelLookupIP = publicLookup
	suffix := fmt.Sprint(time.Now().UnixNano())
	t.Cleanup(func() {
		pg.Exec(`DELETE FROM llm_profiles WHERE name LIKE '%' || $1`, suffix)
		pg.Exec(`DELETE FROM llm_providers pr WHERE NOT EXISTS (SELECT 1 FROM llm_profiles p WHERE p.provider_id=pr.id)`)
	})
	const key = "sk-provider-api-4321"
	call := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		resp := request(method, path, string(raw))
		if resp.Code != want {
			t.Fatalf("%s %s: want HTTP %d, got %d %s", method, path, want, resp.Code, resp.Body.String())
		}
		if strings.Contains(resp.Body.String(), key) || strings.Contains(resp.Body.String(), "sk-rotated") {
			t.Fatalf("%s %s returned an API key", method, path)
		}
		var out map[string]any
		_ = json.Unmarshal(resp.Body.Bytes(), &out)
		return out
	}
	profile := func(name string) LLMProfileDTO {
		t.Helper()
		var list struct{ Profiles []LLMProfileDTO }
		resp := request("GET", "/api/llm/profiles", "")
		if err := json.Unmarshal(resp.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		for _, p := range list.Profiles {
			if p.Name == name+suffix {
				return p
			}
		}
		t.Fatalf("profile %s not listed", name)
		return LLMProfileDTO{}
	}

	create := map[string]any{"name": "Router " + suffix, "format": "openai", "base_url": "https://router.example/v1", "api_key": key}
	id := int64(call("POST", "/api/llm/providers", create, 200)["id"].(float64))
	path := fmt.Sprintf("/api/llm/providers/%d", id)
	call("POST", "/api/llm/providers", create, 409)
	call("POST", "/api/llm/providers", map[string]any{"name": "x" + suffix, "format": "nope"}, 400)
	call("POST", "/api/llm/providers", map[string]any{"name": "x" + suffix, "format": "openai", "proxy": "__masked__"}, 400)
	call("POST", "/api/llm/providers", map[string]any{"name": "x" + suffix, "format": "openai", "custom_headers": "X-A: b"}, 400)
	call("POST", "/api/llm/providers", map[string]any{"name": "x" + suffix, "format": "openai", "base_url": "http://169.254.169.254/v1"}, 400)
	call("POST", "/api/llm/providers", map[string]any{"name": "x" + suffix, "format": "bedrock-gateway", "base_url": "https://gateway.example.com/bedrock"}, 400)
	got := call("GET", path, nil, 200)
	if got["api_key_hint"] != "…4321" || got["base_url"] != "https://router.example/v1" || got["profile_count"] != float64(0) {
		t.Fatalf("provider = %v", got)
	}
	call("GET", "/api/llm/providers", nil, 200)
	call("GET", "/api/llm/providers/999999999", nil, 404)

	// Two models on one provider; neither request carries a key.
	for _, name := range []string{"first-", "second-"} {
		call("POST", "/api/llm/profiles", map[string]any{"name": name + suffix, "provider_id": id, "model": name + "model"}, 200)
	}
	if p := profile("first-"); p.ProviderID != fmt.Sprint(id) || p.Format != "openai" || p.BaseURL != "https://router.example/v1" || p.APIKeyHint != "…4321" {
		t.Fatalf("linked profile = %+v", p)
	}
	firstID := profile("first-").ID
	call("POST", "/api/llm/profiles", map[string]any{"name": "bad-" + suffix, "provider_id": id, "model": "m", "api_key": "sk-rotated"}, 400)
	call("POST", "/api/llm/profiles", map[string]any{"name": "bad-" + suffix, "provider_id": id, "model": "m", "base_url": "https://elsewhere.example/v1"}, 400)
	call("POST", "/api/llm/profiles", map[string]any{"name": "bad-" + suffix, "provider_id": 999999999, "model": "m"}, 400)
	call("POST", "/api/llm/profiles", map[string]any{"name": "bad-" + suffix, "model": "m"}, 400)
	// A model-only update keeps the provider.
	call("POST", "/api/llm/profiles", map[string]any{"id": json.Number(firstID), "name": "first-" + suffix, "model": "renamed"}, 200)
	if p := profile("first-"); p.ProviderID != fmt.Sprint(id) || p.Model != "renamed" {
		t.Fatalf("model-only update = %+v", p)
	}

	// The older inline shape still works and reuses an identical provider.
	call("POST", "/api/llm/profiles", map[string]any{"name": "inline-" + suffix, "format": "openai", "base_url": "https://router.example/v1", "api_key": key, "model": "m"}, 200)
	if p := profile("inline-"); p.ProviderID != fmt.Sprint(id) {
		t.Fatalf("inline save made provider %s, want %d", p.ProviderID, id)
	}

	// Edits: omitted fields are kept, and the key only follows its own route.
	call("POST", path, map[string]any{"name": "Renamed " + suffix}, 200)
	call("POST", path, map[string]any{"base_url": "https://moved.example/v1"}, 400)
	if p := profile("first-"); p.BaseURL != "https://router.example/v1" {
		t.Fatalf("a refused edit changed the endpoint: %s", p.BaseURL)
	}
	call("POST", path, map[string]any{"base_url": "https://moved.example/v1", "api_key": "sk-rotated-8765"}, 200)
	for _, name := range []string{"first-", "second-", "inline-"} {
		if p := profile(name); p.BaseURL != "https://moved.example/v1" || p.APIKeyHint != "…8765" {
			t.Fatalf("%s did not follow its provider: %+v", name, p)
		}
	}

	if msg, _ := call("DELETE", path, nil, 409)["error"].(string); !strings.Contains(msg, "first-"+suffix) {
		t.Fatalf("in-use error does not name the profiles: %q", msg)
	}
	for _, name := range []string{"first-", "second-", "inline-"} {
		call("DELETE", "/api/llm/profiles/"+profile(name).ID, nil, 200)
	}
	call("DELETE", path, nil, 200)
	call("DELETE", path, nil, 404)
}

// A draft that names a provider is tested with that provider's stored key.
func TestLLMTestUsesNamedProvider(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	s.allowLoopbackModels = true // the fake endpoint listens on loopback (test-only guard seam)
	var gotKey atomic.Value
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey.Store(r.Header.Get("x-api-key"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"m","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	t.Cleanup(fake.Close)
	name := fmt.Sprintf("test-provider-%d", time.Now().UnixNano())
	resp := request("POST", "/api/llm/providers", fmt.Sprintf(`{"name":%q,"format":"anthropic","base_url":%q,"api_key":"sk-named-provider"}`, name, fake.URL))
	var created struct{ ID int64 }
	if err := json.Unmarshal(resp.Body.Bytes(), &created); err != nil || created.ID == 0 {
		t.Fatalf("create provider: %d %s", resp.Code, resp.Body.String())
	}
	t.Cleanup(func() { pg.Exec(`DELETE FROM llm_providers WHERE id=$1`, created.ID) })

	resp = request("POST", "/api/llm/test", fmt.Sprintf(`{"provider_id":%d,"model":"claude-x","streaming":false}`, created.ID))
	if k, _ := gotKey.Load().(string); k != "sk-named-provider" {
		t.Fatalf("test sent key %q: %s", k, resp.Body.String())
	}
	// A different endpoint never receives the stored key.
	gotKey.Store("")
	resp = request("POST", "/api/llm/test", fmt.Sprintf(`{"provider_id":%d,"model":"claude-x","base_url":"https://elsewhere.example"}`, created.ID))
	if k, _ := gotKey.Load().(string); k != "" || !strings.Contains(resp.Body.String(), `"ok":false`) {
		t.Fatalf("stored key left its route: %q %s", k, resp.Body.String())
	}
}

// A saved provider is tested with its own key: an Ollama gateway's key is sent,
// and a keyless provider never borrows the active configuration's.
func TestLLMTestNamedProviderKeyOnly(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	s.allowLoopbackModels = true
	var gotAuth atomic.Value
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization") + r.Header.Get("x-api-key"))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(fake.Close)
	create := func(format, key string) int64 {
		t.Helper()
		name := fmt.Sprintf("test-%s-%d", format, time.Now().UnixNano())
		resp := request("POST", "/api/llm/providers", fmt.Sprintf(`{"name":%q,"format":%q,"base_url":%q,"api_key":%q}`, name, format, fake.URL, key))
		var created struct{ ID int64 }
		if err := json.Unmarshal(resp.Body.Bytes(), &created); err != nil || created.ID == 0 {
			t.Fatalf("create provider: %d %s", resp.Code, resp.Body.String())
		}
		t.Cleanup(func() { pg.Exec(`DELETE FROM llm_providers WHERE id=$1`, created.ID) })
		return created.ID
	}

	id := create("ollama", "ollama-gateway-key")
	request("POST", "/api/llm/test", fmt.Sprintf(`{"provider_id":%d,"provider":"ollama","model":"llama","streaming":false}`, id))
	if got, _ := gotAuth.Load().(string); !strings.Contains(got, "ollama-gateway-key") {
		t.Fatalf("ollama provider key not sent: %q", got)
	}

	id = create("anthropic", "")
	s.cfgMu.Lock()
	s.llmCfg = agent.ConfigFrom("anthropic", "m", fake.URL, "sk-global-config", "")
	s.cfgMu.Unlock()
	gotAuth.Store("")
	resp := request("POST", "/api/llm/test", fmt.Sprintf(`{"provider_id":%d,"provider":"anthropic","model":"claude-x"}`, id))
	if got, _ := gotAuth.Load().(string); got != "" || !strings.Contains(resp.Body.String(), "no API key provided") {
		t.Fatalf("keyless provider borrowed a key: %q %s", got, resp.Body.String())
	}
}

// An equivalent spelling of the endpoint keeps the stored key on the older
// inline save; another route asks for the key again.
func TestLLMInlineSaveKeyFollowsRoute(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	s.modelLookupIP = publicLookup
	name := fmt.Sprintf("t-route-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		pg.Exec(`DELETE FROM llm_profiles WHERE name=$1`, name)
		pg.Exec(`DELETE FROM llm_providers pr WHERE NOT EXISTS (SELECT 1 FROM llm_profiles p WHERE p.provider_id=pr.id)`)
	})
	id, err := pg.SaveProfile(&db.LLMProfile{Name: name, Format: "openai", Model: "m", APIKey: "sk-route", BaseURL: "https://route.example/v1"})
	if err != nil {
		t.Fatal(err)
	}
	save := func(baseURL string, want int) {
		t.Helper()
		resp := request("POST", "/api/llm/profiles", fmt.Sprintf(`{"id":%d,"name":%q,"format":"openai","model":"m","base_url":%q}`, id, name, baseURL))
		if resp.Code != want {
			t.Fatalf("save %s: want HTTP %d, got %d %s", baseURL, want, resp.Code, resp.Body.String())
		}
		p, err := pg.ProfileByID(id)
		if err != nil || p.APIKey != "sk-route" || p.BaseURL != "https://route.example/v1" {
			t.Fatalf("after %s: %v %v", baseURL, p, err)
		}
	}
	save("https://route.example/v1/", 200)
	save("https://route.example/v1/chat/completions", 200)
	save("https://elsewhere.example/v1", 400)
}
