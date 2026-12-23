"use client";

import { useEffect, useState } from "react";

import { ACCOUNT_DISPLAY_NAME, accountDisplayName } from "@/lib/account-name";
import { auth, type CurrentUser } from "@/lib/auth";

const FALLBACK: CurrentUser = {
  id: "1",
  name: ACCOUNT_DISPLAY_NAME,
  username: "artex",
  email: "",
  avatar: "",
  role: "operator",
};

export function useCurrentUser(): CurrentUser {
  const [user, setUser] = useState<CurrentUser>(FALLBACK);

  useEffect(() => {
    const u = auth.getCurrentUser();
    if (u) setUser({ ...u, name: accountDisplayName(u.name) });
  }, []);

  return user;
}
