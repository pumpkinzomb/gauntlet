package llmpolicy

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	modelcatalog "github.com/Autumn-27/artex/web/src/lib/model-catalog"
)

// ModelInfo is what a model supports, as far as routing and compaction care.
type ModelInfo struct {
	ContextTokens int
	// Tools and Vision hold the FallbackModel values unless CapabilitiesKnown.
	Tools             bool
	Vision            bool
	CapabilitiesKnown bool
}

// FallbackModel is assumed for a model the catalog does not list. It equals the
// 200K default agent.Config has always used for an unset context window. It is
// a guess that keeps such profiles running, not a statement about the model:
// LookupModel returns false with it.
var FallbackModel = ModelInfo{ContextTokens: 200_000, Tools: true, Vision: false}

// catalog is keyed by modelKey. The rows are shared with the web UI.
var catalog = mustParseCatalog(modelcatalog.JSON)

func mustParseCatalog(data []byte) map[string]ModelInfo {
	models, err := parseCatalog(data)
	if err != nil {
		panic("llmpolicy: embedded model catalog: " + err.Error())
	}
	return models
}

// parseCatalog reads the fields the engine uses; the others are for the UI.
func parseCatalog(data []byte) (map[string]ModelInfo, error) {
	var rows []struct {
		ID            string `json:"id"`
		ContextTokens int    `json:"contextTokens"`
		Tools         *bool  `json:"tools"`
		Vision        *bool  `json:"vision"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	models := make(map[string]ModelInfo, len(rows))
	for _, row := range rows {
		key := modelKey(row.ID)
		switch _, dup := models[key]; {
		case key == "" || dup:
			return nil, fmt.Errorf("empty or duplicate id %q", row.ID)
		case row.ContextTokens <= 0:
			return nil, fmt.Errorf("%s has no context window", row.ID)
		case (row.Tools == nil) != (row.Vision == nil):
			return nil, fmt.Errorf("%s must set both tools and vision or neither", row.ID)
		}
		info := FallbackModel
		info.ContextTokens = row.ContextTokens
		if row.Tools != nil {
			info.Tools, info.Vision, info.CapabilitiesKnown = *row.Tools, *row.Vision, true
		}
		models[key] = info
	}
	return models, nil
}

// modelKey is the lowercase model id without its vendor prefix or ":variant"
// suffix. The web UI normalizes ids the same way.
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
			slog.Warn("[llm-catalog] context window unknown: model is not in the catalog, assuming the default; set the context window on its profile",
				"model", model, "assumed_context_tokens", FallbackModel.ContextTokens)
		}
	}
	return FallbackModel, false
}
