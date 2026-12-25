package llmpolicy

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestLookupModel(t *testing.T) {
	for model, want := range map[string]ModelInfo{
		"z-ai/glm-5.3":                        {1_048_576, true, false},
		"GLM-5.3:free":                        {1_048_576, true, false},
		"deepseek/deepseek-v4.1-flash-1214":   {1_048_576, true, true},
		"openrouter/deepseek/deepseek-v4-pro": {1_048_576, true, false},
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
	if n := strings.Count(buf.String(), "never-heard-of-it"); n != 1 {
		t.Fatalf("logged %d times, want once: %s", n, buf.String())
	}
}
