"use client";

import * as React from "react";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { DownloadIcon, KeyRoundIcon, PlusIcon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { CopyButton } from "@/components/copy-button";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import { queryKeys } from "@/lib/query/keys";
import type { APIToken, APITokenCreated } from "@/lib/types";

const MAX_EXPIRY_DAYS = 3650;

const errMsg = (e: unknown) => (e instanceof Error ? e.message : String(e));
const formatTime = (value: string | null) => formatShortDateTime(value, { seconds: false, year: true });

function downloadToken({ name, token }: APITokenCreated) {
  const filename = name.replace(/[^\p{L}\p{M}\p{N}._-]+/gu, "-").replace(/^[.-]+|[.-]+$/g, "") || "api-token";
  const url = URL.createObjectURL(new Blob([token], { type: "text/plain;charset=utf-8" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = `${filename}.token`;
  link.click();
  URL.revokeObjectURL(url);
}

function StatusBadge({ token }: { token: APIToken }) {
  if (token.revoked_at) return <Badge variant="destructive">{t("Revoked")}</Badge>;
  if (token.expires_at && Date.parse(token.expires_at) <= Date.now()) {
    return <Badge variant="secondary">{t("Expired")}</Badge>;
  }
  return <Badge>{t("Active")}</Badge>;
}

/**
 * APITokensCard manages long-lived tokens for automation. The plaintext token is
 * returned only by create: it lives in this component's state until the operator
 * confirms having copied it, and never enters the query or mutation cache.
 */
export function APITokensCard() {
  const queryClient = useQueryClient();
  const tokensQuery = useQuery({ queryKey: queryKeys.apiTokens(), queryFn: api.apiTokens });
  const tokens = tokensQuery.data?.toSorted((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
  const [form, setForm] = React.useState<{ name: string; days: string } | null>(null);
  const [created, setCreated] = React.useState<APITokenCreated | null>(null);
  const [revoking, setRevoking] = React.useState<APIToken | null>(null);

  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens() });

  const create = useMutation({
    mutationFn: async (body: { name: string; expires_in_days?: number }) => {
      setCreated(await api.apiTokenCreate(body));
      setForm(null);
    },
    onError: (e) => toast.error(t("Failed to create the API token: {error}", { error: errMsg(e) })),
    onSettled: () => void refresh(),
  });
  const revoke = useMutation({
    mutationFn: (token: APIToken) => api.apiTokenRevoke(token.id),
    onSuccess: (_, token) => toast.success(t("Revoked {label}", { label: token.name })),
    onError: (e) => toast.error(t("Failed to revoke the API token: {error}", { error: errMsg(e) })),
    // Stays pending until the list is read again, so the row can't be revoked twice.
    onSettled: refresh,
  });

  const name = form?.name.trim() ?? "";
  const days = form?.days.trim() ?? "";
  const daysValid = days === "" || (/^\d+$/.test(days) && Number(days) >= 1 && Number(days) <= MAX_EXPIRY_DAYS);
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!name || !daysValid || create.isPending) return;
    create.mutate({ name, ...(days ? { expires_in_days: Number(days) } : {}) });
  };

  return (
    <Card className="mb-4 break-inside-avoid">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <KeyRoundIcon className="size-4" />
          {t("API tokens")}
        </CardTitle>
        <CardDescription>
          {t(
            "Long-lived tokens for automation such as the bench harness and scripts. Send one as a bearer token. Changing the password does not revoke them.",
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="flex justify-end gap-2">
          <Button variant="outline" size="sm" onClick={() => void refresh()} disabled={tokensQuery.isFetching}>
            <RefreshCwIcon data-icon="inline-start" className={tokensQuery.isFetching ? "animate-spin" : undefined} />
            {t("Refresh")}
          </Button>
          <Button size="sm" onClick={() => setForm({ name: "", days: "" })}>
            <PlusIcon data-icon="inline-start" />
            {t("Create")}
          </Button>
        </div>
        {tokensQuery.isError && (
          <p className="text-destructive text-xs" role="alert">
            {t("Failed to load API tokens: {error}", { error: errMsg(tokensQuery.error) })}
          </p>
        )}
        {tokensQuery.isPending && <p className="text-muted-foreground text-sm">{t("Loading…")}</p>}
        {tokens?.length === 0 && <p className="text-muted-foreground text-sm">{t("No API tokens yet.")}</p>}
        {!!tokens?.length && (
          <ul aria-label={t("API tokens")} className="flex flex-col divide-y rounded-md border">
            {tokens.map((token) => (
              <li key={token.id} className="flex items-center justify-between gap-3 p-3">
                <div className="flex min-w-0 flex-col gap-1">
                  <div className="flex min-w-0 items-center gap-2">
                    <span className="truncate font-medium text-sm" title={token.name}>
                      {token.name}
                    </span>
                    <StatusBadge token={token} />
                  </div>
                  <p className="flex flex-wrap gap-x-3 gap-y-1 text-muted-foreground text-xs">
                    <span>
                      {t("Created")}: {formatTime(token.created_at)}
                    </span>
                    <span>
                      {t("Last used")}: {token.last_used_at ? formatTime(token.last_used_at) : t("Never")}
                    </span>
                    <span>
                      {t("Expires")}: {token.expires_at ? formatTime(token.expires_at) : t("Never")}
                    </span>
                  </p>
                </div>
                {!token.revoked_at && (
                  <Button variant="ghost" size="sm" disabled={revoke.isPending} onClick={() => setRevoking(token)}>
                    {t("Revoke")}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </CardContent>

      <Dialog open={!!form} onOpenChange={(open) => !open && !create.isPending && setForm(null)}>
        <DialogContent>
          <form onSubmit={submit} className="contents">
            <DialogHeader>
              <DialogTitle>{t("Create API token")}</DialogTitle>
              <DialogDescription>{t("The token is shown once, right after it is created.")}</DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-3">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="api-token-name">{t("Name")}</Label>
                <Input
                  id="api-token-name"
                  autoComplete="off"
                  required
                  maxLength={128}
                  value={form?.name ?? ""}
                  disabled={create.isPending}
                  onChange={(e) => setForm((f) => f && { ...f, name: e.target.value })}
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="api-token-days">{t("Expires in (days)")}</Label>
                {/* Not type="number": it reports invalid input as "", which here means never expires. */}
                <Input
                  id="api-token-days"
                  inputMode="numeric"
                  autoComplete="off"
                  placeholder={t("Never")}
                  value={form?.days ?? ""}
                  disabled={create.isPending}
                  aria-invalid={!daysValid}
                  aria-describedby="api-token-days-hint"
                  onChange={(e) => setForm((f) => f && { ...f, days: e.target.value })}
                />
                <p
                  id="api-token-days-hint"
                  className={daysValid ? "text-muted-foreground text-xs" : "text-destructive text-xs"}
                >
                  {t("A whole number from 1 to {max}. Leave blank for a token that never expires.", {
                    max: MAX_EXPIRY_DAYS,
                  })}
                </p>
              </div>
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" disabled={create.isPending} onClick={() => setForm(null)}>
                {t("Cancel")}
              </Button>
              <Button type="submit" disabled={create.isPending || !name || !daysValid}>
                {t("Create")}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* No onOpenChange or close button: only the acknowledgement below dismisses the one-time token. */}
      <Dialog open={!!created}>
        <DialogContent showCloseButton={false}>
          <DialogHeader>
            <DialogTitle>{t("API token created")}</DialogTitle>
            <DialogDescription>{created?.name}</DialogDescription>
          </DialogHeader>
          <p className="font-medium text-destructive text-sm" role="alert">
            {t("Copy this now — it will not be shown again")}
          </p>
          <div className="flex items-center gap-2">
            <Input
              readOnly
              aria-label={t("API token")}
              className="font-mono"
              value={created?.token ?? ""}
              onFocus={(e) => e.target.select()}
            />
            <CopyButton text={created?.token} size="default" />
            <Button
              type="button"
              variant="outline"
              disabled={!created}
              onClick={() => created && downloadToken(created)}
            >
              <DownloadIcon />
              {t("Download")}
            </Button>
          </div>
          <DialogFooter>
            <Button onClick={() => setCreated(null)}>{t("I have copied the token")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog open={!!revoking} onOpenChange={(open) => !open && setRevoking(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Revoke {label}?", { label: revoking?.name ?? "" })}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("Automation using this token stops working immediately. This action cannot be undone.")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction onClick={() => revoking && revoke.mutate(revoking)}>{t("Revoke")}</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
