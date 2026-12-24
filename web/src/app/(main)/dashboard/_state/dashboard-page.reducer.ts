import { mergePatch, setSlice } from "@/lib/reducers/slice";
import type {
  Activity,
  ConvTokenSummary,
  Finding,
  InterceptPending,
  LLMProfile,
  Settings,
  Stats,
  Task,
  TrafficExchange,
  UsageStats,
} from "@/lib/types";

export type TokenVersion = "old" | "new";
/** "all" = every profile; a number (or null for the default bucket) = one profile. */
export type TokenTab = number | null | "all";
export type TokenDays = 7 | 30 | 90 | 180 | 365;

/** Counted by the server over every row rather than a fetched page: confirmed findings, and those still to triage. */
export type FindingCounts = Record<"total" | "critical" | "high" | "medium" | "low" | "pending", number>;

/** Every 5s. */
export type DashboardLive = {
  /** The newest few, any status. */
  findings: Finding[];
  findingCounts: FindingCounts;
  stats: Stats | null;
  settings: Settings | null;
  pending: InterceptPending[];
  activity: Activity[];
  convTokens: ConvTokenSummary[];
};

/** Every 15s. */
export type DashboardSystem = {
  /** The latest captures plus the number recorded; null when the server has no traffic store. */
  traffic: { exchanges: TrafficExchange[]; count: number | null };
  assetCounts: Record<string, number>;
  llmProfiles: LLMProfile[];
  usageStats: UsageStats | null;
};

export type SourceKey = "tasks" | keyof DashboardLive | keyof DashboardSystem;

/**
 * What a source's value can be trusted for. Before the first answer the state holds
 * empty placeholders, so "loading" and "error" must never be shown as a zero.
 * "stale" keeps the last good value; `since` is when its polls began to fail.
 */
export type SourceState = { status: "loading" | "ok" | "error" } | { status: "stale"; since: number };

export type TokenView = {
  /** Data source: old = activity (task.tokens + conversations), new = the llm_usage metering ledger. */
  version: TokenVersion;
  tab: TokenTab;
  days: TokenDays;
};

export type DashboardPageState = {
  /** Polled on its own: the task list is the most expensive source. */
  tasks: Task[];
  live: DashboardLive;
  system: DashboardSystem;
  /** Absent = loading. */
  sources: Partial<Record<SourceKey, SourceState>>;
  tokenView: TokenView;
};

export type DashboardPageAction =
  | { type: "tasksLoaded"; tasks: Task[] }
  | { type: "liveLoaded"; live: Partial<DashboardLive> }
  | { type: "systemLoaded"; system: Partial<DashboardSystem> }
  | { type: "sourcesFailed"; keys: SourceKey[]; at: number }
  | { type: "companyChanged" }
  | { type: "tokenViewChanged"; patch: Partial<TokenView> };

export const initialDashboardPageState: DashboardPageState = {
  tasks: [],
  live: {
    findings: [],
    findingCounts: { total: 0, critical: 0, high: 0, medium: 0, low: 0, pending: 0 },
    stats: null,
    settings: null,
    pending: [],
    activity: [],
    convTokens: [],
  },
  system: {
    traffic: { exchanges: [], count: null },
    assetCounts: {},
    llmProfiles: [],
    usageStats: null,
  },
  sources: {},
  tokenView: { version: "old", tab: "all", days: 30 },
};

const LOADING: SourceState = { status: "loading" };
const OK: SourceState = { status: "ok" };
const ERROR: SourceState = { status: "error" };

/** The least trustworthy state among the sources a value is computed from. */
export function sourceState(sources: DashboardPageState["sources"], ...keys: SourceKey[]): SourceState {
  const states = keys.map((key) => sources[key] ?? LOADING);
  const stale = states.filter((s) => s.status === "stale");
  return (
    states.find((s) => s.status === "error") ??
    states.find((s) => s.status === "loading") ??
    (stale.length ? { status: "stale", since: Math.min(...stale.map((s) => s.since)) } : OK)
  );
}

function markLoaded(state: DashboardPageState, keys: SourceKey[]): DashboardPageState {
  if (keys.every((key) => state.sources[key]?.status === "ok")) return state;
  return { ...state, sources: { ...state.sources, ...Object.fromEntries(keys.map((key) => [key, OK])) } };
}

function markFailed(state: DashboardPageState, keys: SourceKey[], at: number): DashboardPageState {
  const changed = keys.flatMap((key): [SourceKey, SourceState][] => {
    const status = state.sources[key]?.status ?? "loading";
    if (status === "ok") return [[key, { status: "stale", since: at }]];
    return status === "loading" ? [[key, ERROR]] : [];
  });
  return changed.length ? { ...state, sources: { ...state.sources, ...Object.fromEntries(changed) } } : state;
}

export function dashboardPageReducer(state: DashboardPageState, action: DashboardPageAction): DashboardPageState {
  switch (action.type) {
    case "tasksLoaded": {
      const next = action.tasks === state.tasks ? state : { ...state, tasks: action.tasks };
      return markLoaded(next, ["tasks"]);
    }
    case "liveLoaded": {
      const live = { ...state.live, ...action.live };
      const next = JSON.stringify(live) === JSON.stringify(state.live) ? state : { ...state, live };
      return markLoaded(next, Object.keys(action.live) as SourceKey[]);
    }
    case "systemLoaded": {
      const system = { ...state.system, ...action.system };
      const { tab } = state.tokenView;
      let next = JSON.stringify(system) === JSON.stringify(state.system) ? state : { ...state, system };
      if (
        action.system.llmProfiles &&
        typeof tab === "number" &&
        !system.llmProfiles.some((profile) => Number(profile.id) === tab)
      ) {
        next = { ...next, tokenView: { ...state.tokenView, tab: "all" } };
      }
      return markLoaded(next, Object.keys(action.system) as SourceKey[]);
    }
    case "sourcesFailed":
      return markFailed(state, action.keys, action.at);
    case "companyChanged": {
      // The other company's findings must not stand in for this one's while they load.
      if (!state.sources.findings && !state.sources.findingCounts) return state;
      const { findings, findingCounts } = initialDashboardPageState.live;
      const { findings: _f, findingCounts: _c, ...sources } = state.sources;
      return { ...state, live: { ...state.live, findings, findingCounts }, sources };
    }
    case "tokenViewChanged":
      return setSlice(state, "tokenView", mergePatch(state.tokenView, action.patch));
  }
}
