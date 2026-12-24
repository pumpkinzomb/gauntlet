"use client";

import * as React from "react";

import Link from "next/link";

import {
  ActivityIcon,
  ArrowUpRightIcon,
  BugIcon,
  ClockIcon,
  NetworkIcon,
  ShieldCheckIcon,
  TargetIcon,
  TriangleAlertIcon,
  ZapIcon,
} from "lucide-react";
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";

import { StatusBadge } from "@/components/status-badge";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { type ChartConfig, ChartContainer, ChartTooltip, ChartTooltipContent } from "@/components/ui/chart";
import { Progress } from "@/components/ui/progress";
import { intlLocale, t } from "@/i18n";
import { api } from "@/lib/api";
import { formatTokens } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import { toneClasses } from "@/lib/status";
import type { Activity, Severity } from "@/lib/types";
import { cn } from "@/lib/utils";
import { useActiveCompany } from "@/stores/company/company-store";

import {
  type DashboardPageState,
  dashboardPageReducer,
  type FindingCounts,
  initialDashboardPageState,
  type SourceKey,
  type SourceState,
  sourceState,
} from "./_state/dashboard-page.reducer";
import { firstTokenDay, tokenSegments } from "./_state/token-chart";

// ── chart constants ───────────────────────────────────────────────────────────

const dailyTrendConfig = {
  uncached: { label: t("Input (uncached)"), color: "hsl(217 91% 60%)" },
  cacheRead: { label: t("Cache read"), color: "hsl(160 60% 45%)" },
  output: { label: t("Output"), color: "hsl(263 70% 60%)" },
} satisfies ChartConfig;

// ── helpers ──────────────────────────────────────────────────────────────────

function fmtRel(ts?: string | number): string {
  if (!ts) return "—";
  const ms = Date.now() - (typeof ts === "number" ? ts * 1000 : Date.parse(ts as string));
  const s = Math.floor(ms / 1000);
  if (s < 60) return t("{n}s ago", { n: s });
  const m = Math.floor(s / 60);
  if (m < 60) return t("{n}m ago", { n: m });
  const h = Math.floor(m / 60);
  if (h < 24) return t("{n}h ago", { n: h });
  return t("{n}d ago", { n: Math.floor(h / 24) });
}

/** Requests carry no timeout of their own; a server that hangs has to count as a failed poll. */
function withTimeout<T>(request: Promise<T>, ms = 20_000): Promise<T> {
  let timer: ReturnType<typeof setTimeout>;
  const timeout = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error("timeout")), ms);
  });
  return Promise.race([request, timeout]).finally(() => clearTimeout(timer));
}

/** Waits for every request, so one failing endpoint cannot hold back the others. */
async function settle<T extends Partial<Record<SourceKey, unknown>>>(requests: { [K in keyof T]: Promise<T[K]> }) {
  const loaded: Partial<T> = {};
  const failed: SourceKey[] = [];
  await Promise.all(
    (Object.keys(requests) as (keyof T & SourceKey)[]).map((key) =>
      withTimeout(requests[key]).then(
        (value) => {
          loaded[key] = value;
        },
        () => {
          failed.push(key);
        },
      ),
    ),
  );
  return { loaded, failed };
}

/** The list endpoint returns a page plus the number of matching rows; only that total is used. */
async function loadFindingCounts(company?: string): Promise<FindingCounts> {
  const count = async (severity?: Severity) =>
    (await api.findingsPage({ page: 1, pageSize: 1, status: "confirmed", severity, company })).total;
  const [total, critical, high, medium, low] = await Promise.all([
    count(),
    count("critical"),
    count("high"),
    count("medium"),
    count("low"),
  ]);
  return { total, critical, high, medium, low };
}

const fmtTime = (at: number) => new Date(at).toLocaleTimeString(intlLocale, { hour: "2-digit", minute: "2-digit" });

const SOURCE_LABELS: Record<SourceKey, string> = {
  tasks: t("Tasks"),
  findings: t("Findings"),
  findingCounts: t("Confirmed findings"),
  stats: t("LLM config"),
  settings: t("Traffic capture"),
  pending: t("Pending approvals"),
  activity: t("Activity feed"),
  convTokens: t("Token usage"),
  traffic: t("Traffic exchanges"),
  assetCounts: t("Asset nodes"),
  llmProfiles: t("Token usage"),
  usageStats: t("Token usage"),
};

const ASSET_TYPE_LABELS: Record<string, string> = {
  root_domain: t("Root domain"),
  ip: "IP",
  subdomain: t("Subdomain"),
  app: t("App"),
  service: t("Service"),
  endpoint: t("Endpoint"),
};

const ASSET_COLORS: Record<string, string> = {
  root_domain: "bg-blue-500",
  ip: "bg-indigo-400",
  subdomain: "bg-violet-500",
  app: "bg-orange-400",
  service: "bg-cyan-500",
  endpoint: "bg-emerald-500",
};

function statusColor(code: number): string {
  if (code < 300) return "text-emerald-700 dark:text-emerald-400";
  if (code < 400) return "text-blue-700 dark:text-blue-400";
  if (code < 500) return "text-amber-700 dark:text-amber-400";
  return "text-red-700 dark:text-red-400";
}

function statusBg(code: number): string {
  if (code < 300) return "bg-emerald-500";
  if (code < 400) return "bg-blue-400";
  if (code < 500) return "bg-amber-400";
  return "bg-red-400";
}

// ── sub-components ────────────────────────────────────────────────────────────

function LiveDot({ className }: { className?: string }) {
  return <span className={cn("inline-block size-1.5 shrink-0 animate-pulse rounded-full bg-blue-400", className)} />;
}

const known = (state: SourceState) => state.status === "ok" || state.status === "stale";

function StaleMark({ state }: { state: SourceState }) {
  if (state.status !== "stale") return null;
  return (
    <span
      className={cn("rounded border px-1 text-xs font-medium", toneClasses.amber)}
      title={t("Out of date since {time}", { time: fmtTime(state.since) })}
    >
      {t("Stale")}
    </span>
  );
}

/** Stands in for a value that is not known yet, or could not be read. Never a zero. */
function Unknown({ state }: { state: SourceState }) {
  return state.status === "error" ? (
    <span className="text-red-700 dark:text-red-400">{t("Could not load")}</span>
  ) : (
    <span className="text-muted-foreground">{t("Loading…")}</span>
  );
}

function StatValue({ state, children }: { state: SourceState; children: React.ReactNode }) {
  return (
    <div className="flex items-baseline gap-1.5">
      {known(state) ? (
        children
      ) : (
        <span aria-hidden className="text-2xl font-semibold text-muted-foreground">
          —
        </span>
      )}
      <StaleMark state={state} />
    </div>
  );
}

function DataNotice({ sources }: { sources: DashboardPageState["sources"] }) {
  const missing = new Set<string>();
  const stale = new Set<string>();
  let since = Number.POSITIVE_INFINITY;
  for (const [key, source] of Object.entries(sources) as [SourceKey, SourceState][]) {
    if (source.status === "error") missing.add(SOURCE_LABELS[key]);
    if (source.status === "stale") {
      stale.add(SOURCE_LABELS[key]);
      since = Math.min(since, source.since);
    }
  }
  return (
    <div role="status">
      {missing.size + stale.size > 0 && (
        <div className="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2.5 text-sm">
          <TriangleAlertIcon className="mt-0.5 size-4 shrink-0 text-amber-800 dark:text-amber-400" />
          <div className="min-w-0">
            <p className="font-medium">{t("Some dashboard data is missing or out of date")}</p>
            {missing.size > 0 && (
              <p className="text-muted-foreground">
                {t("Could not load: {names}. These values are unknown, not zero.", { names: [...missing].join(", ") })}
              </p>
            )}
            {stale.size > 0 && (
              <p className="text-muted-foreground">
                {t("Not updated since {time}: {names}", { time: fmtTime(since), names: [...stale].join(", ") })}
              </p>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function SectionTitle({
  icon: Icon,
  children,
  sub,
  state,
}: {
  icon: React.ElementType;
  children: React.ReactNode;
  sub?: React.ReactNode;
  state?: SourceState;
}) {
  return (
    <div className="mb-3 flex items-center justify-between">
      <div className="flex items-center gap-1.5 text-xs font-semibold">
        <Icon className="size-3.5 text-muted-foreground" />
        {children}
        {state && <StaleMark state={state} />}
      </div>
      {sub && <span className="text-xs text-muted-foreground">{sub}</span>}
    </div>
  );
}

// ── page ─────────────────────────────────────────────────────────────────────

export default function DashboardPage() {
  // The sidebar's company switcher narrows the finding-derived panels to that
  // company (server-side `company` filter). Undefined means all companies.
  const company = useActiveCompany();
  const [state, dispatch] = React.useReducer(dashboardPageReducer, initialDashboardPageState);
  const { tasks, live, system, sources, tokenView } = state;
  const { findings, findingCounts, stats, settings, pending, activity, convTokens } = live;
  const { assetCounts, llmProfiles, usageStats } = system;
  const { exchanges: traffic, count: trafficCount } = system.traffic;
  const { version: tokenVersion, tab: tokenTab, days: tokenDays } = tokenView;

  // The task list is the most expensive dashboard source. Poll it independently
  // so a large history cannot hold back every other dashboard panel.
  React.useEffect(() => {
    let alive = true;
    let loading = false;
    let signature = "";
    let failed = false;
    const load = async () => {
      if (loading) return;
      loading = true;
      try {
        const tr = await withTimeout(api.tasks());
        if (!alive) return;
        const nextSignature = JSON.stringify(tr.tasks);
        // An unchanged list is not dispatched again, unless it has to clear a failed poll.
        if (nextSignature !== signature || failed) {
          signature = nextSignature;
          failed = false;
          dispatch({ type: "tasksLoaded", tasks: tr.tasks });
        }
      } catch {
        failed = true;
        if (alive) dispatch({ type: "sourcesFailed", keys: ["tasks"], at: Date.now() });
      } finally {
        loading = false;
      }
    };
    void load();
    const stopPolling = setVisibleInterval(load, 5000);
    return () => {
      alive = false;
      stopPolling();
    };
  }, []);

  // The remaining fast sources stay batched so one poll causes a single render.
  React.useEffect(() => {
    dispatch({ type: "companyChanged" });
    let alive = true;
    let loading = false;
    const load = async () => {
      if (loading) return;
      loading = true;
      const { loaded, failed } = await settle({
        findings: api.findingsPage({ page: 1, pageSize: 8, sort: "time", company }).then((r) => r.items ?? []),
        findingCounts: loadFindingCounts(company),
        stats: api.stats(),
        settings: api.settings(),
        pending: api.interceptPending(),
        activity: api.activity(undefined, { limit: 30 }).then((r) => r.items),
        convTokens: api.conversationTokens(),
      });
      loading = false;
      if (!alive) return;
      dispatch({ type: "liveLoaded", live: loaded });
      if (failed.length) dispatch({ type: "sourcesFailed", keys: failed, at: Date.now() });
    };
    void load();
    const stopPolling = setVisibleInterval(load, 5000);
    return () => {
      alive = false;
      stopPolling();
    };
  }, [company]);

  // slow poll: traffic, assets, LLM profiles and usage (every 15s)
  React.useEffect(() => {
    let alive = true;
    const load = async () => {
      const { loaded, failed } = await settle({
        traffic: api.traffic(0, 50).then((r) => ({ exchanges: r.exchanges ?? [], count: r.count ?? null })),
        assetCounts: api.assetCounts().then((r) => r ?? {}),
        llmProfiles: api.llmProfiles(),
        usageStats: api.usageStats(365),
      });
      if (!alive) return;
      dispatch({ type: "systemLoaded", system: loaded });
      if (failed.length) dispatch({ type: "sourcesFailed", keys: failed, at: Date.now() });
    };
    void load();
    const stopPolling = setVisibleInterval(load, 15000);
    return () => {
      alive = false;
      stopPolling();
    };
  }, []);

  // ── derived ───────────────────────────────────────────────────────────────

  const tasksByStatus = React.useMemo(() => {
    const m: Record<string, number> = {};
    for (const t of tasks) m[t.status] = (m[t.status] ?? 0) + 1;
    return m;
  }, [tasks]);

  const sortedTasks = React.useMemo(
    () =>
      [...tasks]
        .sort((a, b) => (b.last_activity_unix ?? b.created_unix ?? 0) - (a.last_activity_unix ?? a.created_unix ?? 0))
        .slice(0, 5),
    [tasks],
  );

  const recentActivity = React.useMemo(
    () =>
      [...activity]
        .filter((a) => a.kind !== "usage")
        .sort((a, b) => b.seq - a.seq)
        .slice(0, 6),
    [activity],
  );

  const totalAssets = React.useMemo(() => Object.values(assetCounts).reduce((a, b) => a + b, 0), [assetCounts]);

  // asset type breakdown
  const assetByType = React.useMemo(() => {
    return Object.entries(assetCounts)
      .filter(([, n]) => n > 0)
      .sort(([, a], [, b]) => b - a)
      .slice(0, 8);
  }, [assetCounts]);

  const assetMax = assetByType[0]?.[1] ?? 1;

  // traffic status code breakdown
  const trafficByCodes = React.useMemo(() => {
    const m: Record<number, number> = {};
    for (const e of traffic) {
      const bucket = Math.floor(e.status / 100) * 100;
      m[bucket] = (m[bucket] ?? 0) + 1;
    }
    return Object.entries(m)
      .sort(([a], [b]) => Number(a) - Number(b))
      .map(([code, n]) => ({ code: Number(code), n }));
  }, [traffic]);

  const trafficMax = Math.max(...trafficByCodes.map((x) => x.n), 1);
  const recentTraffic = [...traffic].sort((a, b) => Date.parse(b.ts) - Date.parse(a.ts)).slice(0, 5);

  // system
  const activeProfile = llmProfiles.find((p) => p.is_default);
  const pendingCount = pending.length;

  const tasksState = sourceState(sources, "tasks");
  const countsState = sourceState(sources, "findingCounts");
  const findingsState = sourceState(sources, "findings");
  const assetsState = sourceState(sources, "assetCounts");
  const trafficState = sourceState(sources, "traffic");
  const settingsState = sourceState(sources, "settings");
  const statsState = sourceState(sources, "stats");
  const activityState = sourceState(sources, "activity");
  const pendingState = sourceState(sources, "pending");
  const tokenState =
    tokenVersion === "new"
      ? sourceState(sources, "usageStats", "llmProfiles")
      : sourceState(sources, "tasks", "convTokens", "llmProfiles");

  // ── token stats per LLM profile ──────────────────────────────────────────
  // tasks whose llm_profile_id is null/undefined used the active default profile
  const defaultProfileId = activeProfile ? Number(activeProfile.id) : null;

  // profile name → id, mapping llm_usage profile_name to the existing profile tabs.
  const profileIdByName = React.useMemo(() => {
    const m = new Map<string, number>();
    for (const p of llmProfiles) m.set(p.name, Number(p.id));
    return m;
  }, [llmProfiles]);

  type Bucket = { input: number; output: number; cacheRead: number; cacheWrite: number; taskCount: number };

  // Old: bucketed by profile (task.tokens from activity + conversation usage).
  const tokenByProfileOld = React.useMemo<Map<number | null, Bucket>>(() => {
    const m = new Map<number | null, Bucket>();
    const fold = (key: number | null, inp: number, out: number, cr: number, cw: number, addTask: boolean) => {
      const prev = m.get(key) ?? { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, taskCount: 0 };
      m.set(key, {
        input: prev.input + inp,
        output: prev.output + out,
        cacheRead: prev.cacheRead + cr,
        cacheWrite: prev.cacheWrite + cw,
        taskCount: prev.taskCount + (addTask ? 1 : 0),
      });
    };
    for (const t of tasks) {
      fold(
        t.llm_profile_id ?? defaultProfileId,
        t.tokens?.input_tokens ?? 0,
        t.tokens?.output_tokens ?? 0,
        t.tokens?.cache_read_tokens ?? 0,
        t.tokens?.cache_write_tokens ?? 0,
        true,
      );
    }
    for (const c of convTokens) {
      fold(
        c.llm_profile_id ?? defaultProfileId,
        c.input_tokens,
        c.output_tokens,
        c.cache_read_tokens,
        c.cache_write_tokens,
        false,
      );
    }
    return m;
  }, [tasks, convTokens, defaultProfileId]);

  // New: bucketed by profile (from the llm_usage global aggregate, exact per call).
  const tokenByProfileNew = React.useMemo<Map<number | null, Bucket>>(() => {
    const m = new Map<number | null, Bucket>();
    for (const p of usageStats?.by_profile ?? []) {
      // No matching profile (renamed/deleted/empty name) → falls into the default bucket, still counted in "All".
      const key = profileIdByName.get(p.profile_name) ?? defaultProfileId;
      const prev = m.get(key) ?? { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, taskCount: 0 };
      m.set(key, {
        input: prev.input + p.input_tokens,
        output: prev.output + p.output_tokens,
        cacheRead: prev.cacheRead + p.cache_read_tokens,
        cacheWrite: prev.cacheWrite + p.cache_write_tokens,
        taskCount: prev.taskCount + p.tasks,
      });
    }
    return m;
  }, [usageStats, profileIdByName, defaultProfileId]);

  const tokenByProfile = tokenVersion === "new" ? tokenByProfileNew : tokenByProfileOld;

  const displayedTokens = React.useMemo(() => {
    if (tokenTab === "all") {
      let input = 0,
        output = 0,
        cacheRead = 0,
        cacheWrite = 0,
        taskCount = 0;
      for (const v of tokenByProfile.values()) {
        input += v.input;
        output += v.output;
        cacheRead += v.cacheRead;
        cacheWrite += v.cacheWrite;
        taskCount += v.taskCount;
      }
      return { input, output, cacheRead, cacheWrite, taskCount };
    }
    const v = tokenByProfile.get(tokenTab as number | null);
    return v
      ? { input: v.input, output: v.output, cacheRead: v.cacheRead, cacheWrite: v.cacheWrite, taskCount: v.taskCount }
      : { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, taskCount: 0 };
  }, [tokenTab, tokenByProfile]);

  const cutoff = firstTokenDay(tokenDays);

  // Old daily: buckets each task/conversation's total by its creation date (approximate, not real daily spend).
  const dailyTokenDataOld = React.useMemo(() => {
    const m = new Map<string, { input: number; output: number; cacheRead: number }>();
    const fold = (date: string, inp: number, out: number, cr: number) => {
      if (date < cutoff) return;
      const prev = m.get(date) ?? { input: 0, output: 0, cacheRead: 0 };
      m.set(date, { input: prev.input + inp, output: prev.output + out, cacheRead: prev.cacheRead + cr });
    };
    for (const t of tasks) {
      if (tokenTab !== "all" && (t.llm_profile_id ?? defaultProfileId) !== tokenTab) continue;
      fold(
        t.created_at.slice(0, 10),
        t.tokens?.input_tokens ?? 0,
        t.tokens?.output_tokens ?? 0,
        t.tokens?.cache_read_tokens ?? 0,
      );
    }
    for (const c of convTokens) {
      if (tokenTab !== "all" && (c.llm_profile_id ?? defaultProfileId) !== tokenTab) continue;
      fold(c.created_at.slice(0, 10), c.input_tokens, c.output_tokens, c.cache_read_tokens);
    }
    return [...m.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([date, v]) => ({ date: date.slice(5), ...tokenSegments(v) }));
  }, [tasks, convTokens, cutoff, tokenTab, defaultProfileId]);

  // New daily: real daily spend from llm_usage (ts is the actual call time).
  const dailyTokenDataNew = React.useMemo(() => {
    const m = new Map<string, { input: number; output: number; cacheRead: number }>();
    for (const d of usageStats?.daily ?? []) {
      if (d.date < cutoff) continue;
      if (tokenTab !== "all" && (profileIdByName.get(d.profile_name) ?? defaultProfileId) !== tokenTab) continue;
      const prev = m.get(d.date) ?? { input: 0, output: 0, cacheRead: 0 };
      m.set(d.date, {
        input: prev.input + d.input_tokens,
        output: prev.output + d.output_tokens,
        cacheRead: prev.cacheRead + d.cache_read_tokens,
      });
    }
    return [...m.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([date, v]) => ({ date: date.slice(5), ...tokenSegments(v) }));
  }, [usageStats, cutoff, tokenTab, profileIdByName, defaultProfileId]);

  const dailyTokenData = tokenVersion === "new" ? dailyTokenDataNew : dailyTokenDataOld;

  // activity kind label
  function kindLabel(a: Activity): string {
    if (a.kind === "tool_use") return a.tool ?? t("tool_use");
    if (a.kind === "tool_result") return t("tool_result");
    return t(a.kind);
  }

  function workerColor(w: string): string {
    if (w === "planner") return "text-violet-700 dark:text-violet-400";
    if (w === "mainagent") return "text-cyan-700 dark:text-cyan-400";
    return "text-blue-700 dark:text-blue-400";
  }

  function workerBg(w: string): string {
    if (w === "planner") return "bg-violet-500/10 text-violet-700 dark:text-violet-400 border-violet-500/20";
    if (w === "mainagent") return "bg-cyan-500/10 text-cyan-700 dark:text-cyan-400 border-cyan-500/20";
    return "bg-blue-500/10 text-blue-700 dark:text-blue-400 border-blue-500/20";
  }

  // ── render ────────────────────────────────────────────────────────────────

  return (
    <div className="flex flex-1 flex-col gap-4 pb-6">
      {/* ── Header ── */}
      <div>
        <div>
          <h1 className="text-xl font-semibold tracking-tight">{t("Overview")}</h1>
          <p className="text-sm text-muted-foreground">{t("System-wide status · live refresh")}</p>
        </div>
      </div>

      <DataNotice sources={sources} />

      {/* ── Row 1: 5 stat cards ── */}
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
        {/* Active tasks */}
        <Card className="gap-1 [--card-spacing:--spacing(4)]">
          <CardHeader className="pb-0">
            <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <TargetIcon className="size-3" /> {t("Active tasks")}
            </div>
            <StatValue state={tasksState}>
              <span className="text-2xl font-semibold tabular-nums">{tasksByStatus.running ?? 0}</span>
              <span className="text-xs text-muted-foreground">/ {tasks.length}</span>
            </StatValue>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-x-2.5 gap-y-0.5 text-xs">
            {(tasksByStatus.running ?? 0) > 0 && (
              <span className="text-blue-700 dark:text-blue-400">
                {t("Exploring {count}", { count: tasksByStatus.running })}
              </span>
            )}
            {(tasksByStatus.paused ?? 0) > 0 && (
              <span className="text-amber-700 dark:text-amber-400">
                {t("Paused {count}", { count: tasksByStatus.paused })}
              </span>
            )}
            {(tasksByStatus.done ?? 0) > 0 && (
              <span className="text-emerald-700 dark:text-emerald-400">
                {t("Completed {count}", { count: tasksByStatus.done })}
              </span>
            )}
            {!known(tasksState) && <Unknown state={tasksState} />}
            {known(tasksState) && tasks.length === 0 && <span className="text-muted-foreground">{t("No tasks")}</span>}
          </CardContent>
        </Card>

        {/* Confirmed findings */}
        <Card className="gap-1 [--card-spacing:--spacing(4)]">
          <CardHeader className="pb-0">
            <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <BugIcon className="size-3" /> {t("Confirmed findings")}
            </div>
            <StatValue state={countsState}>
              <span className="text-2xl font-semibold tabular-nums">{findingCounts.total}</span>
            </StatValue>
          </CardHeader>
          <CardContent className="flex flex-wrap gap-2.5 text-xs">
            {known(countsState) ? (
              <>
                <span className="text-rose-700 dark:text-rose-400">
                  {t("Critical {count}", { count: findingCounts.critical })}
                </span>
                <span className="text-red-700 dark:text-red-400">
                  {t("High {count}", { count: findingCounts.high })}
                </span>
                <span className="text-amber-700 dark:text-amber-400">
                  {t("Medium {count}", { count: findingCounts.medium })}
                </span>
                <span className="text-slate-700 dark:text-slate-400">
                  {t("Low {count}", { count: findingCounts.low })}
                </span>
              </>
            ) : (
              <Unknown state={countsState} />
            )}
          </CardContent>
        </Card>

        {/* Asset nodes */}
        <Card className="gap-1 [--card-spacing:--spacing(4)]">
          <CardHeader className="pb-0">
            <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <NetworkIcon className="size-3" /> {t("Asset nodes")}
            </div>
            <StatValue state={assetsState}>
              <span className="text-2xl font-semibold tabular-nums">{totalAssets}</span>
            </StatValue>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            {known(assetsState) ? t("Shared across tasks") : <Unknown state={assetsState} />}
          </CardContent>
        </Card>

        {/* Traffic exchanges */}
        <Card className="gap-1 [--card-spacing:--spacing(4)]">
          <CardHeader className="pb-0">
            <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <ActivityIcon className="size-3" /> {t("Traffic exchanges")}
            </div>
            <StatValue state={trafficState}>
              <span className="text-2xl font-semibold tabular-nums">{trafficCount ?? "—"}</span>
            </StatValue>
          </CardHeader>
          <CardContent className="flex items-center gap-1.5 text-xs text-muted-foreground">
            {!known(settingsState) || !known(trafficState) ? (
              <Unknown state={sourceState(sources, "traffic", "settings")} />
            ) : settings?.traffic_capture ? (
              <>
                <LiveDot />
                <span>{t("Recording")}</span>
              </>
            ) : (
              <Link href="/system/settings" className="text-amber-700 dark:text-amber-400 hover:underline">
                {t("Capture is off · required for provable findings")}
              </Link>
            )}
          </CardContent>
        </Card>

        {/* LLM usage */}
        <Card className="gap-1 [--card-spacing:--spacing(4)]">
          <CardHeader className="pb-0">
            <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <ZapIcon className="size-3" /> {t("Token usage")}
            </div>
            <StatValue state={tokenState}>
              <span className="text-2xl font-semibold tabular-nums">
                {formatTokens(displayedTokens.input + displayedTokens.output)}
              </span>
            </StatValue>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            {known(tokenState) ? (
              t("In {input} (incl. cache {cache}) · Out {output}", {
                input: formatTokens(displayedTokens.input),
                cache: formatTokens(displayedTokens.cacheRead),
                output: formatTokens(displayedTokens.output),
              })
            ) : (
              <Unknown state={tokenState} />
            )}
          </CardContent>
        </Card>
      </div>

      {/* ── Row 2: LLM token usage ── */}
      <Card className="p-4">
        {/* Header */}
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-1.5 text-xs font-semibold">
            <ZapIcon className="size-3.5 text-muted-foreground" />
            {t("LLM token usage")}
            {/* Data source toggle: old = activity stats (includes historical tasks), new = the llm_usage metering ledger (more accurate, only covers data since it was enabled) */}
            <div className="ms-1 flex gap-0.5 rounded-md border bg-muted/30 p-0.5">
              {(
                [
                  { v: "old", label: t("Old") },
                  { v: "new", label: t("New") },
                ] as const
              ).map(({ v, label }) => (
                <button
                  type="button"
                  key={v}
                  aria-pressed={tokenVersion === v}
                  onClick={() => dispatch({ type: "tokenViewChanged", patch: { version: v } })}
                  title={
                    v === "new"
                      ? t(
                          "New: from the llm_usage metering ledger, exact per call and including aborted runs; only covers data since it was enabled",
                        )
                      : t(
                          "Old: from activity stats (includes historical tasks); aborted runs are not counted and it cannot break down by model",
                        )
                  }
                  className={cn(
                    "rounded px-2 py-0.5 text-xs font-medium transition-colors",
                    tokenVersion === v
                      ? "bg-background text-foreground shadow-sm"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {label}
                </button>
              ))}
            </div>
            <span className="text-xs font-normal text-muted-foreground">
              {tokenVersion === "new" ? "llm_usage" : "activity"}
            </span>
          </div>
          {/* Profile tabs */}
          <div className="flex flex-wrap items-center gap-1">
            <button
              type="button"
              aria-pressed={tokenTab === "all"}
              onClick={() => dispatch({ type: "tokenViewChanged", patch: { tab: "all" } })}
              className={cn(
                "rounded-md px-2.5 py-1 text-xs font-medium transition-colors",
                tokenTab === "all"
                  ? "bg-foreground text-background"
                  : "bg-muted/30 text-muted-foreground hover:text-foreground",
              )}
            >
              {t("All")}
            </button>
            {llmProfiles.map((p) => {
              const key = Number(p.id);
              const hasData = tokenByProfile.has(key) || (p.is_default && tokenByProfile.has(defaultProfileId));
              const resolvedKey = tokenByProfile.has(key) ? key : p.is_default ? defaultProfileId : key;
              return (
                <button
                  type="button"
                  key={p.id}
                  aria-pressed={tokenTab === resolvedKey}
                  onClick={() => dispatch({ type: "tokenViewChanged", patch: { tab: resolvedKey } })}
                  className={cn(
                    "flex items-center gap-1 rounded-md px-2.5 py-1 text-xs font-medium transition-colors",
                    tokenTab === resolvedKey
                      ? "bg-foreground text-background"
                      : "bg-muted/30 text-muted-foreground hover:text-foreground",
                    !hasData && "opacity-40",
                  )}
                >
                  {p.name}
                  {p.is_default && (
                    <span
                      className={cn(
                        "rounded px-1 py-0 text-xs",
                        tokenTab === resolvedKey
                          ? "bg-background/20 text-background"
                          : "bg-emerald-500/20 text-emerald-700 dark:text-emerald-400",
                      )}
                    >
                      {t("Default")}
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        </div>

        {/* Body: metrics left + bar chart right */}
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-[220px_1fr]">
          {/* Left: key metrics */}
          <div className="flex flex-col gap-4">
            {/* Total */}
            <div>
              <div className="text-xs text-muted-foreground">{t("Total (input+output)")}</div>
              <div className="mt-0.5 text-3xl font-bold tabular-nums tracking-tight">
                {known(tokenState) ? formatTokens(displayedTokens.input + displayedTokens.output) : "—"}
              </div>
              <div className="mt-0.5 text-xs text-muted-foreground">
                {known(tokenState) ? (
                  t("{count} tasks", { count: displayedTokens.taskCount })
                ) : (
                  <Unknown state={tokenState} />
                )}
              </div>
            </div>

            {/* Per-type bars */}
            <div className="space-y-3">
              {(() => {
                // input already includes cache; split into three non-overlapping segments: uncached input + cache hits + output = total.
                const total = displayedTokens.input + displayedTokens.output;
                const segments = tokenSegments(displayedTokens);
                return [
                  {
                    label: t("Input (uncached)"),
                    value: segments.uncached,
                    barColor: dailyTrendConfig.uncached.color,
                    text: "text-blue-700 dark:text-blue-400",
                  },
                  {
                    label: t("Cache hits"),
                    value: segments.cacheRead,
                    barColor: dailyTrendConfig.cacheRead.color,
                    text: "text-emerald-700 dark:text-emerald-400",
                  },
                  {
                    label: t("Output"),
                    value: segments.output,
                    barColor: dailyTrendConfig.output.color,
                    text: "text-violet-700 dark:text-violet-400",
                  },
                ].map(({ label, value, barColor, text }) => {
                  const pct = total > 0 ? (value / total) * 100 : 0;
                  return (
                    <div key={label}>
                      <div className="mb-1 flex items-center justify-between text-xs">
                        <span className="text-muted-foreground">{label}</span>
                        <span className={cn("font-mono font-semibold tabular-nums", text)}>
                          {known(tokenState) ? formatTokens(value) : "—"}
                        </span>
                      </div>
                      <div className="h-1.5 overflow-hidden rounded-full bg-muted">
                        <div
                          className="h-full rounded-full transition-all duration-500"
                          style={{ width: `${pct}%`, background: barColor }}
                        />
                      </div>
                    </div>
                  );
                });
              })()}
            </div>

            {/* Cache hit rate */}
            {(() => {
              // input already includes cache → hit rate = cache hits / total input.
              const denominator = displayedTokens.input;
              const hitPct = denominator > 0 ? Math.round((displayedTokens.cacheRead / denominator) * 100) : null;
              return (
                <div className="flex items-center justify-between rounded-lg border bg-muted/20 px-3 py-2 text-xs">
                  <span className="text-muted-foreground">{t("Cache hit rate")}</span>
                  <span
                    className={cn(
                      "font-semibold tabular-nums",
                      hitPct === null
                        ? "text-muted-foreground"
                        : hitPct > 50
                          ? "text-emerald-700 dark:text-emerald-400"
                          : "text-amber-700 dark:text-amber-400",
                    )}
                  >
                    {hitPct === null ? "—" : `${hitPct}%`}
                  </span>
                </div>
              );
            })()}
          </div>

          {/* Right: daily bar chart */}
          <div className="flex min-h-0 flex-col">
            <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground">
                {(["uncached", "cacheRead", "output"] as const).map((k) => (
                  <span key={k} className="flex items-center gap-1">
                    <span
                      className="inline-block size-2 rounded-sm"
                      style={{ background: dailyTrendConfig[k].color }}
                    />
                    {dailyTrendConfig[k].label}
                  </span>
                ))}
              </div>
              <div className="flex gap-0.5 rounded-md border bg-muted/30 p-0.5">
                {(
                  [
                    { days: 7, label: t("7d") },
                    { days: 30, label: t("30d") },
                    { days: 90, label: t("3mo") },
                    { days: 180, label: t("6mo") },
                    { days: 365, label: t("1y") },
                  ] as const
                ).map(({ days, label }) => (
                  <button
                    type="button"
                    key={days}
                    aria-pressed={tokenDays === days}
                    onClick={() => dispatch({ type: "tokenViewChanged", patch: { days } })}
                    className={cn(
                      "rounded px-2.5 py-0.5 text-xs font-medium transition-colors",
                      tokenDays === days
                        ? "bg-background text-foreground shadow-sm"
                        : "text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            {dailyTokenData.length === 0 ? (
              <div
                className="flex flex-1 items-center justify-center rounded-lg border bg-muted/10 text-xs text-muted-foreground"
                style={{ minHeight: 180 }}
              >
                {known(tokenState) ? t("No data") : <Unknown state={tokenState} />}
              </div>
            ) : (
              <ChartContainer config={dailyTrendConfig} className="h-[200px] w-full">
                <BarChart data={dailyTokenData} margin={{ top: 4, right: 4, bottom: 0, left: 0 }} maxBarSize={40}>
                  <CartesianGrid vertical={false} />
                  <XAxis
                    dataKey="date"
                    tickLine={false}
                    axisLine={false}
                    tick={{ fontSize: 12 }}
                    tickMargin={6}
                    interval="preserveStartEnd"
                  />
                  <YAxis
                    tickFormatter={(v) => formatTokens(Number(v))}
                    tickLine={false}
                    axisLine={false}
                    tick={{ fontSize: 12 }}
                    width={44}
                  />
                  <ChartTooltip
                    cursor={false}
                    content={
                      <ChartTooltipContent
                        indicator="line"
                        formatter={(value, name) => (
                          <div className="flex w-full items-center justify-between gap-4">
                            <span>
                              {(dailyTrendConfig as Record<string, { label: string }>)[String(name)]?.label ??
                                String(name)}
                            </span>
                            <span className="font-mono font-semibold tabular-nums">{formatTokens(Number(value))}</span>
                          </div>
                        )}
                      />
                    }
                  />
                  <Bar dataKey="uncached" stackId="1" fill="var(--color-uncached)" />
                  <Bar dataKey="cacheRead" stackId="1" fill="var(--color-cacheRead)" />
                  <Bar dataKey="output" stackId="1" fill="var(--color-output)" radius={[4, 4, 0, 0]} />
                </BarChart>
              </ChartContainer>
            )}
          </div>
        </div>
      </Card>

      {/* ── Row 3: Activity feed | Findings ── */}
      <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
        {/* Activity feed */}
        <Card className="p-4">
          <div className="mb-3 flex items-center justify-between">
            <div className="flex items-center gap-1.5 text-xs font-semibold">
              <ActivityIcon className="size-3.5 text-muted-foreground" />
              {t("Activity feed")}
            </div>
            <div className="flex items-center gap-2">
              <StaleMark state={activityState} />
              {known(activityState) && (
                <span className="text-xs text-muted-foreground">
                  {t("Latest {count}", { count: activity.filter((a) => a.kind !== "usage").length })}
                </span>
              )}
              <Link
                href="/function/tasks"
                className="flex items-center gap-0.5 text-xs text-muted-foreground hover:text-foreground"
              >
                {t("View tasks")} <ArrowUpRightIcon className="size-3" />
              </Link>
            </div>
          </div>

          <div className="mb-2.5 flex flex-wrap gap-1.5">
            {(["tool_use", "tool_result", "text", "thinking", "result"] as const).map((kind) => {
              const count = activity.filter((a) => a.kind === kind).length;
              if (count === 0) return null;
              return (
                <span key={kind} className="rounded border bg-muted/20 px-1.5 py-0.5 text-xs text-muted-foreground">
                  {t(kind)} <strong className="text-foreground/70">{count}</strong>
                </span>
              );
            })}
          </div>

          <div className="divide-y">
            {recentActivity.length === 0 ? (
              <div className="py-4 text-center text-xs text-muted-foreground">
                {known(activityState) ? t("No activity records") : <Unknown state={activityState} />}
              </div>
            ) : (
              recentActivity.map((a) => (
                <div key={a.seq} className="flex gap-2.5 py-2">
                  <span
                    className={cn(
                      "shrink-0 self-start rounded border px-1.5 py-0.5 font-mono text-xs",
                      workerBg(a.worker),
                    )}
                  >
                    {a.worker}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="text-xs font-medium">{kindLabel(a)}</div>
                    <div className="mt-0.5 truncate text-xs text-muted-foreground">{a.summary}</div>
                  </div>
                  <div className="shrink-0 text-end">
                    <Badge variant="outline" className="px-1.5 py-0 text-xs text-muted-foreground">
                      {t(a.kind)}
                    </Badge>
                    <div className="mt-0.5 text-xs tabular-nums text-muted-foreground">{fmtRel(a.ts)}</div>
                  </div>
                </div>
              ))
            )}
          </div>
        </Card>

        {/* Findings */}
        <Card className="p-4">
          <div className="mb-3 flex items-center justify-between">
            <div className="flex items-center gap-1.5 text-xs font-semibold">
              <BugIcon className="size-3.5 text-muted-foreground" />
              {t("Findings")}
              <StaleMark state={findingsState} />
            </div>
            <Link
              href="/function/findings"
              className="flex items-center gap-0.5 text-xs text-muted-foreground hover:text-foreground"
            >
              {t("All")} <ArrowUpRightIcon className="size-3" />
            </Link>
          </div>

          <div className="divide-y">
            {findings.length === 0 ? (
              <div className="py-4 text-center text-xs text-muted-foreground">
                {known(findingsState) ? t("No findings") : <Unknown state={findingsState} />}
              </div>
            ) : (
              findings.map((f) => (
                <div key={f.id} className="flex items-start gap-2 py-2">
                  <StatusBadge domain="severity" value={f.severity} className="mt-0.5 shrink-0 px-1.5 py-0 text-xs" />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="text-xs font-semibold">{f.vulnclass}</span>
                      {f.task_description && (
                        <span className="truncate text-xs text-muted-foreground">{f.task_description}</span>
                      )}
                    </div>
                    <div className="mt-0.5 line-clamp-2 text-xs leading-snug text-muted-foreground">{f.summary}</div>
                  </div>
                  <span className="shrink-0 text-xs tabular-nums text-muted-foreground">{fmtRel(f.ts)}</span>
                </div>
              ))
            )}
          </div>
        </Card>
      </div>

      {/* ── Row 4: Task table ── */}
      <Card className="overflow-hidden p-0">
        <div className="flex items-center justify-between border-b px-4 py-3">
          <div className="flex items-center gap-1.5 text-xs font-semibold">
            <ClockIcon className="size-3.5 text-muted-foreground" />
            {t("Tasks")}
          </div>
          <div className="flex items-center gap-2">
            <StaleMark state={tasksState} />
            {known(tasksState) && (
              <span className="text-xs text-muted-foreground">{t("{count} tasks", { count: tasks.length })}</span>
            )}
            <Link
              href="/function/tasks"
              className="flex items-center gap-0.5 text-xs text-muted-foreground hover:text-foreground"
            >
              {t("All")} <ArrowUpRightIcon className="size-3" />
            </Link>
          </div>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-xs">
            <thead>
              <tr className="border-b">
                {["Task", "Status", "Engine", "Goal progress", "In flight", "Last activity"].map((h) => (
                  <th
                    key={h}
                    className="px-4 py-2 text-start text-xs font-semibold uppercase tracking-widest text-muted-foreground first:ps-4"
                  >
                    {t(h)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {sortedTasks.length === 0 ? (
                <tr>
                  <td colSpan={6} className="px-4 py-6 text-center text-xs text-muted-foreground">
                    {known(tasksState) ? t("No tasks") : <Unknown state={tasksState} />}
                  </td>
                </tr>
              ) : (
                sortedTasks.map((t) => {
                  const goalsPct = t.goals_total ? Math.round(((t.goals_met ?? 0) / t.goals_total) * 100) : null;
                  return (
                    <tr key={t.id} className="border-b last:border-0 transition-colors hover:bg-muted/30">
                      <td className="max-w-xs px-4 py-3">
                        <Link href={`/function/tasks/detail?id=${t.id}`} className="group flex flex-col">
                          <span className="truncate font-medium group-hover:underline">{t.description}</span>
                          <span className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{t.id}</span>
                        </Link>
                      </td>
                      <td className="px-4 py-3">
                        <StatusBadge domain="task" value={t.status} dot className="px-1.5 py-0 text-xs" />
                      </td>
                      <td className="px-4 py-3">
                        <StatusBadge domain="engine" value={t.engine_mode ?? "idle"} className="px-1.5 py-0 text-xs" />
                      </td>
                      <td className="px-4 py-3">
                        {goalsPct !== null ? (
                          <div className="flex items-center gap-2">
                            <Progress value={goalsPct} className="h-1 w-14" />
                            <span className="tabular-nums text-muted-foreground">
                              {t.goals_met ?? 0}/{t.goals_total}
                            </span>
                          </div>
                        ) : (
                          <span className="text-muted-foreground">—</span>
                        )}
                      </td>
                      <td className="px-4 py-3 tabular-nums">
                        {(t.in_flight ?? 0) > 0 ? (
                          <span className="font-semibold">{t.in_flight}</span>
                        ) : (
                          <span className="text-muted-foreground">—</span>
                        )}
                      </td>
                      <td className="px-4 py-3 tabular-nums text-muted-foreground">
                        {fmtRel(t.last_activity_unix ?? t.created_unix)}
                      </td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>
      </Card>

      {/* ── Row 5: Asset distribution | Traffic status codes | Interception & pending approvals ── */}
      <div className="grid grid-cols-1 gap-3 lg:grid-cols-3">
        {/* Asset distribution */}
        <Card className="p-4">
          <SectionTitle icon={NetworkIcon} sub={known(assetsState) ? t("By type") : undefined} state={assetsState}>
            {t("Asset distribution")}
          </SectionTitle>

          {assetByType.length === 0 ? (
            <div className="py-6 text-center text-xs text-muted-foreground">
              {known(assetsState) ? t("No asset data") : <Unknown state={assetsState} />}
            </div>
          ) : (
            <div className="flex flex-col gap-2">
              {assetByType.map(([type, count]) => (
                <div key={type} className="flex items-center gap-2 text-xs">
                  <span className="w-20 shrink-0 truncate text-end text-xs text-muted-foreground">
                    {ASSET_TYPE_LABELS[type] ?? type}
                  </span>
                  <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted">
                    <div
                      className={cn("h-full rounded-full", ASSET_COLORS[type] ?? "bg-slate-400")}
                      style={{ width: `${(count / assetMax) * 100}%` }}
                    />
                  </div>
                  <span className="min-w-8 text-end tabular-nums">{count}</span>
                </div>
              ))}
            </div>
          )}

          <div className="mt-3 border-t pt-3 text-xs text-muted-foreground">
            {t("{count} nodes in total", { count: known(assetsState) ? totalAssets : "—" })}
          </div>
        </Card>

        {/* Traffic status codes */}
        <Card className="p-4">
          <SectionTitle
            icon={ActivityIcon}
            sub={known(trafficState) ? t("Latest {count}", { count: traffic.length }) : undefined}
            state={trafficState}
          >
            {t("Traffic status codes")}
          </SectionTitle>

          {/* bar chart */}
          {trafficByCodes.length === 0 ? (
            <div className="py-6 text-center text-xs text-muted-foreground">
              {known(trafficState) ? t("No traffic data") : <Unknown state={trafficState} />}
            </div>
          ) : (
            <>
              <div className="mb-3 flex items-end gap-2" style={{ height: 80 }}>
                {trafficByCodes.map(({ code, n }) => (
                  <div key={code} className="flex flex-1 flex-col items-center gap-1">
                    <span className="text-xs tabular-nums text-muted-foreground">{n}</span>
                    <div
                      className={cn("w-full min-h-1 rounded-sm", statusBg(code), "opacity-80")}
                      style={{ height: Math.max(4, (n / trafficMax) * 36) }}
                    />
                    <span className={cn("text-xs font-mono", statusColor(code))}>{code}</span>
                  </div>
                ))}
              </div>

              <div className="border-t pt-2.5">
                <div className="mb-1.5 text-xs text-muted-foreground">{t("Recent requests")}</div>
                <div className="flex flex-col gap-1.5">
                  {recentTraffic.map((e) => (
                    <div key={e.id} className="flex items-center gap-1.5 text-xs">
                      <span
                        className={cn(
                          "shrink-0 rounded border px-1 py-0 font-mono text-xs",
                          e.method === "GET"
                            ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400"
                            : "border-blue-500/30 bg-blue-500/10 text-blue-700 dark:text-blue-400",
                        )}
                      >
                        {e.method}
                      </span>
                      <span className="min-w-0 flex-1 truncate text-muted-foreground">
                        {e.host}
                        {e.url.replace(/^https?:\/\/[^/]+/, "").substring(0, 30)}
                      </span>
                      <span className={cn("shrink-0 font-mono text-xs", statusColor(e.status))}>{e.status}</span>
                    </div>
                  ))}
                </div>
              </div>
            </>
          )}
        </Card>

        {/* System status & pending approvals */}
        <Card className="p-4">
          <SectionTitle icon={ShieldCheckIcon}>{t("System status")}</SectionTitle>

          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between rounded-lg border bg-muted/20 px-3 py-2">
              <div className="text-xs text-muted-foreground">{t("LLM config")}</div>
              {known(statsState) ? (
                <Badge
                  variant="outline"
                  className={cn(
                    "text-xs",
                    stats?.llm_configured
                      ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400"
                      : "border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-400",
                  )}
                >
                  {stats?.llm_configured ? t("Configured") : t("Not configured")}
                </Badge>
              ) : (
                <span className="text-xs">
                  <Unknown state={statsState} />
                </span>
              )}
            </div>

            <div className="rounded-lg border bg-muted/20 px-3 py-2">
              <div className="flex items-center justify-between">
                <div className="text-xs text-muted-foreground">{t("Traffic capture")}</div>
                {known(settingsState) ? (
                  <Badge
                    variant="outline"
                    className={cn(
                      "text-xs",
                      settings?.traffic_capture
                        ? "border-violet-500/30 bg-violet-500/10 text-violet-700 dark:text-violet-400"
                        : "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400",
                    )}
                  >
                    {settings?.traffic_capture ? t("On") : t("Off")}
                  </Badge>
                ) : (
                  <span className="text-xs">
                    <Unknown state={settingsState} />
                  </span>
                )}
              </div>
              {settings && !settings.traffic_capture && (
                <p className="mt-1.5 text-xs leading-relaxed text-amber-700 dark:text-amber-400">
                  {t(
                    "Traffic capture is off: findings stay recorded, but captured HTTP traffic is required for provable findings.",
                  )}{" "}
                  <Link href="/system/settings" className="underline">
                    {t("Enable in settings")}
                  </Link>
                </p>
              )}
            </div>

            {activeProfile && (
              <div className="flex items-center justify-between rounded-lg border bg-muted/20 px-3 py-2">
                <div className="text-xs text-muted-foreground">{t("Active model")}</div>
                <span className="font-mono text-xs">{activeProfile.model}</span>
              </div>
            )}
          </div>

          {/* pending approvals */}
          {pendingCount > 0 && (
            <div className="mt-3">
              <div className="mb-1.5 text-xs font-medium text-amber-700 dark:text-amber-400">
                {t("Pending approvals ({count})", { count: pendingCount })} <StaleMark state={pendingState} />
              </div>
              <div className="flex flex-col gap-1.5">
                {pending.slice(0, 3).map((p) => (
                  <Link
                    key={p.id}
                    href="/system/intercept/approvals"
                    className="flex items-center justify-between rounded-lg border border-amber-500/20 bg-amber-500/5 px-2.5 py-2 hover:bg-amber-500/10"
                  >
                    <div className="min-w-0">
                      <div className="text-xs font-medium">{p.tool_name}</div>
                      <div className="text-xs text-muted-foreground">{p.agent_name}</div>
                    </div>
                    <ArrowUpRightIcon className="size-3 shrink-0 text-amber-700 dark:text-amber-400" />
                  </Link>
                ))}
                {pendingCount > 3 && (
                  <Link
                    href="/system/intercept/approvals"
                    className="text-center text-xs text-muted-foreground hover:text-foreground"
                  >
                    {t("{count} more…", { count: pendingCount - 3 })}
                  </Link>
                )}
              </div>
            </div>
          )}

          {pendingState.status === "error" && (
            <Link
              href="/system/intercept/approvals"
              className="mt-3 flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2.5 text-xs hover:bg-amber-500/15"
            >
              <TriangleAlertIcon className="mt-0.5 size-3.5 shrink-0 text-amber-800 dark:text-amber-400" />
              {t("Could not check for pending approvals. Agents may be waiting for a decision.")}
            </Link>
          )}

          {pendingState.status !== "error" && pendingCount === 0 && (
            <div className="mt-3 rounded-lg border bg-muted/10 px-3 py-3 text-center text-xs text-muted-foreground">
              {pendingState.status === "ok" && (
                <ShieldCheckIcon className="mx-auto mb-1 size-4 text-emerald-700 dark:text-emerald-400/50" />
              )}
              {pendingState.status === "loading" ? (
                <Unknown state={pendingState} />
              ) : (
                <>
                  {t("No pending interception approvals")} <StaleMark state={pendingState} />
                </>
              )}
            </div>
          )}
        </Card>
      </div>
    </div>
  );
}
