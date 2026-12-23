"use client";

import { useEffect, useReducer } from "react";

import { useRouter } from "next/navigation";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { auth } from "@/lib/auth";

import { AuthBrandHeader, AuthBrandPanel } from "../_components/auth-brand-panel";
import { initialSetupPageState, setupPageReducer } from "./_state/setup-page.reducer";

export default function SetupPage() {
  const router = useRouter();
  const [state, dispatch] = useReducer(setupPageReducer, initialSetupPageState);
  const { password, confirm, setupToken } = state.form;
  // when the initialization state cannot be fetched, do not default to "not initialized" — that would show the setup form to an
  // instance that already has a password, and following it would overwrite the original. Close the entrance instead.
  const { checking, unavailable, submitting: loading, error } = state.status;

  useEffect(() => {
    api
      .authStatus()
      .then(({ initialized }) => {
        if (initialized) router.replace("/login");
      })
      .catch((err) => {
        dispatch({
          type: "statusCheckFailed",
          error: err instanceof Error ? err.message : t("Unable to connect to the backend service"),
        });
      })
      .finally(() => dispatch({ type: "statusChecked" }));
  }, [router]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (password !== confirm) {
      dispatch({ type: "validationFailed", error: t("The two passwords do not match") });
      return;
    }
    if (password.length < 12) {
      dispatch({ type: "validationFailed", error: t("Password must be at least 12 characters") });
      return;
    }
    dispatch({ type: "submitStarted" });
    try {
      const { token } = await api.initPassword(password, setupToken.trim());
      auth.setToken(token);
      router.replace("/function/tasks");
    } catch (err) {
      dispatch({ type: "submitFailed", error: err instanceof Error ? err.message : t("Initialization failed") });
    } finally {
      dispatch({ type: "submitFinished" });
    }
  }

  if (checking) return null;

  return (
    <div className="flex h-dvh">
      <AuthBrandPanel />

      {/* Right panel */}
      <div className="flex w-full items-center justify-center overflow-y-auto bg-background p-6 sm:p-8 lg:w-3/5">
        <div className="m-auto w-full max-w-sm space-y-8 py-12">
          <AuthBrandHeader />
          <div className="space-y-2">
            <h1 className="text-2xl font-semibold tracking-tight">
              {unavailable ? t("Cannot confirm initialization state") : t("Set initial password")}
            </h1>
            <p className="text-sm text-muted-foreground">
              {unavailable
                ? t(
                    "The backend or database is temporarily unavailable. To avoid overwriting a password already set on this instance, setup is temporarily closed — restore the service and try again.",
                  )
                : t(
                    "First time using GAUNTLET? Enter the setup token from the server log, then set a login password for the account (at least 12 characters)",
                  )}
            </p>
          </div>
          {unavailable ? (
            <div className="flex flex-col gap-4">
              {error && <p className="text-center text-sm text-destructive">{error}</p>}
              <Button type="button" className="w-full" onClick={() => window.location.reload()}>
                {t("Retry")}
              </Button>
            </div>
          ) : (
            <form onSubmit={handleSubmit} className="flex flex-col gap-4">
              <div className="space-y-1.5">
                <Label htmlFor="setup-token">{t("Setup token")}</Label>
                <Input
                  id="setup-token"
                  value={setupToken}
                  onChange={(e) => dispatch({ type: "formFieldChanged", patch: { setupToken: e.target.value } })}
                  placeholder={t("Printed in the server log at startup")}
                  autoFocus
                  autoComplete="off"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="password">{t("New password")}</Label>
                <Input
                  id="password"
                  type="password"
                  value={password}
                  onChange={(e) => dispatch({ type: "formFieldChanged", patch: { password: e.target.value } })}
                  placeholder={t("At least 12 characters")}
                  autoComplete="new-password"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="confirm">{t("Confirm password")}</Label>
                <Input
                  id="confirm"
                  type="password"
                  value={confirm}
                  onChange={(e) => dispatch({ type: "formFieldChanged", patch: { confirm: e.target.value } })}
                  placeholder={t("Enter the password again")}
                  autoComplete="new-password"
                />
              </div>
              {error && <p className="text-sm text-destructive">{error}</p>}
              <Button
                type="submit"
                className="w-full"
                disabled={loading || !setupToken.trim() || !password || !confirm}
              >
                {loading ? t("Saving...") : t("Set password and sign in")}
              </Button>
              <p className="rounded-md border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
                {t(
                  "Traffic capture is on by default: captured HTTP traffic is required for findings to prove goals. Turn it off in System settings if requests must not be recorded. Disabling it stops agent and proxy recording, but the browser extension keeps capturing until you press Stop in the extension.",
                )}
              </p>
            </form>
          )}
        </div>
      </div>
    </div>
  );
}
