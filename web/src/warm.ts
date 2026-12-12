// Chats warmed ahead (plan "弱网", the user, 2026-11-06): once the page is idle, the newest page of
// the chats you are likely to open next. Each workspace warms visible sessions by their latest
// activity, those next to the open one in the sidebar first. Apart from those,
// a session an agent made (a subagent, a workflow's agent, one started by another session) is
// warmed from the start while it works, and let go once it is done. The open chat is no one's
// place. src/chats.ts holds them and fetches them, one at a time, at low priority.
import type { Session } from "./api/types.gen";
import { coolExcept, mayWarm, warmTo, watchTurns } from "./chats";
import { listFromDevice } from "./device/first";
import { settled } from "./prefetch";
import { family, folderSessions, working, type Tree } from "./tree";
import { keep, kept } from "./ui";

/** How many sessions a workspace warms. */
export const PER_WORKSPACE = 10;
/** How many sessions agents made are warmed at most, the latest first. */
export const MADE_MAX = 12;
/** How many sessions are warmed in all across workspaces, so a server with dozens of workspaces
 *  does not hold hundreds of chats and decoded thumbnails in memory. */
export const WARM_MAX = 30;

/** Whether an agent made s and it works now: a subagent at work, or a session another started,
 *  in its turn. */
export function made(s: Session, byId: Map<string, Session>, now: number): boolean {
  if (s.archived) return false;
  if (s.subagent) return !!s.parent && working(s, byId.get(s.parent), now);
  return !!s.launcher && (s.status === "starting" || s.status === "running" || s.status === "compacting");
}

/** The last workspace, active sessions agents made, then the other workspaces by activity.
 *  Filter before counting neighbors or filling any of the limits. */
export function pick(all: Session[], tree: Tree, open: string | null, lastWs: number | null, visible: ReadonlySet<string>, now = Date.now()): Map<string, number> {
  const byId = new Map(all.map((s) => [s.id, s]));
  const places = tree.workspaces.map((w) => {
    // As the sidebar lists them, the folders in a folder with it, those hung under one
    // (dispatched, tree.ts) with it; not its subagents.
    const order = w.rows.flatMap((r) => (r.kind === "session" ? [r.s] : folderSessions(r.f))).flatMap((s) => family(tree, s).filter((x) => !x.subagent && visible.has(x.id)));
    const at = order.findIndex((s) => s.id === open);
    const near = at < 0 ? [] : [order[at - 1], order[at + 1]].filter((s): s is Session => !!s);
    const rest = order.filter((s) => s.id !== open && !near.includes(s)).sort((a, b) => b.updatedAt - a.updatedAt);
    return { id: w.id, node: w.node, latest: Math.max(0, ...order.map((s) => s.updatedAt)), sessions: [...near, ...rest].slice(0, PER_WORKSPACE) };
  });
  // A node's group's number is the node's (tree.ts withNodes): never the one you were last in.
  const first = places.find((p) => p.id === lastWs && !p.node);
  const others = places.filter((p) => p !== first).sort((a, b) => b.latest - a.latest);
  const byMade = all.filter((s) => s.id !== open && visible.has(s.id) && made(s, byId, now)).sort((a, b) => b.updatedAt - a.updatedAt).slice(0, MADE_MAX);
  const want = new Map<string, number>();
  for (const s of [...(first?.sessions ?? []), ...byMade, ...others.flatMap((p) => p.sessions)]) {
    if (want.size >= WARM_MAX) break;
    if (!want.has(s.id)) want.set(s.id, s.updatedAt);
  }
  return want;
}

/** The workspace of session id as the sidebar has it (0: 未归类), if it is listed: one hung under
 *  another, that one's. */
export function workspaceOf(tree: Tree, id: string): number | undefined {
  const at = (s: Session) => s.id === id || !!tree.hung.get(s.id)?.some((h) => h.id === id);
  for (const w of tree.workspaces) if (!w.node && w.rows.some((r) => (r.kind === "session" ? at(r.s) : folderSessions(r.f).some(at)))) return w.id;
  return undefined;
}

let lastWs: number | null = (() => {
  const v = kept("lastWorkspace");
  return v === null || isNaN(+v) ? null : +v;
})();
/** How long the list must hold still before the warmed set is picked again. */
const QUIET = 1_000;

/** Keep only the sidebar's visible rows. Once it settles, warm them in order.
 *  Leave turn statuses untouched in a hidden tab so it catches up on return. */
export function warmUp(all: Session[], tree: Tree, open: string | null, visible: ReadonlySet<string>, turns: Map<string, string>) {
  coolExcept(visible);
  if (open) {
    const ws = workspaceOf(tree, open);
    if (ws !== undefined && ws !== lastWs) keep("lastWorkspace", String((lastWs = ws)));
  }
  let live = true;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const schedule = () => {
    clearTimeout(timer);
    if (document.hidden) return;
    if (!listFromDevice()) watchTurns(all, turns, open, visible);
    void settled().then(() => {
      if (!live || !mayWarm()) return;
      clearTimeout(timer);
      timer = setTimeout(() => warmTo(pick(all, tree, open, lastWs, visible)), QUIET);
    });
  };
  schedule();
  document.addEventListener("visibilitychange", schedule);
  return () => {
    live = false;
    clearTimeout(timer);
    document.removeEventListener("visibilitychange", schedule);
  };
}
