import type { ComponentProps } from "react";

import { APP_CONFIG } from "@/config/app-config";
import { cn } from "@/lib/utils";

// The brand drawn inline, so it follows the active theme and preset. The same shapes ship as static
// files in public/logo.svg (mark + wordmark) and public/logo-mark.svg (mark), from which logo.png,
// logo.webp, app/icon.png and app/favicon.ico are rendered.

/** Square mark: a chamfered G on a primary tile. Decorative; pair it with a visible or accessible name. */
export function BrandMark({ className, ...props }: ComponentProps<"svg">) {
  return (
    <svg viewBox="0 0 64 64" aria-hidden="true" className={cn("shrink-0", className)} {...props}>
      <rect width="64" height="64" rx="14" className="fill-primary" />
      <path
        d="M48 23.5 40.5 16h-17L16 23.5v17l7.5 7.5h17l7.5-7.5V33H33"
        fill="none"
        strokeWidth="7.5"
        className="stroke-primary-foreground"
      />
    </svg>
  );
}

/** GAUNTLET lettering in the current text color. */
export function BrandWordmark({ className, ...props }: ComponentProps<"svg">) {
  return (
    <svg
      viewBox="0 8 332 48"
      role="img"
      aria-label={APP_CONFIG.name}
      fill="none"
      stroke="currentColor"
      strokeWidth="8"
      className={cn("shrink-0", className)}
      {...props}
    >
      <path d="M32 19l-7-7H11l-7 7v26l7 7h14l7-7V33H18" />
      <path d="M50 56V21l9-9h10l9 9v35M50 38h28" />
      <path d="M96 8v35l9 9h10l9-9V8" />
      <path d="M138 56V8h8l20 34V8h8v48h-8L146 22v34z" fill="currentColor" stroke="none" />
      <path d="M184 12h32M200 12v44" />
      <path d="M227 8v44h26" />
      <path d="M292 12h-28v40h28M264 32h24" />
      <path d="M300 12h32M316 12v44" />
    </svg>
  );
}
