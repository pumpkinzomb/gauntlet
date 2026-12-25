"use client";

import * as React from "react";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { GraduationCapIcon, SearchIcon, XIcon } from "lucide-react";

import { EmptyState } from "@/components/empty-state";
import { PageHeader } from "@/components/page-header";
import { ReadErrorNotice } from "@/components/read-error-notice";
import { TablePagination } from "@/components/table-pagination";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { queryKeys } from "@/lib/query/keys";
import { type Tone, toneClasses } from "@/lib/status";
import type { Lesson } from "@/lib/types";

type KindFilter = "all" | Lesson["kind"];

const DEFAULT_PAGE_SIZE = 20;

// Kind → tone + label: positive is a confirmed lesson (green), negative a falsified
// one (red), caution a hazard to weigh (amber). Mirrors the app's status tones.
const KIND_META: Record<Lesson["kind"], { tone: Tone; label: () => string }> = {
  positive: { tone: "green", label: () => t("Confirmed") },
  negative: { tone: "red", label: () => t("Falsified") },
  caution: { tone: "amber", label: () => t("Caution") },
};

// Whether lessons currently reach the planner's prompts.
function ModeBadge({ mode }: { mode: string }) {
  if (mode === "inject") {
    return <Badge className={toneClasses.green}>{t("Injected into prompts")}</Badge>;
  }
  if (mode === "shadow") {
    return <Badge variant="secondary">{t("Shadow — logged only")}</Badge>;
  }
  return (
    <Badge variant="outline" className="text-muted-foreground">
      {t("Off — not used")}
    </Badge>
  );
}

// LessonRow renders one lesson as a bordered list row: kind badge + evidence-count pill,
// scope (company or Generic + category), the cue/action text, and the evidence chips. A
// dense table can't hold the long action text and monospace evidence chips readably, so the
// list keeps the Tasks-page toolbar/pagination chrome while giving each lesson room.
function LessonRow({ lesson }: { lesson: Lesson }) {
  const meta = KIND_META[lesson.kind];
  return (
    <div className="flex flex-col gap-2 px-4 py-3 lg:px-6">
      <div className="flex flex-wrap items-center gap-2">
        <Badge className={toneClasses[meta.tone]}>{meta.label()}</Badge>
        <Badge variant="outline" className="text-muted-foreground">
          {t("{count} evidence", { count: lesson.support })}
        </Badge>
        <span className="text-muted-foreground text-xs">
          {lesson.company_name ? lesson.company_name : t("Generic")}
        </span>
        {lesson.category_name && <span className="text-muted-foreground text-xs">· {lesson.category_name}</span>}
      </div>

      <div className="min-w-0">
        {lesson.cue && <p className="text-muted-foreground text-xs">{lesson.cue}</p>}
        <p className="text-sm">{lesson.action}</p>
      </div>

      {lesson.evidence.length > 0 && (
        <div className="flex flex-wrap gap-1">
          {lesson.evidence.map((ev, i) => (
            <code
              key={`${lesson.id}-${i}`}
              className="max-w-full wrap-anywhere rounded bg-muted px-1.5 py-0.5 font-mono text-muted-foreground text-xs"
            >
              {ev}
            </code>
          ))}
        </div>
      )}
    </div>
  );
}

export default function LessonsPage() {
  const [kind, setKind] = React.useState<KindFilter>("all");
  // input is the live text field; q is debounced so typing doesn't spam the server.
  const [input, setInput] = React.useState("");
  const [q, setQ] = React.useState("");
  const [page, setPage] = React.useState(1); // 1-based, for TablePagination
  const [pageSize, setPageSize] = React.useState(DEFAULT_PAGE_SIZE);

  React.useEffect(() => {
    const id = setTimeout(() => setQ(input.trim()), 300);
    return () => clearTimeout(id);
  }, [input]);

  // Any filter change resets to the first page so the server offset matches.
  // biome-ignore lint/correctness/useExhaustiveDependencies: q and kind intentionally reset pagination.
  React.useEffect(() => {
    setPage(1);
  }, [q, kind]);

  const offset = (page - 1) * pageSize;
  const kindParam = kind === "all" ? undefined : kind;
  const qParam = q || undefined;

  const lessonsQuery = useQuery({
    // keys.lessons keys by kind/q/offset; pageSize is appended so changing the page
    // size (same offset 0) still busts the cache.
    queryKey: [...queryKeys.lessons({ kind: kindParam, q: qParam, offset }), pageSize],
    queryFn: () => api.lessons({ kind: kindParam, q: qParam, offset, limit: pageSize }),
    placeholderData: keepPreviousData,
  });
  const data = lessonsQuery.data;
  const lessons = data?.lessons ?? [];
  const total = data?.total ?? 0;

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("Lessons")}
        description={t("Cross-task evidence the system reuses when planning")}
        meta={data && <ModeBadge mode={data.mode} />}
      />

      <Card>
        <CardContent className="flex flex-col gap-4 px-0">
          <div className="flex flex-wrap items-center gap-2 px-4 lg:px-6">
            <div className="relative w-full sm:max-w-60">
              <SearchIcon className="pointer-events-none absolute top-1/2 start-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                placeholder={t("Search cue / action / company / category")}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                className="ps-8"
              />
              {input && (
                <button
                  type="button"
                  onClick={() => setInput("")}
                  aria-label={t("Clear search")}
                  className="absolute top-1/2 end-2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                >
                  <XIcon className="size-4" />
                </button>
              )}
            </div>
            <Select value={kind} onValueChange={(value) => setKind(value as KindFilter)}>
              <SelectTrigger className="w-36" aria-label={t("Filter by {label}", { label: t("Kind") })}>
                <SelectValue placeholder={t("Kind")} />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="all">{t("All")}</SelectItem>
                  <SelectItem value="positive">{t("Positive")}</SelectItem>
                  <SelectItem value="negative">{t("Negative")}</SelectItem>
                  <SelectItem value="caution">{t("Caution")}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>

          {lessonsQuery.isPending ? (
            <div className="flex justify-center py-12">
              <Spinner />
            </div>
          ) : lessonsQuery.isError ? (
            <ReadErrorNotice error={lessonsQuery.error} onRetry={() => void lessonsQuery.refetch()} />
          ) : lessons.length === 0 ? (
            <EmptyState
              icon={GraduationCapIcon}
              title={t("No lessons yet")}
              description={t("They appear once tasks confirm findings or workers file debriefs.")}
              className="py-20"
            />
          ) : (
            <div className="flex flex-col divide-y border-t">
              {lessons.map((lesson) => (
                <LessonRow key={lesson.id} lesson={lesson} />
              ))}
            </div>
          )}

          <TablePagination
            page={page}
            pageSize={pageSize}
            total={total}
            onPageChange={setPage}
            onPageSizeChange={(size) => {
              setPageSize(size);
              setPage(1);
            }}
          />
        </CardContent>
      </Card>
    </div>
  );
}
