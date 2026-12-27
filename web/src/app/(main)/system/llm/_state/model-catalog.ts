import catalog from "@/lib/model-catalog/catalog.json";
import type { LLMModelLimits, LLMModelWindow } from "@/lib/types";

import type { ProfileForm } from "./profile-sheet.reducer";

export type ModelPreset = {
  name: string;
  id: string;
  format: "anthropic" | "openai-responses" | "compatible";
  // ARTEX stores decimal thousands and supports up to 1M tokens.
  contextK: number;
  maxOutput?: number;
  deprecated?: boolean;
  /** Optional official OpenAI-compatible base URL shown as a one-click suggestion; never auto-filled. */
  suggestedBaseUrl?: string;
};

// A row of the catalog shared with the Go engine; see catalog.go next to the JSON.
type CatalogRow = Partial<Omit<ModelPreset, "id" | "contextK">> & { id: string; contextTokens: number };

const rows = catalog as readonly CatalogRow[];

function rowContextK(row: CatalogRow) {
  return Math.min(1000, Math.floor(row.contextTokens / 1000));
}

// Versioned choices, not a list of endpoints. Provider aliases (e.g. deepseek-flash)
// can move. A model list from the configured endpoint takes precedence.
// Rows without a name are known to lookups but not offered as a choice.
export const MODEL_CATALOG: readonly ModelPreset[] = rows.flatMap((row) =>
  row.name && row.format
    ? [
        {
          name: row.name,
          id: row.id,
          format: row.format,
          contextK: rowContextK(row),
          maxOutput: row.maxOutput,
          deprecated: row.deprecated,
          suggestedBaseUrl: row.suggestedBaseUrl,
        },
      ]
    : [],
);

// Shown until the server has resolved the model being typed (defaultWindowK and
// maxUnsetWindowK in agent/provider.go). Every other size decision is the server's.
const DEFAULT_CONTEXT_K = 200;
const MAX_UNSET_CONTEXT_K = 256;

export function contextLabel(k: number) {
  return k === 1000 ? "1M" : `${k}K`;
}

// A preset must not accidentally send a third-party key to the native API
// implied by a blank base URL. Explicit gateways keep their chosen protocol.
export function catalogNeedsBaseUrl({ catalogFormat, format }: Pick<ProfileForm, "catalogFormat" | "format">) {
  if (!catalogFormat || format === "ollama" || format === "bedrock-gateway") return false;
  return catalogFormat === "compatible" || (catalogFormat === "anthropic") !== (format === "anthropic");
}

// Optional one-click official URL hint for OpenAI-compatible catalog models.
// Only shown while baseUrl is empty so an explicit gateway or saved route is
// never overwritten or redirected silently.
export function suggestedBaseUrlFor(form: Pick<ProfileForm, "model" | "format" | "baseUrl">) {
  if (form.format !== "openai" || form.baseUrl.trim() !== "") return undefined;
  const preset = MODEL_CATALOG.find((p) => p.id === form.model.trim());
  return preset?.format === "compatible" ? preset.suggestedBaseUrl : undefined;
}

// The field stays unset unless the operator types a window or accepts suggestedK, and
// the engine then decides it: `resolved` is the server's answer for this model with no
// window set, or undefined while it is being asked. The one size filled in unasked is
// what the endpoint reports, up to the 256K the engine would use by itself: a larger
// window costs more per turn, so it is only ever suggested.
export function profileWindow(
  form: Pick<ProfileForm, "cw" | "contextMode" | "model" | "limits">,
  resolved?: LLMModelWindow,
) {
  const preset = MODEL_CATALOG.find((p) => p.id === form.model.trim());
  const reported = form.limits?.context_window;
  const suggestedK =
    reported == null ? resolved?.model_k || preset?.contextK : Math.min(1000, Math.floor(reported / 1000));
  const automatic =
    form.contextMode === "detect" && reported != null && !!suggestedK && suggestedK <= MAX_UNSET_CONTEXT_K;
  const cw = automatic ? String(suggestedK) : form.cw;
  const configuredK = Number(cw) || 0;
  const unsetK = resolved?.effective_k ?? Math.min(MAX_UNSET_CONTEXT_K, preset?.contextK ?? DEFAULT_CONTEXT_K);
  const manual = configuredK > 0;
  return {
    cw,
    contextK: manual ? Math.min(1000, configuredK) : unsetK,
    manual,
    assumed: !manual && resolved?.source === "assumed" && form.model.trim() !== "",
    suggestedK,
    automatic,
    reported: reported != null,
    fromOpenRouter: reported == null && resolved?.source === "openrouter",
    maxOutput: form.limits?.max_output_tokens ?? (reported == null ? preset?.maxOutput : undefined),
  };
}

export function modelLimitsFor(limits: Record<string, LLMModelLimits> | undefined, model: string) {
  const id = model.trim();
  return limits && Object.hasOwn(limits, id) ? limits[id] : undefined;
}
