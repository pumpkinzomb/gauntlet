// The console has one built-in account. Its username is part of the server's login contract and of
// issued tokens, so it keeps its original value on the wire; the UI shows the product name instead.
export const ACCOUNT_USERNAME = "ARTEX";
export const ACCOUNT_DISPLAY_NAME = "GAUNTLET";

export function accountDisplayName(username: string): string {
  return username === ACCOUNT_USERNAME ? ACCOUNT_DISPLAY_NAME : username;
}
