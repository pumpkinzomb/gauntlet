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
        strokeWidth="6.5"
        className="stroke-primary-foreground"
      />
    </svg>
  );
}

/** GAUNTLET lettering in the current text color. */
export function BrandWordmark({ className, ...props }: ComponentProps<"svg">) {
  return (
    <svg
      viewBox="0 8 342 48"
      role="img"
      aria-label={APP_CONFIG.name}
      fill="none"
      stroke="currentColor"
      strokeWidth="6.5"
      className={cn("shrink-0", className)}
      {...props}
    >
      <path d="M31.75 18.25l-7-7h-14.5l-7 7v27.5l7 7h14.5l7-7V33h-13.5" />
      <path d="M51.25 56V18.25l7-7h14.5l7 7V56M51.25 38h28.5" />
      <path d="M99.25 8v37.75l7 7h14.5l7-7V8" />
      <path d="M144 56V8h7l21 35.5V8h7v48h-7L151 20.5V56z" fill="currentColor" stroke="none" />
      <path d="M189 11.25h32M205 11.25V56" />
      <path d="M235.25 8v44.75H259" />
      <path d="M299 11.25h-25.75v41.5H299M273.25 32H296" />
      <path d="M310 11.25h32M326 11.25V56" />
    </svg>
  );
}
