// Package modelcatalog embeds the model catalog shared by the Go engine
// (llmpolicy) and the web UI (the LLM page imports the same JSON). It lives
// under web/ because the frontend is built from that directory alone, and
// go:embed cannot read outside its own package.
//
// At run time the backend prefers OpenRouter's live model list and uses this
// catalog for what that list lacks (llmpolicy.ResolveModel), so a new model
// needs a row here only to be offered as a preset.
//
// Each row has:
//
//   - id and contextTokens, always. Where a provider publishes a rounded size
//     such as "1M", contextTokens is that rounded value.
//   - tools and vision together, or neither when they were not checked.
//   - name and format for a model the UI offers as a preset, optionally with
//     maxOutput, suggestedBaseUrl and deprecated. A row without a name is only
//     used for lookups.
//
// Sizes with tools and vision come from the public OpenRouter model list (GET
// https://openrouter.ai/api/v1/models, read 2026-12-25). A different endpoint
// may serve the same model with a smaller window, which the profile's own
// context window setting covers. suggestedBaseUrl is left out when the
// provider's own API does not list the id: DeepSeek serves V4.1 Flash as
// deepseek-flash, and deepseek-v4.1-flash is the id gateways use.
package modelcatalog

import _ "embed"

//go:embed catalog.json
var JSON []byte
