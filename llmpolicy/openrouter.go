package llmpolicy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// openRouterModelsURL is OpenRouter's public model list. It needs no API key,
// and the request carries nothing about this installation.
const openRouterModelsURL = "https://openrouter.ai/api/v1/models"

const (
	openRouterRefresh  = 24 * time.Hour
	openRouterRetryMin = time.Minute
	openRouterRetryMax = time.Hour
	openRouterMaxBody  = 16 << 20
	// A shorter list is an error page or a filtered mirror, not the catalog.
	openRouterMinModels = 50
)

// liveCatalog is the OpenRouter list in memory; nil until the first fetch.
// Vendors such as Anthropic and OpenAI do not report window sizes on their own
// /v1/models, and OpenRouter lists their models too, so it is the size source
// for every provider. The embedded catalog covers what it does not list, and
// the time before the first successful fetch.
var liveCatalog atomic.Pointer[map[string]ModelInfo]

// parseOpenRouter indexes the list by full id (so ":free" keeps its own size)
// and by modelKey. When rows share a key, the plain id wins over ":variant"
// rows, and among equals the smaller window does: overestimating a window
// makes requests fail, underestimating only compacts earlier.
func parseOpenRouter(data []byte) (map[string]ModelInfo, error) {
	var body struct {
		Data []struct {
			ID            string `json:"id"`
			ContextLength int    `json:"context_length"`
			Architecture  struct {
				Input []string `json:"input_modalities"`
			} `json:"architecture"`
			Parameters []string `json:"supported_parameters"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, err
	}
	models := make(map[string]ModelInfo, 2*len(body.Data))
	plain := make(map[string]bool, len(body.Data))
	listed := 0
	for _, row := range body.Data {
		key := modelKey(row.ID)
		if key == "" || row.ContextLength <= 0 {
			continue
		}
		listed++
		info := ModelInfo{
			ContextTokens:     row.ContextLength,
			Tools:             slices.Contains(row.Parameters, "tools"),
			Vision:            slices.Contains(row.Architecture.Input, "image"),
			CapabilitiesKnown: true,
		}
		isPlain := !strings.Contains(row.ID, ":")
		if old, ok := models[key]; !ok || (isPlain && !plain[key]) ||
			(isPlain == plain[key] && info.ContextTokens < old.ContextTokens) {
			models[key], plain[key] = info, isPlain
		}
		if id := fullKey(row.ID); id != key {
			models[id] = info
		}
	}
	if listed < openRouterMinModels {
		return nil, fmt.Errorf("only %d usable models listed", listed)
	}
	return models, nil
}

func fetchOpenRouter(ctx context.Context, client *http.Client, url string) (map[string]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, openRouterMaxBody))
	if err != nil {
		return nil, err
	}
	return parseOpenRouter(data)
}

// RefreshModelCatalog keeps the OpenRouter list current until ctx ends: once at
// start, then daily, retrying with backoff on failure. A failed refresh keeps
// the last good list.
func RefreshModelCatalog(ctx context.Context) {
	client := &http.Client{Timeout: 30 * time.Second}
	retry := openRouterRetryMin
	for {
		wait := openRouterRefresh
		models, err := fetchOpenRouter(ctx, client, openRouterModelsURL)
		switch {
		case err == nil:
			liveCatalog.Store(&models)
			retry = openRouterRetryMin
			slog.Info("[llm-catalog] model sizes loaded from OpenRouter", "entries", len(models))
		case ctx.Err() != nil:
			return
		default:
			wait = retry
			retry = min(2*retry, openRouterRetryMax)
			slog.Warn("[llm-catalog] could not load model sizes from OpenRouter; keeping the previous list", "err", err, "retry_in", wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
