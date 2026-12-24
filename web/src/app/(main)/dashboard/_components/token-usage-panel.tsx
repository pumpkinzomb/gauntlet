import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";

import { Panel } from "@/components/panel";
import { type ChartConfig, ChartContainer, ChartTooltip, ChartTooltipContent } from "@/components/ui/chart";
import { t } from "@/i18n";
import { formatTokens } from "@/lib/format";
import type { LLMProfile } from "@/lib/types";
import { cn } from "@/lib/utils";

import type { SourceState, TokenView } from "../_state/dashboard-page.reducer";
import { type dailyTokensOld, tokenSegments } from "../_state/token-chart";
import { known, Unknown } from "./source-state";

// Cached input sits between the two, in grey: it is the cheap part and keeps blue and violet apart.
const trendConfig = {
  input: { label: t("Input (uncached)"), color: "var(--info)" },
  cacheRead: { label: t("Cache read"), color: "color-mix(in oklch, var(--muted-foreground) 55%, transparent)" },
  output: { label: t("Output"), color: "var(--agent)" },
} satisfies ChartConfig;

const RANGES = [
  { value: 7, label: t("7d") },
  { value: 30, label: t("30d") },
  { value: 90, label: t("3mo") },
  { value: 180, label: t("6mo") },
  { value: 365, label: t("1y") },
] as const;

function Segmented<T extends string | number | null>({
  options,
  value,
  onChange,
}: {
  options: readonly { value: T; label: string; title?: string; dim?: boolean }[];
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

export function TokenUsagePanel({
  view,
  profiles,
  profilesWithData,
  defaultProfileId,
  tokens,
  daily,
  state,
  onChange,
}: {
  view: TokenView;
  profiles: LLMProfile[];
  profilesWithData: ReadonlyMap<number | null, unknown>;
  defaultProfileId: number | null;
  tokens: { input: number; output: number; cacheRead: number; cacheWrite: number; taskCount: number };
  daily: ReturnType<typeof dailyTokensOld>;
  state: SourceState;
  onChange: (patch: Partial<TokenView>) => void;
}) {
  const ready = known(state);
  // Input already includes cache reads, so uncached input + cache reads + output = total.
  const total = tokens.input + tokens.output;
  const segments = tokenSegments(tokens);
  const parts = [
    { key: "input", value: segments.uncached },
    { key: "cacheRead", value: segments.cacheRead },
    { key: "output", value: segments.output },
  ] as const;
  const hitRate = tokens.input > 0 ? `${Math.round((tokens.cacheRead / tokens.input) * 100)}%` : "—";

  return (
    <Panel
      title={t("LLM token usage")}
      actions={
        <>
          <Segmented
            value={view.tab}
            onChange={(tab) => onChange({ tab })}
            options={[
              { value: "all" as const, label: t("All") },
              ...profiles.map((p) => ({
                value: p.is_default && !profilesWithData.has(Number(p.id)) ? defaultProfileId : Number(p.id),
                label: p.is_default ? `${p.name} · ${t("Default")}` : p.name,
              })),
            ]}
          />
          <Segmented
            value={view.version}
            onChange={(version) => onChange({ version })}
            options={[
              {
                value: "old",
                label: t("Old"),
                title: t(
                  "Old: from activity stats (includes historical tasks); aborted runs are not counted and it cannot break down by model",
                ),
              },
              {
                value: "new",
                label: t("New"),
                title: t(
                  "New: from the llm_usage metering ledger, exact per call and including aborted runs; only covers data since it was enabled",
                ),
              },
            ]}
          />
        </>
      }
    >
      <div className="grid grid-cols-1 gap-6 lg:grid-cols-[14rem_minmax(0,1fr)]">
        <div>
          <p className="text-muted-foreground text-xs">{t("Total (input+output)")}</p>
          <p className="font-semibold text-xl tabular-nums">{ready ? formatTokens(total) : "—"}</p>
          <p className="text-muted-foreground text-xs">
            {ready ? t("{count} tasks", { count: tokens.taskCount }) : <Unknown state={state} />}
          </p>
          <dl className="mt-4 flex flex-col gap-2 text-xs">
            {parts.map(({ key, value }) => (
              <div key={key} className="flex items-center justify-between gap-2">
                <dt className="flex items-center gap-2 text-muted-foreground">
                  <span aria-hidden className="size-2 rounded-xs" style={{ background: trendConfig[key].color }} />
                  {trendConfig[key].label}
                </dt>
                <dd className="font-medium tabular-nums">{ready ? formatTokens(value) : "—"}</dd>
              </div>
            ))}
            <div className="flex items-center justify-between gap-2 border-t pt-2">
              <dt className="text-muted-foreground">{t("Cache hit rate")}</dt>
              <dd className="font-medium tabular-nums">{ready ? hitRate : "—"}</dd>
            </div>
          </dl>
        </div>

        <div className="flex min-w-0 flex-col gap-2">
          <div className="self-end">
            <Segmented value={view.days} onChange={(days) => onChange({ days })} options={RANGES} />
          </div>
          {daily.length === 0 ? (
            <p className="flex min-h-44 flex-1 items-center justify-center border-t border-dashed text-muted-foreground">
              {ready ? t("No data") : <Unknown state={state} />}
            </p>
          ) : (
            <ChartContainer config={trendConfig} className="h-[200px] w-full">
              <BarChart data={daily} margin={{ top: 4, right: 4, bottom: 0, left: 0 }} maxBarSize={32}>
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
                          <span>{trendConfig[name as keyof typeof trendConfig]?.label ?? String(name)}</span>
                          <span className="font-medium tabular-nums">{formatTokens(Number(value))}</span>
                        </div>
                      )}
                    />
                  }
                />
                <Bar dataKey="input" stackId="1" fill="var(--color-input)" />
                <Bar dataKey="cacheRead" stackId="1" fill="var(--color-cacheRead)" />
                <Bar dataKey="output" stackId="1" fill="var(--color-output)" radius={[2, 2, 0, 0]} />
              </BarChart>
            </ChartContainer>
          )}
        </div>
      </div>
    </Panel>
  );
}
