// Sidebar semantic zoom / fold-all overview state (kumo #1, #144, #251, #253, #256, #258):
// unifies grouped semantic zoom-out with the 3-state sidebar view toggle (groups -> folded -> recent),
// while gestures (Ctrl+wheel / pinch) also toggle overview in both groups and recent modes.
import { useSyncExternalStore } from "react";
import type { Session } from "./api/types.gen";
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

export type RecentBucketKey = "today" | "yesterday" | "week" | "month" | "earlier";

export type RecentTimeBucket = {
  key: RecentBucketKey;
  firstIndex: number;
  sessions: Session[];
};

/** Groups time-sorted recent sessions into chronological buckets for sidebar semantic zoom. */
export function recentTimeBuckets(sessions: readonly Session[], now = Date.now()): RecentTimeBucket[] {
  const startOfToday = new Date(now);
  startOfToday.setHours(0, 0, 0, 0);
  const todayMs = startOfToday.getTime();
  const yesterdayMs = todayMs - 86_400_000;
  const weekMs = todayMs - 6 * 86_400_000;
  const monthMs = todayMs - 29 * 86_400_000;

  const order: RecentBucketKey[] = ["today", "yesterday", "week", "month", "earlier"];
  const map = new Map<RecentBucketKey, RecentTimeBucket>();

  for (let i = 0; i < sessions.length; i++) {
    const s = sessions[i]!;
    const t = s.updatedAt || 0;
    const key: RecentBucketKey =
      t >= todayMs ? "today" : t >= yesterdayMs ? "yesterday" : t >= weekMs ? "week" : t >= monthMs ? "month" : "earlier";
    let b = map.get(key);
    if (!b) {
      b = { key, firstIndex: i, sessions: [] };
      map.set(key, b);
    }
    b.sessions.push(s);
  }
  return order.flatMap((k) => {
    const b = map.get(k);
    return b ? [b] : [];
  });
}
