// What the desktop app's rail shows of this Iridium (internal/desktop/rail.go; 霓虹, otae-c,
// 2026-11-26): a green dot while something runs, the number of sessions waiting on you, a short
// bar while something is unread (the title's count, unread.ts). Told to the app only, and only as
// it changes, gathered a moment (a list moving fast says it once). In a browser: nothing.
import type { Needs, Session } from "./api/types.gen";
import { api, queryClient } from "./api/client";
import { ask, inApp } from "./irapp";
import { getCarried, onCarried } from "./store";
import { attention, onUnread } from "./unread";
import { lampOf } from "./ui";

/** approvals: what waits on your yes or no here (api.Approval ids), in the app alone: it pops
 *  each new one up in the corner (internal/desktop/approve.go). */
export type RailStatus = { running: boolean; asks: number; unread: boolean; approvals?: string[] };

const BUSY = new Set(["running", "compacting", "starting"]);

/** The rail's status of the sessions listed. */
export function railStatus(list: Session[], unread: number): RailStatus {
  let running = false;
  let asks = 0;
  for (const s of list) {
    if (s.archived) continue;
    const l = lampOf(s);
    if (BUSY.has(l)) running = true;
    if (l === "waiting") asks++;
  }
  return { running, asks, unread: unread > 0 };
}

let list: Session[] = [];
let said = "";
// The approvals, read again as the sessions waiting change (in the app only).
let approvals: string[] = [];
let waiting = "";
const readApprovals = () =>
  void api.approvals().then(
    (a) => ((approvals = a.pending.map((x) => x.id)), soon()),
    () => {},
  );
let timer: ReturnType<typeof setTimeout> | undefined;
const tell = () => {
  timer = undefined;
  const now = JSON.stringify({ ...railStatus(list, attention()), approvals });
  if (now === said) return;
  said = now;
  ask("status", now);
};
const soon = () => void (timer ??= setTimeout(tell, 500));

/** The session list as it is now (app.tsx), for the rail. */
export function tellRail(now: Session[]) {
  list = now;
  // Which wait, and since when (a new step in one already waiting moves its time).
  const w = now.filter((s) => !s.archived && lampOf(s) === "waiting").map((s) => `${s.id}@${s.updatedAt}`).join(" ");
  if (w !== waiting && inApp()) {
    waiting = w;
    if (w) readApprovals();
    else approvals = [];
  }
  soon();
}

onUnread(soon);

// An agent approver escalated a permission ask: refresh approvals immediately so the desktop corner
// popup and approve window update without waiting for the list's updatedAt to move.
let escalated = 0;
onCarried((key) => {
  if (key !== "needs") return;
  const at = getCarried<Needs>("needs")?.escalatedAt ?? 0;
  if (at && at !== escalated) {
    escalated = at;
    void queryClient.invalidateQueries({ queryKey: ["approvals"] });
    if (inApp()) readApprovals();
  }
});
