// The unified Roles tab inside Settings (manage.tsx + roleboard.tsx): tracks what sub-view is
// shown ("" the cards, a role's id to edit it, "new:<agent>" to create one) and routes every jump
// point (⋯ menus, empty-channel hand cards, save-as-role toast) to Settings's "roles" tab.
import { useSyncExternalStore } from "react";
import { openSettings } from "./route";

let at = "";
const subs = new Set<() => void>();
const opens = new Set<() => void>();
const tell = () => subs.forEach((f) => f());

/** Open Settings directly on the Roles tab, at the cards (""), a role's id, or "new:<agent>". */
export function openRoles(to = "") {
  if (at !== to) {
    at = to;
    tell();
  }
  opens.forEach((f) => f());
  openSettings("roles");
}

/** What the Roles tab shows: "" the cards; a role's id; "new:<agent>". */
export function showRole(to: string) {
  if (at === to) return;
  at = to;
  tell();
}

/** Notifies an already-mounted SettingsWindow to switch its active tab to "roles". */
export const onRolesOpen = (f: () => void) => (opens.add(f), () => void opens.delete(f));
const sub = (f: () => void) => (subs.add(f), () => void subs.delete(f));
export const useRoleShown = () => useSyncExternalStore(sub, () => at);
export const roleShown = () => at;
