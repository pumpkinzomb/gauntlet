"use client";

import { PageHeader } from "@/components/page-header";
import { t } from "@/i18n";

import { SharedBrowserView } from "./_components/shared-browser-view";

// The shared browser: the same Chromium the agents drive through the browser MCP.
// The page shows its viewed tab live (CDP screencast frames over SSE). Take over to
// solve a CAPTCHA, enter an OTP or sign in; the agent's browser tools wait while
// you hold control, and continue in the same tab with the same cookies after
// Hand back. See server/sharedbrowser.go. The live view lives in SharedBrowserView,
// which the task-detail "Live browser" tab reuses; this page is the global,
// ungated entry point.

export default function SharedBrowserPage() {
  return (
    <SharedBrowserView
      header={
        <PageHeader
          title={t("Shared browser")}
          description={t(
            "The browser your agents drive. Take over to solve a CAPTCHA, enter a code or sign in, then hand it back; the agent continues in the same tab.",
          )}
        />
      }
    />
  );
}
