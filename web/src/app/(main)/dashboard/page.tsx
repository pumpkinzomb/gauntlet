"use client";

import * as React from "react";

import Link from "next/link";

import { ArrowUpRightIcon } from "lucide-react";

import { type Metric, MetricStrip } from "@/components/metric-strip";
import { PageHeader } from "@/components/page-header";
import { Panel } from "@/components/panel";
import { StatusText } from "@/components/status-text";
import { Progress } from "@/components/ui/progress";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatTokens } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import { displayEndReason, httpStatusTone, resolveTaskDisplayStatus } from "@/lib/status";
import type { Activity, FindingStatus, Severity } from "@/lib/types";
import { cn } from "@/lib/utils";
import { useActiveCompany } from "@/stores/company/company-store";

import { AttentionPanel } from "./_components/attention-panel";
import { DataNotice, EmptyRow, formatRelative, known, StaleMark, Unknown } from "./_components/source-state";
import { TokenUsagePanel } from "./_components/token-usage-panel";
import {
  dashboardPageReducer,
  type FindingCounts,
  initialDashboardPageState,
  type SourceKey,
  type SourceState,
  sourceState,
} from "./_state/dashboard-page.reducer";
import { dailyTokensNew, dailyTokensOld, firstTokenDay } from "./_state/token-chart";

const ASSET_TYPE_LABELS: Record<string, string> = {
  root_domain: t("Root domain"),
  ip: "IP",
  subdomain: t("Subdomain"),
  app: t("App"),
  service: t("Service"),
  endpoint: t("Endpoint"),
};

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
  const count = async (severity?: Severity, status: FindingStatus = "confirmed") =>
    (await api.findingsPage({ page: 1, pageSize: 1, status, severity, company })).total;
  const [total, critical, high, medium, low, pending] = await Promise.all([
    count(),
    count("critical"),
    count("high"),
    count("medium"),
    count("low"),
    count(undefined, "pending"),
  ]);
  return { total, critical, high, medium, low, pending };
}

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
        .sort(
          (a, b) =>
            Number(b.status === "running") - Number(a.status === "running") ||
            (b.last_activity_unix ?? b.created_unix ?? 0) - (a.last_activity_unix ?? a.created_unix ?? 0),
        )
        .slice(0, 6),
    [tasks],
  );

  const recentActivity = React.useMemo(
    () =>
      [...activity]
        .filter((a) => a.kind !== "usage")
        .sort((a, b) => b.seq - a.seq)
        .slice(0, 8),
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

  // system
  const activeProfile = llmProfiles.find((p) => p.is_default);

  const tasksState = sourceState(sources, "tasks");
  const countsState = sourceState(sources, "findingCounts");
  const findingsState = sourceState(sources, "findings");
  const assetsState = sourceState(sources, "assetCounts");
  const trafficState = sourceState(sources, "traffic");
  const settingsState = sourceState(sources, "settings");
  const statsState = sourceState(sources, "stats");
  const activityState = sourceState(sources, "activity");
  const pendingState = sourceState(sources, "pending");
  const profilesState = sourceState(sources, "llmProfiles");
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
  const dailyTokenDataOld = React.useMemo(
    () => dailyTokensOld(tasks, convTokens, { cutoff, tab: tokenTab, defaultProfileId }),
    [tasks, convTokens, cutoff, tokenTab, defaultProfileId],
  );

  // New daily: real daily spend from llm_usage (ts is the actual call time).
  const dailyTokenDataNew = React.useMemo(
    () => dailyTokensNew(usageStats?.daily ?? [], profileIdByName, { cutoff, tab: tokenTab, defaultProfileId }),
    [usageStats, cutoff, tokenTab, profileIdByName, defaultProfileId],
  );

  const dailyTokenData = tokenVersion === "new" ? dailyTokenDataNew : dailyTokenDataOld;

  // ── render ────────────────────────────────────────────────────────────────

  const running = tasksByStatus.running ?? 0;
  const metrics: Metric[] = [
    {
      key: "running",
      label: t("Active tasks"),
      value: known(tasksState) ? (
        <>
          {running}
          <span className="font-normal text-base text-muted-foreground"> / {tasks.length}</span>
        </>
      ) : (
        "—"
      ),
      hint: known(tasksState) ? (
        tasksByStatus.paused ? (
          t("Paused {count}", { count: tasksByStatus.paused })
        ) : (
          <StaleMark state={tasksState} />
        )
      ) : (
        <Unknown state={tasksState} />
      ),
    },
    {
      key: "confirmed",
      label: t("Confirmed findings"),
      value: known(countsState) ? findingCounts.total : "—",
      hint: known(countsState) ? (
        <span className="flex flex-wrap gap-x-2">
          <span className={cn(findingCounts.critical > 0 && "text-danger")}>
            {t("Critical {count}", { count: findingCounts.critical })}
          </span>
          <span className={cn(findingCounts.high > 0 && "text-danger")}>
            {t("High {count}", { count: findingCounts.high })}
          </span>
          <StaleMark state={countsState} />
        </span>
      ) : (
        <Unknown state={countsState} />
      ),
    },
    {
      key: "assets",
      label: t("Asset nodes"),
      value: known(assetsState) ? totalAssets : "—",
      hint: known(assetsState) ? t("Shared across tasks") : <Unknown state={assetsState} />,
    },
    {
      key: "traffic",
      label: t("Traffic exchanges"),
      value: known(trafficState) ? (trafficCount ?? "—") : "—",
      hint: captureHint(sourceState(sources, "traffic", "settings"), settings?.traffic_capture),
    },
    {
      key: "tokens",
      label: t("Token usage"),
      value: known(tokenState) ? formatTokens(displayedTokens.input + displayedTokens.output) : "—",
      hint: known(tokenState) ? (
        t("In {input} · Out {output}", {
          input: formatTokens(displayedTokens.input),
          output: formatTokens(displayedTokens.output),
        })
      ) : (
        <Unknown state={tokenState} />
      ),
    },
  ];

  return (
    <div className="flex flex-1 flex-col gap-4 pb-6">
      <PageHeader title={t("Overview")} description={t("System-wide status · live refresh")} />

      <DataNotice sources={sources} />

      {/* What needs a person */}
      <AttentionPanel
        pending={pending}
        tasks={tasks}
        findingCounts={findingCounts}
        stats={stats}
        settings={settings}
        states={{
          pending: pendingState,
          tasks: tasksState,
          counts: countsState,
          stats: statsState,
          settings: settingsState,
        }}
      />

      {/* What is running */}
      <MetricStrip items={metrics} />

      <Panel
        title={t("Tasks")}
        meta={known(tasksState) ? t("{count} tasks", { count: tasks.length }) : undefined}
        actions={
          <>
            <StaleMark state={tasksState} />
            <PanelLink href="/function/tasks">{t("All")}</PanelLink>
          </>
        }
        flush
      >
        {sortedTasks.length === 0 ? (
          <EmptyRow state={tasksState}>{t("No tasks")}</EmptyRow>
        ) : (
          <Table className="table-fixed">
            <TableHeader>
              <TableRow>
                <TableHead>{t("Task")}</TableHead>
                <TableHead>{t("Status")}</TableHead>
                <TableHead className="w-28 max-md:hidden">{t("Engine")}</TableHead>
                <TableHead className="w-36 max-sm:hidden">{t("Goal progress")}</TableHead>
                <TableHead className="w-24 text-end max-md:hidden">{t("In flight")}</TableHead>
                <TableHead className="w-28 text-end max-lg:hidden">{t("Last activity")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {sortedTasks.map((task) => (
                <TableRow key={task.id}>
                  <TableCell>
                    <Link
                      href={`/function/tasks/detail?id=${task.id}`}
                      className="flex min-w-0 items-baseline gap-2 hover:underline"
                      title={task.description}
                    >
                      <span className="truncate font-medium">{task.name || task.description}</span>
                      <span className="shrink-0 font-mono text-muted-foreground text-xs max-lg:hidden">{task.id}</span>
                    </Link>
                  </TableCell>
                  <TableCell>
                    <StatusText
                      domain="taskDisplay"
                      value={
                        task.display_status ??
                        resolveTaskDisplayStatus(task.status, displayEndReason(task.status, task.end_reason ?? ""))
                      }
                    />
                  </TableCell>
                  <TableCell className="max-md:hidden">
                    <StatusText domain="engine" value={task.engine_mode ?? "idle"} />
                  </TableCell>
                  <TableCell className="max-sm:hidden">
                    {task.goals_total ? (
                      <div className="flex items-center gap-2">
                        <Progress
                          value={Math.round(((task.goals_met ?? 0) / task.goals_total) * 100)}
                          className="w-14"
                        />
                        <span className="text-muted-foreground text-xs">
                          {task.goals_met ?? 0}/{task.goals_total}
                        </span>
                      </div>
                    ) : (
                      <span className="text-muted-foreground">—</span>
                    )}
                  </TableCell>
                  <TableCell className="text-end max-md:hidden">
                    {task.in_flight ? task.in_flight : <span className="text-muted-foreground">—</span>}
                  </TableCell>
                  <TableCell className="text-end text-muted-foreground text-xs max-lg:hidden">
                    {formatRelative(task.last_activity_unix ?? task.created_unix)}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      {/* What was found, next to what the agents are doing */}
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        <Panel
          title={t("Recent findings")}
          actions={
            <>
              <StaleMark state={findingsState} />
              <PanelLink href="/function/findings">{t("All")}</PanelLink>
            </>
          }
          flush
        >
          {findings.length === 0 ? (
            <EmptyRow state={findingsState}>{t("No findings")}</EmptyRow>
          ) : (
            <ul className="divide-y">
              {findings.map((f) => (
                <li key={f.id}>
                  <Link
                    href={
                      f.finding_id
                        ? `/function/findings/detail?id=${encodeURIComponent(f.finding_id)}`
                        : "/function/findings"
                    }
                    className="flex min-h-9 items-center gap-3 px-4 py-1.5 outline-none hover:bg-muted/50 focus-visible:bg-muted"
                    title={f.summary}
                  >
                    <span className="w-16 shrink-0">
                      <StatusText domain="severity" value={f.severity} />
                    </span>
                    <span className="min-w-0 flex-1 truncate">
                      <span className="font-medium">{f.name || f.vulnclass}</span>
                      <span className="ms-2 text-muted-foreground max-sm:hidden">{f.summary}</span>
                    </span>
                    <span className="shrink-0 text-muted-foreground text-xs tabular-nums">{formatRelative(f.ts)}</span>
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </Panel>

        <Panel
          title={t("Activity feed")}
          actions={
            <>
              <StaleMark state={activityState} />
              <PanelLink href="/function/tasks">{t("View tasks")}</PanelLink>
            </>
          }
          flush
        >
          {recentActivity.length === 0 ? (
            <EmptyRow state={activityState}>{t("No activity records")}</EmptyRow>
          ) : (
            <ul className="divide-y">
              {recentActivity.map((a) => (
                <li key={a.seq} className="flex min-h-9 items-center gap-3 px-4 py-1.5">
                  <span
                    className={cn("w-16 shrink-0 truncate font-mono text-xs", workerColor(a.worker))}
                    title={a.worker}
                  >
                    {a.worker}
                  </span>
                  <span className="min-w-0 flex-1 truncate" title={a.summary}>
                    <span className="font-medium">{kindLabel(a)}</span>
                    <span className="ms-2 text-muted-foreground">{a.summary}</span>
                  </span>
                  <span className="shrink-0 text-muted-foreground text-xs tabular-nums">{formatRelative(a.ts)}</span>
                </li>
              ))}
            </ul>
          )}
        </Panel>
      </div>

      {/* What it cost */}
      <TokenUsagePanel
        view={tokenView}
        profiles={llmProfiles}
        profilesWithData={tokenByProfile}
        defaultProfileId={defaultProfileId}
        tokens={displayedTokens}
        daily={dailyTokenData}
        state={tokenState}
        onChange={(patch) => dispatch({ type: "tokenViewChanged", patch })}
      />

      {/* Coverage and health */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <Panel
          title={t("Asset distribution")}
          meta={known(assetsState) ? t("{count} nodes in total", { count: totalAssets }) : undefined}
          actions={<StaleMark state={assetsState} />}
        >
          {assetByType.length === 0 ? (
            <EmptyRow state={assetsState}>{t("No asset data")}</EmptyRow>
          ) : (
            <BarList
              items={assetByType.map(([type, count]) => ({ key: type, label: ASSET_TYPE_LABELS[type] ?? type, count }))}
            />
          )}
        </Panel>

        <Panel
          title={t("Traffic status codes")}
          meta={known(trafficState) ? t("Latest {count}", { count: traffic.length }) : undefined}
          actions={<StaleMark state={trafficState} />}
        >
          {trafficByCodes.length === 0 ? (
            <EmptyRow state={trafficState}>{t("No traffic data")}</EmptyRow>
          ) : (
            <BarList
              items={trafficByCodes.map(({ code, n }) => ({
                key: String(code),
                label: <span className={cn("font-mono", httpStatusTone(code))}>{`${code / 100}xx`}</span>,
                count: n,
              }))}
            />
          )}
        </Panel>

        <Panel title={t("System status")} flush>
          <dl className="divide-y">
            <SystemRow label={t("LLM config")}>
              {known(statsState) ? (
                <StatusText
                  tone={stats?.llm_configured ? "green" : "red"}
                  label={stats?.llm_configured ? t("Configured") : t("Not configured")}
                />
              ) : (
                <Unknown state={statsState} />
              )}
            </SystemRow>
            <SystemRow label={t("Traffic capture")}>
              {known(settingsState) ? (
                <StatusText
                  tone={settings?.traffic_capture ? "green" : "amber"}
                  label={settings?.traffic_capture ? t("On") : t("Off")}
                />
              ) : (
                <Unknown state={settingsState} />
              )}
            </SystemRow>
            <SystemRow label={t("Active model")}>
              {known(profilesState) ? (
                <span className="truncate font-mono text-xs">{activeProfile?.model ?? "—"}</span>
              ) : (
                <Unknown state={profilesState} />
              )}
            </SystemRow>
          </dl>
        </Panel>
      </div>
    </div>
  );
}

function captureHint(state: SourceState, capturing: boolean | undefined) {
  if (!known(state)) return <Unknown state={state} />;
  if (capturing) return t("Recording");
  return (
    <Link href="/system/settings" className="text-warning hover:underline">
      {t("Capture is off")}
    </Link>
  );
}

function kindLabel(a: Activity): string {
  if (a.kind === "tool_use") return a.tool ?? t("tool_use");
  if (a.kind === "tool_result") return t("tool_result");
  return t(a.kind);
}

function workerColor(worker: string): string {
  if (worker === "planner") return "text-agent";
  if (worker === "mainagent") return "text-data";
  return "text-info";
}

function PanelLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <Link
      href={href}
      className="inline-flex items-center gap-0.5 text-muted-foreground text-xs hover:text-foreground hover:underline"
    >
      {children} <ArrowUpRightIcon aria-hidden className="size-3" />
    </Link>
  );
}

/** Counts of one kind of thing, so one bar colour: the labels tell the rows apart. */
function BarList({ items }: { items: { key: string; label: React.ReactNode; count: number }[] }) {
  const max = Math.max(1, ...items.map((item) => item.count));
  return (
    <ul className="flex flex-col gap-2">
      {items.map((item) => (
        <li key={item.key} className="flex items-center gap-3">
          <span className="w-24 shrink-0 truncate text-muted-foreground text-xs">{item.label}</span>
          <span className="h-1.5 min-w-0 flex-1 overflow-hidden rounded-full bg-muted">
            <span className="block h-full rounded-full bg-primary" style={{ width: `${(item.count / max) * 100}%` }} />
          </span>
          <span className="min-w-8 text-end text-xs tabular-nums">{item.count}</span>
        </li>
      ))}
    </ul>
  );
}

function SystemRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex min-h-9 items-center justify-between gap-3 px-4 py-1.5">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className="flex min-w-0 text-xs">{children}</dd>
    </div>
  );
}
