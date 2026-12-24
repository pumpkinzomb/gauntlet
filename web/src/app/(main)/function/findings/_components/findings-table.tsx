"use client";

import * as React from "react";

import Link from "next/link";

import {
  ActivityIcon,
  ArrowUpRightIcon,
  BugIcon,
  ChevronRightIcon,
  FileTextIcon,
  FlaskConicalIcon,
  RotateCcwIcon,
  ShieldAlertIcon,
  Trash2Icon,
} from "lucide-react";

import { CopyButton } from "@/components/copy-button";
import { EmptyState } from "@/components/empty-state";
import { Markdown } from "@/components/markdown";
import { StatusText } from "@/components/status-text";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { t } from "@/i18n";
import { findingReportMarkdown } from "@/lib/finding-report";
import { formatShortDateTime } from "@/lib/format";
import { usePendingVariables } from "@/lib/query/use-pending";
import { statusMeta, type Tone } from "@/lib/status";
import type {
  ActiveFindingRetest,
  Finding,
  FindingReportState,
  FindingStatus,
  Severity,
  VerificationStatus,
} from "@/lib/types";
import { cn } from "@/lib/utils";

export const SEVERITIES: Severity[] = ["critical", "high", "medium", "low"];

export const FINDING_STATUSES: FindingStatus[] = [
  "pending",
  "in_progress",
  "confirmed",
  "resolved",
  "fixed",
  "false_positive",
  "ignored",
  "duplicate",
  "risk_accepted",
];

export const VERIFICATION_STATUSES: VerificationStatus[] = [
  "verified",
  "unverified",
  "blocked",
  "not_assessed",
  "false_positive",
];

export const FINDING_REPORT_STATES: FindingReportState[] = ["none", "submitted", "accepted", "rejected", "duplicate"];

export const REPORT_STATE_META: Record<FindingReportState, { label: string; tone: Tone }> = {
  none: { label: t("Not submitted"), tone: "slate" },
  submitted: { label: t("Submitted"), tone: "amber" },
  accepted: { label: t("Accepted"), tone: "green" },
  rejected: { label: t("Rejected"), tone: "red" },
  duplicate: { label: t("Duplicate report"), tone: "neutral" },
};

export function ReportStateBadge({ state }: { state?: FindingReportState }) {
  const meta = REPORT_STATE_META[state ?? "none"] ?? REPORT_STATE_META.none;
  return <StatusText tone={meta.tone} label={meta.label} />;
}

// Verification outcome → label/tone, on the same tone tokens StatusBadge uses.
export const VERIFICATION_META: Record<VerificationStatus, { label: string; tone: Tone }> = {
  verified: { label: t("Verified"), tone: "green" },
  unverified: { label: t("Unverified"), tone: "slate" },
  blocked: { label: t("Blocked"), tone: "amber" },
  not_assessed: { label: t("Not assessed"), tone: "red" },
  false_positive: { label: t("False positive"), tone: "neutral" },
};

// VerificationBadge shows the automated verification outcome ("Verified L3" when a
// proof-of-exploitation level is declared). It renders nothing when the finding carries
// no verification status (in-task nodes, payloads from before the column existed).
export function VerificationBadge({ finding }: { finding: Pick<Finding, "verification_status" | "poe_level"> }) {
  const meta = finding.verification_status ? VERIFICATION_META[finding.verification_status] : undefined;
  if (!meta) return null;
  const label =
    finding.verification_status === "verified" && finding.poe_level
      ? `${meta.label} L${finding.poe_level}`
      : meta.label;
  return <StatusText tone={meta.tone} label={label} />;
}

export const UNASSIGNED_TASK = "__unassigned__";

// Inline edit buffer: the expanded row's name/category/severity.
export interface FindingEdit {
  name: string;
  vulnclass: string;
  severity: Severity;
}

export type FindingReport =
  | { status: "loading" | "error" }
  | ({ status: "done" } & Pick<Finding, "report" | "traffic_count" | "report_stale">);

// Exploration node ids are only unique inside a task. Prefer the persisted
// finding id and otherwise namespace the node id by task so editing one group
// cannot update a similarly-named node in another expanded group.
export function findingRowKey(finding: Finding): string {
  if (finding.finding_id) return `finding:${finding.finding_id}`;
  return `node:${finding.task_id ?? UNASSIGNED_TASK}:${finding.id}`;
}

export function isSameFinding(left: Finding, right: Finding): boolean {
  return findingRowKey(left) === findingRowKey(right);
}

export const FINDING_PATCH_KEY = ["patchFinding"] as const;

export type FindingPatch =
  | { severity: Finding["severity"] }
  | { status: FindingStatus }
  | { report_state: FindingReportState };

export function withPendingPatches<T extends Finding>(
  finding: T,
  pending: { finding: Finding; patch: FindingPatch }[],
): T {
  return pending.reduce(
    (row, change) => (row.finding_id === change.finding.finding_id ? { ...row, ...change.patch } : row),
    finding,
  );
}

const COLUMN_COUNT = 10;

interface FindingsTableProps {
  items: Finding[];
  selectedIds: Set<string>;
  onToggleSelected: (id: string, checked: boolean) => void;
  onToggleSelectedPage: (ids: string[], checked: boolean) => void;
  /** The expanded row's findingRowKey; null = all collapsed. */
  expandedKey: string | null;
  onToggleRow: (finding: Finding) => void;
  reports: Record<string, FindingReport>;
  onRetryReport: () => void;
  edit: FindingEdit | null;
  onEditChange: React.Dispatch<React.SetStateAction<FindingEdit | null>>;
  saving: boolean;
  onSave: (finding: Finding) => void;
  onStatusChange: (finding: Finding, next: FindingStatus) => void;
  onReportStateChange: (finding: Finding, next: FindingReportState) => void;
  onRetest: (finding: Finding) => void;
  activeRetests: Record<string, ActiveFindingRetest>;
  onDeepen: (finding: Finding) => void;
  onDelete: (finding: Finding) => void;
  /** The select-all checkbox's accessibility label; the flat and grouped views word it differently. */
  selectAllLabel?: string;
}

/** Retest, deepen and delete. In the row on a wide screen, in the expanded area on a narrow one. */
function FindingActions({
  finding: f,
  retest,
  onRetest,
  onDeepen,
  onDelete,
}: { finding: Finding; retest?: ActiveFindingRetest } & Pick<
  FindingsTableProps,
  "onRetest" | "onDeepen" | "onDelete"
>) {
  return (
    <div className="flex items-center justify-end gap-1">
      {retest ? (
        <Button asChild size="icon-sm" variant="ghost">
          <Link
            href={`/chat?c=${retest.conversation_id}`}
            aria-label={t("View the retest in progress")}
            title={t("View the retest in progress")}
          >
            <Spinner />
          </Link>
        </Button>
      ) : null}
      {!retest && f.finding_id && !f.inherited ? (
        <Button
          size="icon-sm"
          variant="ghost"
          onClick={() => onRetest(f)}
          aria-label={t("Retest")}
          title={t("Retest this vulnerability in a separate conversation")}
        >
          <RotateCcwIcon />
        </Button>
      ) : null}
      {f.finding_id && f.task_id && (
        <Button size="icon-sm" variant="ghost" onClick={() => onDeepen(f)} aria-label={t("Deepen")} title={t("Deepen")}>
          <FlaskConicalIcon />
        </Button>
      )}
      {f.finding_id && (
        <AlertDialog>
          <AlertDialogTrigger asChild>
            <Button
              size="icon"
              variant="ghost"
              className="size-7 text-muted-foreground hover:text-destructive"
              aria-label={t("Delete vulnerability")}
              title={t("Delete vulnerability")}
            >
              <Trash2Icon className="size-4" />
            </Button>
          </AlertDialogTrigger>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t("Delete this vulnerability?")}</AlertDialogTitle>
              <AlertDialogDescription className="[overflow-wrap:anywhere]">
                {t(
                  '"{name}" will be permanently deleted and removed from the findings list, the task findings tab, and the exploration graph. This action cannot be undone.',
                  { name: f.name || f.vulnclass || f.summary || `#${f.finding_id}` },
                )}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t("Cancel")}</AlertDialogCancel>
              <AlertDialogAction onClick={() => onDelete(f)}>{t("Delete")}</AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
    </div>
  );
}

// FindingsTable is the findings list's table body; the flat view and the grouped-by-task view share the same row rendering
// (selection / inline expand / rename & status change / retest / deepen / delete), differing only in the outer container and pagination.
export function FindingsTable({
  items: confirmedItems,
  selectedIds,
  onToggleSelected,
  onToggleSelectedPage,
  expandedKey,
  onToggleRow,
  reports,
  onRetryReport,
  edit,
  onEditChange,
  saving,
  onSave,
  onStatusChange,
  onReportStateChange,
  onRetest,
  activeRetests,
  onDeepen,
  onDelete,
  selectAllLabel = t("Select all on this page"),
}: FindingsTableProps) {
  const pendingPatches = usePendingVariables<{ finding: Finding; patch: FindingPatch }>(FINDING_PATCH_KEY);
  const items = confirmedItems.map((finding) => withPendingPatches(finding, pendingPatches));
  const selectableIds = items.map((finding) => finding.finding_id).filter((id): id is string => Boolean(id));
  const selectedCount = selectableIds.filter((id) => selectedIds.has(id)).length;
  let headerChecked: boolean | "indeterminate" = false;
  if (selectableIds.length > 0 && selectedCount === selectableIds.length) {
    headerChecked = true;
  } else if (selectedCount > 0) {
    headerChecked = "indeterminate";
  }

  return (
    /* Fixed column widths keep expanded content from stretching the table; narrow screens drop columns, which the expanded row and the detail page still show. */
    <Table className="table-fixed">
      <TableHeader>
        <TableRow>
          <TableHead className="w-10">
            <Checkbox
              checked={headerChecked}
              onCheckedChange={(checked) => onToggleSelectedPage(selectableIds, checked === true)}
              aria-label={selectAllLabel}
            />
          </TableHead>
          <TableHead className="w-8 px-1" />
          <TableHead className="w-24">{t("Severity")}</TableHead>
          <TableHead>{t("Vulnerability")}</TableHead>
          <TableHead className="w-40 max-xl:hidden">{t("Asset")}</TableHead>
          <TableHead className="w-32 max-sm:hidden">{t("Status")}</TableHead>
          <TableHead className="w-36 max-lg:hidden">{t("Report")}</TableHead>
          <TableHead className="w-44 max-2xl:hidden">{t("Task")}</TableHead>
          <TableHead className="w-30 max-lg:hidden">{t("Time")}</TableHead>
          <TableHead className="w-28 text-end max-md:hidden">{t("Actions")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((f) => {
          const rowKey = findingRowKey(f);
          const open = expandedKey === rowKey;
          const rep = reports[rowKey];
          const report = open && rep?.status === "done" ? findingReportMarkdown(rep) : "";
          const retest = f.finding_id ? activeRetests[f.finding_id] : undefined;
          return (
            <React.Fragment key={rowKey}>
              <TableRow
                className="cursor-pointer"
                role="button"
                tabIndex={0}
                aria-expanded={open}
                onClick={() => onToggleRow(f)}
                onKeyDown={(event) => {
                  if (event.target !== event.currentTarget || (event.key !== "Enter" && event.key !== " ")) return;
                  event.preventDefault();
                  onToggleRow(f);
                }}
              >
                <TableCell onClick={(e) => e.stopPropagation()}>
                  {f.finding_id && (
                    <Checkbox
                      checked={selectedIds.has(f.finding_id)}
                      onCheckedChange={(c) => onToggleSelected(f.finding_id as string, c === true)}
                      aria-label={t("Select this vulnerability")}
                    />
                  )}
                </TableCell>
                <TableCell className="px-1">
                  <ChevronRightIcon
                    className={cn("size-4 text-muted-foreground transition-transform", open && "rotate-90")}
                  />
                </TableCell>
                <TableCell>
                  <StatusText domain="severity" value={f.severity} />
                </TableCell>
                <TableCell>
                  <div className="flex min-w-0 items-center gap-2">
                    {f.finding_id && (
                      <Badge
                        variant="outline"
                        className="border-0 px-0 font-mono font-normal text-muted-foreground max-sm:hidden"
                      >
                        #{f.finding_id}
                      </Badge>
                    )}
                    {f.finding_id ? (
                      <Link
                        href={`/function/findings/detail?id=${f.finding_id}`}
                        onClick={(e) => e.stopPropagation()}
                        className="max-w-full truncate font-medium hover:text-primary hover:underline sm:max-w-[80%] sm:shrink-0"
                        title={t("View finding details")}
                      >
                        {f.name || f.vulnclass || t("Uncategorized")}
                      </Link>
                    ) : (
                      <span className="truncate font-medium">{f.name || f.vulnclass || t("Uncategorized")}</span>
                    )}
                    <span className="min-w-0 flex-1 truncate text-muted-foreground max-sm:hidden" title={f.summary}>
                      {f.summary}
                    </span>
                    <span className="flex shrink-0 items-center gap-2 max-md:hidden">
                      <VerificationBadge finding={f} />
                      {f.traffic_count != null && (
                        <span
                          className="inline-flex items-center gap-1 text-muted-foreground text-xs"
                          title={t("Traffic evidence: {count}", { count: f.traffic_count })}
                        >
                          <ActivityIcon aria-hidden className="size-3.5" />
                          <span className="sr-only">{t("Traffic evidence: {count}", { count: f.traffic_count })}</span>
                          <span aria-hidden>{f.traffic_count}</span>
                        </span>
                      )}
                    </span>
                  </div>
                  <span className="sm:hidden">
                    <StatusText domain="finding" value={f.status} />
                  </span>
                </TableCell>
                <TableCell className="max-xl:hidden">
                  {f.assets && f.assets.length > 0 ? (
                    <div className="flex min-w-0 items-center gap-1.5" title={f.assets.map((a) => a.label).join("\n")}>
                      <code className="truncate text-xs">{f.assets[0].label}</code>
                      {f.assets.length > 1 && (
                        <span className="shrink-0 text-muted-foreground text-xs">+{f.assets.length - 1}</span>
                      )}
                    </div>
                  ) : (
                    <span className="text-muted-foreground">—</span>
                  )}
                </TableCell>
                <TableCell className="max-sm:hidden" onClick={(e) => e.stopPropagation()}>
                  {f.finding_id ? (
                    <Select value={f.status} onValueChange={(v) => onStatusChange(f, v as FindingStatus)}>
                      <SelectTrigger
                        size="sm"
                        className="-ms-1.5 w-full border-transparent px-1.5 hover:bg-muted dark:bg-transparent"
                      >
                        <StatusText domain="finding" value={f.status} />
                      </SelectTrigger>
                      <SelectContent position="popper" align="end">
                        {FINDING_STATUSES.map((st) => (
                          <SelectItem key={st} value={st}>
                            {statusMeta("finding", st).label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  ) : (
                    <StatusText domain="finding" value={f.status} />
                  )}
                </TableCell>
                <TableCell className="max-lg:hidden" onClick={(e) => e.stopPropagation()}>
                  {f.finding_id ? (
                    <Select
                      value={f.report_state ?? "none"}
                      onValueChange={(v) => onReportStateChange(f, v as FindingReportState)}
                    >
                      <SelectTrigger
                        size="sm"
                        className="-ms-1.5 w-full border-transparent px-1.5 hover:bg-muted dark:bg-transparent"
                      >
                        <ReportStateBadge state={f.report_state} />
                      </SelectTrigger>
                      <SelectContent position="popper" align="end">
                        {FINDING_REPORT_STATES.map((st) => (
                          <SelectItem key={st} value={st}>
                            {REPORT_STATE_META[st].label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  ) : (
                    <ReportStateBadge state={f.report_state} />
                  )}
                </TableCell>
                <TableCell className="max-2xl:hidden">
                  {f.task_id ? (
                    <Link
                      href={`/function/tasks/detail?id=${f.task_id}`}
                      onClick={(e) => e.stopPropagation()}
                      className="inline-flex max-w-full items-center gap-1 text-primary hover:underline"
                      title={f.task_description}
                    >
                      <span className="truncate">{f.task_description}</span>
                      <ArrowUpRightIcon className="size-3 shrink-0" />
                    </Link>
                  ) : (
                    <span className="text-muted-foreground">—</span>
                  )}
                </TableCell>
                <TableCell className="text-muted-foreground text-xs max-lg:hidden">
                  {formatShortDateTime(f.ts, { seconds: false })}
                </TableCell>
                <TableCell className="max-md:hidden" onClick={(e) => e.stopPropagation()}>
                  <FindingActions
                    finding={f}
                    retest={retest}
                    onRetest={onRetest}
                    onDeepen={onDeepen}
                    onDelete={onDelete}
                  />
                </TableCell>
              </TableRow>
              {open && (
                <TableRow className="hover:bg-transparent">
                  {/* whitespace-normal overrides TableCell's default nowrap, otherwise the expanded area's text
                      is forced onto one line and overflows the cell. */}
                  <TableCell colSpan={COLUMN_COUNT} className="bg-muted/30 whitespace-normal">
                    <div className="flex flex-col gap-3 py-2">
                      <div className="flex items-center justify-between gap-2 md:hidden">
                        <span className="text-muted-foreground text-xs tabular-nums">
                          {formatShortDateTime(f.ts, { seconds: false })}
                        </span>
                        <FindingActions
                          finding={f}
                          retest={retest}
                          onRetest={onRetest}
                          onDeepen={onDeepen}
                          onDelete={onDelete}
                        />
                      </div>
                      {/* Inline edit: name/category/severity, editable and savable (standalone finding rows only). */}
                      {f.finding_id && edit && (
                        <div className="flex flex-wrap items-end gap-3">
                          <div className="flex min-w-[12rem] flex-1 flex-col gap-1">
                            <Label className="text-xs text-muted-foreground">{t("Vulnerability")}</Label>
                            <Input
                              value={edit.name}
                              onChange={(e) => onEditChange((s) => (s ? { ...s, name: e.target.value } : s))}
                              placeholder={t("Readable title; falls back to category when empty")}
                            />
                          </div>
                          <div className="flex min-w-[10rem] flex-col gap-1">
                            <Label className="text-xs text-muted-foreground">{t("Category")}</Label>
                            <Input
                              value={edit.vulnclass}
                              onChange={(e) => onEditChange((s) => (s ? { ...s, vulnclass: e.target.value } : s))}
                              placeholder={t("e.g. SQL Injection")}
                            />
                          </div>
                          <div className="flex flex-col gap-1">
                            <Label className="text-xs text-muted-foreground">{t("Severity")}</Label>
                            <Select
                              value={edit.severity}
                              onValueChange={(v) => onEditChange((s) => (s ? { ...s, severity: v as Severity } : s))}
                            >
                              <SelectTrigger size="sm" className="w-28">
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                {SEVERITIES.map((sv) => (
                                  <SelectItem key={sv} value={sv}>
                                    {statusMeta("severity", sv).label}
                                  </SelectItem>
                                ))}
                              </SelectContent>
                            </Select>
                          </div>
                          <Button size="sm" disabled={saving} onClick={() => onSave(f)}>
                            {saving ? t("Saving…") : t("Save")}
                          </Button>
                        </div>
                      )}
                      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                        <ShieldAlertIcon className="size-3.5" />
                        {t("Evidence")}
                        {f.vulnclass && (
                          <span>
                            · {t("Type:")}
                            <code className="rounded bg-muted px-1.5 py-0.5 font-mono">{f.vulnclass}</code>
                          </span>
                        )}
                        {f.param_id && <code className="rounded bg-muted px-1.5 py-0.5 font-mono">{f.param_id}</code>}
                        {f.assets && f.assets.length > 0 && (
                          <span className="flex flex-wrap items-center gap-1">
                            · {t("Assets:")}
                            {f.assets.map((a) => (
                              <code key={a.id} className="rounded bg-muted px-1.5 py-0.5 font-mono" title={a.type}>
                                {a.label}
                              </code>
                            ))}
                          </span>
                        )}
                      </div>
                      <pre className="overflow-x-auto rounded-md bg-muted px-3 py-2 font-mono text-xs whitespace-pre-wrap">
                        {f.evidence}
                      </pre>

                      {/* Detailed report (Markdown): lazily loaded by finding_id on expand, viewable without entering the detail page. */}
                      {f.finding_id && (
                        <div className="flex flex-col gap-1.5">
                          <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
                            <Link
                              className="inline-flex items-center gap-2 text-foreground hover:underline"
                              href={`/function/findings/detail?id=${encodeURIComponent(f.finding_id)}&tab=report`}
                            >
                              <FileTextIcon className="size-3.5" />
                              {t("Detailed report")}
                              <ArrowUpRightIcon className="size-3.5" />
                            </Link>
                            {report && (
                              <CopyButton
                                text={report}
                                successMessage={t("Detailed report copied")}
                                variant="ghost"
                                className="h-6 px-2 text-xs"
                              />
                            )}
                          </div>
                          {(() => {
                            if (!rep || rep.status === "loading")
                              return <p className="text-xs text-muted-foreground">{t("Loading…")}</p>;
                            if (rep.status === "error")
                              return (
                                <div className="flex items-center justify-between gap-3 text-destructive text-xs">
                                  {t("Failed to load the report.")}
                                  <Button variant="outline" size="sm" onClick={onRetryReport}>
                                    {t("Retry")}
                                  </Button>
                                </div>
                              );
                            if (!report)
                              return <p className="text-xs text-muted-foreground">{t("No detailed report yet.")}</p>;
                            return (
                              // break-words inherits into paragraphs/lists; pre additionally gets
                              // whitespace-pre-wrap so code blocks wrap too — otherwise long code lines/URLs
                              // would stretch the colSpan cell and push the whole table into horizontal scrolling.
                              <div className="min-w-0 break-words border-t pt-3 [&_pre]:whitespace-pre-wrap">
                                <Markdown text={report} />
                              </div>
                            );
                          })()}
                        </div>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              )}
            </React.Fragment>
          );
        })}
        {items.length === 0 && (
          <TableRow>
            <TableCell colSpan={COLUMN_COUNT} className="whitespace-normal py-10">
              <EmptyState
                icon={BugIcon}
                title={t("No matching findings.")}
                description={t("Clear the filters, or check back once a task confirms a finding.")}
              />
            </TableCell>
          </TableRow>
        )}
      </TableBody>
    </Table>
  );
}
