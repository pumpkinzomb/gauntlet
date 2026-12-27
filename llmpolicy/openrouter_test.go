package llmpolicy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

type orRow struct {
	ID            string              `json:"id"`
	ContextLength int                 `json:"context_length"`
	Architecture  map[string][]string `json:"architecture"`
	Parameters    []string            `json:"supported_parameters"`
}

func orList(t *testing.T, rows ...orRow) []byte {
	t.Helper()
	for i := range openRouterMinModels {
		rows = append(rows, orRow{ID: "filler/model-" + strconv.Itoa(i), ContextLength: 1000})
	}
	data, err := json.Marshal(map[string]any{"data": rows})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func useLive(t *testing.T, data []byte) {
	t.Helper()
	models, err := parseOpenRouter(data)
	if err != nil {
		t.Fatal(err)
	}
	previous := liveCatalog.Swap(&models)
	t.Cleanup(func() { liveCatalog.Store(previous) })
}

func TestOpenRouterSizesCoverEveryProvider(t *testing.T) {
	useLive(t, orList(t,
		orRow{"anthropic/claude-opus-4.8", 1_000_000, map[string][]string{"input_modalities": {"text", "image"}}, []string{"tools"}},
		orRow{ID: "anthropic/claude-haiku-4.5", ContextLength: 200_000},
		orRow{ID: "openai/gpt-5", ContextLength: 400_000},
		orRow{ID: "qwen/qwen3-coder:free", ContextLength: 65_536},
		orRow{ID: "qwen/qwen3-coder", ContextLength: 262_144},
		orRow{ID: "a/shared", ContextLength: 128_000},
		orRow{ID: "b/shared", ContextLength: 64_000},
		orRow{ID: "z-ai/glm-5.3", ContextLength: 777_000},
	))
	for model, want := range map[string]int{
		"claude-opus-4-8":           1_000_000, // Anthropic's own id
		"anthropic/claude-opus-4.8": 1_000_000,
		"claude-haiku-4-5-20251001": 200_000,
		"gpt-5-2025-08-07":          400_000,
		"qwen/qwen3-coder":          262_144,
		"qwen/qwen3-coder:free":     65_536, // a variant keeps its own size
		"qwen/qwen3-coder:unlisted": 262_144,
		"shared":                    64_000,
		"a/shared":                  128_000,
		"glm-5.3":                   777_000, // OpenRouter wins over the embedded row
	} {
		info, source := ResolveModel(model)
		if source != SourceOpenRouter || info.ContextTokens != want {
			t.Errorf("%q = %d from %s, want %d from openrouter", model, info.ContextTokens, source, want)
		}
	}
	if info, _ := ResolveModel("claude-opus-4-8"); !info.Tools || !info.Vision || !info.CapabilitiesKnown {
		t.Errorf("capabilities not read: %+v", info)
	}
	if _, source := ResolveModel("deepseek-flash"); source != SourceCatalog {
		t.Errorf("a model OpenRouter does not list came from %s", source)
	}
	for _, model := range []string{"my-local-model", "", " "} {
		if info, source := ResolveModel(model); source != SourceAssumed || info != FallbackModel {
			t.Errorf("%q = %+v from %s", model, info, source)
		}
	}
}

func TestFetchOpenRouterRejectsUnusableAnswers(t *testing.T) {
	status, body := http.StatusOK, orList(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the public list was requested with a credential")
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	fetch := func() error {
		_, err := fetchOpenRouter(context.Background(), srv.Client(), srv.URL)
		return err
	}
	if err := fetch(); err != nil {
		t.Fatalf("good list rejected: %v", err)
	}
	status = http.StatusBadGateway
	if fetch() == nil {
		t.Error("an error status was accepted")
	}
	status = http.StatusOK
	for _, bad := range []string{`{`, `{"data":[]}`, `{"data":[{"id":"a/b","context_length":1000}]}`} {
		body = []byte(bad)
		if fetch() == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
