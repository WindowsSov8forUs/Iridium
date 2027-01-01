// The sidebar's shape: workspace → folder → channel. Only a channel is a row
// of a group (kumo, 2026-12-06: a session is no channel): a session in a channel is no row, its
// lamp that channel's; one in none (found in a terminal, taken out of every channel) is no row at
// all (kumo, 2026-12-06): found by the jump box, its record opened by 上下文, continued in a new
// channel from its menu. Below, "session" is a row of the list, a channel as well.
// A folder is a session's
// directory under its workspace's root, shown even with one session in it: only those at the root
// sit right under the workspace (the user, 2026-11-06); one in another folder listed, under that
// one (2026-11-10). Sessions keep the list's order (pinned
// first, then the latest); folders follow the sessions at the root, by their latest session, or
// where they were dragged to; those pinned come before them (reorder.ts). Sessions in no workspace go under 未归类; archived
// ones (no shown marker) only under 归档; those that wait on you only in 需要你, back in their place
// once answered (the user's decision, 2026-11-05). A session's row says its folder where the tree does
// not: those under 需要你 and 归档, out of their place (2026-11-05).
// A subagent is no row of its own, nor in any folder: it sits under the session that started it,
// and only while it works; done, it is gone, as Claude Code lets it go (the user, 2026-11-06).
// Those under one session keep the order they came in, the newest last, not the order they last
// wrote in, which swapped them back and forth (the user, 2026-11-08); so do a workflow run's agents
// (2026-11-09).
// This machine's groups are always listed; a group at another machine only while a person opened a
// session in it (Session.own) not archived; a session one started (ir new, Session.launcher) hangs
// under the topmost listed one it came from, a whole session, listed always (docs/api.md
// "文件夹组和目录", the user, 2026-11-10). One 未归类, this machine's.
import type { Color, Session, Workspace } from "./api/types.gen";
import type { Places } from "./guilds";
import { isDrive } from "./places";
import { nodeOf } from "./node";

/** pinned: above the sessions at its group's root, or its parent's (reorder.ts). sessions: its
 *  own; children: the folders in it (pinned first), each named by its path under it. */
export type Folder = { key: string; name: string; path: string; sessions: Session[]; children: Folder[]; pinned?: boolean };
export type Row = { kind: "session"; s: Session } | { kind: "folder"; f: Folder };
/** machine: the machine its folder is at, by ID; none for this machine's, nor 未归类. only: it holds
 *  only the sessions right in its folder (Workspace.only). Groups are one level, each a row at the
 *  top, one whose folder is in another's too (kumo, 2026-12-01: no 显示方式, no group in a group).
 *  scratch: a computer's scratch folder's (Workspace.scratch): 临时, last, folded at first.
 *  node: another Iridium's (a remote workspace, docs/node.md "Link 共享"), its app's ID (node.ts nodeOf).
 *  offline: its node or computer not connected (Workspace.offline). */
export type WsNode = { avatar?: string; color?: Color; key: string; id: number; name: string; root: string; rows: Row[]; count: number; machine?: string; only?: boolean; scratch?: boolean; node?: string; offline?: boolean; gone?: boolean; parent?: number };

/** The groups as the page names them: a computer's scratch folder's (~/Iridium, where an agent
 *  started with no folder chosen works; Workspace.scratch) is scratch ("临时"), at another computer
 *  "临时 · <its name>", whatever its folder is called (kumo, 2026-12-03). The same list if none is. */
export function scratchNamed(ws: Workspace[], scratch: string, machines: readonly { id: string; name: string }[]): Workspace[] {
  if (!ws.some((w) => w.scratch)) return ws;
  return ws.map((w) => {
    if (!w.scratch) return w;
    const at = machineOf(w.path);
    const name = at && machines.find((m) => m.id === at)?.name;
    return { ...w, name: name ? `${scratch} · ${name}` : scratch };
  });
}

/** The keys of the scratch folders' groups (WsNode.key): folded until opened by hand. */
export const scratchKeys = (ws: readonly Workspace[] | null | undefined) => new Set(ws?.filter((w) => w.scratch).map((w) => `w${w.id}`));
/** A workflow run at work under the session that started it, as Claude Code's /workflows shows it:
 *  its name, the phase its latest agent at work is in, how many of the agents seen so far are done,
 *  and those at work. */
export type Run = { id: string; name: string; phase: string; done: number; total: number; working: Session[] };

/** kids: the subagents at work, by the session that started them, but a workflow's: those are in
 *  runs, one row a run (the user, 2026-11-06). hung: the sessions others started, under the topmost
 *  listed one (standing). unlisted: those not listed, in 归档 or found by the jump box (a group at
 *  another machine no one opened a session in, their subagents too). */
/** workspaces: every group listed, in the order dragged to, each drawn at the top; top: those
 *  drawn (a guest's: guestTree). */
/** member: a session in a channel, by the channel whose row its lamp lights. */
export type Tree = { workspaces: WsNode[]; top: WsNode[]; archived: Session[]; where: Map<string, string>; kids: Map<string, Session[]>; runs: Map<string, Run[]>; hung: Map<string, Session[]>; unlisted: Set<string>; member: Map<string, string> };

const bareChannel = (full?: string) => (!full ? undefined : full.includes("/") ? full.slice(full.indexOf("/") + 1) : full);
/** The channel a session is in whose row its lamp lights: its home channel if seated there,
 *  else the one it was started for, else the first; none: in no channel. */
export const channelOf = (s: Pick<Session, "ownership" | "spawned" | "in">) => {
  if (!s.in?.length) return undefined;
  const home = bareChannel(s.ownership?.home);
  if (home && s.in.includes(home)) return home;
  return s.spawned?.channel && s.in.includes(s.spawned.channel) ? s.spawned.channel : s.in[0];
};

/** How long a subagent may write nothing and still count as at work: one its parent dropped (a
 *  stop, a crash) never writes its final answer. */
export const SUB_QUIET = 5 * 60_000;

/** A subagent at work: not done, written lately, the session that started it with its process
 *  alive. Not that session's turn: background agents and workflows work on after it ends. */
export const working = (s: Session, parent: Session | undefined, now: number) => !s.done && !!parent?.live && parent.status !== "error" && now - s.updatedAt < SUB_QUIET;

/** The path a session is grouped by, as the server's (remote.GroupPath): its cwd, or at another
 *  machine "<machine>:<cwd, '/'-separated>", as that machine's groups' roots are written. */
export const groupPath = (s: Pick<Session, "cwd" | "computer">) => (s.computer ? `${s.computer}:${s.cwd.replaceAll("\\", "/")}` : s.cwd);

/** The groups made by hand from this page since it loaded (guilds.ts makeGroup): listed though no
 *  channel is in them yet. */
export const madeByHand = new Set<number>();

/** A folder at another computer: its path is "<computer ID>:…", never absolute here (a Windows
 *  drive, C:/x, is a path here; internal/place FromKey). */
export const remotePath = (path: string) => path !== "" && !path.startsWith("/") && !path.startsWith("~") && !isDrive(path);

/** The machine a path is at ("<machine>:…"), by ID; undefined for this machine's. */
export const machineOf = (path: string) => (remotePath(path) ? path.slice(0, path.indexOf(":")) : undefined);

const under = (path: string, root: string) => root !== "" && (path === root || path.startsWith(root.endsWith("/") ? root : root + "/"));

const rel = (path: string, root: string) => (path === root ? "" : path.slice(root.length).replace(/^\/+/, ""));

/** Where the sessions not archived stand in the list (docs/api.md "文件夹组和目录"). rows: listed on
 *  their own, in their group (or 未归类). hung: the dispatched ones (a launcher, not own) under the
 *  topmost listed session they came from, a chain all under it, in the list's order. own: opened by
 *  a person as the page takes it: Session.own, or one whose launcher is not listed (archived, gone,
 *  a subagent, in a cycle, in a group not listed), so none is lost. groups: the groups listed (this
 *  machine's, and those at another holding an own one, or one of this machine's sessions, or a
 *  launcher not listed with one it started beside it). Not in any: not listed. The server's
 *  session.standOf is the same, for what it pushes (internal/session/testdata/standing.json). */
export type Standing = { rows: Set<string>; hung: Map<string, Session[]>; own: Set<string>; groups: Set<number> };

/** Puts x in m's list at k. */
function put<K, V>(m: Map<K, V[]>, k: K, x: V) {
  const l = m.get(k);
  if (l) l.push(x);
  else m.set(k, [x]);
}

/** Where each session stands (Standing). workspaces: the groups, by whose paths a group is at
 *  another machine (without them, by its sessions' machine); a session in none known is in 未归类. */
export function standing(all: Session[], workspaces?: Workspace[]): Standing {
  const live = all.filter((s) => !s.subagent && !s.archived);
  const byId = new Map(live.map((s) => [s.id, s]));
  const paths = workspaces && new Map(workspaces.map((w) => [w.id, w.path]));
  const wsOf = (s: Session) => {
    const id = s.workspace ?? 0;
    return !paths || paths.has(id) ? id : 0;
  };
  const remote = (s: Session) => {
    const id = wsOf(s);
    return id && paths ? remotePath(paths.get(id)!) : !!s.computer;
  };
  const own = new Set<string>();
  // Started by another (its ir new), not taken out from under it by hand, nor taken as own here.
  const dispatched = (s: Session) => !!s.launcher && !s.own && !own.has(s.id);
  // The topmost one a chain of launchers goes up to: the first not dispatched, or whose launcher
  // is not listed (archived, gone, a subagent); in a cycle, its least ID.
  const top = new Map<string, string>();
  const tops = () => {
    top.clear();
    for (const s of live) {
      const path: Session[] = [];
      const seen = new Set<string>();
      let cur = s;
      let t: string;
      for (;;) {
        const known = top.get(cur.id);
        if (known !== undefined) {
          t = known;
          break;
        }
        if (seen.has(cur.id)) {
          t = path.slice(path.indexOf(cur)).map((x) => x.id).sort()[0]!;
          break;
        }
        seen.add(cur.id);
        path.push(cur);
        const up = dispatched(cur) ? byId.get(cur.launcher!) : undefined;
        if (!up) {
          t = cur.id;
          break;
        }
        cur = up;
      }
      for (const x of path) top.set(x.id, t);
    }
  };
  tops();
  const isTop = (s: Session) => top.get(s.id) === s.id;
  for (const s of live) if (isTop(s) && (s.own || dispatched(s))) own.add(s.id);
  // A group at another machine listed while it holds an own one, or one of this machine's.
  const groups = new Set<number>();
  const count = (s: Session) => {
    const id = wsOf(s);
    if (id && (!remote(s) || !s.computer || own.has(s.id))) groups.add(id);
  };
  for (const s of live) if (isTop(s)) count(s);
  const shown = (s: Session) => !remote(s) || (wsOf(s) ? groups.has(wsOf(s)) : own.has(s.id));
  // Those whose launcher is not listed (in a group at another machine no one opened). One in its
  // launcher's group lists that group, and so hangs under it after all; the others, their
  // launcher still not listed then, are as a person opened them: on their own, their groups listed
  // for them, the top of those they started. Decided all at once, so a group is listed only for
  // one that stays own.
  const up = (s: Session) => byId.get(s.launcher!)!;
  const orphans = live.filter((s) => !isTop(s) && isTop(up(s)) && !shown(up(s)));
  for (const s of orphans) if (wsOf(s) && wsOf(s) === wsOf(up(s))) groups.add(wsOf(s));
  const taken = orphans.filter((s) => !shown(up(s)));
  for (const s of taken) own.add(s.id);
  for (const s of taken) count(s);
  if (taken.length) tops();
  const rows = new Set<string>();
  const hung = new Map<string, Session[]>();
  for (const s of live) {
    const t = byId.get(top.get(s.id)!)!;
    if (s === t) {
      if (shown(s)) rows.add(s.id);
    } else if (shown(t)) put(hung, t.id, s);
    else if (shown(s)) rows.add(s.id);
  }
  return { rows, hung, own, groups };
}

/** Whether a person opened s, as the page takes it (standing): never a subagent. list: the list. */
export const isOwn = (s: Session, list: Session[]) => !s.subagent && (s.archived ? !!s.own : standing(list).own.has(s.id));

/** The sessions others started, under the topmost listed one they came from (standing).
 *  workspaces: the groups, as the list is built with them. */
export const hungUnder = (list: Session[], workspaces?: Workspace[]) => standing(list, workspaces).hung;

/** The groups at other machines listed (a person opened a session there), by their paths
 *  ("<machine>:<path>"). */
export function listedRemote(list: Session[], workspaces: Workspace[]): Set<string> {
  const st = standing(list, workspaces);
  return new Set(workspaces.filter((w) => remotePath(w.path) && st.groups.has(w.id) && list.some((s) => st.rows.has(s.id) && s.workspace === w.id)).map((w) => w.path));
}

/** The order subagents and runs were first seen in, by id ("run:" before a run's): the list says
 *  nothing of when one began. Those first seen together (the page opened) go by when they last
 *  wrote, the earliest first. */
const SEEN = new Map<string, number>();
function bySeen<T>(xs: T[], key: (x: T) => string, at: (x: T) => number, seen: Map<string, number>): T[] {
  const fresh = xs.filter((x) => !seen.has(key(x))).sort((a, b) => at(a) - at(b));
  for (const x of fresh) seen.set(key(x), seen.size);
  return [...xs].sort((a, b) => seen.get(key(a))! - seen.get(key(b))!);
}

const placed = new WeakMap<Session, { w: Workspace | undefined; at: string }>();
/** An archived row's place, out of it now: its group w and the folder in it, or the directory's name
 *  in none. Worked out once a row: they are most of the list, and stay as they are. */
function placeOf(s: Session, w: Workspace | undefined): string {
  const was = placed.get(s);
  if (was && was.w === w) return was.at;
  const p = groupPath(s);
  const r = w?.path && rel(p, w.path);
  const at = w && (!w.path || under(p, w.path)) ? (r ? `${w.name}/${r}` : w.name) : (p.split("/").filter(Boolean).pop() ?? p);
  placed.set(s, { w, at });
  return at;
}

/** places: where the rows were put by hand (from the carried "guilds"): the groups' rows by key, the
 *  folders by path. */
export function buildTree(all: Session[], workspaces: Workspace[], unsorted: string, now = Date.now(), seen = SEEN, places: Places = { groups: [], order: {}, pinned: [] }): Tree {
  const list = all.filter((s) => !s.subagent);
  const byId = new Map(list.map((s) => [s.id, s]));
  const kids = new Map<string, Session[]>();
  const runs = new Map<string, Run[]>();
  for (const s of all) {
    const starter = s.subagent && s.parent ? byId.get(s.parent) : undefined;
    const parent = starter?.id;
    if (!starter || !parent || !byId.has(parent)) continue;
    const at = working(s, starter, now);
    const w = s.workflow;
    if (!w) {
      if (at) put(kids, parent, s);
      continue;
    }
    const list = runs.get(parent) ?? [];
    let r = list.find((x) => x.id === w.run);
    if (!r) list.push((r = { id: w.run, name: w.name || w.run, phase: "", done: 0, total: 0, working: [] }));
    runs.set(parent, list);
    r.total++;
    if (s.done) r.done++;
    if (at) r.working.push(s);
  }
  // A run shows while one of its agents works; its phase, the latest one's at work.
  for (const [parent, list] of runs) {
    const live = list.filter((r) => r.working.length);
    for (const r of live) {
      r.phase = [...r.working].sort((a, b) => b.updatedAt - a.updatedAt)[0]!.workflow?.phase ?? "";
      r.working = bySeen(r.working, (s) => s.id, (s) => s.updatedAt, seen);
    }
    if (live.length) runs.set(parent, bySeen(live, (r) => `run:${r.id}`, (r) => Math.min(...r.working.map((s) => s.updatedAt)), seen));
    else runs.delete(parent);
  }
  for (const [parent, list] of kids) kids.set(parent, bySeen(list, (s) => s.id, (s) => s.updatedAt, seen));
  // One that waits on you stays in its place, its lamp breathing amber: no 需要你 group of its own
  // (the user, 2026-11-08).
  const st = standing(all, workspaces);
  // A session is no row of a group: in a channel, that channel's lamp is lit by it (member); in
  // none, no row (listed all the same: the jump box finds it). Rendering only: where it stands is
  // the server's too (standing).
  const member = new Map<string, string>();
  for (const s of list) {
    const at = !s.channel && !s.archived && channelOf(s);
    if (at) member.set(s.id, at);
  }
  const live = list.filter((s) => st.rows.has(s.id) && s.channel);
  const byWs = new Map<number, Session[]>();
  const wsAt = new Map(workspaces.map((w) => [w.id, w]));
  for (const s of live) put(byWs, wsAt.has(s.workspace!) ? s.workspace! : 0, s);
  const node = (key: string, id: number, name: string, root: string, sessions: Session[], only?: boolean, scratch?: boolean, at?: string, gone?: boolean, offline?: boolean, avatar?: string, color?: Color): WsNode => {
    const machine = id ? machineOf(root) : undefined;
    const folders = new Map<string, Folder>();
    const rows: Row[] = [];
    for (const s of sessions) {
      const p = groupPath(s);
      // Only directories under a group's bound root become subfolders; a channel whose cwd lies
      // outside the root (rebound group, explicit cwd override, or pre-bind scratch) sits right
      // under the group instead of spawning a raw absolute-path folder row.
      const r = id ? (root && under(p, root) ? rel(p, root) : "") : under(p, root) ? rel(p, root) : p;
      if (r === "") {
        rows.push({ kind: "session", s });
        continue;
      }
      let f = folders.get(r);
      if (!f) folders.set(r, (f = { key: `${key}/${r}`, name: r, path: p, sessions: [], children: [], ...(places.pinned.includes(p) ? { pinned: true } : {}) }));
      f.sessions.push(s);
    }
    // A folder in another one listed is under it, named by its path there: the nearest one listed,
    // the directories between with no session of their own in its name, not rows of their own
    // ("b/c" under "a" for a/b/c) (the user, 2026-11-10).
    const top: Folder[] = [];
    for (const [r, f] of folders) {
      const segs = r.split("/");
      let parent: Folder | undefined;
      for (let i = segs.length - 1; i > 0 && !parent; i--) {
        const up = segs.slice(0, i).join("/");
        parent = folders.get(up);
        if (parent) f.name = r.slice(up.length + 1);
      }
      (parent ? parent.children : top).push(f);
    }
    const arrange = (fs: Folder[]): Folder[] => {
      const sorted = fs.sort((a, b) => folderKey(b, places.order) - folderKey(a, places.order));
      for (const f of sorted) f.children = arrange(f.children);
      return [...sorted.filter((f) => f.pinned), ...sorted.filter((f) => !f.pinned)];
    };
    const sub = arrange(top);
    const folder = (f: Folder): Row => ({ kind: "folder", f });
    // Pinned folders above the sessions at the root, the rest under them.
    return { key, id, name, root, ...(avatar ? { avatar } : {}), ...(color ? { color } : {}), rows: [...sub.filter((f) => f.pinned).map(folder), ...rows, ...sub.filter((f) => !f.pinned).map(folder)], count: sessions.length, ...(machine ? { machine } : {}), ...(only ? { only } : {}), ...(scratch ? { scratch } : {}), ...(at ? { node: at } : {}), ...(gone ? { gone } : {}), ...(offline ? { offline } : {}) };
  };
  // Keep a newly created empty group available for its first channel. Once the
  // last channel is archived, only the archive lists it, until a restore.
  const archivedGroups = new Set(list.filter((s) => s.archived && s.channel).map((s) => s.workspace));
  const byHand = (w: Workspace) => !!w.id && !nodeOf(w) && !archivedGroups.has(w.id) && (!w.path || madeByHand.has(w.id));
  // A subgroup (parent, kumo #477) listed as any; the sidebar draws it in its parent (parentKey).
  const nodes = workspaces.filter((w) => byWs.get(w.id)?.length || byHand(w) || (!!w.id && !nodeOf(w) && workspaces.some((x) => x.parent === w.id))).map((w) => ({ ...node(`w${w.id}`, w.id, w.name, w.path, byWs.get(w.id) ?? [], w.only, w.scratch, nodeOf(w), w.gone, w.offline, w.avatar, w.color), ...(w.parent ? { parent: w.parent } : {}) }));
  // 未归类 has no root: its folders are grouped under the directory all its sessions share, and shown
  // by their whole path (~ for the home directory, not its bare name). One, this machine's: one of
  // another machine's in it only as a person opened it (2026-11-10).
  const none = byWs.get(0);
  if (none?.length) nodes.push(node("w0", 0, unsorted, commonDir(none.map(groupPath)), none));
  // The groups' rows in the order they were dragged to, whichever machine each is at (the user,
  // 2026-11-09, no longer a section a machine); those never dragged after them, as the groups are
  // listed. The scratch folders' (临时) after them all, this machine's first (kumo, 2026-12-03);
  // 未归类 last.
  const n = places.groups.length;
  const tier = (w: WsNode) => (w.id === 0 ? 3 : w.scratch ? (w.machine ? 2 : 1) : 0);
  const rank = (w: WsNode) => places.groups.indexOf(w.key) + 1 || n + 1;
  nodes.sort((a, b) => tier(a) - tier(b) || rank(a) - rank(b));
  // In 归档: one of this machine's, one a person opened, one in a group listed, one another started
  // (restored with it); not those of a group at another machine no one opened (DSH Desktop's
  // archive there).
  const kept = (s: Session) => !s.computer || !!s.own || (!!s.workspace && st.groups.has(s.workspace)) || (!!s.launcher && byId.has(s.launcher));
  // The last at work first, pinned or not: a pin is for the list in use (the user, 2026-11-08).
  const archived = list.filter((s) => s.archived && kept(s)).sort((a, b) => b.updatedAt - a.updatedAt);
  const where = new Map<string, string>();
  for (const s of archived) where.set(s.id, placeOf(s, wsAt.get(s.workspace!)));
  const hung = new Map([...st.hung].filter(([at]) => st.rows.has(at)));
  const listed = new Set(st.rows);
  for (const ss of hung.values()) for (const s of ss) listed.add(s.id);
  for (const s of archived) listed.add(s.id);
  for (const id of member.keys()) listed.add(id);
  const unlisted = new Set<string>();
  for (const s of all) if (s.subagent ? !!s.parent && byId.has(s.parent) && !listed.has(s.parent) : !listed.has(s.id)) unlisted.add(s.id);
  return { workspaces: nodes, top: nodes, archived, where, kids, runs, hung, unlisted, member };
}

const sameItems = (a: readonly unknown[], b: readonly unknown[]) => a.length === b.length && a.every((x, i) => x === b[i]);
const itemOf = (r: Row) => (r.kind === "session" ? r.s : r.f);

function keptFolder(was: Folder | undefined, now: Folder): Folder {
  if (!was) return now;
  const old = new Map(was.children.map((f) => [f.key, f]));
  const children = now.children.map((f) => keptFolder(old.get(f.key), f));
  return was.name === now.name && was.path === now.path && was.pinned === now.pinned && sameItems(was.sessions, now.sessions) && sameItems(was.children, children) ? was : { ...now, children };
}

function keptGroup(was: WsNode | undefined, now: WsNode): WsNode {
  if (!was) return now;
  const old = new Map(was.rows.flatMap((r) => (r.kind === "folder" ? [[r.f.key, r.f] as const] : [])));
  const rows = now.rows.map((r): Row => (r.kind === "folder" ? { kind: "folder", f: keptFolder(old.get(r.f.key), r.f) } : r));
  const of = ({ rows: _, ...w }: WsNode) => Object.entries(w).flat();
  return sameItems(was.rows.map(itemOf), rows.map(itemOf)) && sameItems(of(was), of(now)) ? was : { ...now, rows };
}

/** now, each group and folder in it that is as it was in was the very object it was, its sessions
 *  told by reference (one that did not change stays the object it was: store.ts sharedRows): what is
 *  drawn of a group is not drawn again as a session of another changes. */
export function keptTree(was: Tree | undefined, now: Tree): Tree {
  if (!was) return now;
  const keep = (old: WsNode[], ws: WsNode[]) => {
    const at = new Map(old.map((w) => [w.key, w]));
    return ws.map((w) => keptGroup(at.get(w.key), w));
  };
  const workspaces = keep(was.workspaces, now.workspaces);
  return { ...now, workspaces, top: now.top === now.workspaces ? workspaces : keep(was.top, now.top) };
}

/** The group listed that holds path (a group path, "<machine>:…" at another machine), as the server
 *  groups: the one of that folder, else the deepest whose folder it is in and that holds more than
 *  its own (not /, a home, a drive's root, one split: Workspace.only). None: no group listed does. */
export function groupHolding(nodes: WsNode[], path: string): WsNode | undefined {
  let best: WsNode | undefined;
  for (const w of nodes) {
    if (!w.root || w.id === 0 || !(w.root === path || (!w.only && under(path, w.root)))) continue;
    if (!best || w.root.length > best.root.length) best = w;
  }
  return best;
}

/** The folders of group w that hold path, from its own row down to the deepest one listed in
 *  another (each opened to show it); none: right at the group's root, or in no folder listed. */
export function foldersHolding(w: WsNode, path: string): Folder[] {
  const chain: Folder[] = [];
  let fs = w.rows.flatMap((r) => (r.kind === "folder" ? [r.f] : []));
  for (let f; (f = fs.find((x) => under(path, x.path))); fs = f.children) chain.push(f);
  return chain;
}

/** t with the rows mine alone (onlymine.ts): the folders left with none gone, and the groups, but
 *  those own keeps and those with a group in them kept. What hangs under a row, and what is told of
 *  sessions not drawn (unlisted, member), as in t. */
export function mineTree(t: Tree, mine: (s: Session) => boolean, own: (w: WsNode) => boolean): Tree {
  const folder = (f: Folder): Folder[] => {
    const sessions = f.sessions.filter(mine), children = f.children.flatMap(folder);
    return sessions.length || children.length ? [{ ...f, sessions, children }] : [];
  };
  const cut = (ws: WsNode[]): WsNode[] => {
    const all = ws.map((w) => {
      const rows = w.rows.flatMap((r): Row[] => (r.kind === "session" ? (mine(r.s) ? [r] : []) : folder(r.f).map((f) => ({ kind: "folder", f }))));
      return { ...w, rows, count: rows.reduce((n, r) => n + (r.kind === "session" ? 1 : folderSessions(r.f).length), 0) };
    });
    const kept = new Set(all.filter((w) => w.rows.length || own(w)).map((w) => w.key));
    const up = new Set(all.filter((w) => kept.has(w.key)).map(parentKey));
    return all.filter((w) => kept.has(w.key) || up.has(w.key));
  };
  const workspaces = cut(t.workspaces);
  return { ...t, workspaces, top: t.top === t.workspaces ? workspaces : cut(t.top), archived: t.archived.filter(mine) };
}

/** The deepest directory all paths are in ("" for none but the root); another machine's paths
 *  ("<machine>:C:/…", "<machine>:/…") keep their machine in front. */
export function commonDir(paths: string[]): string {
  if (!paths.length) return "";
  const split = paths.map((p) => p.split("/").filter(Boolean));
  const first = split[0]!;
  let n = 0;
  while (n < first.length && split.every((p) => p[n] === first[n])) n++;
  // A lone directory is its own parent's folder: its name shows.
  if (paths.every((p) => p === paths[0]) && n > 0) n--;
  return n ? (paths[0]!.startsWith("/") ? "/" : "") + first.slice(0, n).join("/") : "";
}

/** How many sessions a folder, a group's root, or favorites shows while the rest are folded (the
 *  user, 2026-11-09): with more than n + 1, the first n and a row for the rest, opened by hand;
 *  kept items (pinned or the currently open session) stay shown wherever they are. Above n + 1,
 *  even a single remaining item folds so "收起" stays available regardless of which item is open
 *  (kumo, 2027-01-02). */
export const FOLD_SHOW = 5;
export function foldRest<T>(ss: T[], kept: (s: T) => boolean, n = FOLD_SHOW): { shown: T[]; rest: number } {
  if (ss.length <= n + 1) return { shown: ss, rest: 0 };
  const shown = ss.filter((s, i) => i < n || kept(s));
  return shown.length >= ss.length ? { shown: ss, rest: 0 } : { shown, rest: ss.length - shown.length };
}

/** How many more "还有 N 个" opens a press (the user, 2026-11-22: a few at a time, not all). */
export const FOLD_STEP = 5;

/** foldRest with extra more opened by hand (FOLD_STEP a press). less: all are shown only because
 *  of those, so the row at their foot folds them again. */
export function foldMore<T>(ss: T[], kept: (s: T) => boolean, extra: number): { shown: T[]; rest: number; less: boolean } {
  const f = foldRest(ss, kept, FOLD_SHOW + extra);
  return { ...f, less: f.rest === 0 && extra > 0 && foldRest(ss, kept).rest > 0 };
}

/** A folder's sessions and its folders', as the sidebar shows them: the pinned folders, its own,
 *  the other folders. */
export const folderSessions = (f: Folder): Session[] => [...f.children.filter((c) => c.pinned).flatMap(folderSessions), ...f.sessions, ...f.children.filter((c) => !c.pinned).flatMap(folderSessions)];
/** A folder and those in it, at any depth. */
export const allFolders = (fs: Folder[]): Folder[] => fs.flatMap((f) => [f, ...allFolders(f.children)]);

const latest = (f: Folder) => Math.max(...folderSessions(f).map((s) => s.updatedAt));
/** What a folder is sorted by among those in its group: where it was dragged to, else its latest
 *  session's activity (reorder.ts). */
export const folderKey = (f: Folder, order: Places["order"]) => order[f.path] || latest(f);

/** A session's row and those drawn under it: its subagents at work, its runs' agents, then the
 *  sessions hung under it (dispatched), each with its own. */
const withUnder = (t: Tree, s: Session): Session[] => [s, ...(t.kids.get(s.id) ?? []), ...(t.runs.get(s.id) ?? []).flatMap((r) => r.working)];
export const family = (t: Tree, s: Session): Session[] => [...withUnder(t, s), ...(t.hung.get(s.id) ?? []).flatMap((h) => withUnder(t, h))];

/** A group's sessions as the sidebar draws them: its rows, a folder's sessions where it is. */
const drawnIn = (w: WsNode): Session[] => w.rows.flatMap((r) => (r.kind === "session" ? [r.s] : folderSessions(r.f)));

/** The rows as the sidebar shows them from top to bottom, for Alt+↑↓ and the jump box. */
export const flat = (t: Tree) => t.top.flatMap(drawnIn).flatMap((s) => family(t, s));

/** All listed non-archived sessions sorted by latest activity (most recent first), along with a
 *  muted group/folder label for each row in the group-free recent sidebar view. */
export function recentList(t: Tree, skip?: (w: WsNode) => boolean): { sessions: Session[]; where: Map<string, string> } {
  const sessions: Session[] = [];
  const where = new Map<string, string>();
  const addFolder = (w: WsNode, f: Folder) => {
    const r = w.id && w.root && under(f.path, w.root) ? rel(f.path, w.root) : "";
    const label = w.id ? (r ? `${w.name}/${r}` : w.name) : (f.path.split("/").filter(Boolean).pop() ?? f.path);
    for (const s of f.sessions) {
      sessions.push(s);
      if (label) where.set(s.id, label);
    }
    for (const c of f.children) addFolder(w, c);
  };
  for (const w of t.workspaces) {
    if (skip?.(w)) continue;
    for (const row of w.rows) {
      if (row.kind === "session") {
        sessions.push(row.s);
        if (w.id) where.set(row.s.id, w.name);
        else {
          const p = groupPath(row.s);
          const tail = p.split("/").filter(Boolean).pop() ?? p;
          if (tail) where.set(row.s.id, tail);
        }
      } else {
        addFolder(w, row.f);
      }
    }
  }
  sessions.sort((a, b) => b.updatedAt - a.updatedAt || a.id.localeCompare(b.id));
  return { sessions, where };
}

/** The sessions in recent view order from top to bottom (including dispatched/subagent families),
 *  for Alt+↑↓ and the jump box. */
export const flatRecent = (t: Tree, skip?: (w: WsNode) => boolean) => recentList(t, skip).sessions.flatMap((s) => family(t, s));

/** The key of the group w is in (WsNode.parent, one level, kumo #477): of the same Iridium; "" at
 *  the top. */
export const parentKey = (w: WsNode) => (!w.parent ? "" : w.node ? nodeGroupKey(w.node, w.parent) : `w${w.parent}`);

/** The key of a node's group (Workspace.node; WsNode.key): by its ID here, "<node>/<id>", never
 *  one of this Iridium's (w<id>), whose numbers its own may share. */
export const nodeGroupKey = (node: string, id: number) => `w${node}/${id}`;

/** t with the groups the nodes share (noderows.ts) after this Iridium's own, before the scratch
 *  folders' and 未归类 (docs/node.md "目标"): a group a node's, its channels in it, the pinned first,
 *  then where dragged to, else the latest (reorder.ts sortKey); no folders (a node tells none). A channel of no group listed is not drawn. */
export function withNodes(t: Tree, guilds: readonly Workspace[], channels: readonly Session[], places?: Places): Tree {
  if (!guilds.length) return t;
  const groups: WsNode[] = guilds.flatMap((g) => {
    const node = g.node;
    if (!node) return [];
    const ss = channels.filter((s) => (s.node || s.id.slice(0, s.id.indexOf("/"))) === node && s.workspace === g.id && !s.archived && !s.subagent).sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned) || (b.order || b.updatedAt) - (a.order || a.updatedAt));
    if (!ss.length && !guilds.some((x) => x.node === node && x.parent === g.id)) return [];
    return [{ key: nodeGroupKey(node, g.id), id: g.id, name: g.name, root: "", ...(g.avatar ? { avatar: g.avatar } : {}), ...(g.color ? { color: g.color } : {}), rows: ss.map((s): Row => ({ kind: "session", s })), count: ss.length, node, ...(g.offline ? { offline: true } : {}), ...(g.parent ? { parent: g.parent } : {}) }];
  });
  if (!groups.length) return t;
  const order = places?.groups ?? [];
  const tier = (w: WsNode) => (w.id === 0 ? 3 : w.scratch ? (w.machine ? 2 : 1) : 0);
  const rank = (w: WsNode) => {
    const i = order.indexOf(w.key);
    return i < 0 ? order.length : i;
  };
  const put = (ws: WsNode[]) => {
    const at = ws.findIndex((w) => w.id === 0 || w.scratch);
    const merged = at < 0 ? [...ws, ...groups] : [...ws.slice(0, at), ...groups, ...ws.slice(at)];
    return order.length ? merged.sort((a, b) => tier(a) - tier(b) || rank(a) - rank(b)) : merged;
  };
  return { ...t, workspaces: put(t.workspaces), top: put(t.top) };
}

/** A guest's list (docs/access.md "成员"): the folder groups given it, each with its folders, as a
 *  non-guest's (kumo, 2026-12-03); the channels given one by one in a group not given (未归类
 *  here) flat under them, no row of their own: the pinned first, then the latest (where dragged
 *  to, else its last activity). */
export function guestTree(t: Tree): Tree {
  const loose = t.top.find((w) => w.id === 0);
  if (!loose) return t;
  const all = drawnIn(loose).sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned) || (b.order || b.updatedAt) - (a.order || a.updatedAt));
  const w: WsNode = { ...loose, name: "", root: "", rows: all.map((s) => ({ kind: "session", s })), count: all.length };
  const swap = (ws: WsNode[]) => ws.map((x) => (x === loose ? w : x));
  return { ...t, workspaces: swap(t.workspaces), top: swap(t.top) };
}
