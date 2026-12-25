"use client";

import * as React from "react";

import { useQuery } from "@tanstack/react-query";
import { GraduationCapIcon } from "lucide-react";

import { EmptyState } from "@/components/empty-state";
import { PageHeader } from "@/components/page-header";
import { ReadErrorNotice } from "@/components/read-error-notice";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { queryKeys } from "@/lib/query/keys";
import { type Tone, toneClasses } from "@/lib/status";
import type { Lesson } from "@/lib/types";

type KindFilter = "all" | Lesson["kind"];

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

function LessonCard({ lesson }: { lesson: Lesson }) {
  const meta = KIND_META[lesson.kind];
  return (
    <Card>
      <CardContent className="flex flex-col gap-2 py-3">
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
      </CardContent>
    </Card>
  );
}

export default function LessonsPage() {
  const [kind, setKind] = React.useState<KindFilter>("all");

  const lessonsQuery = useQuery({
    queryKey: queryKeys.lessons(kind === "all" ? undefined : kind),
    queryFn: () => api.lessons(kind === "all" ? undefined : kind),
  });
  const data = lessonsQuery.data;
  const lessons = data?.lessons ?? [];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={t("Lessons")}
        description={t("Cross-task evidence the system reuses when planning")}
        meta={data && <ModeBadge mode={data.mode} />}
      />

      <ToggleGroup
        type="single"
        value={kind}
        onValueChange={(value) => value && setKind(value as KindFilter)}
        variant="outline"
        size="sm"
        spacing={0}
      >
        {(
          [
            ["all", t("All")],
            ["positive", t("Positive")],
            ["negative", t("Negative")],
            ["caution", t("Caution")],
          ] as const
        ).map(([val, label]) => (
          <ToggleGroupItem key={val} value={val} aria-label={t("Filter by {label}", { label })}>
            {label}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>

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
        />
      ) : (
        <div className="flex flex-col gap-2">
          {lessons.map((lesson) => (
            <LessonCard key={lesson.id} lesson={lesson} />
          ))}
        </div>
      )}
    </div>
  );
}
