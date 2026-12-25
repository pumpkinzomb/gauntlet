import catalog from "@/lib/model-catalog/catalog.json";
import type { LLMModelLimits } from "@/lib/types";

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

// Same normalization as modelKey in llmpolicy/catalog.go: no vendor prefix, no ":variant".
function modelKey(model: string) {
  const key = model.trim().toLowerCase();
  return key.slice(key.lastIndexOf("/") + 1).split(":")[0];
}

const contextKByKey = new Map(rows.map((row) => [modelKey(row.id), rowContextK(row)]));

/** The catalog's window for a model, or undefined when the catalog does not know it. */
export function knownContextK(model: string) {
  return contextKByKey.get(modelKey(model));
}

// What the engine assumes for an unlisted model on a profile without a window (defaultWindowK in agent/provider.go).
const DEFAULT_CONTEXT_K = 200;
// The most it uses of a listed model's window on such a profile (maxUnsetWindowK there).
const MAX_UNSET_CONTEXT_K = 256;

/**
 * The window the engine uses for a model and a profile's context_window_k (0 = unset).
 * "assumed" means that nobody knows the real size; contextK is then only the default.
 */
export function effectiveWindow(
  model: string,
  configuredK: number,
): { contextK: number; source: "manual" | "default" | "assumed" } {
  if (configuredK > 0) return { contextK: Math.min(1000, configuredK), source: "manual" };
  const knownK = knownContextK(model);
  return knownK === undefined
    ? { contextK: DEFAULT_CONTEXT_K, source: "assumed" }
    : { contextK: Math.min(MAX_UNSET_CONTEXT_K, knownK), source: "default" };
}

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
// the engine then resolves it (effectiveWindow). The one size filled in unasked is what
// the endpoint reports, up to the 256K the engine would use by itself: a larger window
// costs more per turn, so it is only ever suggested.
export function profileWindow(form: Pick<ProfileForm, "cw" | "contextMode" | "model" | "limits">) {
  const preset = MODEL_CATALOG.find((p) => p.id === form.model.trim());
  const reported = form.limits?.context_window;
  const suggestedK = reported == null ? preset?.contextK : Math.min(1000, Math.floor(reported / 1000));
  const automatic =
    form.contextMode === "detect" && reported != null && !!suggestedK && suggestedK <= MAX_UNSET_CONTEXT_K;
  const cw = automatic ? String(suggestedK) : form.cw;
  const { contextK, source } = effectiveWindow(form.model, Number(cw) || 0);
  return {
    cw,
    contextK,
    source,
    assumed: source === "assumed" && form.model.trim() !== "",
    suggestedK,
    automatic,
    reported: reported != null,
    maxOutput: form.limits?.max_output_tokens ?? (reported == null ? preset?.maxOutput : undefined),
  };
}

export function modelLimitsFor(limits: Record<string, LLMModelLimits> | undefined, model: string) {
  const id = model.trim();
  return limits && Object.hasOwn(limits, id) ? limits[id] : undefined;
}
