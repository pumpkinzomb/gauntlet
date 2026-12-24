import { TriangleAlertIcon } from "lucide-react";

import { intlLocale, t } from "@/i18n";
import { toneClasses } from "@/lib/status";
import { cn } from "@/lib/utils";

import type { DashboardPageState, SourceKey, SourceState } from "../_state/dashboard-page.reducer";

const fmtTime = (at: number) => new Date(at).toLocaleTimeString(intlLocale, { hour: "2-digit", minute: "2-digit" });

export function formatRelative(ts?: string | number): string {
  if (!ts) return "—";
  const s = Math.floor((Date.now() - (typeof ts === "number" ? ts * 1000 : Date.parse(ts))) / 1000);
  if (s < 60) return t("{n}s ago", { n: s });
  const m = Math.floor(s / 60);
  if (m < 60) return t("{n}m ago", { n: m });
  const h = Math.floor(m / 60);
  if (h < 24) return t("{n}h ago", { n: h });
  return t("{n}d ago", { n: Math.floor(h / 24) });
}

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

export const known = (state: SourceState) => state.status === "ok" || state.status === "stale";

export function StaleMark({ state }: { state: SourceState }) {
  if (state.status !== "stale") return null;
  return (
    <span
      className={cn("rounded border px-1 font-medium text-xs", toneClasses.amber)}
      title={t("Out of date since {time}", { time: fmtTime(state.since) })}
    >
      {t("Stale")}
    </span>
  );
}

/** Stands in for a value that is not known yet, or could not be read. Never a zero. */
export function Unknown({ state }: { state: SourceState }) {
  return state.status === "error" ? (
    <span className="text-danger">{t("Could not load")}</span>
  ) : (
    <span className="text-muted-foreground">{t("Loading…")}</span>
  );
}

/** The body of a panel without rows: empty when the source answered, otherwise loading or failed. */
export function EmptyRow({ state, children }: { state: SourceState; children: React.ReactNode }) {
  return (
    <p className="px-4 py-6 text-center text-muted-foreground">{known(state) ? children : <Unknown state={state} />}</p>
  );
}

export function DataNotice({ sources }: { sources: DashboardPageState["sources"] }) {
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
    <div role="status" className="empty:hidden">
      {missing.size + stale.size > 0 && (
        <div className="flex items-start gap-2 rounded-lg border border-warning/40 bg-warning/10 px-3 py-2">
          <TriangleAlertIcon className="mt-0.5 size-4 shrink-0 text-warning" />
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
