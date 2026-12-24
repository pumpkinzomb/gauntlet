"use client";

import { getClientCookie, setClientCookie } from "../cookie.client";
import { setLocalStorageValue } from "../local-storage.client";
import { PREFERENCE_PERSISTENCE, type PreferenceKey } from "./preferences-config";

// A preference is a standing choice. A short-lived cookie would drop a saved
// light theme back to the dark default once it expired.
const PREFERENCE_COOKIE_DAYS = 365;

/** Extends the choices already saved in this browser, including older 7-day cookies. */
export function renewSavedPreferences() {
  for (const key of Object.keys(PREFERENCE_PERSISTENCE) as PreferenceKey[]) {
    const value = getClientCookie(key);
    if (value) setClientCookie(key, value, PREFERENCE_COOKIE_DAYS);
  }
}

export async function persistPreference(key: PreferenceKey, value: string) {
  const mode = PREFERENCE_PERSISTENCE[key];

  switch (mode) {
    case "none":
      return;

    // Static export has no Node server; server-cookie degrades to a browser cookie (equivalent write semantics).
    case "server-cookie":
    case "client-cookie":
      setClientCookie(key, value, PREFERENCE_COOKIE_DAYS);
      return;

    case "localStorage":
      setLocalStorageValue(key, value);
      return;

    default:
      return;
  }
}
