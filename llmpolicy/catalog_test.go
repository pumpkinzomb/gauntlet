package llmpolicy

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestLookupModel(t *testing.T) {
	for model, want := range map[string]ModelInfo{
		"z-ai/glm-5.3":                        {1_048_576, true, false, true},
		"GLM-5.3:free":                        {1_048_576, true, false, true},
		"deepseek/deepseek-v4.1-flash-1214":   {1_048_576, true, true, true},
		"openrouter/deepseek/deepseek-v4-pro": {1_048_576, true, false, true},
		"z-ai/glm-5.3-flash":                  {1_048_576, true, true, true},
		"deepseek-v4.1-flash":                 {1_048_576, true, true, true},
		"deepseek-flash":                      {1_048_576, true, true, true},
		// UI presets whose tools and vision nobody recorded.
		"gpt-5.3-codex": {400_000, true, false, false},
		"MiniMax-M4":    {1_000_000, true, false, false},
	} {
		if got, ok := LookupModel(model); !ok || got != want {
			t.Errorf("LookupModel(%q) = %+v, %v", model, got, ok)
		}
	}
	for key, info := range catalog {
		if key != modelKey(key) || info.ContextTokens <= 0 {
			t.Errorf("catalog entry %q = %+v is unreachable or has no window", key, info)
		}
	}
}

func TestLookupUnlistedModelFallsBackLoudlyOnce(t *testing.T) {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(previous)
	for range 2 {
		if got, ok := LookupModel("vendor/never-heard-of-it"); ok || got != FallbackModel || got.ContextTokens <= 0 {
			t.Fatalf("got %+v, %v", got, ok)
		}
	}
	if !strings.Contains(buf.String(), "context window unknown") || !strings.Contains(buf.String(), "assumed_context_tokens=200000") {
		t.Errorf("the log does not say the window is assumed: %s", buf.String())
	}
	if n := strings.Count(buf.String(), "never-heard-of-it"); n != 1 {
		t.Fatalf("logged %d times, want once: %s", n, buf.String())
	}
}

func TestParseCatalogRejectsBadRows(t *testing.T) {
	for name, data := range map[string]string{
		"not json":       `{`,
		"no id":          `[{"contextTokens":1000}]`,
		"no window":      `[{"id":"a"}]`,
		"same key twice": `[{"id":"a","contextTokens":1000},{"id":"vendor/A:free","contextTokens":2000}]`,
		"tools only":     `[{"id":"a","contextTokens":1000,"tools":true}]`,
	} {
		if got, err := parseCatalog([]byte(data)); err == nil {
			t.Errorf("%s: accepted as %+v", name, got)
		}
	}
}
