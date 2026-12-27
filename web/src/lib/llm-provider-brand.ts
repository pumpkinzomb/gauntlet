// Who serves a model connection. `format` is only the wire protocol: OpenRouter,
// OpenCode and Z.ai all speak "openai", so the UI names the vendor from the host
// of the base URL instead.

import { PUBLIC_OPENAI_HOST } from "@/lib/openai-compatible";

export type LLMConnection = { format: string; base_url?: string | null };

// Matched against the host itself and its subdomains.
const BRANDS: readonly (readonly [domain: string, label: string])[] = [
  ["openrouter.ai", "OpenRouter"],
  ["opencode.ai", "OpenCode"],
  ["anthropic.com", "Anthropic"],
  ["openai.com", "OpenAI"],
  ["openai.azure.com", "Azure OpenAI"],
  ["z.ai", "Z.ai"],
  ["bigmodel.cn", "Z.ai"],
  ["deepseek.com", "DeepSeek"],
  ["moonshot.ai", "Moonshot"],
  ["moonshot.cn", "Moonshot"],
  ["minimax.io", "MiniMax"],
  ["aliyuncs.com", "Alibaba Cloud"],
  ["generativelanguage.googleapis.com", "Google"],
  ["x.ai", "xAI"],
  ["groq.com", "Groq"],
  ["mistral.ai", "Mistral"],
  ["together.xyz", "Together"],
  ["fireworks.ai", "Fireworks"],
];

const PROTOCOLS: Record<string, string> = {
  anthropic: "Anthropic Messages",
  openai: "OpenAI Chat",
  "openai-responses": "OpenAI Responses",
  ollama: "Ollama",
  "bedrock-gateway": "Bedrock gateway",
};

function hostOf(raw: string) {
  try {
    return new URL(raw).hostname.toLowerCase();
  } catch {
    return "";
  }
}

/** The vendor behind a connection; an unknown gateway is named by its host. */
export function providerBrand({ format, base_url }: LLMConnection): string {
  if (format === "ollama") return "Ollama";
  if (format === "bedrock-gateway") return "Bedrock";
  const raw = (base_url ?? "").trim();
  // A blank base URL is the vendor's own public endpoint.
  const host = raw ? hostOf(raw) : format === "anthropic" ? "api.anthropic.com" : PUBLIC_OPENAI_HOST;
  const known = BRANDS.find(([domain]) => host === domain || host.endsWith(`.${domain}`));
  return known?.[1] ?? (host || protocolLabel(format));
}

/** The wire protocol, for secondary text next to the brand. */
export function protocolLabel(format: string): string {
  return PROTOCOLS[format] ?? format;
}
