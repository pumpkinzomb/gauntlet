import catalog from "../../../../../lib/model-catalog/catalog.json" with { type: "json" };
import {
  catalogNeedsBaseUrl,
  effectiveWindow,
  knownContextK,
  MODEL_CATALOG,
  profileWindow,
  suggestedBaseUrlFor,
} from "./model-catalog.ts";
import {
  createProfileSheetState,
  profileAffinityModes,
  profileSheetReducer,
  profileTimeoutConfirmed,
  profileTimeoutInput,
  profileTimeoutSaveStatus,
  profileTimeoutUpdate,
} from "./profile-sheet.reducer.ts";
import assert from "node:assert/strict";
import test from "node:test";

const form = {
  name: "",
  format: "anthropic",
  model: "",
  baseUrl: "",
  proxy: "",
  apiKey: "",
  rps: "0",
  rpm: "0",
  cw: "0",
  contextMode: "detect",
  thinkingType: "none",
  effort: "none",
  priority: "0",
  poolExclude: false,
  streaming: true,
  maxTokens: "0",
  maxTokensField: "none",
  requestTimeout: "0",
  ...profileAffinityModes(),
  sessionHeaderKey: "",
  userAgent: "",
  customHeaders: "",
  providerId: "",
  providerName: "",
  retry: {},
};
const initial = createProfileSheetState(form);
const reduce = (actions, state = initial) => actions.reduce(profileSheetReducer, state);

const preset = MODEL_CATALOG.find((p) => p.id === "deepseek-v4-pro");
const pick = { type: "catalogPicked", isNew: true, preset };
const loaded = {
  type: "modelsLoaded",
  models: [preset.id],
  limits: { [preset.id]: { context_window: 65536, max_output_tokens: 8192 } },
  silent: true,
};

test("catalog IDs are unique, versioned choices with no baked endpoints", () => {
  assert.equal(new Set(MODEL_CATALOG.map((m) => m.id)).size, 18);
  for (const model of MODEL_CATALOG) {
    const state = reduce([{ ...pick, preset: model }]);
    assert.equal(state.form.model, model.id);
    assert.equal(state.form.baseUrl, "");
    assert.equal(state.form.apiKey, "");
    assert.equal(state.form.maxTokens, "0");
    // A pick never stores the published size; anything above the default is offered instead.
    const window = profileWindow(state.form);
    assert.equal(window.cw, "0");
    assert.equal(window.contextK, Math.min(256, model.contextK));
    assert.equal(window.suggestedK, model.contextK);
    assert.ok(model.contextK > 0 && model.contextK <= 1000);
  }
});

test("the shared catalog holds the production models and well-formed rows", () => {
  const ids = MODEL_CATALOG.map((m) => m.id);
  for (const id of ["glm-5.3", "glm-5.3-flash", "deepseek-v4.1-flash", "deepseek-flash", "deepseek-v4-pro"]) {
    assert.ok(ids.includes(id), `${id} is not offered`);
    assert.equal(knownContextK(id), 1000);
  }
  const fields = "id contextTokens tools vision name format maxOutput suggestedBaseUrl deprecated".split(" ");
  for (const row of catalog) {
    for (const key of Object.keys(row)) assert.ok(fields.includes(key), `${row.id}: unknown field ${key}`);
    assert.equal(!row.name, !row.format, `${row.id}: a preset needs both name and format`);
    if (row.format) assert.ok(["anthropic", "openai-responses", "compatible"].includes(row.format), row.id);
  }
  // Looked up like the engine does, also for rows that are not presets.
  assert.equal(knownContextK("z-ai/GLM-5.3:free"), 1000);
  assert.equal(knownContextK("gpt-6.2-sol"), 1000);
  assert.equal(ids.includes("gpt-6.2-sol"), false);
});

test("an unset window is the catalog's up to 256K, and only an unlisted model is assumed", () => {
  const info = (patch) => {
    const { cw, contextK, source, assumed } = profileWindow({ ...form, contextMode: "manual", ...patch });
    return { cw, contextK, source, assumed };
  };
  for (const model of ["glm-5.3", "z-ai/glm-5.3", "deepseek-flash", "gpt-6.2-sol"]) {
    // The field stays unset, so 1M is only used once the operator sets it.
    assert.deepEqual(info({ model }), { cw: "0", contextK: 256, source: "default", assumed: false });
    assert.equal(info({ model, cw: "1000" }).contextK, 1000);
  }
  assert.equal(info({ model: "gpt-5.3-codex" }).contextK, 256);
  assert.equal(info({ model: "glm-5.1" }).contextK, 200);
  assert.equal(profileWindow({ ...form, contextMode: "manual", model: "glm-5.3" }).suggestedK, 1000);
  assert.deepEqual(info({ model: "my-local-model" }), { cw: "0", contextK: 200, source: "assumed", assumed: true });
  for (const model of ["glm-5.3", "my-local-model"]) {
    assert.deepEqual(info({ model, cw: "96" }), { cw: "96", contextK: 96, source: "manual", assumed: false });
  }
  // The engine does not see a size the endpoint reported until the profile stores it.
  const limits = { context_window: 65536 };
  assert.equal(info({ model: "my-local-model", limits }).assumed, true);
  assert.equal(info({ model: "my-local-model", limits, contextMode: "detect" }).source, "manual");
  assert.equal(info({ model: " " }).assumed, false);
});

test("a saved profile card shows the window the engine uses", () => {
  assert.deepEqual(effectiveWindow("glm-5.3", 0), { contextK: 256, source: "default" });
  assert.deepEqual(effectiveWindow("deepseek-flash", 0), { contextK: 256, source: "default" });
  assert.deepEqual(effectiveWindow("my-local-model", 0), { contextK: 200, source: "assumed" });
  assert.deepEqual(effectiveWindow("my-local-model", 128), { contextK: 128, source: "manual" });
  assert.deepEqual(effectiveWindow("glm-5.3", 2000), { contextK: 1000, source: "manual" });
});

test("detected context wins over a preset, rounds down, and never changes the output cap", () => {
  const state = reduce([pick, loaded]);
  assert.equal(state.models.open, false);
  assert.equal(state.form.compatPreset, true);
  assert.equal(profileWindow(state.form).cw, "65");
  assert.equal(profileWindow(state.form).maxOutput, 8192);
  assert.equal(state.form.maxTokens, "0");
  assert.equal(profileWindow({ ...state.form, limits: { context_window: 512 } }).cw, "0");
});

test("a reported window above 256K is offered, never filled in", () => {
  const report = (model, context_window) => ({
    type: "modelsLoaded",
    models: [model],
    limits: { [model]: { context_window } },
    silent: true,
  });
  const typed = (model) => ({ type: "formFieldChanged", patch: { model } });
  assert.equal(profileWindow(reduce([pick, report(preset.id, 256_000)]).form).cw, "256");
  const listed = reduce([pick, report(preset.id, 1_048_576)]);
  const window = profileWindow(listed.form);
  assert.equal(window.cw, "0");
  assert.equal(window.contextK, 256);
  assert.equal(window.suggestedK, 1000);
  assert.equal(window.automatic, false);
  assert.equal(profileWindow(reduce([{ type: "useSuggestedContext" }], listed).form).cw, "1000");
  assert.equal(profileWindow(reduce([pick, report(preset.id, 262_144)]).form).cw, "0");
  // The engine cannot know the size reported for an unlisted model, so it still assumes 200K.
  const unlisted = profileWindow(reduce([typed("my-local-model"), report("my-local-model", 1_000_000)]).form);
  assert.equal(unlisted.cw, "0");
  assert.equal(unlisted.contextK, 200);
  assert.equal(unlisted.assumed, true);
  assert.equal(unlisted.suggestedK, 1000);
});

test("an accepted size is stored as offered and belongs to its model and format", () => {
  const accepted = reduce([
    pick,
    loaded,
    { type: "formFieldChanged", patch: { cw: "0" } },
    { type: "useSuggestedContext" },
  ]);
  assert.equal(profileWindow(accepted.form).cw, "65");
  // Losing the reported size with the route must not turn 65K into the catalog's 1M.
  const rerouted = reduce([{ type: "formFieldChanged", patch: { baseUrl: "https://example.test" } }], accepted);
  assert.equal(rerouted.form.limits, undefined);
  assert.equal(profileWindow(rerouted.form).cw, "65");
  const other = MODEL_CATALOG.find((p) => p.id === "glm-5.3");
  for (const action of [
    { type: "modelPicked", model: "glm-5.3" },
    { ...pick, preset: other },
    { type: "formFieldChanged", patch: { model: "glm-5.3" } },
    { type: "formFieldChanged", patch: { format: "anthropic" } },
  ]) {
    assert.equal(profileWindow(reduce([action], accepted).form).cw, "0");
  }
  // A typed value stays, as before.
  const manual = reduce([pick, { type: "formFieldChanged", patch: { cw: "1000" } }, { ...pick, preset: other }]);
  assert.equal(profileWindow(manual.form).cw, "1000");
});

test("saved profiles and manual edits including zero are never silently resized", () => {
  for (const cw of ["0", "96", "1000"]) {
    const saved = { ...form, contextMode: "manual", cw, format: "openai", model: preset.id };
    const edit = reduce([{ type: "opened", form: saved }, { ...pick, isNew: false }, loaded]);
    assert.equal(profileWindow(edit.form).cw, cw);
    const manual = reduce([pick, { type: "formFieldChanged", patch: { cw } }, loaded]);
    assert.equal(profileWindow(manual.form).cw, cw);
    const accepted = reduce([{ type: "useSuggestedContext" }], manual);
    assert.equal(profileWindow(accepted.form).cw, "65");
  }
});

test("catalog selection leaves an existing key, format and route alone", () => {
  for (const patch of [{ apiKey: "fixture" }, { baseUrl: "https://example.test" }, { format: "ollama" }]) {
    const current = reduce([{ type: "formFieldChanged", patch }]);
    const next = reduce([pick], current);
    assert.equal(catalogNeedsBaseUrl(next.form), patch.format !== "ollama");
    for (const field of ["format", "apiKey", "baseUrl"]) assert.equal(next.form[field], current.form[field]);
  }
});

test("compatible catalog presets offer an optional official base URL only when baseUrl is empty", () => {
  for (const model of MODEL_CATALOG) {
    const state = reduce([{ ...pick, preset: model }]);
    assert.equal(state.form.baseUrl, "");
    const suggested = suggestedBaseUrlFor(state.form);
    // DeepSeek's own API does not list this id, only gateways do.
    if (model.format === "compatible" && model.id !== "deepseek-v4.1-flash") {
      assert.ok(suggested?.startsWith("https://"), `missing suggestedBaseUrl for ${model.id}`);
      const applied = reduce([{ type: "formFieldChanged", patch: { baseUrl: suggested } }], state);
      assert.equal(applied.form.baseUrl, suggested);
      assert.equal(suggestedBaseUrlFor(applied.form), undefined);
    } else {
      assert.equal(suggested, undefined);
    }
  }
  const deepseek = reduce([pick]);
  assert.equal(suggestedBaseUrlFor(deepseek.form), "https://api.deepseek.com/v1");
  for (const format of ["ollama", "bedrock-gateway", "anthropic", "openai-responses"]) {
    const switched = reduce([{ type: "formFieldChanged", patch: { format } }], deepseek);
    assert.equal(suggestedBaseUrlFor(switched.form), undefined);
  }
});

test("local and Bedrock deployments only store a public context when explicitly accepted", () => {
  for (const format of ["ollama", "bedrock-gateway"]) {
    const change = { type: "formFieldChanged", patch: { format } };
    for (const state of [reduce([pick, change]), reduce([change, pick])]) {
      assert.equal(state.form.format, format);
      assert.equal(profileWindow(state.form).cw, "0");
      const accepted = reduce([{ type: "useSuggestedContext" }], state);
      assert.equal(profileWindow(accepted.form).cw, "1000");
    }
  }
});

test("reselecting the same ID in a metadata-free list keeps an accepted catalog window", () => {
  const state = reduce([
    pick,
    { type: "formFieldChanged", patch: { cw: "32" } },
    { type: "useSuggestedContext" },
    { type: "modelsLoaded", models: [preset.id] },
    { type: "modelPicked", model: preset.id },
  ]);
  assert.equal(profileWindow(state.form).cw, "1000");
  assert.equal(catalogNeedsBaseUrl(state.form), true);
});

test("model-list metadata belongs to the exact model and endpoint", () => {
  const state = reduce([loaded, { type: "modelPicked", model: preset.id }]);
  assert.equal(profileWindow(state.form).cw, "65");
  for (const patch of [{ baseUrl: "other" }, { apiKey: "other" }, { proxy: "other" }, { format: "openai" }]) {
    const changed = reduce([{ type: "formFieldChanged", patch }], state);
    assert.equal(changed.form.limits, undefined);
    assert.deepEqual(changed.models.items, []);
    assert.equal(profileWindow(changed.form).cw, "0");
  }
  const typed = reduce([{ type: "formFieldChanged", patch: { model: `gateway/${preset.id}` } }], state);
  assert.equal(profileWindow(typed.form).cw, "0");
  assert.equal(profileWindow(typed.form).suggestedK, undefined);
});

const provider = {
  id: "7",
  name: "OpenRouter",
  format: "openai",
  base_url: "https://openrouter.ai/api/v1",
  proxy: "__masked__",
  api_key_hint: "…1234",
  user_agent: "gauntlet-test",
  profile_count: 1,
};

test("picking a provider takes its connection and drops typed secrets and model lists", () => {
  const typed = reduce([{ type: "formFieldChanged", patch: { apiKey: "typed", customHeaders: "X-A: b" } }, loaded]);
  const state = reduce([{ type: "providerPicked", provider }], typed);
  assert.equal(state.form.providerId, "7");
  assert.equal(state.form.format, "openai");
  assert.equal(state.form.baseUrl, "https://openrouter.ai/api/v1");
  assert.equal(state.form.userAgent, "gauntlet-test");
  assert.equal(state.form.apiKey, "");
  assert.equal(state.form.customHeaders, "");
  assert.deepEqual(state.models.items, []);
  const cleared = reduce([{ type: "providerPicked", provider: null }], state);
  assert.equal(cleared.form.providerId, "");
  assert.equal(cleared.form.baseUrl, "");
  assert.equal(cleared.form.proxy, "");
  assert.equal(cleared.form.userAgent, "");
});

test("a catalog pick never changes the format of a saved provider", () => {
  const anthropic = { ...provider, format: "anthropic", base_url: "" };
  const state = reduce([{ type: "providerPicked", provider: anthropic }, pick]);
  assert.equal(state.form.format, "anthropic");
  assert.equal(state.form.model, preset.id);
});

test("a refreshed provider list updates a form that still names the provider it was fetched for", () => {
  const picked = reduce([{ type: "providerPicked", provider }]);
  const refreshed = (providers, state = picked) =>
    profileSheetReducer(state, { type: "providersRefreshed", providerId: "7", providers });
  assert.equal(refreshed([provider]), picked);
  const edited = refreshed([{ ...provider, format: "anthropic", base_url: "https://new.example/v1" }]);
  assert.equal(edited.form.providerId, "7");
  assert.equal(edited.form.format, "anthropic");
  assert.equal(edited.form.baseUrl, "https://new.example/v1");
  assert.equal(refreshed([]).form.providerId, "");
  // A list fetched before the form moved on says nothing about the newer provider.
  const moved = profileSheetReducer(picked, { type: "providerPicked", provider: { ...provider, id: "9" } });
  assert.equal(refreshed([], moved), moved);
});

test("a provider stored by an earlier save never replaces the one the form names", () => {
  const picked = reduce([{ type: "providerPicked", provider }]);
  assert.equal(profileSheetReducer(picked, { type: "providerCreated", providerId: "9" }), picked);
});

test("a stored new provider is reused when the save is retried", () => {
  const typed = reduce([{ type: "formFieldChanged", patch: { apiKey: "typed" } }]);
  const state = reduce([{ type: "providerCreated", providerId: "9" }], typed);
  assert.equal(state.form.providerId, "9");
  assert.equal(state.form.apiKey, "");
});

test("model picker: loading clears the list and filter, closing clears the filter, picking sets the model", () => {
  const loaded = reduce([
    { type: "modelsLoadStarted" },
    { type: "modelsLoaded", models: ["a", "b"] },
    { type: "modelQueryChanged", query: "a" },
  ]);
  assert.deepEqual(loaded.models, { items: ["a", "b"], open: true, query: "a" });
  const restarted = reduce([{ type: "modelsLoadStarted" }], loaded);
  assert.deepEqual(restarted.models.items, []);
  assert.equal(restarted.models.query, "");
  assert.equal(reduce([{ type: "modelsOpenChanged", open: false }], loaded).models.query, "");
  assert.equal(reduce([{ type: "modelsOpenChanged", open: true }], loaded).models.query, "a");
  const picked = reduce([{ type: "modelPicked", model: "b" }], loaded);
  assert.equal(picked.form.model, "b");
  assert.equal(picked.models.open, false);
});

test("opened replaces the form and drops the model list", () => {
  const busy = reduce([
    { type: "modelsLoaded", models: ["x"] },
    { type: "formFieldChanged", patch: { name: "old" } },
  ]);
  const s = reduce([{ type: "opened", form: { ...form, name: "new" } }], busy);
  assert.equal(s.form.name, "new");
  assert.deepEqual(s.models, { items: [], open: false, query: "" });
});

test("affinity changes preserve output caps and reopening resets all policy modes", () => {
  const configured = { ...form, maxTokens: "32768", maxTokensField: "max_completion_tokens", requestTimeout: "300" };
  const edited = reduce([
    { type: "opened", form: configured },
    { type: "formFieldChanged", patch: { sessionHeaderMode: "custom", sessionHeaderKey: "x-session-id" } },
    { type: "formFieldChanged", patch: { sessionRecoveryMode: "off", promptCacheKeyMode: "session" } },
  ]);
  assert.equal(edited.form.sessionHeaderMode, "custom");
  assert.equal(edited.form.sessionHeaderKey, "x-session-id");
  assert.equal(edited.form.sessionRecoveryMode, "off");
  assert.equal(edited.form.promptCacheKeyMode, "session");
  assert.equal(edited.form.maxTokens, "32768");
  assert.equal(edited.form.maxTokensField, "max_completion_tokens");
  assert.equal(edited.form.requestTimeout, "300");
  const reopened = reduce([{ type: "opened", form: { ...form } }], edited);
  assert.equal(reopened.form.sessionHeaderMode, "off");
  assert.equal(reopened.form.sessionRecoveryMode, "off");
  assert.equal(reopened.form.promptCacheKeyMode, "off");
  assert.equal(reopened.form.sessionHeaderKey, "");
});

test("new and existing profiles inherit both server timeouts unless overridden", () => {
  assert.equal(profileTimeoutInput(null), "0");
  assert.equal(profileTimeoutInput({}), "0");
  assert.equal(profileTimeoutInput({ request_timeout_seconds: 0 }), "0");
  assert.equal(profileTimeoutInput({ request_timeout_seconds: -1 }), "-1");
  assert.equal(profileTimeoutInput({ request_timeout_seconds: 600 }), "600");
});

test("saving other fields leaves a concurrent timeout change intact", () => {
  const opened = { request_timeout_seconds: 600 };
  assert.equal(profileTimeoutUpdate(opened, 600), undefined);
  assert.equal(profileTimeoutUpdate({}, 0), undefined);
  assert.equal(profileTimeoutUpdate(opened, 0), 0);
  assert.equal(profileTimeoutUpdate(opened, -1), -1);
  assert.equal(profileTimeoutUpdate({ request_timeout_seconds: -1 }, 600), 600);
  assert.equal(profileTimeoutUpdate(null, 600), 600);
});

test("a timeout needs confirmation only when explicitly submitted", () => {
  assert.equal(profileTimeoutConfirmed(undefined, 90), true);
  assert.equal(profileTimeoutConfirmed(0, undefined), false);
  assert.equal(profileTimeoutConfirmed(600, undefined), false);
  assert.equal(profileTimeoutConfirmed(600, 90), false);
  assert.equal(profileTimeoutConfirmed(-1, -1), true);
  assert.equal(profileTimeoutConfirmed(600, 600), true);
});

test("a saved timeout can differ from a tested draft when another editor updated it", () => {
  assert.equal(profileTimeoutSaveStatus(600, undefined, 90), "changed");
  assert.equal(profileTimeoutSaveStatus(-1, undefined, 0), "changed");
  assert.equal(profileTimeoutSaveStatus(600, undefined, 600), "saved");
  assert.equal(profileTimeoutSaveStatus(600, 600, undefined), "unconfirmed");
  assert.equal(profileTimeoutSaveStatus(0, 0, 90), "unconfirmed");
});

test("mock tests confirm the draft without overwriting the saved timeout", async () => {
  const { mockHandle } = await import("@/lib/mock/handler");
  const post = (path, body) => mockHandle("POST", path, JSON.stringify(body));
  const saved = await post("/llm/profiles", { id: 1, request_timeout_seconds: 600 });
  assert.equal(saved.active_profile_reload, "applied");
  assert.equal((await post("/llm/profiles/reload", {})).active_profile_reload, "applied");
  assert.equal(saved.request_timeout_seconds, 600);
  const draft = await post("/llm/test", { profile_id: 1, request_timeout_seconds: -1 });
  assert.equal(draft.request_timeout_seconds, -1);
  const { profiles } = await mockHandle("GET", "/llm/profiles");
  assert.equal(profiles.find((p) => p.id === "1").request_timeout_seconds, 600);
  assert.equal((await post("/llm/profiles", { id: 1 })).request_timeout_seconds, 600);
  assert.equal((await post("/llm/test", { profile_id: 1 })).request_timeout_seconds, 600);
  assert.equal((await post("/llm/profiles", { id: 1, request_timeout_seconds: 0 })).request_timeout_seconds, 0);
  assert.equal((await post("/llm/profiles", {})).request_timeout_seconds, 0);
});

test("affinity requires opt-in for new and legacy profiles and preserves explicit modes", () => {
  const off = { sessionHeaderMode: "off", sessionRecoveryMode: "off", promptCacheKeyMode: "off" };
  for (const profile of [undefined, null, {}, { session_header_key: " " }]) {
    assert.deepEqual(profileAffinityModes(profile), off);
  }
  assert.deepEqual(profileAffinityModes({ session_header_key: "X-Legacy" }), { ...off, sessionHeaderMode: "custom" });
  assert.deepEqual(profileAffinityModes({ session_header_key: "X-Legacy", session_header_mode: "off" }), off);
  assert.deepEqual(profileAffinityModes({ prompt_cache_key_mode: "session" }), {
    ...off,
    promptCacheKeyMode: "session",
  });
  assert.deepEqual(
    profileAffinityModes({ session_header_mode: "auto", session_recovery_mode: "auto", prompt_cache_key_mode: "auto" }),
    { sessionHeaderMode: "auto", sessionRecoveryMode: "auto", promptCacheKeyMode: "auto" },
  );
});
