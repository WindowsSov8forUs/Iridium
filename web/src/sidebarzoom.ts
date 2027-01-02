// Sidebar 3-state view cycle (kumo #251, #253, #256):
// groups (remembered folds) -> folded (all groups collapsed without overwriting memory) -> recent.
import { useSyncExternalStore } from "react";
import { sidebarMode } from "./sidebarmode";

let overviewOn = false;
const subs = new Set<() => void>();
const sub = (f: () => void) => (subs.add(f), () => void subs.delete(f));
const tell = () => subs.forEach((f) => f());

export const sidebarOverviewNow = () => overviewOn;
export const useSidebarOverview = () => useSyncExternalStore(sub, sidebarOverviewNow, () => false);

export function setSidebarOverview(on: boolean) {
  if (overviewOn === on) return;
  overviewOn = on;
  tell();
}

export type SidebarView = "groups" | "folded" | "recent";

export function sidebarViewNow(): SidebarView {
  return sidebarMode.now() === "recent" ? "recent" : overviewOn ? "folded" : "groups";
}

export function useSidebarView(): SidebarView {
  const mode = sidebarMode.use();
  const overview = useSidebarOverview();
  return mode === "recent" ? "recent" : overview ? "folded" : "groups";
}

/** 3-state sidebar view cycle (kumo #251, #253): groups (remembered folds) -> folded (all groups
 *  collapsed without overwriting memory) -> recent (time-ordered) -> groups. */
export function cycleSidebarView() {
  const mode = sidebarMode.now();
  if (mode === "groups" && !overviewOn) {
    setSidebarOverview(true);
  } else if (mode === "groups") {
    setSidebarOverview(false);
    sidebarMode.set("recent");
  } else {
    setSidebarOverview(false);
    sidebarMode.set("groups");
  }
}
