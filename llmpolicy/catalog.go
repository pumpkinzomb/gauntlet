package llmpolicy

import (
	"log/slog"
	"strings"
	"sync"
)

// ModelInfo is what a model supports, as far as routing and compaction care.
type ModelInfo struct {
	ContextTokens int
	Tools         bool
	Vision        bool
}

// FallbackModel is assumed for a model the catalog does not list. It equals the
// 200K default agent.Config has always used for an unset context window.
var FallbackModel = ModelInfo{ContextTokens: 200_000, Tools: true, Vision: false}

// catalog is keyed by the lowercase model id without its vendor prefix or
// ":variant" suffix. Values come from the public OpenRouter model list
// (GET https://openrouter.ai/api/v1/models, read 2026-12-25); a different
// endpoint may serve the same model with a smaller window, which the profile's
// own context window setting covers.
var catalog = map[string]ModelInfo{
	"glm-5.3":                  {1_048_576, true, false},
	"glm-5.3-flash":            {1_048_576, true, true},
	"glm-5.4":                  {1_048_576, true, true},
	"deepseek-v4.1-flash":      {1_048_576, true, true},
	"deepseek-v4.1-flash-1017": {1_048_576, true, true},
	"deepseek-v4.1-flash-1214": {1_048_576, true, true},
	"deepseek-v4-pro":          {1_048_576, true, false},
	"gpt-6.2-sol":              {1_050_000, true, true},
}

func modelKey(model string) string {
	key := strings.ToLower(strings.TrimSpace(model))
	key = key[strings.LastIndexByte(key, '/')+1:]
	key, _, _ = strings.Cut(key, ":")
	return key
}

var unlistedLogged sync.Map // model key -> struct{}

// LookupModel returns the catalog entry of model, or FallbackModel and false
// when it is not listed. The first miss of each model is logged.
func LookupModel(model string) (ModelInfo, bool) {
	key := modelKey(model)
	if info, ok := catalog[key]; ok {
		return info, true
	}
	if key != "" {
		if _, seen := unlistedLogged.LoadOrStore(key, struct{}{}); !seen {
			slog.Warn("[llm-catalog] model is not listed, using the fallback; set the context window on its profile",
				"model", model, "context_tokens", FallbackModel.ContextTokens, "tools", FallbackModel.Tools, "vision", FallbackModel.Vision)
		}
	}
	return FallbackModel, false
}
