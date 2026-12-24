"use client";

import * as React from "react";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2Icon, PlusIcon, SaveIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { ReadErrorNotice } from "@/components/read-error-notice";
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
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { OPENAI_COMPATIBLE_PRESET } from "@/lib/openai-compatible";
import { refreshQueries } from "@/lib/query/client";
import { queryKeys } from "@/lib/query/keys";
import type { LLMProvider } from "@/lib/types";

/** Wire formats; `compatible` adds the profile form's OpenAI-compatible preset. */
export function FormatItems({ compatible }: { compatible?: boolean }) {
  return (
    <>
      <SelectItem value="anthropic">Anthropic</SelectItem>
      <SelectItem value="openai">OpenAI (Chat Completions)</SelectItem>
      <SelectItem value="openai-responses">OpenAI (Responses API)</SelectItem>
      {compatible && <SelectItem value={OPENAI_COMPATIBLE_PRESET}>Custom OpenAI-compatible</SelectItem>}
      <SelectItem value="ollama">{t("Ollama (local, no key needed)")}</SelectItem>
      <SelectItem value="bedrock-gateway">Bedrock gateway</SelectItem>
    </>
  );
}

function providerDraft(provider: LLMProvider | null) {
  return {
    name: provider?.name ?? "",
    format: provider?.format ?? "anthropic",
    baseUrl: provider?.base_url ?? "",
    proxy: provider?.proxy ?? "",
    userAgent: provider?.user_agent ?? "",
    apiKey: "",
    customHeaders: "",
    clearCustomHeaders: false,
  };
}

/** Mounted only while open, so every opening starts from the saved provider. */
function ProviderForm({
  provider,
  onClose,
  onSaved,
}: {
  provider: LLMProvider | null; // null = create
  onClose: () => void;
  onSaved: () => void;
}) {
  const [form, setForm] = React.useState(() => providerDraft(provider));
  const set = (patch: Partial<typeof form>) => setForm((f) => ({ ...f, ...patch }));
  const bedrock = form.format === "bedrock-gateway";

  const save = useMutation({
    // Variables hold the key; do not keep them after the request.
    gcTime: 0,
    mutationFn: () =>
      api.saveLLMProvider(provider?.id, {
        name: form.name.trim(),
        format: form.format,
        base_url: form.baseUrl.trim(),
        proxy: form.proxy.trim(),
        user_agent: form.userAgent.trim(),
        api_key: form.apiKey,
        custom_headers: bedrock ? form.customHeaders : "",
        clear_custom_headers: form.clearCustomHeaders,
      }),
    onSuccess: ({ active_profile_reload: reload, cleared_extra_body: cleared }) => {
      if (reload === "failed") toast.warning(t("Profile saved, but the active profile could not be reloaded."));
      else toast.success(t("Saved"));
      if (cleared?.length) {
        toast.warning(
          t("The endpoint changed, so extra arguments were cleared on: {names}", { names: cleared.join(", ") }),
          {
            duration: 15000,
          },
        );
      }
      onSaved();
      onClose();
    },
    onError: (e) => toast.error(t("Save failed: {error}", { error: e.message })),
  });

  const keyPlaceholder = provider?.api_key_hint
    ? t("Set ({hint}); leave empty to keep it", { hint: provider.api_key_hint })
    : "sk-…";

  return (
    <>
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="grid gap-2">
            <Label htmlFor="pv-name">{t("Name")}</Label>
            <Input id="pv-name" value={form.name} onChange={(e) => set({ name: e.target.value })} />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="pv-format">{t("Format")}</Label>
            <Select value={form.format} onValueChange={(v) => set({ format: v as LLMProvider["format"] })}>
              <SelectTrigger id="pv-format">
                <SelectValue placeholder={t("Select a format")} />
              </SelectTrigger>
              <SelectContent>
                <FormatItems />
              </SelectContent>
            </Select>
          </div>
        </div>
        <div className="grid gap-2">
          <Label htmlFor="pv-base-url">{bedrock ? "Gateway base URL (required)" : t("Base URL (optional)")}</Label>
          <Input
            id="pv-base-url"
            className="font-mono"
            value={form.baseUrl}
            onChange={(e) => set({ baseUrl: e.target.value })}
          />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="pv-api-key">{bedrock ? "Bearer token" : "API Key"}</Label>
          <Input
            id="pv-api-key"
            type="password"
            placeholder={keyPlaceholder}
            value={form.apiKey}
            onChange={(e) => set({ apiKey: e.target.value })}
            // Keep password managers from overwriting the stored key.
            autoComplete="new-password"
            spellCheck={false}
            data-1p-ignore="true"
            data-lpignore="true"
          />
        </div>
        {bedrock && (
          <div className="grid gap-2">
            <Label htmlFor="pv-custom-headers">Custom gateway headers (optional)</Label>
            <textarea
              id="pv-custom-headers"
              className="min-h-20 w-full rounded-md border bg-background px-3 py-2 font-mono text-sm"
              placeholder="X-Example-Route: demo"
              value={form.customHeaders}
              onChange={(e) => set({ customHeaders: e.target.value, clearCustomHeaders: false })}
              spellCheck={false}
            />
            <p className="text-muted-foreground text-xs">
              One Name: Value per line. Values are encrypted and cannot be viewed after saving. Leave blank to keep
              saved headers.
            </p>
            {provider?.custom_headers_set && (
              <label className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={form.clearCustomHeaders}
                  onChange={(e) =>
                    set({
                      clearCustomHeaders: e.target.checked,
                      customHeaders: e.target.checked ? "" : form.customHeaders,
                    })
                  }
                />
                Clear saved custom headers
              </label>
            )}
          </div>
        )}
        <div className="grid gap-2">
          <Label htmlFor="pv-proxy">{t("Proxy (optional)")}</Label>
          <Input
            id="pv-proxy"
            className="font-mono"
            placeholder="socks5://user:pass@127.0.0.1:1080 · http://127.0.0.1:8080"
            value={form.proxy}
            onChange={(e) => set({ proxy: e.target.value })}
          />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="pv-user-agent">{t("Custom User-Agent (optional)")}</Label>
          <Input
            id="pv-user-agent"
            className="font-mono"
            placeholder={t("e.g. my-app/1.0 (empty = default UA)")}
            value={form.userAgent}
            onChange={(e) => set({ userAgent: e.target.value })}
          />
        </div>
      </div>
      <div className="flex gap-2 border-t px-4 py-3">
        <Button
          className="flex-1"
          disabled={save.isPending}
          onClick={() => {
            if (!form.name.trim()) toast.error(t("Please fill in a provider name"));
            else save.mutate();
          }}
        >
          {save.isPending && <Loader2Icon className="animate-spin" />}
          {!save.isPending && (provider ? <SaveIcon /> : <PlusIcon />)}
          {provider ? t("Save") : t("Create")}
        </Button>
      </div>
    </>
  );
}

export function ProvidersPanel() {
  const queryClient = useQueryClient();
  const query = useQuery({ queryKey: queryKeys.llmProviders(), queryFn: api.llmProviders });
  const providers = query.data ?? [];
  // The provider stays put on close so the title does not change while the drawer animates out.
  const [editor, setEditor] = React.useState<{ open: boolean; provider: LLMProvider | null }>({
    open: false,
    provider: null,
  });
  const setOpen = (open: boolean) => setEditor((e) => ({ ...e, open }));

  // A provider edit changes what its profiles and the pool report.
  const reload = () =>
    Promise.all(
      [queryKeys.llmProviders(), queryKeys.llmProfiles(), queryKeys.llmPool()].map((queryKey) =>
        refreshQueries(queryClient, { queryKey }),
      ),
    );

  // The target stays put on close so the name does not blank out while the dialog animates away.
  const [deleting, setDeleting] = React.useState<{ open: boolean; target: LLMProvider | null }>({
    open: false,
    target: null,
  });

  async function remove(p: LLMProvider) {
    try {
      await api.deleteLLMProvider(p.id);
      toast.success(t("Deleted: {name}", { name: p.name }));
      await reload();
    } catch (e) {
      toast.error(t("Delete failed: {error}", { error: (e as Error).message }));
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex justify-end">
        <Button size="sm" variant="outline" onClick={() => setEditor({ open: true, provider: null })}>
          <PlusIcon /> {t("Add provider")}
        </Button>
      </div>
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        {providers.map((p) => (
          // biome-ignore lint/a11y/useSemanticElements: the card contains its own action buttons; a native <button> would nest buttons (invalid HTML)
          <Card
            key={p.id}
            role="button"
            tabIndex={0}
            onClick={() => setEditor({ open: true, provider: p })}
            onKeyDown={(e) => {
              // Keys pressed on the card's own buttons bubble up here; leave those to the button.
              if (e.target !== e.currentTarget) return;
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                setEditor({ open: true, provider: p });
              }
            }}
            className="cursor-pointer gap-0 py-4 outline-none transition-shadow hover:ring-foreground/30 focus-visible:ring-2 focus-visible:ring-ring"
          >
            <CardContent className="flex items-start gap-2 px-4">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate font-medium text-sm">{p.name}</span>
                  <Badge variant="outline" className="uppercase" lang="en">
                    {p.format}
                  </Badge>
                </div>
                {p.base_url && (
                  <code className="mt-1 block truncate font-mono text-muted-foreground text-xs">{p.base_url}</code>
                )}
                <div className="mt-1 flex flex-wrap gap-x-3 text-muted-foreground text-xs">
                  {p.api_key_hint && <span>{p.api_key_hint}</span>}
                  <span>{t("Profiles: {count}", { count: p.profile_count })}</span>
                  {p.proxy && <span className="truncate">{t("Proxy {proxy}", { proxy: p.proxy })}</span>}
                </div>
              </div>
              <Button
                size="icon"
                variant="outline"
                aria-label={t("Delete provider")}
                title={p.profile_count > 0 ? t("A provider with profiles cannot be deleted") : t("Delete provider")}
                disabled={p.profile_count > 0}
                onClick={(e) => {
                  e.stopPropagation();
                  setDeleting({ open: true, target: p });
                }}
              >
                <Trash2Icon className="text-destructive" />
              </Button>
            </CardContent>
          </Card>
        ))}
        {!query.data &&
          (query.isError ? (
            <div className="col-span-full">
              <ReadErrorNotice error={query.error} onRetry={() => void reload()} />
            </div>
          ) : (
            <p className="col-span-full p-10 text-center text-muted-foreground text-sm">{t("Loading…")}</p>
          ))}
        {query.data && providers.length === 0 && (
          <div className="col-span-full rounded-lg border border-dashed p-10 text-center text-muted-foreground text-sm">
            {t("No providers yet")}
          </div>
        )}
      </div>

      <AlertDialog open={deleting.open} onOpenChange={(open) => setDeleting((d) => ({ ...d, open }))}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Delete {label}?", { label: deleting.target?.name ?? "" })}</AlertDialogTitle>
            <AlertDialogDescription>{t("This action cannot be undone.")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => deleting.target && void remove(deleting.target)}>
              {t("Delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <Sheet open={editor.open} onOpenChange={setOpen}>
        <SheetContent
          side="right"
          className="flex flex-col gap-0 p-0 data-[side=right]:w-full data-[side=right]:sm:max-w-xl"
        >
          <SheetHeader className="px-4">
            <SheetTitle>
              {editor.provider ? t("Edit: {name}", { name: editor.provider.name }) : t("New provider")}
            </SheetTitle>
            <SheetDescription>{t("Every profile of a provider shares its endpoint and key.")}</SheetDescription>
          </SheetHeader>
          {editor.open && (
            <ProviderForm provider={editor.provider} onClose={() => setOpen(false)} onSaved={() => void reload()} />
          )}
        </SheetContent>
      </Sheet>
    </div>
  );
}
