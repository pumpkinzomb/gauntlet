import { protocolLabel, providerBrand } from "./llm-provider-brand.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("the badge names the vendor, not the wire format", () => {
  for (const [format, base_url, want] of [
    ["openai", "https://openrouter.ai/api/v1", "OpenRouter"],
    ["anthropic", "https://openrouter.ai/api", "OpenRouter"],
    ["openai", "https://opencode.ai/zen/v1", "OpenCode"],
    ["openai", "https://api.z.ai/api/paas/v4", "Z.ai"],
    ["anthropic", "https://api.anthropic.com", "Anthropic"],
    ["anthropic", "", "Anthropic"],
    ["openai", undefined, "OpenAI"],
    ["openai-responses", "https://api.openai.com/v1", "OpenAI"],
    ["openai", "https://llm.example.test/v1", "llm.example.test"],
    // A look-alike host must not borrow a vendor's name.
    ["openai", "https://openrouter.ai.example.test/v1", "openrouter.ai.example.test"],
    ["openai", "https://notopenrouter.ai/v1", "notopenrouter.ai"],
    ["openai", "not a url", "OpenAI Chat"],
    ["ollama", "http://127.0.0.1:11434/v1", "Ollama"],
    ["bedrock-gateway", "https://gw.example.test", "Bedrock"],
  ]) {
    assert.equal(providerBrand({ format, base_url }), want, `${format} ${base_url}`);
  }
  assert.equal(protocolLabel("openai"), "OpenAI Chat");
});
