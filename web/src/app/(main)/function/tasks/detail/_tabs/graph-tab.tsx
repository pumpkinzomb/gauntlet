"use client";

import * as React from "react";

import { ExplorationGraph } from "@/components/exploration-graph";
import { Card, CardContent } from "@/components/ui/card";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import type { Edge, TaskNode } from "@/lib/types";

const HINTS = { loading: t("Loading…"), error: t("Could not load"), ok: undefined };

export function GraphTab({ taskId }: { taskId: string }) {
  const [nodes, setNodes] = React.useState<TaskNode[]>([]);
  const [edges, setEdges] = React.useState<Edge[]>([]);
  // Signature of the previous graph data: polling skips setState on identical data to avoid
  // rebuilding the whole graph (so dragging is not jarred by the 20s poll). Only render-affecting fields count.
  const [status, setStatus] = React.useState<"loading" | "ok" | "error">("loading");
  const sigRef = React.useRef("");

  React.useEffect(() => {
    let cancelled = false;
    sigRef.current = ""; // task switch: force the next refresh
    const load = () => {
      api
        .explorationGraph(taskId)
        .then((g) => {
          if (cancelled) return;
          setStatus("ok");
          const ns = g.nodes ?? [];
          const es = g.edges ?? [];
          const sig = JSON.stringify([
            ns.map((n) => [n.id, n.type, n.state, n.priority, n.payload]),
            es.map((e) => [e.src, e.dst, e.rel]),
          ]);
          if (sig === sigRef.current) return; // unchanged → do not rebuild
          sigRef.current = sig;
          setNodes(ns);
          setEdges(es);
        })
        .catch(() => {
          // Keep the last good graph; before the first one, say so instead of showing an empty graph.
          if (!cancelled) setStatus((current) => (current === "ok" ? current : "error"));
        });
    };
    load();
    const stopPolling = setVisibleInterval(load, 20000);
    return () => {
      cancelled = true;
      stopPolling();
    };
  }, [taskId]);

  return (
    <Card className="py-0">
      <CardContent className="p-0">
        <ExplorationGraph nodes={nodes} edges={edges} taskId={taskId} className="h-[72vh]" emptyHint={HINTS[status]} />
      </CardContent>
    </Card>
  );
}
