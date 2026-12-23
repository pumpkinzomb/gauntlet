import { BrandMark, BrandWordmark } from "@/components/brand";
import { APP_CONFIG } from "@/config/app-config";

/** Left half of the sign-in and setup screens. Always dark, so both themes open on the same surface. */
export function AuthBrandPanel() {
  return (
    <div className="dark hidden flex-col justify-between border-e bg-sidebar p-12 text-foreground lg:flex lg:w-2/5">
      <BrandMark className="size-12" />
      <div className="max-w-md space-y-6">
        <BrandWordmark className="h-auto w-full max-w-80" />
        {/* Prerendered in the build-time locale; the reader's locale may differ. */}
        <p className="text-base text-muted-foreground leading-relaxed" suppressHydrationWarning>
          {APP_CONFIG.meta.description}
        </p>
      </div>
      <p className="font-mono text-muted-foreground text-xs">v{APP_CONFIG.version}</p>
    </div>
  );
}

/** Brand line above the form on screens too narrow for the panel. */
export function AuthBrandHeader() {
  return (
    <div className="flex items-center gap-3 lg:hidden">
      <BrandMark className="size-9" />
      <BrandWordmark className="h-4 w-auto" />
    </div>
  );
}
