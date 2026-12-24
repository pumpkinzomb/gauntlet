import type { TokenDays } from "./dashboard-page.reducer";

/** Daily buckets use UTC, and today counts toward the selected range. */
export function firstTokenDay(days: TokenDays, now = Date.now()): string {
  const start = new Date(now);
  start.setUTCDate(start.getUTCDate() - (days - 1));
  return start.toISOString().slice(0, 10);
}

/**
 * Splits token usage into parts that add up to input + output. `input` already
 * includes cache reads, so stacking the raw values would count those twice.
 */
export function tokenSegments(usage: { input: number; output: number; cacheRead: number }) {
  const cacheRead = Math.min(usage.cacheRead, usage.input);
  return { uncached: usage.input - cacheRead, cacheRead, output: usage.output };
}
