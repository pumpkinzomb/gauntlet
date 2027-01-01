"use client";

import { useMemo, useState } from "react";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { GraduationCapIcon, LineChartIcon, TargetIcon } from "lucide-react";
import { Area, AreaChart, CartesianGrid, Line, LineChart, XAxis, YAxis } from "recharts";

import { EmptyState } from "@/components/empty-state";
import { MetricStrip } from "@/components/metric-strip";
import { PageHeader } from "@/components/page-header";
import { Panel } from "@/components/panel";
import { ReadErrorNotice } from "@/components/read-error-notice";
import { StatTile } from "@/components/stat-tile";
import { StatusBadge } from "@/components/status-badge";
import { Badge } from "@/components/ui/badge";
import {
  type ChartConfig,
  ChartContainer,
  ChartLegend,
  ChartLegendContent,
  ChartTooltip,
  ChartTooltipContent,
} from "@/components/ui/chart";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatTokens } from "@/lib/format";
import { queryKeys } from "@/lib/query/keys";
import { type TaskDisplayStatus, type Tone, taskDisplayStatusMeta, toneClasses, toneDot } from "@/lib/status";
import type { Bucket, EffMetric, Prescription, Series } from "@/lib/types";
import { cn } from "@/lib/utils";

// ---- local helpers (kept in-file, same as the dashboard keeps BarList local) ----

// Segmented control — copied verbatim from the token-usage panel so the two
// read identically.
function Segmented<T extends string | number | null>({
  options,
  value,
  onChange,
}: {
  options: readonly { value: T; label: string; title?: string }[];
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <div className="flex max-w-full flex-wrap gap-0.5 rounded-md bg-muted p-0.5">
      {options.map((option) => (
        <button
          type="button"
          key={String(option.value)}
          aria-pressed={option.value === value}
          title={option.title}
          onClick={() => onChange(option.value)}
          className={cn(
            "min-h-6 rounded px-2 text-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-ring",
            option.value === value
              ? "bg-card font-medium text-foreground ring-1 ring-border"
              : "text-muted-foreground hover:text-foreground",
          )}
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}

// A pass-rate bar row: label · tone-coloured fill (width = pass rate) · passed/total.
type BarRow = { key: string; label: string; passed: number; total: number; rate: number; tone: Tone };

function BarList({ items }: { items: BarRow[] }) {
  return (
    <ul className="flex flex-col gap-2">
      {items.map((item) => (
        <li key={item.key} className="flex items-center gap-3">
          <span className="flex w-24 shrink-0 items-center gap-1.5 truncate text-muted-foreground text-xs">
            <span className="truncate">{item.label}</span>
            {item.total === 0 ? (
              <Badge className={cn("shrink-0 px-1 py-0 text-[10px]", toneClasses.slate)}>{t("untested")}</Badge>
            ) : item.passed === 0 ? (
              <Badge className={cn("shrink-0 px-1 py-0 text-[10px]", toneClasses.red)}>{t("0 solved")}</Badge>
            ) : null}
          </span>
          <span className="h-1.5 min-w-0 flex-1 overflow-hidden rounded-full bg-muted">
            <span
              className={cn("block h-full rounded-full", toneDot[item.tone])}
              style={{ width: `${Math.round(item.rate * 100)}%` }}
            />
          </span>
          <span className="min-w-12 text-end text-xs tabular-nums">
            {item.passed}/{item.total}
          </span>
        </li>
      ))}
    </ul>
  );
}

// Weakness tone ladder: untested → slate, zero-solve → red, then rose/amber/green.
function rateTone(rate: number, total: number): Tone {
  if (total === 0) return "slate";
  if (rate === 0) return "red";
  if (rate < 0.5) return "rose";
  if (rate < 0.8) return "amber";
  return "green";
}

// Seconds → compact "3m 20s" / "45s".
function formatSec(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return "—";
  const m = Math.floor(sec / 60);
  const s = Math.round(sec % 60);
  return m > 0 ? `${m}m ${s}s` : `${s}s`;
}

function relativeTime(iso: string): string {
  const then = new Date(iso).getTime();
  if (!Number.isFinite(then)) return "";
  const diff = Date.now() - then;
  const mins = Math.round(diff / 60000);
  if (mins < 1) return t("just now");
  if (mins < 60) return t("{n}m ago", { n: mins });
  const hrs = Math.round(mins / 60);
  if (hrs < 24) return t("{n}h ago", { n: hrs });
  const days = Math.round(hrs / 24);
  return t("{n}d ago", { n: days });
}

const solveConfig = {
  inject: { label: t("Inject (seeded)"), color: "var(--agent)" },
  shadow: { label: t("Shadow baseline"), color: "color-mix(in oklch, var(--muted-foreground) 55%, transparent)" },
} satisfies ChartConfig;

const effConfig = {
  inject: { label: t("Inject (seeded)"), color: "var(--info)" },
  shadow: { label: t("Shadow baseline"), color: "color-mix(in oklch, var(--muted-foreground) 55%, transparent)" },
} satisfies ChartConfig;

const lessonConfig = {
  positive: { label: t("Confirmed"), color: "var(--success)" },
  negative: { label: t("Falsified"), color: "var(--danger)" },
  caution: { label: t("Caution"), color: "var(--warning)" },
} satisfies ChartConfig;

// ---- page ----

export default function ProgressPage() {
  const [series, setSeries] = useState<Series>("both");
  const [metric, setMetric] = useState<EffMetric>("tokens");

  const overview = useQuery({
    queryKey: queryKeys.progressOverview(series),
    queryFn: () => api.progressOverview(series),
    placeholderData: keepPreviousData,
  });
  const efficiency = useQuery({
    queryKey: queryKeys.progressEfficiency(series, metric),
    queryFn: () => api.progressEfficiency(series),
    placeholderData: keepPreviousData,
  });
  const lessons = useQuery({
    queryKey: queryKeys.progressLessons(),
    queryFn: () => api.progressLessons(),
  });
  const weakness = useQuery({
    queryKey: queryKeys.progressWeakness(),
    queryFn: () => api.progressWeakness(),
  });

  const current = overview.data?.current ?? null;
  const rate = current && current.total > 0 ? current.passed / current.total : 0;
  const delta = current?.delta_passed ?? null;

  const overviewMetrics = [
    {
      key: "solved",
      label: t("Solved"),
      value: current ? `${current.passed} / ${current.total}` : "—",
      hint: current ? t("{pct}% pass rate", { pct: Math.round(current.pass_rate_pct) }) : undefined,
      tone: (current ? (rate >= 0.9 ? "green" : "amber") : "neutral") as Tone,
    },
    {
      key: "delta",
      label: t("Change vs last sweep"),
      value: delta === null ? "—" : delta > 0 ? `+${delta}` : String(delta),
      tone: (delta === null || delta === 0 ? "neutral" : delta > 0 ? "green" : "red") as Tone,
    },
    {
      key: "recorded",
      label: t("Sweeps recorded"),
      value: overview.data ? overview.data.sweeps_recorded : "—",
      tone: "neutral" as Tone,
    },
  ];

  return (
    <div className="flex flex-1 flex-col gap-4 pb-6">
      <PageHeader
        title={t("Progress (RSI)")}
        description={t("Is the agent getting stronger, and what weakness to supplement next.")}
        meta={
          current ? (
            <span className="text-muted-foreground text-xs">
              {t("Last sweep: {label}", { label: current.sweep_label })} · {relativeTime(current.ts)}
            </span>
          ) : null
        }
        actions={
          <Segmented
            value={series}
            onChange={setSeries}
            options={[
              { value: "both" as Series, label: t("Both") },
              { value: "inject" as Series, label: t("Inject") },
              { value: "shadow" as Series, label: t("Baseline") },
            ]}
          />
        }
      />

      {/* Headline figures */}
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
        {overviewMetrics.map((m) => (
          <StatTile key={m.key} label={m.label} value={m.value} sub={m.hint} tone={m.tone} />
        ))}
      </div>

      {/* Benchmark task status — hidden entirely on servers that omit the counts map */}
      <TaskStatusPanel query={overview} />

      {/* Panel 4 is the hero — full width, first */}
      <WeaknessPanel query={weakness} />

      {/* Trends — two up on large screens */}
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        <SolveRatePanel query={overview} series={series} />
        <EfficiencyPanel query={efficiency} series={series} metric={metric} setMetric={setMetric} />
      </div>

      {/* Lesson growth — full width under the trends */}
      <LessonGrowthPanel query={lessons} />
    </div>
  );
}

// ---- Benchmark task status ----

// Display-taxonomy keys in canonical order (unknown last). The Select offers every
// key but unknown — a filter should never land on a bucket the user cannot reason
// about — while the "all" view still renders an unknown chip if the server reports one.
const TASK_STATUS_KEYS: TaskDisplayStatus[] = [
  "created",
  "queued",
  "running",
  "paused",
  "done",
  "early_stopped",
  "failed",
  "deadline_timeout",
  "budget_exhausted",
  "cancelled",
  "unknown",
];

const TASK_STATUS_FILTER_KEYS = TASK_STATUS_KEYS.filter((key) => key !== "unknown");

function TaskStatusPanel({
  query,
}: {
  query: ReturnType<typeof useQuery<Awaited<ReturnType<typeof api.progressOverview>>>>;
}) {
  // Independent of the page's series toggle: this is a snapshot of the benchmark run,
  // not a per-series trend. Defaults to every status.
  const [filter, setFilter] = useState<TaskDisplayStatus | "all">("all");
  const counts = query.data?.task_status_counts;

  // Older servers omit the map entirely: hide the panel rather than imply zero tasks.
  // A present-but-empty map ({}) is a real "no tasks yet" state and still renders.
  if (!query.isPending && !query.isError && counts == null) return null;

  let shownKeys: TaskDisplayStatus[];
  if (filter === "all") {
    shownKeys = TASK_STATUS_KEYS.filter((key) => (counts?.[key] ?? 0) > 0);
  } else {
    shownKeys = (counts?.[filter] ?? 0) > 0 ? [filter] : [];
  }
  const total = shownKeys.reduce((sum, key) => sum + (counts?.[key] ?? 0), 0);

  return (
    <Panel
      title={t("Benchmark task status")}
      actions={
        <Select value={filter} onValueChange={(value) => setFilter(value as TaskDisplayStatus | "all")}>
          <SelectTrigger className="w-auto min-w-36 max-w-full" aria-label={t("Status")}>
            <SelectValue placeholder={t("Status")} />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="all">{t("All statuses")}</SelectItem>
              {TASK_STATUS_FILTER_KEYS.map((key) => (
                <SelectItem key={key} value={key}>
                  {taskDisplayStatusMeta(key).label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      }
    >
      {query.isPending ? (
        <div className="flex justify-center py-12">
          <Spinner />
        </div>
      ) : query.isError ? (
        <ReadErrorNotice error={query.error} onRetry={() => void query.refetch()} />
      ) : (
        <>
          {shownKeys.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t("No tasks")}</p>
          ) : (
            <div className="flex flex-wrap gap-2">
              {shownKeys.map((key) => (
                <span key={key} className="inline-flex items-center gap-1.5">
                  <StatusBadge domain="taskDisplay" value={key} dot />
                  <span className="text-xs tabular-nums">{counts?.[key] ?? 0}</span>
                </span>
              ))}
            </div>
          )}
          {/* Announce the visible total once per change, politely. */}
          <span aria-live="polite" className="sr-only">
            {t("{count} tasks", { count: total })}
          </span>
        </>
      )}
    </Panel>
  );
}

// ---- Panel 1: solve rate ----

function SolveRatePanel({
  query,
  series,
}: {
  query: ReturnType<typeof useQuery<Awaited<ReturnType<typeof api.progressOverview>>>>;
  series: Series;
}) {
  const points = query.data?.points ?? [];
  const single = points.length === 1;
  return (
    <Panel title={t("Solve rate")} meta={query.data?.current?.sweep_label ?? undefined}>
      {query.isPending ? (
        <div className="flex justify-center py-12">
          <Spinner />
        </div>
      ) : query.isError ? (
        <ReadErrorNotice error={query.error} onRetry={() => void query.refetch()} />
      ) : points.length === 0 ? (
        <EmptyState
          icon={LineChartIcon}
          title={t("No sweeps recorded yet")}
          description={t("Solve-rate history appears once a benchmark sweep completes.")}
          className="py-16"
        />
      ) : (
        <ChartContainer config={solveConfig} className="h-[220px] w-full">
          <LineChart data={points} margin={{ top: 4, right: 8, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} />
            <XAxis
              dataKey="sweep_label"
              tickLine={false}
              axisLine={false}
              tick={{ fontSize: 12 }}
              tickMargin={6}
              interval="preserveStartEnd"
            />
            <YAxis
              domain={[0, 100]}
              tickFormatter={(v) => `${v}%`}
              tickLine={false}
              axisLine={false}
              tick={{ fontSize: 12 }}
              width={40}
            />
            <ChartTooltip
              cursor={false}
              content={
                <ChartTooltipContent
                  indicator="line"
                  formatter={(value, name) => (
                    <div className="flex w-full items-center justify-between gap-4">
                      <span>{solveConfig[name as keyof typeof solveConfig]?.label ?? String(name)}</span>
                      <span className="font-medium tabular-nums">{Math.round(Number(value))}%</span>
                    </div>
                  )}
                />
              }
            />
            <ChartLegend content={<ChartLegendContent />} />
            {series !== "shadow" && (
              <Line dataKey="inject" stroke="var(--color-inject)" strokeWidth={2} dot={single} connectNulls />
            )}
            {series !== "inject" && (
              <Line
                dataKey="shadow"
                stroke="var(--color-shadow)"
                strokeWidth={2}
                strokeDasharray="4 3"
                dot={single}
                connectNulls
              />
            )}
          </LineChart>
        </ChartContainer>
      )}
    </Panel>
  );
}

// ---- Panel 2: efficiency ----

function EfficiencyPanel({
  query,
  series,
  metric,
  setMetric,
}: {
  query: ReturnType<typeof useQuery<Awaited<ReturnType<typeof api.progressEfficiency>>>>;
  series: Series;
  metric: EffMetric;
  setMetric: (m: EffMetric) => void;
}) {
  const points = query.data?.points ?? [];
  const data = useMemo(
    () =>
      points.map((p) => ({
        sweep_label: p.sweep_label,
        inject: metric === "tokens" ? p.inject_tokens_per_solve : p.inject_median_duration_sec,
        shadow: metric === "tokens" ? p.shadow_tokens_per_solve : p.shadow_median_duration_sec,
      })),
    [points, metric],
  );
  const fmt = (v: number) => (metric === "tokens" ? formatTokens(v) : formatSec(v));
  const hasData = data.some((d) => d.inject !== null || d.shadow !== null);
  const single = data.length === 1;

  return (
    <Panel
      title={t("Efficiency")}
      meta={t("Lower is better")}
      actions={
        <Segmented
          value={metric}
          onChange={setMetric}
          options={[
            { value: "tokens" as EffMetric, label: t("Tokens / solve") },
            { value: "duration" as EffMetric, label: t("Median duration") },
          ]}
        />
      }
    >
      {query.isPending ? (
        <div className="flex justify-center py-12">
          <Spinner />
        </div>
      ) : query.isError ? (
        <ReadErrorNotice error={query.error} onRetry={() => void query.refetch()} />
      ) : !hasData ? (
        <EmptyState
          icon={LineChartIcon}
          title={t("No efficiency data yet")}
          description={t("Solve-rate history appears once a benchmark sweep completes.")}
          className="py-16"
        />
      ) : (
        <ChartContainer config={effConfig} className="h-[220px] w-full">
          <LineChart data={data} margin={{ top: 4, right: 8, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} />
            <XAxis
              dataKey="sweep_label"
              tickLine={false}
              axisLine={false}
              tick={{ fontSize: 12 }}
              tickMargin={6}
              interval="preserveStartEnd"
            />
            <YAxis
              tickFormatter={(v) => fmt(Number(v))}
              tickLine={false}
              axisLine={false}
              tick={{ fontSize: 12 }}
              width={48}
            />
            <ChartTooltip
              cursor={false}
              content={
                <ChartTooltipContent
                  indicator="line"
                  formatter={(value, name) => (
                    <div className="flex w-full items-center justify-between gap-4">
                      <span>{effConfig[name as keyof typeof effConfig]?.label ?? String(name)}</span>
                      <span className="font-medium tabular-nums">{fmt(Number(value))}</span>
                    </div>
                  )}
                />
              }
            />
            <ChartLegend content={<ChartLegendContent />} />
            {series !== "shadow" && (
              <Line dataKey="inject" stroke="var(--color-inject)" strokeWidth={2} dot={single} connectNulls />
            )}
            {series !== "inject" && (
              <Line
                dataKey="shadow"
                stroke="var(--color-shadow)"
                strokeWidth={2}
                strokeDasharray="4 3"
                dot={single}
                connectNulls
              />
            )}
          </LineChart>
        </ChartContainer>
      )}
    </Panel>
  );
}

// ---- Panel 4: weakness → prescription (hero) ----

function prescriptionText(p: Prescription): string {
  if (p.zero_solve) return t("{tag}: 0/{total} — no solves yet; prioritise.", { tag: p.label, total: p.total });
  return t("{tag}: {passed}/{total} solved — add targeted lessons / skills here.", {
    tag: p.label,
    passed: p.passed,
    total: p.total,
  });
}

function WeaknessPanel({
  query,
}: {
  query: ReturnType<typeof useQuery<Awaited<ReturnType<typeof api.progressWeakness>>>>;
}) {
  const data = query.data;
  const toRows = (buckets: Bucket[]): BarRow[] =>
    buckets.map((b) => {
      const r = b.pass_rate_pct / 100;
      return { key: b.key, label: b.label, passed: b.passed, total: b.total, rate: r, tone: rateTone(r, b.total) };
    });
  const empty = !!data && data.by_level.length === 0 && data.by_tag.length === 0;

  return (
    <Panel title={t("Weakness → prescription")} meta={t("Live config")}>
      {query.isPending ? (
        <div className="flex justify-center py-12">
          <Spinner />
        </div>
      ) : query.isError ? (
        <ReadErrorNotice error={query.error} onRetry={() => void query.refetch()} />
      ) : !data || empty ? (
        <EmptyState
          icon={TargetIcon}
          title={t("No sweep to analyse")}
          description={t("Per-level and per-tag breakdowns appear after the first sweep.")}
          className="py-16"
        />
      ) : (
        <div className="flex flex-col gap-4">
          <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
            <div className="flex flex-col gap-2">
              <p className="font-medium text-muted-foreground text-xs">{t("By level")}</p>
              <BarList items={toRows(data.by_level)} />
            </div>
            <div className="flex flex-col gap-2">
              <p className="font-medium text-muted-foreground text-xs">{t("By tag")}</p>
              <BarList items={toRows(data.by_tag)} />
            </div>
          </div>
          <div className="border-t pt-4">
            <ul className="flex flex-col gap-2">
              {data.prescriptions.map((p) => {
                const r = p.pass_rate_pct / 100;
                const tone = rateTone(r, p.total);
                return (
                  <li key={`${p.dimension}:${p.key}`} className="flex items-center gap-3 text-sm">
                    <Badge className={cn("shrink-0", toneClasses[tone])}>{p.label}</Badge>
                    <span className="min-w-0 text-muted-foreground">{prescriptionText(p)}</span>
                  </li>
                );
              })}
            </ul>
          </div>
        </div>
      )}
    </Panel>
  );
}

// ---- Panel 3: lesson growth ----

function LessonGrowthPanel({
  query,
}: {
  query: ReturnType<typeof useQuery<Awaited<ReturnType<typeof api.progressLessons>>>>;
}) {
  const data = query.data;
  const totals = data?.totals;
  const cumulative = data?.cumulative ?? [];
  const metrics = [
    { key: "positive", label: t("Confirmed"), value: totals ? totals.positive : "—", tone: "green" as Tone },
    { key: "negative", label: t("Falsified"), value: totals ? totals.negative : "—", tone: "red" as Tone },
    { key: "caution", label: t("Caution"), value: totals ? totals.caution : "—", tone: "amber" as Tone },
    { key: "injected", label: t("Injected now"), value: totals ? totals.injected : "—", tone: "blue" as Tone },
  ];

  return (
    <Panel
      title={t("Lesson growth")}
      meta={totals ? t("{n} injected into prompts", { n: totals.injected }) : t("Live config")}
    >
      {query.isPending ? (
        <div className="flex justify-center py-12">
          <Spinner />
        </div>
      ) : query.isError ? (
        <ReadErrorNotice error={query.error} onRetry={() => void query.refetch()} />
      ) : !data || cumulative.length === 0 ? (
        <EmptyState
          icon={GraduationCapIcon}
          title={t("No lessons recorded yet")}
          description={t("Lesson-library growth appears as confirmed and falsified lessons accrue.")}
          className="py-16"
        />
      ) : (
        <div className="flex flex-col gap-4">
          <MetricStrip items={metrics} />
          <ChartContainer config={lessonConfig} className="h-[200px] w-full">
            <AreaChart data={cumulative} margin={{ top: 4, right: 8, bottom: 0, left: 0 }}>
              <CartesianGrid vertical={false} />
              <XAxis
                dataKey="date"
                tickLine={false}
                axisLine={false}
                tick={{ fontSize: 12 }}
                tickMargin={6}
                interval="preserveStartEnd"
              />
              <YAxis tickLine={false} axisLine={false} tick={{ fontSize: 12 }} width={36} allowDecimals={false} />
              <ChartTooltip cursor={false} content={<ChartTooltipContent indicator="line" />} />
              <ChartLegend content={<ChartLegendContent />} />
              <Area
                dataKey="positive"
                stackId="1"
                stroke="var(--color-positive)"
                fill="var(--color-positive)"
                fillOpacity={0.15}
              />
              <Area
                dataKey="negative"
                stackId="1"
                stroke="var(--color-negative)"
                fill="var(--color-negative)"
                fillOpacity={0.15}
              />
              <Area
                dataKey="caution"
                stackId="1"
                stroke="var(--color-caution)"
                fill="var(--color-caution)"
                fillOpacity={0.15}
              />
            </AreaChart>
          </ChartContainer>
        </div>
      )}
    </Panel>
  );
}
