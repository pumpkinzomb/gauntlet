import { openAICompatiblePresetSelected } from "@/lib/openai-compatible";
import type { LLMModelLimits, LLMModelWindow, LLMProfile, LLMProvider, LLMRetryOverride } from "@/lib/types";

import { type ModelPreset, modelLimitsFor, profileWindow } from "./model-catalog";

export function profileTimeoutInput(profile: Partial<LLMProfile> | null): string {
  return String(profile?.request_timeout_seconds ?? 0);
}

export function profileTimeoutUpdate(profile: Partial<LLMProfile> | null, seconds: number): number | undefined {
  // An unchanged field must not overwrite a newer value from another editor.
  return profile && seconds === (profile.request_timeout_seconds ?? 0) ? undefined : seconds;
}

export function profileTimeoutConfirmed(sent: number | undefined, received: number | undefined): boolean {
  return sent === undefined || received === sent;
}

export function profileTimeoutSaveStatus(draft: number, sent: number | undefined, received: number | undefined) {
  if (!profileTimeoutConfirmed(sent, received)) return "unconfirmed";
  return received !== undefined && received !== draft ? "changed" : "saved";
}

export function profileAffinityModes(
  profile?: Partial<LLMProfile> | null,
): Pick<ProfileForm, "sessionHeaderMode" | "sessionRecoveryMode" | "promptCacheKeyMode"> {
  return {
    sessionHeaderMode: profile?.session_header_mode ?? (profile?.session_header_key?.trim() ? "custom" : "off"),
    sessionRecoveryMode: profile?.session_recovery_mode ?? "off",
    promptCacheKeyMode: profile?.prompt_cache_key_mode ?? "off",
  };
}

// LLM profile formats. The default in the create form is "anthropic"; "ollama" is the
// keyless local-server format (base URL defaults to http://127.0.0.1:11434/v1).
export type ProfileFormat = "anthropic" | "openai" | "openai-responses" | "ollama" | "bedrock-gateway";

export type ProfileForm = {
  name: string;
  /** The saved provider this profile uses; "" = a new one, described by the connection fields. */
  providerId: string;
  /** Name of the new provider; empty = the profile name. */
  providerName: string;
  format: ProfileFormat;
  /** The "OpenAI-compatible" preset: UI-only, selects the openai format, never stored. */
  compatPreset: boolean;
  model: string;
  baseUrl: string;
  proxy: string;
  apiKey: string;
  rps: string;
  rpm: string;
  /** Context window (K tokens); 0 = the catalog's window up to 256K, or 200K for an unlisted model. */
  cw: string;
  /**
   * "manual": a stored or typed value, kept until explicitly changed. "accepted": a suggested size the
   * operator took for this model; another model or format drops it. "detect": unset, see profileWindow.
   */
  contextMode: "manual" | "detect" | "accepted";
  limits?: LLMModelLimits;
  catalogFormat?: ModelPreset["format"];
  /** EUR per 1M tokens; "0" = unset. */
  prices: { input: string; output: string; cacheRead: string; cacheWrite: string };
  thinkingType: string;
  effort: string;
  /** Pool order; higher = tried earlier. */
  priority: string;
  poolExclude: boolean;
  /** true = streaming (default); false = non-streaming. */
  streaming: boolean;
  /** Per-reply output cap; 0 = not sent. */
  maxTokens: string;
  /** Which field name carries the cap; the "none" sentinel = max_tokens. */
  maxTokensField: string;
  /** Per-request HTTP timeout in seconds; 0 = inherit server limits, -1 = no timeout. */
  requestTimeout: string;
  /** Additional top-level OpenAI Responses arguments as a JSON object. */
  extraBody: string;
  sessionHeaderMode: NonNullable<LLMProfile["session_header_mode"]>;
  sessionRecoveryMode: NonNullable<LLMProfile["session_recovery_mode"]>;
  promptCacheKeyMode: NonNullable<LLMProfile["prompt_cache_key_mode"]>;
  /** Custom session header name; only sent in custom mode. */
  sessionHeaderKey: string;
  /** Custom User-Agent; empty = keep the default UA. */
  userAgent: string;
  customHeaders: string;
  /** Retry override for this profile; all 0 = follow the global. */
  retry: LLMRetryOverride;
};

export type ModelPicker = {
  items: string[];
  limits?: Record<string, LLMModelLimits>;
  open: boolean;
  /** Filter text for the loaded list; reset on open/close. */
  query: string;
};

export type ProfileSheetState = {
  form: ProfileForm;
  models: ModelPicker;
};

export type ProfileSheetAction =
  | { type: "opened"; form: ProfileForm }
  /** null = describe a new provider. */
  | { type: "providerPicked"; provider: LLMProvider | null }
  /** The new provider was stored, so a retried save must reuse it. */
  | { type: "providerCreated"; providerId: string }
  /** A list fetched after the form was filled; providerId is the one the form had when the fetch started. */
  | { type: "providersRefreshed"; providerId: string; providers: LLMProvider[] }
  | { type: "formFieldChanged"; patch: Partial<ProfileForm> }
  | { type: "modelsLoadStarted" }
  | { type: "modelsLoaded"; models: string[]; limits?: Record<string, LLMModelLimits>; silent?: boolean }
  | { type: "catalogPicked"; preset: ModelPreset; isNew: boolean }
  | { type: "useSuggestedContext"; resolved?: LLMModelWindow }
  | { type: "modelsOpenChanged"; open: boolean }
  | { type: "modelQueryChanged"; query: string }
  | { type: "modelPicked"; model: string };

const CLOSED_PICKER: ModelPicker = { items: [], open: false, query: "" };

// A size accepted for one model says nothing about the next one.
function dropAcceptedWindow(form: ProfileForm, previous: ProfileForm): ProfileForm {
  const kept = form.contextMode !== "accepted" || (form.model === previous.model && form.format === previous.format);
  return kept ? form : { ...form, contextMode: "detect", cw: "0" };
}

export function createProfileSheetState(form: ProfileForm): ProfileSheetState {
  return { form, models: CLOSED_PICKER };
}

export function profileSheetReducer(state: ProfileSheetState, action: ProfileSheetAction): ProfileSheetState {
  switch (action.type) {
    case "opened":
      return { ...state, form: action.form, models: CLOSED_PICKER };
    case "providerPicked": {
      const { provider } = action;
      const form: ProfileForm = {
        ...state.form,
        providerId: provider?.id ?? "",
        format: provider?.format ?? state.form.format,
        compatPreset: openAICompatiblePresetSelected(provider?.format, provider?.base_url),
        baseUrl: provider?.base_url ?? "",
        proxy: provider?.proxy ?? "",
        userAgent: provider?.user_agent ?? "",
        apiKey: "",
        customHeaders: "",
        limits: undefined,
      };
      return { ...state, form: dropAcceptedWindow(form, state.form), models: CLOSED_PICKER };
    }
    case "providersRefreshed": {
      const { form } = state;
      // A provider picked or created since the fetch started is newer than the list.
      if (form.providerId !== action.providerId) return state;
      const provider = action.providers.find((p) => p.id === action.providerId) ?? null;
      const unchanged =
        provider?.format === form.format &&
        provider.base_url === form.baseUrl &&
        provider.proxy === form.proxy &&
        provider.user_agent === form.userAgent;
      return unchanged ? state : profileSheetReducer(state, { type: "providerPicked", provider });
    }
    case "providerCreated":
      // A provider picked while the save was in flight stands.
      if (state.form.providerId) return state;
      return {
        ...state,
        form: { ...state.form, providerId: action.providerId, apiKey: "", customHeaders: "" },
      };
    case "formFieldChanged": {
      const { patch } = action;
      const form = { ...state.form, ...patch };
      if (patch.cw !== undefined) form.contextMode = "manual";
      if (form.model !== state.form.model) form.catalogFormat = undefined;
      const routeChanged =
        form.format !== state.form.format ||
        form.baseUrl !== state.form.baseUrl ||
        form.proxy !== state.form.proxy ||
        form.apiKey !== state.form.apiKey;
      const models = routeChanged ? CLOSED_PICKER : state.models;
      if (routeChanged || form.model !== state.form.model) form.limits = modelLimitsFor(models.limits, form.model);
      return { ...state, form: dropAcceptedWindow(form, state.form), models };
    }
    case "modelsLoadStarted":
      return { ...state, models: { ...CLOSED_PICKER, open: state.models.open } };
    case "modelsLoaded":
      return {
        ...state,
        form: { ...state.form, limits: modelLimitsFor(action.limits, state.form.model) },
        models: {
          items: action.models,
          ...(action.limits && { limits: action.limits }),
          query: state.models.query,
          open: !action.silent,
        },
      };
    case "modelsOpenChanged":
      return {
        ...state,
        models: { ...state.models, open: action.open, query: action.open ? state.models.query : "" },
      };
    case "modelQueryChanged":
      return { ...state, models: { ...state.models, query: action.query } };
    case "useSuggestedContext": {
      // Store the size that was offered: a later model list must not change what the operator accepted.
      const { suggestedK } = profileWindow(state.form, action.resolved);
      return suggestedK
        ? { ...state, form: { ...state.form, contextMode: "accepted", cw: String(suggestedK) } }
        : state;
    }
    case "catalogPicked": {
      const { form } = state;
      const { id, format } = action.preset;
      // Never reroute a configured endpoint or a credential when choosing a model.
      const separateDeployment = form.format === "ollama" || form.format === "bedrock-gateway";
      const setFormat =
        action.isNew &&
        !form.providerId &&
        !form.baseUrl.trim() &&
        !form.apiKey &&
        !form.customHeaders &&
        !separateDeployment;
      const compatible = format === "compatible";
      const models = setFormat ? CLOSED_PICKER : state.models;
      return {
        ...state,
        form: dropAcceptedWindow(
          {
            ...form,
            model: id,
            catalogFormat: format,
            ...(setFormat && { format: compatible ? "openai" : format, compatPreset: compatible }),
            limits: modelLimitsFor(models.limits, id),
          },
          form,
        ),
        models,
      };
    }
    case "modelPicked": {
      const changed = state.form.model !== action.model;
      return {
        ...state,
        form: dropAcceptedWindow(
          {
            ...state.form,
            model: action.model,
            catalogFormat: changed ? undefined : state.form.catalogFormat,
            limits: modelLimitsFor(state.models.limits, action.model),
          },
          state.form,
        ),
        models: { ...state.models, open: false },
      };
    }
  }
}
