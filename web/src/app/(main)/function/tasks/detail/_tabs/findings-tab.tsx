"use client";

import * as React from "react";

import Link from "next/link";

import { ActivityIcon, ArrowDownIcon, ArrowUpIcon, ArrowUpRightIcon, ChevronRightIcon, InfoIcon } from "lucide-react";
import { toast } from "sonner";

import { FindingEvidenceView } from "@/components/finding-evidence-view";
import { FindingSummary } from "@/components/finding-summary";
import { StatusText } from "@/components/status-text";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger } from "@/components/ui/select";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import { useStoredSortPreference } from "@/lib/sort-preference";
import { statusMeta } from "@/lib/status";
import type { Finding, FindingStatus } from "@/lib/types";
import { cn } from "@/lib/utils";

import { FINDING_STATUSES, VerificationBadge } from "../../../findings/_components/findings-table";

type FindingSortField = "time";

const FINDING_SORT_FIELDS: readonly FindingSortField[] = ["time"];
const FINDING_SORT_PREFERENCE_KEY = "artex_task_findings_sort";

function findingLabel(finding: Finding): string {
  if (finding.name?.trim()) return finding.name;
  if (finding.vulnclass?.trim()) return finding.vulnclass;
  return t("Uncategorized");
}

function Row({
  f,
  contextTaskId,
  onStatus,
}: {
  f: Finding;
  contextTaskId: string;
  onStatus: (f: Finding, next: FindingStatus) => void;
}) {
  const [open, setOpen] = React.useState(false);
  const panelId = React.useId();
  const poeLevel = f.poe_level ?? 0;
  const hasVerification = Boolean(f.verification_status) || poeLevel > 0 || Boolean(f.verification_note?.trim());
  const detailsLink = f.finding_id && (
    <Link
      href={
        f.inherited
          ? `/function/findings/detail?id=${f.finding_id}&context_task=${contextTaskId}&from_task=${contextTaskId}`
          : `/function/findings/detail?id=${f.finding_id}&from_task=${contextTaskId}`
      }
      className="inline-flex items-center gap-1 font-medium text-primary text-xs hover:underline"
      title={t("View vulnerability details")}
    >
      {t("Details")}
      <ArrowUpRightIcon className="size-3.5" />
    </Link>
  );

  return (
    <div className="border-b last:border-b-0">
      <div className="flex @4xl:grid @4xl:grid-cols-[minmax(0,1fr)_3rem_9rem_14rem] min-h-9 flex-wrap items-center gap-x-3 gap-y-1 px-4 py-1 hover:bg-muted/50">
        <button
          type="button"
          aria-expanded={open}
          aria-controls={open ? panelId : undefined}
          onClick={() => setOpen((o) => !o)}
          className="flex w-full min-w-0 items-center gap-2 rounded text-start focus-visible:ring-2 focus-visible:ring-ring"
        >
          <ChevronRightIcon
            className={cn("size-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-90")}
          />
          <span className="flex min-w-0 flex-1 items-center gap-3">
            <span className="w-16 shrink-0">
              <StatusText domain="severity" value={f.severity} />
            </span>
            <span className="flex min-w-0 flex-1 items-center gap-2">
              <span className={cn("max-w-full font-medium", open ? "wrap-anywhere" : "shrink-0 truncate")}>
                {findingLabel(f)}
              </span>
              {f.inherited && f.source_task_id && (
                <Badge variant="outline" className="wrap-anywhere h-auto max-w-full whitespace-normal">
                  {t("Source #{id} · read-only", { id: f.source_task_id })}
                </Badge>
              )}
              {!open && f.summary && <span className="min-w-0 truncate text-muted-foreground">{f.summary}</span>}
            </span>
          </span>
        </button>
        <span
          className="inline-flex items-center gap-1 text-muted-foreground text-xs tabular-nums"
          title={[
            t("Traffic evidence {count}", { count: f.traffic_count ?? "—" }),
            ...(f.assets ?? []).map((a) => `${a.type} · ${a.label}`),
          ].join("\n")}
        >
          <ActivityIcon aria-hidden className="size-3.5" />
          <span className="sr-only">{t("Traffic evidence {count}", { count: f.traffic_count ?? "—" })}</span>
          <span aria-hidden>{f.traffic_count ?? "—"}</span>
        </span>
        {f.finding_id && !f.inherited ? (
          <Select value={f.status} onValueChange={(v) => onStatus(f, v as FindingStatus)}>
            <SelectTrigger
              size="sm"
              aria-label={`${t("Triage status")} · ${statusMeta("finding", f.status).label}`}
              className="max-w-full border-transparent px-1.5 py-0.5 hover:bg-muted data-[size=sm]:h-auto dark:bg-transparent"
            >
              <StatusText domain="finding" value={f.status} className="whitespace-normal" />
            </SelectTrigger>
            <SelectContent position="popper" align="end">
              <SelectGroup>
                {FINDING_STATUSES.map((st) => (
                  <SelectItem key={st} value={st}>
                    {statusMeta("finding", st).label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        ) : (
          <StatusText domain="finding" value={f.status} className="@4xl:ms-1 w-fit whitespace-normal" />
        )}
        <div className="ms-auto flex items-center justify-end gap-3">
          <time dateTime={f.ts} className="text-muted-foreground text-xs tabular-nums">
            {formatShortDateTime(f.ts, { seconds: false })}
          </time>
          {!open && detailsLink}
        </div>
      </div>
      {open && (
        <div id={panelId} className="wrap-anywhere min-w-0 space-y-3 border-t bg-muted/30 @lg:p-4 p-2">
          {(hasVerification || detailsLink) && (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2 px-1 text-xs">
              {hasVerification && (
                <>
                  <span className="text-muted-foreground">{t("Automated verification")}</span>
                  {f.verification_status ? <VerificationBadge finding={f} /> : <span>{t("Not recorded")}</span>}
                  {poeLevel > 0 && f.verification_status !== "verified" && (
                    <Badge variant="outline">{t("PoE L{level}", { level: poeLevel })}</Badge>
                  )}
                </>
              )}
              {detailsLink && <span className="ms-auto">{detailsLink}</span>}
              {f.verification_note?.trim() && (
                <p className="flex w-full items-start gap-2 whitespace-pre-wrap text-sm leading-relaxed">
                  <InfoIcon className="mt-1 size-4 shrink-0 text-muted-foreground" />
                  {f.verification_note}
                </p>
              )}
            </div>
          )}
          <FindingSummary finding={f} />
          <FindingEvidenceView finding={f} />
        </div>
      )}
    </div>
  );
}

export function FindingsTab({ taskId }: { taskId: string }) {
  const [findings, setFindings] = React.useState<Finding[]>([]);
  // Until the first good read an empty list means "unknown", not "none".
  const [read, setRead] = React.useState<"loading" | "ok" | "error">("loading");
  const [sortPreference, setSortPreference] = useStoredSortPreference(
    FINDING_SORT_PREFERENCE_KEY,
    FINDING_SORT_FIELDS,
    "time",
    "desc",
  );

  React.useEffect(() => {
    let active = true;
    const load = () => {
      api
        .findings(taskId)
        .then((fs) => {
          if (!active) return;
          setFindings(fs);
          setRead("ok");
        })
        .catch(() => {
          // Keep the last successful snapshot during transient refresh failures.
          if (active) setRead((current) => (current === "ok" ? current : "error"));
        });
    };
    load();
    const stopPolling = setVisibleInterval(load, 3000);
    return () => {
      active = false;
      stopPolling();
    };
  }, [taskId]);

  const onStatus = React.useCallback(async (f: Finding, next: FindingStatus) => {
    if (f.inherited || !f.finding_id || next === f.status) return;
    const prev = f.status;
    setFindings((cur) => cur.map((x) => (x.id === f.id ? { ...x, status: next } : x)));
    try {
      await api.setFindingStatus(f.finding_id, next);
      toast.success(t('Marked as "{status}"', { status: statusMeta("finding", next).label }));
    } catch (e) {
      setFindings((cur) => cur.map((x) => (x.id === f.id ? { ...x, status: prev } : x)));
      toast.error(t("Update failed: {error}", { error: (e as Error).message }));
    }
  }, []);

  const items = findings
    .filter((f) => f.task_id === taskId || f.inherited)
    .sort((a, b) => {
      const compared = Date.parse(a.ts) - Date.parse(b.ts);
      if (compared !== 0) return sortPreference.direction === "asc" ? compared : -compared;
      return b.id.localeCompare(a.id, undefined, { numeric: true });
    });

  return (
    <Card className="@container overflow-hidden py-0">
      <CardContent className="px-0">
        <div className="flex items-center border-b px-4 py-2 text-muted-foreground text-xs">
          <span className="min-w-0 flex-1">{t("Vulnerabilities")}</span>
          <button
            type="button"
            className="inline-flex items-center gap-1 outline-none focus-visible:underline"
            aria-label={
              sortPreference.direction === "asc"
                ? t("Discovery time currently ascending, click to toggle sort direction")
                : t("Discovery time currently descending, click to toggle sort direction")
            }
            onClick={() =>
              setSortPreference((current) => ({
                field: "time",
                direction: current.direction === "asc" ? "desc" : "asc",
              }))
            }
          >
            <span>{t("Discovery time")}</span>
            {sortPreference.direction === "asc" ? (
              <ArrowUpIcon className="size-3.5" />
            ) : (
              <ArrowDownIcon className="size-3.5" />
            )}
          </button>
        </div>
        {items.map((f) => (
          <Row key={f.id} f={f} contextTaskId={taskId} onStatus={onStatus} />
        ))}
        {items.length === 0 && (
          <p className="px-4 py-8 text-center text-muted-foreground text-sm">
            {read === "loading" && t("Loading…")}
            {read === "error" && <span className="text-danger">{t("Could not load")}</span>}
            {read === "ok" && t("No confirmed findings yet for this task or its directly linked tasks.")}
          </p>
        )}
      </CardContent>
    </Card>
  );
}
