// The one list (plan "网页", "风格"; web/sample's design): group → folder → session, a group the
// folder its sessions are in (no workspaces to make or delete: the user, 2026-11-08). No panel, no
// cards, no headings; groups split by space, chevrons in their own column, colour only in logos and
// lamps, the selected row only bolder. A session's row is one line (the user, 2026-11-08): its name
// (the title its agent gave it, plan "会话标题") and, where the tree does not say it, its folder; out
// of a turn, it ends with how long ago it was. 归档 folded at the bottom, its bin where a group's
// folder is. A group's row: its name a size up, a faint "+" at its end for a new session there. A
// row's menu (right click, long-press): pin, rename, stop, archive, and at its foot the colour tags
// (colors.tsx); a group's: rename, its path. The mouse resting
// on a row fetches its chat ahead.
import { Menu } from "@base-ui/react/menu";
import { Popover } from "@base-ui/react/popover";
import { Archive, ArchiveRestore, RotateCw, Bookmark, BookmarkMinus, BookmarkX, Bot, CheckCheck, Inbox, ChevronRight, Contact, Copy, Ellipsis, ListCollapse, MessageSquarePlus, Moon, Pencil, Pin, PinOff, Plus, Search, Square, FolderPlus } from "lucide-react";
import { ConfirmIcon, confirmName, confirmTitle } from "./confirmname";
import { Fragment, lazy, memo, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type ReactElement, type ReactNode, type RefObject } from "react";
import { tellSidebarW } from "./irapp";
import { api } from "./api/client";
import { openChat } from "./route";
import { newChannelThere } from "./create";
import { recordAhead, showRecord } from "./chat/recordopen";
import type { Agent, ChannelAgent, Color, Guilds, Need, Session, Side } from "./api/types.gen";
import { freshTaken, NO_GUILDS, placesOf, useFresh, withGroupOrder, withMark, type Places } from "./guilds";
import { colorVar, Marked, sessionTags, TagDots, useFolderColors, type Tags } from "./colors";
import { ahead, behind, mayWarm } from "./chats";
import { ahead as prefetch } from "./prefetch";
import { warmUp } from "./warm";
import { t, useLang } from "./i18n";
import { motion, useMoves } from "./motion";
import { allFolders, folderSessions, foldersHolding, FOLD_SHOW, FOLD_STEP, foldMore, groupHolding, machineOf, remotePath, type Folder as FolderNode, type Tree, type WsNode } from "./tree";
import { createAt, onOpenPlace, type Place } from "./places";
import { FileBrowserTrigger } from "./filebrowser-trigger";
import { listKept } from "./chat/channel/adding";
import { Paged } from "./chat/channel/pages";
import { LinkDot } from "./link";
import { errText, toast } from "./toast";
import { saveAsRole } from "./roles";
import { manages, useApps, useMachines, useMe, useSaidLine, useManages, useUpdate } from "./data";
import { jeb } from "./fun";
import { agentName, ago, cn, fine, IconKey, IrMark, keep, kept, Lamp, lampOf, Logo, own, sessionStatusText, statusText, tilde, Tip, titleOf, useEver, untitled, useLongPress, useMenuAt, useMinute, usePointAnchor, MenuPortal, MENU_ITEM, PopSurface } from "./ui";
import { AppName } from "./appkey";
import { MAKING, patchSessions } from "./pending";
import { clearFavorites, favoriteAt, inOpenFavorites, isFavorite, placeFavorite, setFavorite, setFavoritesColor, setFavoritesName, useFavorites, useFavoritesColor, useFavoritesName } from "./favorites";
import type { SideRow } from "./api/types.gen";
import { crossAhead, crossAway, crossBehind, crossDrop, crossOf, crossOpen, crossOrder, crossShow, onInboxAsked, others, takeInbox, useSides, type CrossRowOf, type SideServer } from "./side";
import { PLACE_DRAG, SESSION_DRAG } from "./chat/refs";
import { atOf, badge, isQuiet, markAllRead, markRead, onUnread, setQuiet, unreadOf, useAt, useQuiet, useUnread } from "./unread";
import { Face, FaceStack, type StackMember } from "./chat/channel/face";
import { MachineFace, OwnerBadge, remoteOf, shownPath, useAway, useMachine, type Machine } from "./machines";
import { FolderMark, GroupKey } from "./groupcard";
import { getCarried, setCarried, useCarried, useLink, useList, useListed } from "./store";
import { channelLamp, isMulti } from "./chat/channel/lib";
import { useVoiceItem, VoiceDock, VoiceMark } from "./voice/dock";
import { ANY, AWAY, dropMark, dropTarget, endDrag, listDrop, pinFolder, placeFolder, placeGroup as placeGroupKey, placeSession, startDrag, touchDrag, useDragged, useOver, type Dragged, type Edge, type Over } from "./reorder";
import { usePx } from "./chat/size";
import { badgeSize, isFar, nodeIn, nodeOf, type NodeInfo } from "./node";
import { useNodeRows } from "./noderows";
import { NodeGroupMark, NodeGroupState, NodeOn, useNode } from "./nodebadge";

const STEP = 18;
/** The deepest a folder is drawn in: those deeper are drawn as deep, the sidebar being narrow. */
const MAX_IN = 3;
const BUSY = new Set(["running", "compacting", "starting"]);
/** While its agent works, an approval awaited too: then it may be stopped (the user, 2026-11-06). */
const WORKING = new Set([...BUSY, "waiting"]);

/** How many of 归档's sessions are drawn at a time. */
const ARCHIVE_STEP = 50;

type Props = {
  tree: Tree;
  expanded: (key: string) => boolean;
  toggle: (key: string) => void;
  /** How many of a folder's folded sessions were opened beyond the first few (app.tsx useExpanded). */
  more: (key: string) => number;
  showMore: (key: string) => void;
  foldBack: (keys: string[]) => void;
  selected: string;
  onSelect: (id: string) => void;
  phone: boolean;
  /** The jump box open: drawn here, under the head, in the tree's place (the user, 2026-11-06). */
  searching: boolean;
  search: ReactNode;
  onSearch: () => void;
  /** What agents' ir asked this panel for (invites, tokens): under 需要你 too. */
  confirms: Need[];
  onConfirm: (c: Need) => void;
  filesKey?: ReactNode;
  wsPlus: (ws: WsNode, trigger: ReactElement, open: boolean, setOpen: (o: boolean) => void) => ReactNode;
  me: ReactNode;
  /** The chat's code, fetched as a row is pressed. */
  chatCode: () => void;
  /** The settings' and the jump box's code and answers, fetched as a pointer comes on their keys. */
  panelsCode: () => void;
  /** Without its foot, me and the settings key: on a phone they are a sheet of their own. */
  noFoot?: boolean;
  /** On a phone: the sheet brought out, a place shown in it (openPlace). */
  reveal?: () => void;
  /** On a computer, folded away to the left (sideshut.ts); onShut: its [Ir] pressed. */
  shut?: boolean;
  onShut?: () => void;
};

/** How wide the sidebar may be dragged, and at first: freely, to 640px or 60% of the window (the
 *  user, 2026-11-06). The width is --sidebar-w on the page too: the settings dialog sizes by it. */
/** Kept "0": 收藏 not held over the list, scrolling with it (otae-c #882). */
const FAV_PIN = "ir.favPinned";
/** How much of the list 收藏, pinned, leaves under it at least (some three rows), or it lets go. */
const FAV_ROOM = 150;

const WIDTH = { min: 220, max: 640, start: 292 };
const WIDTH_KEY = "ir.sidebarWidth";
const clampWidth = (w: number) => Math.round(Math.min(WIDTH.max, innerWidth * 0.6, Math.max(WIDTH.min, w)));

/** The width the desktop app gives every page (?sw=, internal/desktop/gui.go themed); 0: none. */
const appWidth = () => Number(new URLSearchParams(location.search).get("sw")) || 0;

/** The line to the main pane, fading out toward its top and its foot; dragged, it sets how wide
 *  the sidebar is, within WIDTH; a double click puts it back; ← → by a step on the keyboard. */
function Divider({ width, setWidth }: { width: number; setWidth: (w: number) => void }) {
  const [dragging, setDragging] = useState(false);
  const from = useRef({ x: 0, w: 0 });
  const set = (w: number, done: boolean) => {
    const v = clampWidth(w);
    setWidth(v);
    if (done) (keep(WIDTH_KEY, String(v)), tellSidebarW(v));
  };
  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={t("nav.resize")}
      aria-valuemin={WIDTH.min}
      aria-valuemax={WIDTH.max}
      aria-valuenow={width}
      tabIndex={0}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.preventDefault();
        e.currentTarget.setPointerCapture(e.pointerId);
        from.current = { x: e.clientX, w: width };
        setDragging(true);
      }}
      onPointerMove={(e) => dragging && set(from.current.w + e.clientX - from.current.x, false)}
      onPointerUp={(e) => {
        if (!dragging) return;
        setDragging(false);
        set(from.current.w + e.clientX - from.current.x, true);
      }}
      onPointerCancel={() => setDragging(false)}
      onDoubleClick={() => set(WIDTH.start, true)}
      onKeyDown={(e) => {
        const by = { ArrowLeft: -16, ArrowRight: 16 }[e.key];
        if (by) (e.preventDefault(), set(width + by, true));
      }}
      className="group absolute inset-y-0 -right-1 z-30 w-2 cursor-col-resize touch-none outline-none"
    >
      <span
        aria-hidden
        className={cn(
          "pointer-events-none absolute inset-y-0 right-1 w-px bg-[linear-gradient(to_bottom,transparent,var(--edge)_18%,var(--edge)_82%,transparent)] transition-[background] duration-(--dur-1)",
          "group-hover:bg-[linear-gradient(to_bottom,transparent,var(--ink-4)_18%,var(--ink-4)_82%,transparent)] group-focus-visible:bg-[linear-gradient(to_bottom,transparent,var(--ink-4)_18%,var(--ink-4)_82%,transparent)]",
          dragging && "bg-[linear-gradient(to_bottom,transparent,var(--ink-3)_18%,var(--ink-3)_82%,transparent)]",
        )}
      />
    </div>
  );
}

/** The favorites' key in the open-or-folded record, and the lane of their row's drop (none of its kind). */
const FAV = "fav";
const FAV_HEAD = "fav-head";

/** Needs includes requests other people started and this login may answer. Only its own work
 *  and direct mentions keep a row visible. Running and done are personal already. */
function foldActivity(side?: Side) {
  const rows = new Map<string, "active" | "done" | "other">();
  for (const r of side?.needs ?? []) rows.set(r.id, r.mine || (!r.asked && r.at === "me") ? "active" : "other");
  for (const r of side?.running ?? []) rows.set(r.id, "active");
  for (const r of side?.done ?? []) rows.set(r.id, "done");
  return rows;
}

export function Sidebar(p: Props) {
  const machines = useMachines();
  // A guest's list is its groups and folders as a non-guest's, its channels given one by one flat
  // (app.tsx, tree.ts guestTree); nothing dragged into a new place (docs/api.md "身份"). Its
  // "+" makes a channel in a group given to it, of this computer (makes).
  const full = useManages();
  // Nothing made in a node's group (docs/node.md "目标"): its channels are made there.
  // A node's group: a channel made there as its guest makes one (create.tsx newChannelThere).
  const makes = (w: WsNode) => (w.node ? full && w.id > 0 : full || (w.id > 0 && !w.machine));
  // Another Iridium's groups (noderows.ts, tree.ts withNodes): their node, its badge on the
  // group's mark; not connected, the group greyed, 已断开 after its name. What is made, moved or
  // changed there is done there (docs/link.md "对方 agent 的操作").
  const apps = useApps().data?.apps;
  saidNow = useSaidLine();
  const list = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(() => clampWidth(appWidth() || Number(kept(WIDTH_KEY)) || WIDTH.start));
  // Dragged on another Iridium's page in the desktop app (irapp.ts): this one the same.
  useEffect(() => {
    const h = (e: Event) => {
      const v = clampWidth((e as CustomEvent<number>).detail);
      setWidth(v);
      keep(WIDTH_KEY, String(v));
    };
    window.addEventListener("ir-side-width", h);
    return () => window.removeEventListener("ir-side-width", h);
  }, []);
  useLayoutEffect(() => void document.documentElement.style.setProperty("--sidebar-w", `${p.phone || p.shut ? 0 : width}px`), [width, p.phone, p.shut]);
  const [plusOpen, setPlusOpen] = useState<string | null>(null);
  // A confirmation an agent's ir asked for lights its session's lamp; one of no session listed
  // here is a row of its own at the top (no 需要你 group: the user, 2026-11-08). The sessions a
  // session launched are not rows (kumo, 2026-11-15): theirs, and one of them waiting on you,
  // light the launcher's.
  // A session in a channel (tree.ts member) is not a row either: theirs light the channel's.
  const hungAt = new Map([...[...p.tree.hung].flatMap(([at, ss]) => ss.map((s) => [s.id, at] as const)), ...p.tree.member]);
  const listed = new Set([...p.tree.workspaces.flatMap((w) => w.rows.flatMap((r) => (r.kind === "session" ? [r.s.id] : folderSessions(r.f).map((s) => s.id)))), ...hungAt.keys()]);
  const asked = new Set(p.confirms.flatMap((c) => (c.session && listed.has(c.session) ? [hungAt.get(c.session) ?? c.session] : [])));
  for (const [at, ss] of p.tree.hung) if (ss.some((s) => lampOf(s) === "waiting")) asked.add(at);
  const loose = p.confirms.filter((c) => !c.session || !listed.has(c.session));
  useEffect(() => setLoose(loose));
  const last = p.tree.top.at(-1);
  // Open, or a guest's rows given one by one (always shown).
  const shown = (w: WsNode) => (p.expanded(w.key) || (!full && w.id === 0)) && w.rows.length > 0;
  const lastOpen = last ? shown(last) : false;
  // A folder, or a group's root, with many sessions: the first few and a row for the rest (tree.ts
  // foldRest), opened by hand; one open, pinned, at work or waiting on you shown wherever it is.
  const everyone = useList();
  const side = useCarried<Side>("side");
  const activity = useMemo(() => foldActivity(side), [side]);
  const lingers = useRef(new Set<string>());
  const [, unreadMoved] = useState(0);
  useEffect(() => onUnread(() => unreadMoved((n) => n + 1)), []);
  const active = new Set<string>();
  for (const [id, state] of activity) if (state === "active") active.add(id);
  // The page can count an unread reply before the server has a read position. Keep that
  // previous turn until read. A newly visible request from another turn never starts a linger.
  for (const id of lingers.current) {
    if (side && listed.has(id) && !activity.has(id) && unreadOf(id) > 0) active.add(id);
  }
  useLayoutEffect(() => { lingers.current = active; });
  const peeks = (s: Session) => {
    // Linked nodes share global session status, but their unread mention is personal (remoteAts).
    const mention = isFar(s.id) ? atOf(s.id) : undefined;
    return s.id === p.selected || active.has(s.id) || activity.get(s.id) === "done" || (!!mention && !mention.everyone);
  };
  const stays = (s: Session) => !!s.pinned || peeks(s);
  const roots = (w: WsNode) => w.rows.flatMap((r) => (r.kind === "session" ? [r.s] : []));
  const tops = (w: WsNode) => w.rows.flatMap((r) => (r.kind === "folder" ? [r.f] : []));
  // The keys of what a group's or a folder's row folds: its folders and the groups drawn under it.
  const folderKeys = (fs: FolderNode[]): string[] => allFolders(fs).map((f) => f.key);
  const groupKeysOf = (w: WsNode): string[] => [w.key, ...folderKeys(tops(w))];
  // 折叠会话 in a group's or a folder's menu: what was opened of the folded sessions in it, and
  // in the folders in it, folded again; none when nothing is.
  const foldBackOf = (keys: string[]) => (keys.some((k) => p.more(k) > 0) ? () => p.foldBack(keys) : undefined);
  // 归档 drawn ARCHIVE_STEP at a time, more as asked: all of it at once (some hundreds) held the
  // page for most of a second as it opened (kumo, 2026-11-23). Folded, it starts again from the first.
  const [archShown, setArchShown] = useState(ARCHIVE_STEP);
  const archOpen = p.expanded("archive");
  useEffect(() => void (!archOpen && setArchShown(ARCHIVE_STEP)), [archOpen]);
  // My favorites (favorites.ts): those listed, not archived, in my order; none, no block.
  const favIds = useFavorites();
  // A node's channel too (noderows.ts), as last read.
  const farRows = useNodeRows().channels;
  const favs = favIds.flatMap((id) => {
    const s = everyone?.find((x) => x.id === id) ?? farRows.find((x) => x.id === id);
    return s && !s.archived && !s.subagent ? [s] : [];
  });
  // In the desktop app, the other Iridiums' 收藏 (side.ts), as the app reads them from each.
  const sides = useSides();
  const otherFavs = others(sides).some((x) => (x.side?.favs.length ?? 0) > 0);
  // A row of another Iridium's group dropped among them: that Iridium's order, by the app.
  const placeCross = (srv: SideServer) => (dragged: string, target: string, edge: Edge) => {
    const ids = (srv.side?.favs ?? []).map((r) => `${srv.url}#${r.id}`);
    if (!ids.includes(dragged)) return;
    void crossOrder(srv.url, favoriteAt(ids, dragged, target, edge).map((k) => k.slice(srv.url.length + 1)));
  };
  const favOpen = p.expanded(FAV);
  // 收藏 held over the list (pinned, as at first) or scrolling with it: its head's pin, on hover
  // where a folder's "+" is (otae-c #882), kept on this device.
  const [favPinned, setFavPinned] = useState(() => kept(FAV_PIN) !== "0");
  const pinFavs = useCallback(() => setFavPinned((v) => (keep(FAV_PIN, v ? "0" : null), !v)), []);
  // Pinned, it is held only while the list keeps FAV_ROOM under it: opened so far that it would
  // leave less, it scrolls with the list till folded back, its pin as it was; the list at its top
  // as it lets go, 收藏 just opened not gone from under the pointer (Neon-ir #902, otae-c #899:
  // no scrolling in it, the list the one scroller).
  const favBlock = useRef<HTMLDivElement>(null);
  const [favFits, setFavFits] = useState(true);
  const [, refit] = useState(0);
  useEffect(() => {
    const f = () => refit((n) => n + 1);
    addEventListener("resize", f);
    return () => removeEventListener("resize", f);
  }, []);
  useLayoutEffect(() => {
    const el = favBlock.current;
    const l = list.current;
    if (!el || !l || p.searching) return;
    const fits = el.offsetHeight <= l.clientHeight - FAV_ROOM;
    if (fits === favFits) return;
    setFavFits(fits);
    if (!fits && favPinned) l.scrollTop = 0;
  });
  // Five shown, the rest folded under "还有 N 个" as a folder's are (otae-c #886; FOLD_SHOW, opened
  // FOLD_STEP a press): this one's first, then the other Iridiums'. The open one and those at
  // work or waiting on me stay shown, as in a folder.
  const favRows = [
    ...favs.map((s) => ({ k: `fav:${s.id}`, stays: stays(s), peeks: peeks(s), s })),
    ...others(sides).flatMap((x) => {
      const rows = foldActivity(x.side);
      return (x.side?.favs ?? []).map((r) => {
        const state = rows.get(r.id);
        const peek = state === "active" || state === "done";
        return { k: `fav:${x.url}#${r.id}`, stays: peek, peeks: peek, x, r };
      });
    }),
  ];
  const favMore = p.more(FAV);
  const favCut = (n: number) => {
    if (favRows.length <= n + 1) return { shown: favRows, rest: 0 };
    const shown = favRows.filter((x, i) => i < n || x.stays);
    return shown.length >= favRows.length - 1 ? { shown: favRows, rest: 0 } : { shown, rest: favRows.length - shown.length };
  };
  const favFold = { ...favCut(FOLD_SHOW + favMore), less: favMore > 0 && favCut(FOLD_SHOW + favMore).rest === 0 && favCut(FOLD_SHOW).rest > 0 };
  const shownFavs = favOpen ? favFold.shown : favRows.filter((x) => x.peeks);
  const favShape = favRows.length ? `${favOpen}:${shownFavs.map((x) => x.k).join(",")}${favOpen ? `+${favFold.rest}${favFold.less ? "-" : ""}` : ""}` : "";

  // Rendering, warming and the order used for motion share the same rows. A closed head
  // shows only its peeks, including those from deeper folders. Its children have no rows.
  type Section = WsNode | FolderNode;
  const sections = new Map<string, ReturnType<typeof foldMore>>();
  const children = (g: Section) => ("rows" in g ? tops(g) : g.children);
  // Opened a few at a time (tree.ts foldMore; the user, 2026-11-22: not all at once).
  const slice = (g: Section, extra = 0) => foldMore("rows" in g ? roots(g) : g.sessions, stays, p.more(g.key) + extra);
  const collect = (g: Section) => {
    const flat = !full && "rows" in g && g.id === 0;
    if (flat || !p.expanded(g.key)) {
      const all = "rows" in g ? g.rows.flatMap((r) => (r.kind === "session" ? [r.s] : folderSessions(r.f))) : folderSessions(g);
      sections.set(g.key, { shown: flat ? all : all.filter(peeks), rest: 0, less: false });
      return;
    }
    sections.set(g.key, slice(g));
    children(g).forEach(collect);
  };
  p.tree.top.forEach(collect);
  const shape = [
    favShape,
    ...Array.from(sections, ([key, f]) => `${key}:${p.expanded(key)}:${f.shown.map((s) => s.id)}${f.rest ? `+${f.rest}` : f.less ? "-" : ""}`),
    archOpen, p.tree.archived.length, archShown,
  ].join("|");
  const visible = new Set(shownFavs.flatMap((x) => ("s" in x && x.s ? [x.s.id] : [])));
  for (const f of sections.values()) for (const s of f.shown) visible.add(s.id);
  const turns = useRef(new Map<string, string>());
  useEffect(() => {
    if (!everyone) return;
    const open = p.selected || null;
    const ids = new Set(visible);
    // A member or subagent has no row of its own; follow the row that carries its lamp.
    for (const [id, at] of hungAt) if (visible.has(at)) ids.add(id);
    for (const s of everyone) if (s.subagent && s.parent && ids.has(s.parent)) ids.add(s.id);
    return warmUp(everyone, p.tree, open, ids, turns.current);
  }, [everyone, p.tree, p.selected, shape]);

  // Pointing at an expansion key fetches just the first new row. Other rows wait
  // until they are visible and the page is idle.
  const prepare = (s?: Session) => {
    if (!s || !mayWarm()) return;
    if (!s.channel) return void recordAhead(s.id);
    p.chatCode();
    ahead(s.id);
  };
  const nextRow = (g: Section, more = false): Session | undefined => {
    const rows = slice(g, more ? FOLD_STEP : 0).shown;
    const first = rows.find((s) => !visible.has(s.id));
    if (first || more) return first;
    for (const child of children(g)) {
      if (!p.expanded(child.key)) continue;
      const row = nextRow(child);
      if (row) return row;
    }
  };
  const nextFav = () => {
    for (const x of favCut(FOLD_SHOW + favMore + (favOpen ? FOLD_STEP : 0)).shown) {
      if ("s" in x && x.s && !visible.has(x.s.id)) return prepare(x.s);
    }
  };
  useMoves(list, true)(shape);
  // Dragged to a new place (reorder.ts): the sessions beside each other, by the key of their
  // group's root or folder, and the groups, as last drawn. The page shows the new order at once.
  const lanes = useRef(new Map<string, Session[]>());
  lanes.current = new Map(p.tree.workspaces.flatMap((w) => [[w.key, roots(w)] as const, ...allFolders(tops(w)).map((f) => [f.key, f.sessions] as const)]));
  // A folder's siblings: those of its group's root, or of the folder it is in, by that one's key.
  const folderLanes = useRef(new Map<string, FolderNode[]>());
  folderLanes.current = new Map(p.tree.workspaces.flatMap((w) => [[w.key, tops(w)] as const, ...allFolders(tops(w)).map((f) => [f.key, f.children] as const)]));
  // The groups' rows, all machines', as listed (未归类 not among them).
  const groupKeys = useRef<string[]>([]);
  groupKeys.current = p.tree.workspaces.flatMap((w) => (w.id !== 0 && !w.scratch ? [w.key] : []));
  const place = useCallback((id: string, target: Session, edge: Edge, lane: string) => {
    const sibs = lanes.current.get(lane) ?? [];
    const s = sibs.find((x) => x.id === id);
    if (!s) return;
    const at = placeSession(sibs, s, target, edge);
    void patchSessions(id, { order: at.order, ...(at.pinned !== !!s.pinned ? { pinned: at.pinned } : {}) }).catch((e: unknown) => toast(t("err.action"), { error: true, description: errText(e) }));
  }, []);
  // Among my favorites: one of them moved, or one from anywhere put there.
  // Another Iridium's row (its key "<url>#<id>", CrossRow) is not one of this one's: dropped among
  // these, it stays where it was, not put here by a key no session has.
  const placeFav = useCallback((id: string, target: Session, edge: Edge) => void (!crossKey(id) && placeFavorite(id, target.id, edge)), []);
  // A folder put (dragged, pinned): shown so at once, then told the server.
  const putFolder = useCallback((path: string, at: (was: Places) => { order?: number; pinned?: boolean }) => {
    const was = getCarried<Guilds>("guilds") ?? NO_GUILDS;
    const put = at(placesOf(was));
    const shown = withMark(was, path, put);
    setCarried("guilds", shown);
    void api.markFolder(path, put).catch((e: unknown) => {
      if (getCarried("guilds") === shown) setCarried("guilds", was);
      toast(t("err.action"), { error: true, description: errText(e) });
    });
  }, []);
  const placeFolderAt = useCallback((path: string, target: FolderNode, edge: Edge, lane: string) => {
    const sibs = folderLanes.current.get(lane) ?? [];
    const f = sibs.find((x) => x.path === path);
    if (f) putFolder(path, (was) => placeFolder(sibs, f, target, edge, was));
  }, [putFolder]);
  const pinFolderOn = useCallback((path: string, on: boolean) => putFolder(path, () => ({ pinned: on })), [putFolder]);
  // Dropped on a session at its group's root: pinned, last of the pinned, above them.
  const pinFolderAt = useCallback((path: string, lane: string) => {
    const sibs = folderLanes.current.get(lane) ?? [];
    const f = sibs.find((x) => x.path === path);
    if (f) putFolder(path, (was) => pinFolder(sibs, f, was));
  }, [putFolder]);
  // A group's row moved, by its key.
  const placeGroup = useCallback((key: string, target: string, edge: Edge) => {
    const was = getCarried<Guilds>("guilds") ?? NO_GUILDS;
    // Its place among the groups (未归类, w0, is always last).
    const keys = placeGroupKey(placesOf(was).groups, groupKeys.current, key, target, edge).filter((k) => k !== "w0");
    const shown = withGroupOrder(was, keys);
    setCarried("guilds", shown);
    void api.setGuildOrder(keys).catch((e: unknown) => {
      if (getCarried("guilds") === shown) setCarried("guilds", was);
      toast(t("err.action"), { error: true, description: errText(e) });
    });
  }, []);
  const scrolled = useRef(0);
  useLayoutEffect(() => void (!p.searching && list.current && (list.current.scrollTop = scrolled.current)), [p.searching]);
  // A group just made from this page (guilds.ts makeGroup), named in its row (WsRow): on a phone
  // the sheet brought out to it.
  const fresh = useFresh();
  useEffect(() => void (fresh !== null && p.tree.workspaces.some((w) => w.id === fresh) && p.reveal?.()), [fresh, p.tree]);
  // A place pressed elsewhere (a card in a chat, places.ts): its group opened and scrolled to, its
  // folder too, nothing selected; one no group listed holds, the "+" opened there.
  const now = useRef({ tree: p.tree, expanded: p.expanded, toggle: p.toggle, reveal: p.reveal });
  now.current = { tree: p.tree, expanded: p.expanded, toggle: p.toggle, reveal: p.reveal };
  useEffect(
    () =>
      onOpenPlace((at: Place) => {
        const { tree, expanded, toggle, reveal } = now.current;
        const path = at.machine ? `${at.machine}:${at.path}` : at.path;
        const w = groupHolding(tree.workspaces, path);
        // On a phone the sheet comes out first: the "+" is on it.
        if (!w) return reveal?.(), createAt(at);
        // A folder in another one: those it is in opened too.
        const fs = foldersHolding(w, path);
        const f = fs.at(-1);
        if (!expanded(w.key)) toggle(w.key);
        for (const x of fs) if (!expanded(x.key)) toggle(x.key);
        reveal?.();
        requestAnimationFrame(() => list.current?.querySelector(`[data-flip="${CSS.escape(f ? `f:${f.key}` : `w:${w.key}`)}"]`)?.scrollIntoView({ block: "nearest", behavior: "smooth" }));
      }),
    [],
  );
  // The open session's row in sight as it is opened, or first listed (one just started, say): its
  // folded ancestors already show the selected row. Scroll only when neither copy is in sight.
  const selListed = listed.has(p.selected) && !hungAt.has(p.selected);
  // Opened from my favorites (in sight there): its row there in sight, its group left as it is.
  const selFav = inOpenFavorites(p.selected, favOpen, favs.map((s) => s.id));
  // Any of its rows in sight (a favorite has two: in my favorites and in its group), none moves:
  // its group's row pressed, the list went up to the favorite's (kumo, 2026-12-02).
  const toRow = (key: string) =>
    requestAnimationFrame(() => {
      const el = list.current;
      if (!el) return;
      const box = el.getBoundingClientRect();
      const rows = [`s:${p.selected}`, `fav:${p.selected}`].map((k) => el.querySelector<HTMLElement>(`[data-flip="${CSS.escape(k)}"]`));
      if (rows.some((r) => r && r.offsetParent !== null && (({ top, bottom }) => top >= box.top && bottom <= box.bottom)(r.getBoundingClientRect()))) return;
      el.querySelector(`[data-flip="${CSS.escape(key)}"]`)?.scrollIntoView({ block: "nearest", behavior: "smooth" });
    });
  useEffect(() => {
    if (!selListed || p.searching) return;
    if (selFav) return void toRow(`fav:${p.selected}`);
    // One just made from a row here: the list stays (chat/channel/adding.ts).
    if (listKept(p.selected)) return;
    toRow(`s:${p.selected}`);
  }, [p.selected, selListed, p.searching]);
  // A session's row (its subagents have none: kumo, 2026-11-15). The sessions it started (ir new)
  // are not rows (kumo, 2026-11-15), nor the agents of its channel: those in its members key.
  // shown: its machine is said by the group above it (no cloud on its logo, no face after its name).
  // lane: the rows it may be dragged among (reorder.ts), none out of its place.
  // pinLine: at a group's root, a folder dropped on it is pinned, the line at the top of the first.
  const row = (s: Session, depth: number, shown = false, flip = `s:${s.id}`, lane?: string, pinLine?: string, off = false) => (
    <Fragment key={flip}>
      <SessionRow
        s={s}
        where={p.tree.where.get(s.id)}
        depth={depth}
        flip={flip}
        selected={p.selected === s.id}
        onSelect={p.onSelect}
        chatCode={p.chatCode}
        kidsAt={!!p.tree.kids.get(s.id)?.length || !!p.tree.runs.get(s.id)?.length}
        asked={asked.has(s.id)}
        machineShown={shown}
        lane={lane}
        place={place}
        pinLine={pinLine}
        pinFolder={pinFolderAt}
        groupOff={off}
      />
    </Fragment>
  );
  // Those hung under sessions, all of them: what archiving those archives too (the server's
  // cascade, SessionPatch.archived).
  const hungOf = (ss: Session[]) => ss.flatMap((s) => p.tree.hung.get(s.id) ?? []);
  // The sessions of a folder or a group's root, those folded under one row: "还有 N 个" opens
  // FOLD_STEP more a press, "收起" at its right once some are open; all open, "收起" in its place.
  const folded = (g: Section, depth: number, draw: (s: Session) => ReactNode) => {
    const key = g.key;
    const f = sections.get(key)!;
    return (
      <>
        {f.shown.map(draw)}
        {(f.rest > 0 || f.less) && (
          <Row
            key={`more:${key}`}
            depth={depth}
            flip={`more:${key}`}
            expanded={!f.rest}
            prepare={() => prepare(nextRow(g, true))}
            onClick={() => (f.rest ? p.showMore(key) : p.foldBack([key]))}
            icon={<Ellipsis size={15} className="text-ink-3" />}
            label={<span className="text-ink-3">{f.rest ? t("nav.more", { n: f.rest }) : t("nav.less")}</span>}
            // Opened some, more still under it: 收起 at its right too (kumo, 2026-12-03).
            end={
              f.rest > 0 && p.more(key) > 0 ? (
                <button type="button" onClick={(e) => (e.stopPropagation(), p.foldBack([key]))} onKeyDown={(e) => e.stopPropagation()} className="g-press -mr-1 cursor-pointer rounded-md px-1.5 py-0.5 text-xs text-ink-3 hover:text-ink">
                  {t("nav.less")}
                </button>
              ) : undefined
            }
          />
        )}
      </>
    );
  };

  // At a machine no longer paired: no "+" (nowhere to open it).
  const gone = (path: string) => !!machineOf(path) && !machines.some((m) => m.id === machineOf(path));
  // A group's row and what is in it: every group at the top (kumo, 2026-12-01: none in another).
  // away: its computer not connected (GroupAway).
  const groupBody = (w: WsNode, away: boolean) => {
    const open = p.expanded(w.key);
    // Its node as the apps have it; the group read as last known (offline) greyed all the same.
    const known = w.node ? nodeIn(w.node, apps) : undefined;
    const node = known && w.offline ? { ...known, online: false } : known;
    // Its node or its computer not connected: the whole group greyed, its channels read, none made
    // (kumo, 2026-12-09: a computer's as a node's).
    const off = (!!node && !node.online) || away;
    // Its "+" as it is, or one that takes no press while where it is is not connected, saying so.
    const plusOf = (target: WsNode, key: string, name: string, shown: boolean) =>
      off ? (
        <Tip label={t("status.offline")}>
          <span className="grid" onClick={(e) => e.stopPropagation()}>
            <button type="button" disabled aria-label={t("nav.newHere", { ws: name })} className={cn(plusKey(shown), "pointer-events-none disabled:opacity-40")}>
              <Plus size={15} />
            </button>
          </span>
        </Tip>
      ) : target.node ? (
        // A node's group: a channel made there and opened (create.tsx newChannelThere).
        <button type="button" onClick={(e) => (e.stopPropagation(), void newChannelThere(target.node!, target.id).then((id) => id && openChat(id)))} aria-label={t("nav.newHere", { ws: name })} className={plusKey(shown)}>
          <Plus size={15} />
        </button>
      ) : (
        p.wsPlus(
          target,
          <button type="button" onClick={(e) => e.stopPropagation()} aria-label={t("nav.newHere", { ws: name })} className={plusKey(shown)}>
            <Plus size={15} />
          </button>,
          plusOpen === key,
          (o) => setPlusOpen(o ? key : null),
        )
      );
    // A guest's rows stay where they are (no lane to be dragged in); a node's move among its own.
    const laneOf = (key: string) => (full ? key : undefined);
    // Its rows under its folder at the far left.
    const base = 0;
    // A folder of the group and its sessions; pinned ones above the sessions at the root.
    const firstRoot = roots(w)[0];
    // A folder of the group and its sessions, the folders in it under them, a step in each (none
    // past MAX_IN); pinned ones above the sessions at the root, or at the folder they are in. Those
    // hung under a session (dispatched) are under it wherever it is; the groups drawn under the
    // folder last.
    const folderEl = (f: FolderNode, lane: string, level: number): ReactNode => {
      const at = Math.min(level, MAX_IN);
      const first = f.sessions[0];
      const fOpen = p.expanded(f.key);
      const fKeys = folderKeys([f]);
      return (
        <div key={f.key} role="group">
          <FolderRow
            f={f}
            depth={at}
            label={level === 0 && w.id === 0 ? <FolderLabel path={f.path} /> : <span className={jeb(f.name)}>{f.name}</span>}
            hung={hungOf(folderSessions(f))}
            open={fOpen}
            prepare={() => prepare(nextRow(f))}
            // Folding a folder folds any expanded sessions inside it too (otae-c, 2026-11-27).
            onToggle={() => (fOpen && p.foldBack(fKeys), p.toggle(f.key))}
            foldBack={foldBackOf(fKeys)}
            lane={lane}
            place={placeFolderAt}
            pin={pinFolderOn}
            newSub={!full || gone(f.path) || off ? undefined : () => setPlusOpen(f.key)}
            off={away}
            // As a workspace's: not its count, the "+" that opens a session in the folder
            // (the user, 2026-11-06).
            plus={makes(w) && !gone(f.path) && plusOf({ ...w, key: f.key, root: f.path }, f.key, f.name, fOpen)}
          />
          {!fOpen && sections.get(f.key)!.shown.map((s) => row(s, at + 1, !!w.machine || !!w.node))}
          {fOpen && (
            <>
              {f.children.flatMap((c) => (c.pinned ? [folderEl(c, f.key, level + 1)] : []))}
              {folded(f, at + 1, (s) => row(s, at + 1, !!w.machine || !!w.node, undefined, laneOf(f.key), full && first && f.children.length > 0 ? dropMark({ kind: "s", id: first.id, lane: f.key }) : undefined, away))}
              {f.children.flatMap((c) => (c.pinned ? [] : [folderEl(c, f.key, level + 1)]))}
            </>
          )}
        </div>
      );
    };
    const wKeys = groupKeysOf(w);
    return (
      <>
        <WsRow
          flip={`w:${w.key}`}
          machine={machines.find((m) => m.id === w.machine)}
          remote={!!w.machine}
          node={node}
          away={away}
          scratch={!!w.scratch}
          folderGone={!!w.gone}
          makes={makes(w)}
          id={w.id}
          name={w.name}
          sessions={w.rows.flatMap((r) => (r.kind === "session" ? [r.s] : folderSessions(r.f)))}
          hung={hungOf(w.rows.flatMap((r) => (r.kind === "session" ? [r.s] : folderSessions(r.f))))}
          root={w.root}
          open={open}
          prepare={() => prepare(nextRow(w))}
          onToggle={() => (open && p.foldBack(wKeys), p.toggle(w.key))}
          foldBack={foldBackOf(wKeys)}
          newSub={full && w.id !== 0 && !w.node && !gone(w.root) && !off ? () => setPlusOpen(w.key) : undefined}
          wkey={w.key}
          place={placeGroup}
          // Not its count: the "+" that opens a session here, at the row's end (the user,
          // 2026-11-06), seen while the group is open or the row hovered (plusKey).
          end={
            w.id !== 0 &&
            !gone(w.root) && (
              <>
                {/* Who is in the group's voice; the way in is its menu. */}
                {!w.node && <VoiceMark guild={w.id} />}
                {makes(w) && plusOf(w, w.key, w.name, open)}
              </>
            )
          }
        />
        {!open && sections.get(w.key)!.shown.map((s) => row(s, base, !!w.machine || !!w.node))}
        {open && w.rows.flatMap((r) => (r.kind === "folder" && r.f.pinned ? [folderEl(r.f, w.key, base)] : []))}
        {open && folded(w, base, (s) => row(s, base, !!w.machine || !!w.node, undefined, laneOf(w.key), full && firstRoot ? dropMark({ kind: "s", id: firstRoot.id, lane: w.key }) : undefined, away))}
        {open && w.rows.flatMap((r) => (r.kind === "folder" && !r.f.pinned ? [folderEl(r.f, w.key, base)] : []))}
      </>
    );
  };
  const group = (w: WsNode, i: number, ws: WsNode[]) => {
    // A gap after what is open above; folded groups one under another stay close (the user,
    // 2026-11-08).
    const prev = ws[i - 1];
    const apart = prev ? shown(prev) : false;
    return (
      <div key={w.key} className={apart ? "mt-4" : "mt-1"} role="group">
        {/* A guest's channels given one by one: rows alone, no group's (tree.ts guestTree). */}
        {!full && w.id === 0 ? sections.get(w.key)!.shown.map((s) => row(s, 0)) : <GroupAway w={w}>{(away) => groupBody(w, away)}</GroupAway>}
      </div>
    );
  };


  // On a phone no head of its own: its keys stand by the sheet's tabs (app.tsx, pager.tsx).
  const head = !p.phone && (
    <div data-app-drag className="flex h-12 shrink-0 items-center gap-0.5 px-2">
      {/* The name at the left, the keys at the right (the user, 2026-11-06); no switch of machines
          (the user, 2026-11-10: a group at another is listed as a session is opened there). */}
      <div className="flex min-w-0 flex-1 items-center gap-2 pl-2">
        {p.onShut ? <SideKey label={t("nav.shut")} onClick={p.onShut} /> : <IrMark size={18} className="text-ink" />}
        {/* In the app, the name this Iridium goes by there, pressed to change (appkey.tsx). */}
        <AppName />
        {/* The link's dot and latency, by the name (the user, 2026-11-08). */}
        <LinkDot className="shrink-0" />
      </div>
      <HeadKeys {...p} />
    </div>
  );

  const favRow = (x: (typeof favRows)[number]) =>
    "s" in x && x.s ? (
      <SessionRow
        key={x.k}
        s={x.s}
        depth={0}
        flip={x.k}
        selected={p.selected === x.s.id}
        onSelect={p.onSelect}
        chatCode={p.chatCode}
        kidsAt={!!p.tree.kids.get(x.s.id)?.length || !!p.tree.runs.get(x.s.id)?.length}
        asked={asked.has(x.s.id)}
        lane={FAV}
        anyLane
        place={placeFav}
      />
    ) : "r" in x && x.r ? (
      <CrossRow key={x.k} row={x.r} srv={x.x} lane={`fav:${x.x.url}`} place={placeCross(x.x)} />
    ) : null;
  // 收藏's part: over the list, or (unpinned, otae-c #882) the list's first, scrolling with it.
  const favPart = (favs.length > 0 || otherFavs) && (
      <div ref={favBlock} data-held={(favPinned && favFits) || undefined} className={cn("-mx-2 flex flex-col px-2", favPinned && favFits && "sticky top-0 z-[5] bg-[var(--row-bg,var(--paper))]")}>
        <div className="shrink-0 pt-1">
          <FavHead open={favOpen} prepare={nextFav} onToggle={() => p.toggle(FAV)} first={favs[0]?.id ?? ""} pinned={favPinned} onPin={pinFavs} />
        </div>
        <div role="group" aria-label={t("nav.favorites")} className="pb-1.5">
          {shownFavs.map(favRow)}
          {favOpen && (favFold.rest > 0 || favFold.less) && (
            <Row
              key={`more:${FAV}`}
              depth={0}
              flip={`more:${FAV}`}
              expanded={!favFold.rest}
              prepare={nextFav}
              onClick={() => (favFold.rest ? p.showMore(FAV) : p.foldBack([FAV]))}
              icon={<Ellipsis size={15} className="text-ink-3" />}
              label={<span className="text-ink-3">{favFold.rest ? t("nav.more", { n: favFold.rest }) : t("nav.less")}</span>}
              end={
                favFold.rest > 0 && favMore > 0 ? (
                  <button type="button" onClick={(e) => (e.stopPropagation(), p.foldBack([FAV]))} onKeyDown={(e) => e.stopPropagation()} className="g-press -mr-1 cursor-pointer rounded-md px-1.5 py-0.5 text-xs text-ink-3 hover:text-ink">
                    {t("nav.less")}
                  </button>
                ) : undefined
              }
            />
          )}
        </div>
        <div aria-hidden className="mx-2 mb-1 h-px shrink-0 bg-edge opacity-70" />
      </div>
  );

  const searchShown = useGoing(p.searching) || p.searching;
  const aside = (
    <aside className={cn("relative flex h-full flex-col select-none [-webkit-touch-callout:none]", p.phone ? "w-full" : "shrink-0 bg-rail [--row-bg:var(--rail)]")} style={p.phone ? undefined : { width }}>
      {!p.phone && <Divider width={width} setWidth={setWidth} />}
      {head}
      {/* While searching, the jump box in the tree's place; the tree stays mounted, hidden, and
          comes back scrolled as it was. Put away, the box fades out over the tree come back, where
          it stood (its words and hits as they were), and comes back from where its fading is if
          opened again meanwhile (SearchBox). */}
      {searchShown && <SearchBox open={p.searching}>{p.search}</SearchBox>}
      {/* The one scroller of the list, its movers moves.ts's alone (otae-c #892): no scroll
          anchoring, which moved the rows as 收藏 over them folded with the list scrolled, and
          they jumped and slid back (#873). My favorites, the list's first part (favorites.ts):
          there while it holds any; pinned, held at its top as the rest scrolls under it (while
          it leaves FAV_ROOM under it; never scrolling in itself), else scrolling with it (otae-c
          #815, #882); a faint line under it, the groups another part, as Arc's (#864); five rows
          shown, the rest folded as a folder's are (#879, #886). A session dragged from anywhere
          onto its row goes first in it, onto one of its rows beside that one. In the desktop app
          the other Iridiums' after this one's, in the rail's order, no head of each: their rows
          carry its face (#821). */}
      <div ref={list} {...listDrop()} data-keep-scroll="sidebar" onScroll={(e) => void (scrolled.current = e.currentTarget.scrollTop)} hidden={p.searching} className="relative min-h-0 flex-1 no-bar overflow-y-auto px-2 pb-3 [overflow-anchor:none]" role="tree" aria-label={t("nav.sessions")}>
        <DropLine list={list} />
        {favPart}
        {p.tree.top.map(group)}
        {p.tree.archived.length > 0 && (
          <div className={lastOpen ? "mt-4" : "mt-1"} role="group">
            <Row depth={0} flip="archive" head expanded={p.expanded("archive")} onClick={() => p.toggle("archive")} icon={<TrashLid open={p.expanded("archive")} />} label={<span className="text-ink-2">{t("nav.archive")}</span>} end={<Count n={p.tree.archived.length} faint />} />
            {archOpen && p.tree.archived.slice(0, archShown).map((s) => row(s, 0))}
            {archOpen && p.tree.archived.length > archShown && (
              <Row
                key="more:archive"
                depth={0}
                flip="more:archive"
                onClick={() => setArchShown((n) => n + ARCHIVE_STEP)}
                icon={<Ellipsis size={15} className="text-ink-3" />}
                label={<span className="text-ink-3">{t("nav.more", { n: p.tree.archived.length - archShown })}</span>}
              />
            )}
          </div>
        )}
        {!p.tree.top.length && !favs.length && !otherFavs && <Empty />}
      </div>
      {!p.noFoot && <Foot me={p.me} />}
    </aside>
  );
  if (p.phone) return aside;
  // Shut or opened at once, no slide (kumo, 2026-11-26: two [Ir] Iridium side by side as it slid,
  // the rows cut in half); the box kept, the list in it keeping its own width.
  return (
    <div
      data-ir-side=""
      inert={p.shut || undefined}
      className={cn("relative h-full shrink-0", p.shut && "overflow-hidden")}
      style={{ width: p.shut ? 0 : width }}
    >
      {aside}
    </div>
  );
}

/** [Ir], pressed to shut the sidebar (its head) or open it again (the main pane's top bar). */
export function SideKey({ label, onClick, className }: { label: string; onClick?: () => void; className?: string }) {
  return (
    <Tip label={label} side="bottom">
      <button type="button" aria-label={label} onClick={onClick} className={cn("g-press -m-2 grid shrink-0 place-items-center rounded-md p-2 hover:g-picked", className)}>
        <IrMark size={18} className="text-ink" />
      </button>
    </Tip>
  );
}

/** on, and for a fade after it is off: what goes stays as long as it fades. */
function useGoing(on: boolean): boolean {
  const [was, setWas] = useState(on);
  const [going, setGoing] = useState(false);
  // Told in the draw it changes in (not an effect after): what goes is never taken out a frame.
  if (was !== on) (setWas(on), setGoing(!on));
  useEffect(() => {
    if (!going) return;
    const t = setTimeout(() => setGoing(false), motion.fade());
    return () => clearTimeout(t);
  }, [going]);
  return going && !on;
}

/** The jump box where the tree is; put away (open false), over the tree, at the place it stood,
 *  on the list's ground, fading out (opacity alone, of a box the list's size), not to be pressed
 *  nor typed in. */
function SearchBox({ open, children }: { open: boolean; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const top = useRef(0);
  useLayoutEffect(() => void (open && box.current && (top.current = box.current.offsetTop)));
  return (
    <div
      ref={box}
      inert={!open || undefined}
      className={cn("flex min-h-0 flex-col transition-opacity duration-(--fade) ease-(--ease-out)", open ? "flex-1" : "pointer-events-none absolute inset-x-0 bottom-0 z-10 opacity-0")}
      style={open ? undefined : { top: top.current, background: "var(--row-bg, var(--paper))" }}
    >
      {children}
    </div>
  );
}

/** The search (jump.tsx; ⌘K / Ctrl+K) and the file browser, at the right of the list's head; on
 *  a phone, of the sheet's (app.tsx), the settings and the usage at its left. */
export function HeadKeys(p: Pick<Props, "filesKey" | "searching" | "onSearch" | "panelsCode" | "selected" | "onSelect" | "onConfirm" | "chatCode">) {
  return (
    <span className="flex shrink-0 items-center gap-0.5">
      <InboxKey selected={p.selected} onSelect={p.onSelect} onConfirm={p.onConfirm} chatCode={p.chatCode} />
      {/* data-search-key: a press on it is not one outside the search, which would close it first. */}
      <IconKey label={`${t("nav.search")} ${t("nav.searchKey")}`} aria-label={t("nav.search")} aria-pressed={p.searching} data-search-key="" onPointerEnter={p.panelsCode} onClick={p.onSearch} className={cn("text-ink-3", p.searching && "g-picked text-ink")}>
        <Search size={17} />
      </IconKey>
      {p.filesKey}
    </span>
  );
}

/** The confirmations of no row listed here (Sidebar works them out), 待办's first: its key is on a
 *  phone's sheet too, not in the sidebar. */
let looseNow: Need[] = [];
const looseSubs = new Set<() => void>();
const looseSub = (f: () => void) => (looseSubs.add(f), () => void looseSubs.delete(f));
const useLoose = () => useSyncExternalStore(looseSub, () => looseNow, () => looseNow);
function setLoose(l: Need[]) {
  if (l.length === looseNow.length && l.every((c, i) => c === looseNow[i])) return;
  looseNow = l;
  looseSubs.forEach((f) => f());
}

/** 待办 (otae-c #729, #815): requests counted in amber, otherwise unread completions in grey,
 *  here and at the app's other Iridiums. Pressed, a popover of its
 *  parts: 需要你 (the confirmations of no row first), 已完成 (unread, last said by me), 运行中;
 *  this Iridium's rows as its server works them out (the carried "side", the one the app reads of
 *  the others), the others' after theirs. All of it comes with the page: whole as it opens. */
export function InboxKey(p: Pick<Props, "selected" | "onSelect" | "onConfirm" | "chatCode">) {
  useLang();
  const [open, setOpen] = useState(false);
  // The tray's 待办 pressed (side.ts onInboxAsked).
  useEffect(() => onInboxAsked(() => takeInbox() && setOpen(true)), []);
  const own = useCarried<Side>("side");
  const sides = useSides();
  const loose = useLoose();
  const everyone = useList();
  const byId = new Map((everyone ?? []).map((s) => [s.id, s] as const));
  const here = (rows?: SideRow[] | null) => (rows ?? []).flatMap((r) => byId.get(r.id) ?? []);
  const needs = here(own?.needs);
  // In 需要你 for an @ alone (otae-c #1042): its lamp its own, not lit amber.
  const askedNow = new Set((own?.needs ?? []).flatMap((r) => (r.asked ? [r.id] : [])));
  const done = here(own?.done);
  const going = here(own?.running);
  const xNeeds = crossOf(sides, "needs");
  const xDone = crossOf(sides, "done");
  const xGoing = crossOf(sides, "running");
  const xAsks = others(sides).filter((x) => (x.side?.asks ?? 0) > 0);
  // Its asks of no row as the server counts them (as the others'), the page's own till it has.
  const n = (own ? own.asks ?? 0 : loose.length) + needs.length + xNeeds.length + xAsks.reduce((m, x) => m + (x.side?.asks ?? 0), 0);
  const doneN = done.length + xDone.filter(({ row }) => row.unread !== 0).length;
  const unreadDone = done.filter((s) => unreadOf(s.id) > 0);
  const close = () => setOpen(false);
  const pick = p.onSelect;
  const inbox = t("nav.inbox");
  const label = n ? `${inbox}, ${badge(n)}` : doneN ? `${inbox}, ${t("inbox.done")} ${badge(doneN)}` : inbox;
  // Lit as the server has its row (its subagents', its launched ones' work): SideRow.lamp.
  const lit = new Set((own?.running ?? []).flatMap((r) => (r.lamp === "running" ? [r.id] : [])));
  const row = (s: Session, asked = false) => <SessionRow key={`in:${s.id}`} s={s} depth={0} flip={`in:${s.id}`} selected={p.selected === s.id} onSelect={pick} chatCode={p.chatCode} asked={asked} kidsAt={lit.has(s.id)} />;
  const cross = (c: CrossRowOf) => <CrossRow key={`in:${c.srv.url}#${c.row.id}`} row={c.row} srv={c.srv} view="inbox" done={close} />;
  const readAll = () => void Promise.all(unreadDone.map((s) => markRead(s.id))).catch((e: unknown) => toast(t("err.action"), { error: true, description: errText(e) }));
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Tip label={label}>
        <Popover.Trigger render={<button type="button" aria-label={label} className="g-press relative grid size-8 shrink-0 place-items-center rounded-md text-ink-3 hover:g-picked hover:text-ink data-popup-open:g-picked data-popup-open:text-ink pointer-coarse:size-10" />}>
          <Inbox size={17} aria-hidden="true" />
          {(n > 0 || doneN > 0) && (
            <span className={cn("g-pop absolute top-0.5 right-0 grid h-4 min-w-4 place-items-center rounded-full px-1 text-[length:calc(10px*var(--s))] leading-none font-semibold tabular-nums", n ? "bg-need" : "bg-ink-2 text-on-ink")} style={{ color: n ? "rgb(255 255 255 / 0.92)" : undefined, boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}>
              {badge(n || doneN)}
            </span>
          )}
        </Popover.Trigger>
      </Tip>
      <PopSurface align="end" className="no-bar flex max-h-[min(calc(560px*var(--s)),var(--available-height))] w-[min(calc(340px*var(--s)),calc(100vw-16px))] flex-col overflow-y-auto px-1.5 pb-1.5">
        {/* A row pressed, whatever it opens (a chat, a session's record, a confirmation): put away. */}
        <div role="tree" aria-label={t("nav.inbox")} className="flex flex-col" onClickCapture={(e) => (e.target as Element).closest("[data-flip]") && close()}>
        {loose.length + needs.length + xNeeds.length + xAsks.length > 0 && <InboxPart tone="bg-need" label={t("inbox.needs")} />}
        {loose.map((c) => (
          <Row
            key={`in:c:${c.id}`}
            depth={0}
            face
            flip={`in:c:${c.id}`}
            onClick={() => (close(), p.onConfirm(c))}
            icon={
              <span className="grid size-9 place-items-center rounded-full bg-[color-mix(in_oklch,var(--need)_14%,transparent)] text-need">
                <ConfirmIcon c={c} size={17} />
              </span>
            }
            label={<span className="truncate">{confirmTitle(c)}</span>}
            sub={confirmName(c) || undefined}
            end={<Lamp status="waiting" />}
            aria={`${confirmTitle(c)} ${confirmName(c) ?? ""}, ${t("status.needs")}`}
          />
        ))}
        {needs.map((s) => row(s, askedNow.has(s.id)))}
        {xNeeds.map(cross)}
        {xAsks.map((x) => (
          <ServerHead key={`in:asks:${x.url}`} srv={x} note={t("side.asks", { n: x.side?.asks ?? 0 })} />
        ))}
        {done.length + xDone.length > 0 && (
          <InboxPart
            tone="bg-ink-4"
            label={t("inbox.done")}
            end={
              unreadDone.length > 0 && (
                <Tip label={t("inbox.read")}>
                  <button type="button" aria-label={t("inbox.read")} onClick={readAll} className="g-press -my-1 grid size-6 place-items-center rounded-md text-ink-3 hover:text-ink">
                    <CheckCheck size={15} />
                  </button>
                </Tip>
              )
            }
          />
        )}
        {done.map((s) => row(s))}
        {xDone.map(cross)}
        {going.length + xGoing.length > 0 && <InboxPart tone="bg-run" label={t("inbox.running")} />}
        {going.map((s) => row(s))}
        {xGoing.map(cross)}
        {!n && !done.length && !going.length && !xDone.length && !xGoing.length && <p className="m-0 px-2 py-6 text-center text-sm text-ink-4">{t("inbox.empty")}</p>}
        </div>
      </PopSurface>
    </Popover.Root>
  );
}

/** A part of 待办: its dot, its name, a key at its right. */
function InboxPart({ tone, label, end }: { tone: string; label: string; end?: ReactNode }) {
  return (
    <div className="flex h-8 items-center gap-1.5 px-2 pt-2 text-xs text-ink-3">
      <span aria-hidden className={cn("size-1.5 shrink-0 rounded-full", tone)} />
      {label}
      {end && <span className="ml-auto flex">{end}</span>}
    </div>
  );
}

/** Me, the key to the 终端 panel (me.tsx MeKey), right on the sidebar's ground at its foot: no card
 *  around it (the user, 2026-11-06); 更新 beside it once a newer release is out. Not on a phone with a
 *  chat open: there the panel comes by a swipe up from the left quarter or the chat bar's ⋯ (app.tsx). */
function Foot(p: Pick<Props, "me">) {
  return (
    <div className="flex h-14 shrink-0 items-center justify-between gap-2 px-2 pointer-coarse:h-16">
      <div className="flex min-w-0 flex-1">{p.me}</div>
      {/* The voice this page is in, beside me; nothing while in none (the user, 2026-11-12). */}
      <VoiceDock />
      <UpdateKey />
    </div>
  );
}

/** 更新 by the me key (updatekey.tsx), loaded only once a newer release is found. */
const UpdateKeyPart = lazy(() => import("./updatekey").then((m) => ({ default: m.UpdateKey })));
function UpdateKey() {
  const u = useUpdate().data;
  const me = useMe().data;
  if (!u?.available || !manages(me)) return null;
  return (
    <Suspense>
      <UpdateKeyPart />
    </Suspense>
  );
}

function Count({ n, faint }: { n: number; faint?: boolean }) {
  return <span className={cn("text-xs tabular-nums", faint ? "text-ink-4" : "text-ink-3")}>{n}</span>;
}

/** The archive's mark: lucide's trash-2 with its lid a group of its own, lifting as the archive
 *  opens (the user, 2026-11-06). motion.css "lid". */
function TrashLid({ open }: { open: boolean }) {
  return (
    <svg width={15} height={15} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" data-open={open || undefined} className="shrink-0 overflow-visible text-ink-3" aria-hidden>
      <g className="g-lid">
        <path d="M3 6h18" />
        <path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
      </g>
      <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6" />
      <path d="M10 11v6" />
      <path d="M14 11v6" />
    </svg>
  );
}

/** Its column is every row's, a chevron in it or not, so the names line up. onClick: a key of its
 *  own (a launcher's, folding those hung under it), the row's press still the row's. */
function Chevron({ state, onClick }: { state?: "open" | "closed"; onClick?: () => void }) {
  const mark = state && <ChevronRight size={13} strokeWidth={2.25} className="transition-transform duration-(--dur-2) ease-(--ease-out)" style={{ transform: state === "open" ? "rotate(90deg)" : undefined }} />;
  if (onClick)
    return (
      <button type="button" tabIndex={-1} aria-label={state === "open" ? t("menu.fold") : t("menu.unfold")} onClick={(e) => (e.stopPropagation(), onClick())} className="grid w-4.5 shrink-0 place-items-center self-stretch rounded-sm text-ink-4 hover:text-ink-2">
        {mark}
      </button>
    );
  return (
    <span className="grid w-4.5 shrink-0 place-items-center text-ink-4" aria-hidden>
      {mark}
    </span>
  );
}

type RowProps = {
  depth: number;
  flip: string;
  chevron?: "open" | "closed";
  /** Open or not, for a row whose icon says it (a folder, the archive) and has no chevron. */
  expanded?: boolean;
  prepare?: () => void;
  icon?: ReactNode;
  label: ReactNode;
  end?: ReactNode;
  selected?: boolean;
  onClick?: () => void;
  aria?: string;
  extra?: Record<string, unknown>;
  faded?: boolean;
  /** A second line, under the label: the row is two lines high, its icon by the first. */
  sub?: ReactNode;
  /** A workspace's own row (the user, 2026-11-06): a larger name; no chevron nor its column (the user, 2026-11-08): its folder
   *  at the far left, the rows in it one step in under it, as a tree. */
  reveal?: boolean;
  /** A group's place without its larger name: the bin of 归档, under the groups' folders. */
  head?: boolean;
  /** The row dragged now (reorder.ts): faded while it is. */
  dim?: boolean;
  /** The chevron a key of its own (→ ← on the keyboard too). */
  onChevron?: () => void;
  /** A session's row (the user, 2026-11-13): its icon a face as tall as its two lines. */
  face?: boolean;
  /** Its id as one of a list to pick from (the search's, jump.tsx), not a row of the tree. */
  option?: string;
  /** No chevron's column: a list with no folders (管理's), its face as far in from the row's
   *  edge as its keys are from the other (kumo, 2026-12-02: the row stood out left of its title). */
  bare?: boolean;
};

export function Row({ depth, flip, chevron, expanded, prepare, icon, label, end, selected, onClick, aria, extra, faded, sub, reveal, head, dim, onChevron, face, option, bare }: RowProps) {
  const two = sub !== undefined;
  const top = reveal || head;
  const before = !expanded && prepare ? prefetch(prepare) : undefined;
  return (
    <div
      data-flip={flip}
      onPointerEnter={before?.onPointerEnter}
      onFocus={before?.onFocus}
      onPointerDownCapture={before?.onPointerDown}
      id={option}
      role={option ? "option" : "treeitem"}
      aria-selected={selected}
      aria-expanded={option ? undefined : chevron ? chevron === "open" : expanded}
      aria-label={aria}
      tabIndex={option ? -1 : 0}
      onClick={onClick}
      onKeyDown={(e) => {
        if (e.target !== e.currentTarget) return;
        if (e.key === "Enter" || e.key === " ") (e.preventDefault(), onClick?.());
        else if (onChevron && ((e.key === "ArrowRight" && chevron === "closed") || (e.key === "ArrowLeft" && chevron === "open"))) (e.preventDefault(), onChevron());
      }}
      className={cn(
        "group relative flex cursor-default rounded-md pr-2 transition-opacity duration-(--dur-2) select-none",
        // The row open: white paper lifted off the rail; under the pointer a faint wash of ink (kumo,
        // 2026-11-27, 设计's 方案一; styles.css --picked); its words as any row's (2026-11-26: no bold).
        selected ? "g-picked-row [--row-bg:var(--picked)]" : "hover:g-picked-row",
        face ? "items-center py-1.5 pointer-coarse:py-2" : two ? "items-start py-1.25 pointer-coarse:py-2" : "h-7.5 items-center pointer-coarse:h-10",
        faded && "opacity-60",
        dim && "opacity-40",
      )}
      // A group's folder under the Ir mark at the top, its name under "Iridium" (the user, 2026-11-08).
      style={{ paddingLeft: top || bare ? 8 : depth * STEP } as CSSProperties}
      {...extra}
    >
      {!top && !bare && <Chevron state={chevron} onClick={onChevron} />}
      {icon && <span className={cn("grid shrink-0 place-items-center", face ? "mr-2.5 size-9" : top ? "mr-2 w-4.5" : "mr-2 w-4", !face && two && "h-5 pointer-coarse:h-5.75")}>{icon}</span>}
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-center">
          <span
            className={cn(
              "min-w-0 flex-1",
              reveal ? "text-md" : "text-base pointer-coarse:text-md",
              two ? "flex items-baseline leading-5 pointer-coarse:leading-5.75" : "truncate",
              "text-ink",
            )}
          >
            {label}
          </span>
          {end && !bare && <span className="ml-2 flex shrink-0 items-center">{end}</span>}
        </span>
        {two && <span className="block truncate text-sm text-ink-3">{sub}</span>}
      </span>
      {/* 管理's rows: the keys in the middle of the row's height, at its right, not on its first
          line (kumo, 2026-12-02: pressed where they looked to be, the row was hit). */}
      {end && bare && <span className="-my-1 ml-2 flex shrink-0 items-center self-center">{end}</span>}
    </div>
  );
}

/** The line where a dragged row goes (reorder.ts): one for the list, gliding from row to row as
 *  the mouse moves, fading in where it first shows and out where it was dropped, while the rows
 *  glide to their new places (useMoves). */
function DropLine({ list }: { list: RefObject<HTMLDivElement | null> }) {
  const over = useOver();
  // on: the line's row is in this list (收藏 has one of its own over the list).
  const [at, setAt] = useState({ x: 0, y: 0, w: 0, glide: false, on: false });
  const was = useRef<Over | null>(null);
  useLayoutEffect(() => {
    const root = list.current;
    // Again as the list scrolls under a drag (its edges scroll it): a row held at its top (收藏)
    // stays where it is on the screen, the line with it.
    const place = (first: boolean) => {
    const el = over && root?.querySelector<HTMLElement>(`[data-place="${CSS.escape(over.line)}"]`);
    if (el && root) {
      const pad = parseFloat(getComputedStyle(el).paddingLeft) || 0;
      // Where it is in the list, through what it is in (收藏, held at the top, scrolling in itself).
      let x = 0;
      let y = 0;
      for (let n: HTMLElement | null = el; n && n !== root; n = n.offsetParent as HTMLElement | null) (x += n.offsetLeft, (y += n.offsetTop));
      for (let n = el.parentElement; n && n !== root; n = n.parentElement) y -= n.scrollTop;
      const line = { x: x + pad, y: y + (over.edge === "bottom" ? el.offsetHeight : 0) - 1, w: el.offsetWidth - pad, on: true };
      setAt((a) => ({ ...line, glide: first ? was.current !== null && a.on : false }));
    } else if (over) setAt((a) => (a.on ? { ...a, on: false } : a));
    };
    place(true);
    was.current = over;
    if (!over || !root) return;
    const scrolled = () => place(false);
    root.addEventListener("scroll", scrolled, { passive: true });
    return () => root.removeEventListener("scroll", scrolled);
  }, [over, list]);
  return (
    <div
      aria-hidden
      className={cn("pointer-events-none absolute top-0 left-0 z-10 h-0.5 rounded-full bg-ink-2 duration-(--dur-2) ease-(--ease-out) motion-reduce:transition-none", at.glide ? "transition-[transform,width,opacity]" : "transition-opacity")}
      style={{ transform: `translate(${at.x}px, ${at.y}px)`, width: at.w, opacity: over && at.on ? 1 : 0 }}
    />
  );
}

/** A group's row, at the top; its menu (right click, long-press): its sessions archived, as a
 *  folder's (the user, 2026-11-08: a group is a folder now), rename, its path copied, open or
 *  folded. No 显示方式 and no 按子文件夹拆开 (kumo, 2026-12-01): groups are one level, the
 *  folders in one drawn in it. 未归类 itself (id 0): its sessions archived. */
function WsRow({ flip, id, name, root, sessions, hung, machine, remote, node, away, scratch, folderGone, makes, open, prepare, onToggle, foldBack, newSub, end, wkey, place }: { flip: string; id: number; name: string; root: string; sessions: Session[]; hung: Session[]; machine?: Machine; remote?: boolean; node?: NodeInfo; away?: boolean; scratch?: boolean; folderGone?: boolean; makes: boolean; open: boolean; prepare: () => void; onToggle: () => void; foldBack?: () => void; newSub?: () => void; end: ReactNode; wkey: string; place: (key: string, target: string, edge: Edge) => void }) {
  // Dragged among all the groups' rows.
  const lane = "";
  const machines = useMachines();
  // This server's computer, for its card (its system).
  const host = useMachines(true).find((m) => !m.id);
  const me = useMe().data;
  // A guest: no change to the group or its sessions (docs/api.md "身份").
  const full = manages(me);
  // A node's group (docs/node.md "目标"): its own there, nothing changed here.
  const real = id !== 0 && full && !node;
  // Where it is not connected: its node, or its computer (away).
  const off = node ? !node.online : !!away;
  const [at, setAt] = useMenuAt();
  const [renaming, setRenaming] = useState(false);
  // Just made from this page (guilds.ts makeGroup): in sight, then named in place, its folder's
  // name given and selected (kumo + Mio, 2026-12-08); Enter keeps what is typed, Esc the name.
  const fresh = useFresh();
  useEffect(() => {
    if (fresh !== id || !real) return;
    freshTaken();
    document.querySelector(`[data-flip="${CSS.escape(flip)}"]`)?.scrollIntoView({ block: "nearest" });
    setRenaming(true);
  }, [fresh, id, real, flip]);
  // Held and moved: dragged among all groups' rows, as with a mouse (reorder.ts touchDrag). A
  // scratch folder's (临时) stays last, its name the page's: neither dragged nor renamed.
  const movable = id !== 0 && full && !renaming && !scratch;
  // Its menu opened only with something in it (a node's group may have nothing).
  const menu = useRef(false);
  const lp = useLongPress((p) => menu.current && setAt({ x: p.x, y: p.y }), { onHeldMove: movable ? (row, from, pid) => (setAt(null), touchDrag({ kind: "ws", id: wkey, lane }, row, from, pid)) : undefined });
  const anchor = usePointAnchor(at);
  const failed = (e: unknown) => toast(t("err.action"), { error: true, description: errText(e) });
  // The group's voice, its way in (kumo, 2026-11-16).
  const voice = useVoiceItem(id);
  // Its colour tag, as a folder's (its folder's mark): here only, a colour going on a folder of
  // this machine (kumo, 2026-11-26).
  const color = useFolderColors()[root];
  const tags: Tags | undefined = real && !remote ? { value: color, set: (c) => void api.markFolder(root, { color: c as Color }).catch(failed) } : undefined;
  const items = [
    ...(id > 0 && !node ? [voice] : []),
    // Those hung under its sessions go with them (the server's cascade): counted, not sent. The way
    // a group at another machine is no longer listed (the user, 2026-11-10).
    ...(full && !node && sessions.length
      ? [{ icon: <Archive size={15} />, label: t("menu.archiveHere", { n: sessions.length + hung.length }), sure: t("menu.archiveSure"), run: () => void patchSessions(sessions.map((s) => s.id), { archived: true }).then(() => toast(t("toast.archived")), failed) }]
      : []),
    // What was opened of its folded sessions, folded again (the user, 2026-11-22).
    ...(foldBack ? [{ icon: <ListCollapse size={15} />, label: t("menu.foldSessions"), run: foldBack }] : []),
    ...(newSub ? [{ icon: <FolderPlus size={15} />, label: t("new.subFolder"), run: newSub }] : []),
    ...(real
      ? [
          ...(scratch ? [] : [{ icon: <Pencil size={15} />, label: t("menu.rename"), run: () => setRenaming(true) }]),
          { icon: <Copy size={15} />, label: t("menu.copyPath"), run: () => void navigator.clipboard.writeText(shownPath(root, machines).real).then(() => toast(t("toast.copied")), failed) },
        ]
      : []),
  ];
  menu.current = items.length > 0 || !!tags;
  // Dragged among the groups' rows, by its key (tree.ts WsNode.key).
  const dim = useDragged("ws", wkey);
  const dragging = movable
    ? {
        draggable: fine(),
        onDragStart: (e: React.DragEvent) => {
          e.dataTransfer.setData("text/plain", name);
          // Dropped on a chat: the group named there (chat.tsx), so a copy too.
          if (id && !node && root) e.dataTransfer.setData(PLACE_DRAG, JSON.stringify({ path: root, name }));
          e.dataTransfer.effectAllowed = "copyMove";
          startDrag({ kind: "ws", id: wkey, lane }, e.currentTarget as HTMLElement);
        },
        onDragEnd: endDrag,
        ...dropTarget("ws", wkey, lane, (d, edge) => place(d.id, wkey, edge)),
      }
    : {};
  // Its "+" popover is a portal, but React events bubble through it: a press in it must not fold
  // the workspace (the user's, 2026-11-05: only you fold or unfold).
  return (
    <>
      <Row
        depth={0}
        flip={flip}
        // No chevron, on a phone either (the user, 2026-11-08): its sessions shown under it, or not.
        expanded={open}
        prepare={prepare}
        // Its folder at the far left, its name a size up.
        reveal
        // A group of this Iridium's (not 未归类, not a node's): its folder a key of its own, its
        // card popping out of it (groupcard.tsx; kumo, 2026-12-08).
        icon={
          id !== 0 && !node ? (
            <GroupKey g={{ id, name, root, m: machine, host, sessions, gone: folderGone, color, makes, browses: full }}>
              <WsMark open={open} remote={!!remote} m={machine} color={color} off={away} />
            </GroupKey>
          ) : (
            <NodeGroupMark node={node}>
              <WsMark open={open} remote={!!remote} m={machine} color={color} />
            </NodeGroupMark>
          )
        }
        // Its node or computer not connected: greyed, 已断开 after its name (NodeGroupState).
        faded={off}
        onClick={() => !renaming && onToggle()}
        label={
          renaming ? (
            <WsRename id={id} name={name} done={() => setRenaming(false)} />
          ) : (
            <span className="flex min-w-0 items-center">
              <span className={cn("truncate font-medium", jeb(name))}>{name}</span>
              <NodeGroupState node={node} off={away} />
              {/* Its folder gone (docs/channels.md "路径不存在"): kept, said after its name. */}
              {folderGone && <span className="ml-2 shrink-0 text-xs font-normal text-ink-4">{t("row.gone")}</span>}
              {/* At another machine: its Bot's face after the name, its link said at the head. */}
              {machine && (
                <Tip label={machine.name} side="bottom">
                  <span className="ml-2 inline-flex shrink-0">
                    <MachineFace m={machine} size={16} className={cn("transition-[opacity,filter] duration-(--dur-2)", away && "opacity-50 grayscale")} />
                  </span>
                </Tip>
              )}
            </span>
          )
        }
        end={end && !renaming && <span className="flex items-center" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>{end}</span>}
        dim={dim}
        extra={{ ...lp, onContextMenu: (e: React.MouseEvent) => !lp.onContextMenu(e) && own(e) && (e.preventDefault(), menu.current && setAt({ x: e.clientX, y: e.clientY })), onClickCapture: lp.onClickCapture, ...dragging }}
      />
      <Menu.Root open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
        <MenuPortal>
          <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
            {/* No 删除 (the user, 2026-11-08): a group is the folder its sessions are in; it goes
                once none is shown. */}
            <MenuItems items={items} tags={tags} />
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    </>
  );
}

/** A group's mark: a folder as a folder's in it is (the user, 2026-11-08: a group is only a folder),
 *  shut or open as the group is. */
/** A folder by its path, in 未归类: ~ for home; one at another machine (a person opened a session
 *  there) by its path there. */
function FolderLabel({ path }: { path: string }) {
  const sp = shownPath(path, useMachines());
  // At another machine: its path there; the group's mark says which.
  return <span className={jeb(path)}>{sp.m ? sp.label : tilde(path)}</span>;
}

function WsMark({ open, remote, m, color, off }: { open: boolean; remote: boolean; m?: Machine; color?: Color; off?: boolean }) {
  return <FolderMark open={open} remote={remote} m={m} color={color} off={off} className="text-ink-2" />;
}

/** A group at another computer, away while that computer is not connected (its group's offline, or
 *  the computer's own; machines.tsx useAway: at once as the page opens, else once it stays gone):
 *  greyed whole, as a node's group not connected; back as soon as it is. */
function GroupAway({ w, children }: { w: WsNode; children: (away: boolean) => ReactNode }) {
  const m = useMachine(w.machine);
  const away = useAway(w.machine, !!w.machine && (!!w.offline || (!!m && !m.online)));
  return <>{children(away)}</>;
}

/** My favorites' row (favorites.ts): open or folded; a session dropped on it goes first among
 *  them; its menu (right click, long-press) its colour tag, mine alone (kumo, 2026-11-26), the
 *  bookmark tinted as a folder is. */
function FavHead({ open, prepare, onToggle, first, pinned, onPin }: { open: boolean; prepare: () => void; onToggle: () => void; first: string; pinned: boolean; onPin: () => void }) {
  const color = useFavoritesColor();
  // Its name, mine alone (kumo, 2026-11-26): 改名 in its menu, in place; none given: 收藏.
  const name = useFavoritesName() ?? t("nav.favorites");
  const [renaming, setRenaming] = useState(false);
  const [at, setAt] = useMenuAt();
  const lp = useLongPress((p) => setAt({ x: p.x, y: p.y }));
  const anchor = usePointAnchor(at);
  return (
    <>
      <Row
        depth={0}
        flip="fav"
        head
        expanded={open}
        prepare={prepare}
        onClick={() => !renaming && onToggle()}
        icon={
          <span
            aria-hidden
            className={cn("grid transition-colors duration-(--dur-2)", color ? "[&_svg]:[fill:color-mix(in_oklch,currentColor_24%,transparent)]" : "text-ink-2")}
            style={color ? { color: colorVar(color) } : undefined}
          >
            <Bookmark size={15} />
          </span>
        }
        label={renaming ? <FavRename name={name} done={() => setRenaming(false)} /> : name}
        end={
          <Tip label={pinned ? t("nav.favUnpin") : t("nav.favPin")}>
            <button type="button" aria-label={pinned ? t("nav.favUnpin") : t("nav.favPin")} aria-pressed={pinned} onClick={(e) => (e.stopPropagation(), onPin())} className={cn(plusKey(pinned), "focus-visible:visible pointer-coarse:visible")}>
              <Pin size={15} className={cn(pinned && "[fill:currentColor]")} />
            </button>
          </Tip>
        }
        extra={{
          ...lp,
          onContextMenu: (e: React.MouseEvent) => !lp.onContextMenu(e) && own(e) && (e.preventDefault(), setAt({ x: e.clientX, y: e.clientY })),
          onClickCapture: lp.onClickCapture,
          ...dropTarget("ws", FAV, FAV_HEAD, () => {}, { kind: "s", lane: ANY, line: dropMark({ kind: "ws", id: FAV, lane: FAV_HEAD }), edge: "bottom", drop: (d) => void (!crossKey(d.id) && placeFavorite(d.id, first, "top")) }),
        }}
      />
      <Menu.Root open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
        <MenuPortal>
          <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
            <MenuItems
              items={[
                { icon: <Pencil size={15} />, label: t("menu.rename"), run: () => setRenaming(true) },
                { icon: pinned ? <PinOff size={15} /> : <Pin size={15} />, label: pinned ? t("nav.favUnpin") : t("nav.favPin"), run: onPin },
                // Asked again in place (docs/前端设计规范.md "确认在原处").
                { icon: <BookmarkX size={15} />, label: t("menu.unfavoriteAll"), sure: t("menu.unfavoriteAllSure"), run: clearFavorites },
              ]}
              tags={{ value: color, set: setFavoritesColor }}
            />
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    </>
  );
}

/** My favorites' new name, in place of its row's: Enter or leaving it names them ("" gives back
 *  收藏), Esc leaves it. */
function FavRename({ name, done }: { name: string; done: () => void }) {
  const over = useRef(false);
  const end = (value?: string) => {
    if (over.current) return;
    over.current = true;
    done();
    if (value !== undefined && value.trim() !== name) setFavoritesName(value.trim());
  };
  return (
    <input
      autoFocus
      aria-label={t("menu.rename")}
      defaultValue={name}
      maxLength={40}
      onFocus={(e) => e.currentTarget.select()}
      onClick={(e) => e.stopPropagation()}
      onPointerDown={(e) => e.stopPropagation()}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.nativeEvent.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") end(e.currentTarget.value);
        else if (e.key === "Escape") end();
      }}
      onBlur={(e) => end(e.currentTarget.value)}
      className="no-ring h-6 w-full min-w-0 rounded-sm g-field px-1.5 text-md font-medium"
    />
  );
}

/** A workspace's new name, in place of its row's: Enter or leaving it renames, Esc leaves it. */
function WsRename({ id, name, done }: { id: number; name: string; done: () => void }) {
  const over = useRef(false);
  const end = async (value?: string) => {
    if (over.current) return;
    over.current = true;
    const to = value?.trim();
    done();
    if (to && to !== name) await api.patchGuild(id, { name: to }).catch((e: unknown) => toast(t("err.rename"), { error: true, description: errText(e) }));
  };
  return (
    <input
      autoFocus
      aria-label={t("menu.rename")}
      defaultValue={name}
      maxLength={80}
      onFocus={(e) => e.currentTarget.select()}
      onClick={(e) => e.stopPropagation()}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.nativeEvent.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") void end(e.currentTarget.value);
        else if (e.key === "Escape") void end();
      }}
      onBlur={(e) => void end(e.currentTarget.value)}
      className="no-ring h-6 w-full min-w-0 rounded-sm g-field px-1.5 text-md font-medium"
    />
  );
}

/** A session's row: its logo and lamp, its name, unread or pinned at the end. The mouse resting on
 *  it 0.1 s, counted from its last move, or a press, fetches its chat ahead. */
/** The last thing said in a session as a row writes it (data.ts useSaidLine), as the list last
 *  drew it: read by the rows as they draw, so that a name changing elsewhere draws none of them. */
let saidNow: ReturnType<typeof useSaidLine> = () => undefined;

/** A session's face in the list (the user, 2026-11-13): its channel's picture, round, else (one of
 *  several agents) their own faces (FaceStack; the user, 2026-11-16: not their logos), else its
 *  agent's; what is unread of it a badge on its top right corner, red, or grey
 *  while it is quiet (unread.ts) and nothing unread names me, or archived (StarFreedomX,
 *  2026-11-27), 99+ past 99; wine: its agent compacting, the face dancing (g-wine). */
function RowFace({ s, group, one, unread, quiet, wine }: { s: Session; group?: StackMember[]; one?: StackMember; unread: number; quiet: boolean; wine?: boolean }) {
  const px = usePx("ui");
  const logo = group ? <FaceStack members={group} size={px(36)} /> : one ? <Face id={one.id} agent={one.agent} src={one.src} size={px(36)} logo={px(20)} low /> : <Logo agent={s.agent} size={px(20)} />;
  return (
    <span className={cn("face-c relative grid size-9 place-items-center rounded-face", !group && "g-disc", wine && "g-wine")}>
      <Face id={s.id} agent={one?.agent ?? s.agent} size={px(36)} none={logo} className="place-items-center" low channel={!!s.channel} />
      {unread > 0 && (
        <span
          className={cn("g-pop absolute -top-1 -right-1.5 grid h-4 min-w-4 place-items-center rounded-full px-1 text-[length:calc(10px*var(--s))] leading-none font-semibold tabular-nums", quiet ? "bg-ink-4" : "bg-err")}
          style={{ color: "rgb(255 255 255 / 0.92)", boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}
        >
          {badge(unread)}
        </span>
      )}
    </span>
  );
}

/** Another Iridium's face, as a machine's is after a row's name (MachineFace): its own, else its
 *  name's first letter. */
function ServerFace({ srv, size = 14, className }: { srv: { title: string; face?: string; local?: boolean }; size?: number; className?: string }) {
  return srv.face ? (
    <img src={srv.face} alt="" width={size} height={size} className={cn("shrink-0 rounded-full object-cover", className)} />
  ) : (
    <span className={cn("grid shrink-0 place-items-center rounded-full g-disc text-[length:calc(9px*var(--s))] leading-none font-semibold text-ink-2", className)} style={{ width: size, height: size }}>
      {srv.local ? "Ir" : [...srv.title][0]?.toUpperCase()}
    </span>
  );
}

/** Whether a dragged row's id is another Iridium's (CrossRow's "<url>#<id>"). */
const crossKey = (id: string) => id.includes("#");

/** A row of another Iridium (side.ts), as a session's row is drawn (SessionRow): its face
 *  (fetched by the app) or its agent's mark, its unread count on it, its Iridium's face at its
 *  foot (otae-c #821: no head over each Iridium's), its name, who said what last, its time or its
 *  lamp. Pressed, that Iridium is shown at it (in the view it was pressed in, inbox: 待办's); its
 *  menu: 打开, 在新窗口打开, 取消收藏 (a favorite's). Dragged among its Iridium's, it moves there
 *  (lane: theirs). */
function CrossRow({ row, srv, lane, place, view, done }: { row: SideRow; srv: SideServer; lane?: string; place?: (dragged: string, target: string, edge: Edge) => void; view?: "inbox"; done?: () => void }) {
  useLang();
  const now = useMinute();
  const [menuAt, setMenuAt] = useMenuAt();
  const anchor = usePointAnchor(menuAt);
  const k = `${srv.url}#${row.id}`;
  const busy = BUSY.has(row.lamp);
  const unread = row.unread ?? 0;
  const fresh = unread > 0 && (!row.quiet || !!row.at) && row.lamp === "idle";
  const when = row.updatedAt > 0 && <span className={cn("text-xs whitespace-nowrap tabular-nums", fresh ? "font-medium text-ink" : "text-ink-4")}>{ago(row.updatedAt, now, true)}</span>;
  const dim = useDragged("s", k);
  const open = () => (void crossOpen(srv.url, row.id, view), done?.());
  // Its chat fetched ahead in its Iridium's page, as this one's rows are (side.ts crossAhead): the
  // switch there then shows it whole at once (otae-c #558: pressed, it came in steps).
  const rest = useRef<number | undefined>(undefined);
  useEffect(() => () => clearTimeout(rest.current), []);
  const hover = {
    onPointerMove: (e: React.PointerEvent) => {
      if (e.pointerType !== "mouse") return;
      clearTimeout(rest.current);
      rest.current = window.setTimeout(() => crossAhead(srv.url, row.id), 100);
    },
    onPointerLeave: () => (clearTimeout(rest.current), crossBehind(srv.url)),
    onPointerDown: () => (clearTimeout(rest.current), crossAhead(srv.url, row.id, true)),
  };
  const items: MenuItem[] = [
    { icon: <ChevronRight size={15} />, label: t("menu.openHere"), run: open },
    { icon: <Copy size={15} />, label: t("menu.openWindow"), run: () => void crossAway(srv.url, row.id) },
    ...(view ? [] : [{ icon: <BookmarkMinus size={15} />, label: t("menu.unfavorite"), run: () => void crossDrop(srv.url, row.id) }]),
  ];
  const last = row.last ? (row.last.role === "user" ? row.last.text : `${row.last.nick || agentName(row.agent as Agent)}: ${row.last.text}`) : "";
  const face = row.face ? (
    <img src={row.face} alt="" draggable={false} className="size-9 rounded-face object-cover" />
  ) : row.faces?.length ? (
    <span className="relative block size-9 shrink-0">
      {row.faces.slice(0, 2).map((f, i) => (
        <span key={i} className={cn("absolute grid size-6 place-items-center overflow-hidden rounded-face bg-fill", i ? "right-0 bottom-0" : "top-0 left-0")} style={{ boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}>
          {f ? <img src={f} alt="" draggable={false} className="size-6 object-cover" /> : <Logo agent={(row.agents?.[i] ?? row.agent) as Agent} size={15} />}
        </span>
      ))}
    </span>
  ) : (
    <Logo agent={row.agent as Agent} size={20} />
  );
  return (
    <>
      <Row
        depth={0}
        flip={`${view ? "in" : "fav"}:${k}`}
        selected={false}
        onClick={open}
        aria={`${row.title || t("session.new")}, ${srv.title}${unread ? `, ${t("status.unreadCount", { n: badge(unread) })}` : ""}`}
        icon={
          <span className={cn("face-c relative grid size-9 place-items-center rounded-face", !row.faces?.length && "g-disc")}>
            {face}
            {unread > 0 && (
              <span
                className={cn("g-pop absolute -top-1 -right-1.5 grid h-4 min-w-4 place-items-center rounded-full px-1 text-[length:calc(10px*var(--s))] leading-none font-semibold tabular-nums", row.quiet && !row.at ? "bg-ink-4" : "bg-err")}
                style={{ color: "rgb(255 255 255 / 0.92)", boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}
              >
                {badge(unread)}
              </span>
            )}
            <span className="absolute -right-1 -bottom-1 grid rounded-full" style={{ boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}>
              <ServerFace srv={srv} size={14} />
            </span>
          </span>
        }
        label={<Marked color={row.color}>{row.untitled ? <span className="text-ink-3">{t("session.new")}</span> : <span className={jeb(row.title)}>{row.title}</span>}</Marked>}
        end={busy || row.lamp !== "idle" ? <Lamp status={row.lamp} /> : when || undefined}
        sub={
          <>
            {row.at && <span className="text-err">{t(row.at === "all" ? "row.atAll" : "row.atMe")} </span>}
            {last}
          </>
        }
        face
        dim={dim}
        extra={{
          ...hover,
          onContextMenu: (e: React.MouseEvent) => {
            if (!own(e)) return;
            e.preventDefault();
            setMenuAt({ x: e.clientX, y: e.clientY });
          },
          ...(lane && place
            ? {
                draggable: fine(),
                onDragStart: (e: React.DragEvent) => {
                  e.dataTransfer.setData("text/plain", row.title);
                  e.dataTransfer.effectAllowed = "move";
                  startDrag({ kind: "s", id: k, lane }, e.currentTarget as HTMLElement);
                },
                onDragEnd: endDrag,
                ...dropTarget("s", k, lane, (d: Dragged, edge) => place(d.id, k, edge)),
              }
            : {}),
        }}
      />
      <Menu.Root open={menuAt !== null} onOpenChange={(o) => !o && setMenuAt(null)}>
        <MenuPortal>
          <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
            <MenuItems items={items} />
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    </>
  );
}

/** Another Iridium's head over its rows in 收藏 (and its asks of no row in 收件箱): its face and
 *  name; not logged in to, or its stream down, said at its right, faded. Pressed, it is shown. */
function ServerHead({ srv, note, count }: { srv: SideServer; note?: string; count?: number }) {
  const off = srv.out || !srv.up;
  return (
    <Row
      depth={0}
      head
      flip={`srv:${srv.url}`}
      onClick={() => void crossShow(srv.url)}
      icon={<ServerFace srv={srv} size={16} />}
      label={<span className={cn("text-sm", off ? "text-ink-4" : "text-ink-2")}>{srv.title}</span>}
      end={note ? <span className="text-xs text-ink-4">{note}</span> : count ? <Count n={count} /> : srv.out ? <span className="text-xs text-ink-4">{t("side.out")}</span> : !srv.up ? <span className="text-xs text-ink-4">{t("side.down")}</span> : undefined}
    />
  );
}

/** Drawn again only as its props change, not with every draw of the list: a page of the phone's
 *  sheet turned drew every row, its menu and its tip, again (the user, 2026-11-08). */
/** said: a message of it the search found (jump.tsx), under its name and at its time in place
 *  of the last said. */
export const SessionRow = memo(function SessionRow({ s, where, depth, flip, selected, onSelect, chatCode, kidsAt, asked, machineShown, lane, anyLane, place, pinLine, pinFolder, option, said, groupOff }: { s: Session; where?: string; depth: number; flip: string; selected: boolean; onSelect: (id: string) => void; chatCode: () => void; kidsAt?: boolean; asked?: boolean; machineShown?: boolean; lane?: string; anyLane?: boolean; place?: (id: string, target: Session, edge: Edge, lane: string) => void; pinLine?: string; pinFolder?: (path: string, lane: string) => void; option?: string; said?: { line: ReactNode; at: number }; groupOff?: boolean }) {
  useLang();
  const machines = useMachines();
  const unread = useUnread(s.id);
  const quiet = useQuiet(s.id);
  // A message I have not read names me (docs/channels.md "有人 @ 我").
  const at = useAt(s.id);
  const now = useMinute();
  const title = titleOf(s);
  // A confirmation its agent asked for waits on you too, while it is not at work.
  // A channel's agents (one or several): its lamp is theirs, lit while any of them works. A node's
  // channel (noderows.ts): its agents are sessions there, none here: their lamps and faces as its
  // row carries them (ChannelAgent), as one another Iridium runs in a channel here.
  const far = isFar(s.id);
  const ags = s.agents;
  const multi = isMulti(s) ? ags! : undefined;
  // Those of the list alone: the row is drawn again as one of them changes, not as any row does.
  const agIds = useMemo(() => (far ? undefined : ags?.map((a) => a.session)), [ags, far]);
  const allMembers = useListed(agIds);
  const members = multi ? allMembers : undefined;
  const faceOf = (a: ChannelAgent, i: number): StackMember => ({ id: a.session, agent: allMembers?.[i]?.agent ?? a.agent ?? s.agent, ...(far || a.avatar ? { src: a.avatar ?? "" } : {}) });
  const one = s.channel && ags?.length === 1 ? faceOf(ags[0], 0) : undefined;
  // A channel's agents at work, or a session's subagents (no rows of their own, kumo 2026-11-15):
  // its lamp says so: each agent only where its turn is for, as the row carries it
  // (ChannelAgent.status), this Iridium's and another's alike.
  const base = channelLamp(lampOf(s), [...(ags ?? []).flatMap((a) => (a.status ? [a.status] : [])), ...(kidsAt ? (["running"] as const) : [])]);
  const status = asked && !BUSY.has(base) ? "waiting" : base;
  const told = status !== base ? statusText("waiting") : base !== lampOf(s) ? statusText(base) : sessionStatusText(s);
  // How long ago it was last active (its turn ended, it was last written to), but in a turn. Unread,
  // it is in ink: no grey dot for it (the user, 2026-11-06).
  const fresh = unread > 0 && (!quiet || !!at) && status === "idle";
  // At work, its lamp stands in the time's place: the two cross-fade there (g-swap), the time still
  // drawn under it so the row keeps its width (the user, 2026-11-08).
  const busy = BUSY.has(status);
  const lastBusy = useRef<typeof status | null>(null);
  if (busy) lastBusy.current = status;
  const whenAt = said?.at ?? s.updatedAt;
  const when = whenAt > 0 && !s.archived && (
    <span aria-hidden={busy || undefined} className={cn("text-xs whitespace-nowrap tabular-nums transition-colors duration-(--dur-2)", fresh && !said ? "font-medium text-ink" : "text-ink-4")}>
      {ago(whenAt, now, true)}
    </span>
  );
  // Under its name, who last spoke and what (the user, 2026-11-13): you, a person by name, its
  // agent by its nick, else its kind; nothing said yet, its agents.
  const nicks = multi?.map((a) => a.nick).filter(Boolean).join(" · ");
  // A channel's: the agent that spoke there, by its nick (s.last.nick).
  const speaker = s.last?.nick || agentName(one?.agent ?? s.agent);
  const line = s.last ? (s.last.role === "user" ? saidNow(s.last, s) : `${speaker}: ${s.last.text}`) : nicks || (one ? agentName(one.agent) : s.channel ? "" : agentName(s.agent));
  const [menuAt, setMenuAt] = useMenuAt();
  // Its menu made as it is first opened (ui.tsx useEver), not shut with every row of the list.
  const menuEver = useEver(menuAt !== null);
  const [renaming, setRenaming] = useState(false);
  const rest = useRef<number | undefined>(undefined);
  // Held and moved: dragged among those beside it, as with a mouse (reorder.ts touchDrag); one out
  // of its place (a search's, another Iridium's channel) only to a chat, to be named there.
  const lp = useLongPress((p) => setMenuAt({ x: p.x, y: p.y }), { onHeldMove: !renaming ? (row, from, pid) => (setMenuAt(null), touchDrag({ kind: "s", id: s.id, lane: lane && place && !far ? lane : AWAY }, row, from, pid)) : undefined });
  // A session is no chat (kumo, 2026-12-06): pressed, its record in the window over the page
  // (上下文, recordopen.ts), fetched ahead as a channel's chat is.
  const record = !s.channel && !s.subagent;
  const hover = {
    onPointerMove: (e: React.PointerEvent) => {
      lp.onPointerMove(e);
      if (e.pointerType !== "mouse") return;
      clearTimeout(rest.current);
      rest.current = window.setTimeout(() => (record ? void recordAhead(s.id) : (chatCode(), ahead(s.id))), 100);
    },
    onPointerLeave: () => (clearTimeout(rest.current), behind()),
    onPointerDown: (e: React.PointerEvent) => {
      lp.onPointerDown(e);
      if (record) return void recordAhead(s.id);
      chatCode();
      // A finger may be scrolling the list: only the chat's code, not this row's messages.
      if (e.pointerType === "mouse") ahead(s.id, true);
    },
    onContextMenu: (e: React.MouseEvent) => {
      if (lp.onContextMenu(e) || !own(e)) return;
      e.preventDefault();
      setMenuAt({ x: e.clientX, y: e.clientY });
    },
  };
  // Dragged to a chat, it is named in that chat's composer (chat.tsx): with a mouse, as a finger's
  // long press is the menu. Nothing changes as it is dragged (the user, 2026-11-06), but the line
  // where it goes among those beside it (reorder.ts).
  const dim = useDragged("s", s.id);
  // A node's channel: moved among its group's as one here, its place told its node (channel.update,
  // the node's to allow: docs/link.md "对方 agent 的操作").
  const farNode = useNode(far ? s : undefined);
  const drag = !renaming
    ? {
        draggable: fine(),
        onDragStart: (e: React.DragEvent) => {
          e.dataTransfer.setData(SESSION_DRAG, s.id);
          e.dataTransfer.setData("text/plain", s.id);
          e.dataTransfer.effectAllowed = "all";
          if (lane) startDrag({ kind: "s", id: s.id, lane }, e.currentTarget as HTMLElement);
        },
        onDragEnd: endDrag,
        ...(lane && place
          ? dropTarget("s", s.id, lane, (d: Dragged, edge) => place(d.id, s, edge, lane), pinLine && pinFolder ? { kind: "f", lane, line: pinLine, drop: (d) => pinFolder(d.id, lane) } : undefined, anyLane)
          : {}),
      }
    : {};
  // An archived one (no shown marker): one press brings it back.
  const restore = (e: React.MouseEvent) => {
    e.stopPropagation();
    void patchSessions(s.id, { archived: false }).then(
      () => toast(t("toast.restored")),
      (err) => toast(t("err.action"), { error: true, description: errText(err) }),
    );
  };
  const full = useManages();
  const mark = s.archived && full && !s.gone ? (
    <IconKey label={t("menu.unarchive")} onClick={restore} className="-mr-1 size-6 text-ink-3 pointer-coarse:size-8">
      <ArchiveRestore size={14} />
    </IconKey>
  ) : s.pinned ? (
    <Pin size={12} className="text-ink-4" aria-label={t("menu.pinned")} />
  ) : undefined;
  const lamp = status !== "idle";
  const slot = (when || lastBusy.current) && (
    <span className="g-swap items-center" data-on={busy ? "" : undefined}>
      {when || <span />}
      <span className="grid justify-self-end">{lastBusy.current && <Lamp status={lastBusy.current} />}</span>
    </span>
  );
  // At another machine, out of its group (in 归档, in 未归类): a cloud on
  // its logo, as a folder there has, its machine's face after its name (the user, 2026-11-10); in
  // its group, the group's row says both. Not connected now, a grey ring for its lamp.
  // A node's channel: its computer is one there, none here.
  const machine = useMachine(far ? undefined : s.computer);
  const remote = !far && !!s.computer && !s.subagent && !machineShown;
  // Gone a moment (a proxy's cut, a Mac waking) is not shown as gone (machines.tsx useAway). A
  // node's channel with its node not connected: the row greyed instead (as its group's).
  const farOff = far && (!!s.offline || (!!farNode && !farNode.online));
  // In a group whose computer is not connected (groupOff): greyed with it, as a node's, no lamp of
  // its own (the group's row says it).
  const away = useAway(s.computer, !!s.offline && !far) && !busy && !groupOff;
  const end = slot || mark || lamp || away ? (
    <span className="flex items-center gap-1.5">
      {mark}
      {slot}
      {!busy && (away ? <span className="row-lamp g-pop" data-s="offline" role="img" aria-label={t("status.offline")} /> : <Lamp status={status} />)}
    </span>
  ) : undefined;
  return (
    <>
      <Row
        depth={depth}
        flip={flip}
        selected={selected}
        // One being made (pending.ts making): nothing to open yet.
        onClick={() => !renaming && !s.id.startsWith(MAKING) && (record ? showRecord(s.id, title) : onSelect(s.id))}
        faded={s.archived || farOff || groupOff}
        aria={`${title}, ${told}${s.color ? `, ${t("color.tagged", { color: t(`color.${s.color}`) })}` : ""}${unread ? `, ${t("status.unreadCount", { n: badge(unread) })}` : ""}${at ? `, ${t(at.everyone ? "row.atAll" : "row.atMe")}` : ""}${quiet ? `, ${t("menu.quiet")}` : ""}`}
        icon={
          <Tip label={[multi ? multi.map((a, i) => `${agentName(members?.[i]?.agent ?? a.agent ?? s.agent)} ${a.nick ?? ""}`.trim()).join(", ") : agentName(one?.agent ?? s.agent), machine?.name, s.subagent && t("row.subagent"), away ? t("status.offline") : status !== "idle" && told].filter(Boolean).join(" · ")} side="bottom">
            <span className="relative grid">
              <RowFace s={s} group={multi?.map(faceOf)} one={one} unread={unread} quiet={(quiet && !at) || !!s.archived} wine={status === "compacting"} />
              {/* At another computer (out of its group): its owner's face on the corner (kumo, 2026-12-08). */}
              {remote && <OwnerBadge m={machine} size={badgeSize(36)} />}
              {/* Another Iridium's: its node's badge; a session it runs for this one only out of its
                  group (its group's row says it there), a channel of its in its group too. */}
              {(!machineShown || far) && !s.subagent && (nodeOf(s) || far) && <NodeOn of={s} size={36} />}
              {/* A subagent: no word for it, a small agent badge on the logo's corner (the user, 2026-11-06). */}
              {s.subagent && (
                <span role="img" aria-label={t("row.subagent")} className="absolute -right-0.5 -bottom-0.5 grid size-3.25 place-items-center rounded-full text-ink-2" style={{ background: "var(--row-bg, var(--paper))" }}>
                  <Bot size={9} strokeWidth={2.5} />
                </span>
              )}
            </span>
          </Tip>
        }
        label={
          renaming ? (
            <Rename s={s} done={() => setRenaming(false)} />
          ) : (
            <span className="flex min-w-0 items-baseline">
              <Marked color={s.color}>{untitled(s) ? <span className="text-ink-3">{title}</span> : <span className={jeb(title)}>{title}</span>}</Marked>
              {/* Its folder gone (docs/channels.md "路径不存在"): said faintly after its name. */}
              {s.gone && <span className="ml-1.5 shrink-0 text-xs font-normal text-ink-4">{t("row.gone")}</span>}
              {/* Lifted to the middle of the name's glyphs (the user, 2026-11-10). */}
              {remote && machine && <MachineFace m={machine} size={14} className={cn("ml-1.5 -translate-y-[1.5px] self-center", !machine.online && "opacity-50 grayscale")} />}
              {where && (
                <Tip label={tilde(s.cwd)} side="bottom">
                  <span className="ml-1.5 max-w-[35%] shrink-0 truncate text-xs font-normal text-ink-3">{where.startsWith("/") ? tilde(where) : shownPath(where, machines).label}</span>
                </Tip>
              )}
            </span>
          )
        }
        end={end}
        sub={said ? said.line : at ? <><span className="text-err">{t(at.everyone ? "row.atAll" : "row.atMe")}</span>{line ? ` ${line}` : ""}</> : line}
        face
        dim={dim}
        option={option}
        extra={{ ...lp, ...hover, ...drag, onClickCapture: lp.onClickCapture }}
      />
      {menuEver && <SessionMenu s={s} at={menuAt} close={() => setMenuAt(null)} rename={() => setRenaming(true)} />}
    </>
  );
});

/** The new name, in place of the row's: Enter or leaving it renames, Esc leaves it as it was. */
export function Rename({ s, done, className }: { s: Session; done: () => void; className?: string }) {
  const over = useRef(false);
  const end = async (value?: string) => {
    if (over.current) return;
    over.current = true;
    const to = value?.trim();
    done();
    if (to !== undefined && to !== (s.name ?? "") && to !== titleOf(s)) await patchSessions(s.id, { name: to }).catch((e) => toast(t("err.rename"), { error: true, description: errText(e) }));
  };
  return (
    <input
      autoFocus
      aria-label={t("menu.rename")}
      defaultValue={untitled(s) ? "" : titleOf(s)}
      maxLength={80}
      onFocus={(e) => e.currentTarget.select()}
      onClick={(e) => e.stopPropagation()}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.nativeEvent.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") void end(e.currentTarget.value);
        else if (e.key === "Escape") void end();
      }}
      onBlur={(e) => void end(e.currentTarget.value)}
      className={cn("no-ring h-6 w-full min-w-0 rounded-sm g-field px-1.5 text-base", className)}
    />
  );
}

/** A session's actions: pin, rename, stop its agent while it works, archive; restore an archived
 *  one. */
export function sessionActions(s: Session, rename: () => void, full = true): { icon: ReactNode; label: string; run: () => void }[] {
  const run = (f: () => Promise<unknown>, done?: string) => () =>
    void f().then(
      () => done && toast(done),
      (e) => toast(t("err.action"), { error: true, description: errText(e) }),
    );
  // A node's channel (noderows.ts): as one here, what is changed of it changed there as this
  // login's there, a guest of it (docs/link.md "对方 agent 的操作"), its refusal told: archived,
  // 收藏 (this login's own), pinned, 标为已读, 免打扰, renamed, its ID.
  if (isFar(s.id))
    return [
      { icon: <Archive size={15} />, label: t("menu.archive"), run: run(() => patchSessions(s.id, { archived: true }), t("toast.archived")) },
      isFavorite(s.id) ? { icon: <BookmarkMinus size={15} />, label: t("menu.unfavorite"), run: () => setFavorite(s.id, false) } : { icon: <Bookmark size={15} />, label: t("menu.favorite"), run: () => setFavorite(s.id, true) },
      s.pinned ? { icon: <PinOff size={15} />, label: t("menu.unpin"), run: run(() => patchSessions(s.id, { pinned: false })) } : { icon: <Pin size={15} />, label: t("menu.pin"), run: run(() => patchSessions(s.id, { pinned: true })) },
      ...(unreadOf(s.id) > 0 || atOf(s.id) ? [{ icon: <CheckCheck size={15} />, label: t("menu.markRead"), run: run(() => markRead(s.id)) }] : []),
      { icon: <Moon size={15} />, label: t(isQuiet(s.id) ? "menu.unquiet" : "menu.quiet"), run: () => setQuiet(s.id, !isQuiet(s.id)) },
      { icon: <Pencil size={15} />, label: t("menu.rename"), run: rename },
      { icon: <Copy size={15} />, label: t("menu.copyId"), run: run(() => navigator.clipboard.writeText(s.id), t("toast.copied")) },
    ];
  // A guest, of a channel it is in (docs/api.md "身份"): its own 收藏, 标为已读 and 免打扰, the
  // channel's pin and name, the ID; not its archiving (one not a guest may be in it).
  if (!full)
    return [
      ...(!s.archived || isFavorite(s.id) ? [isFavorite(s.id) ? { icon: <BookmarkMinus size={15} />, label: t("menu.unfavorite"), run: () => setFavorite(s.id, false) } : { icon: <Bookmark size={15} />, label: t("menu.favorite"), run: () => setFavorite(s.id, true) }] : []),
      ...(s.archived ? [] : [s.pinned ? { icon: <PinOff size={15} />, label: t("menu.unpin"), run: run(() => patchSessions(s.id, { pinned: false })) } : { icon: <Pin size={15} />, label: t("menu.pin"), run: run(() => patchSessions(s.id, { pinned: true })) }]),
      ...(unreadOf(s.id) > 0 || atOf(s.id) ? [{ icon: <CheckCheck size={15} />, label: t("menu.markRead"), run: run(() => markRead(s.id)) }] : []),
      { icon: <Moon size={15} />, label: t(isQuiet(s.id) ? "menu.unquiet" : "menu.quiet"), run: () => setQuiet(s.id, !isQuiet(s.id)) },
      ...(s.archived ? [] : [{ icon: <Pencil size={15} />, label: t("menu.rename"), run: rename }]),
      { icon: <Copy size={15} />, label: t("menu.copyId"), run: run(() => navigator.clipboard.writeText(s.id), t("toast.copied")) },
    ];
  // Archive first, the one most used (the user, 2026-11-06). One archived for its folder gone
  // (docs/channels.md "路径不存在"): 重新检查 in its place; back, it leaves the archive by itself.
  return [
    s.gone
      ? { icon: <RotateCw size={15} />, label: t("channel.recheck"), run: () => void recheck(s) }
      : s.archived
      ? { icon: <ArchiveRestore size={15} />, label: t("menu.unarchive"), run: run(() => patchSessions(s.id, { archived: false })) }
      : { icon: <Archive size={15} />, label: t("menu.archive"), run: run(() => patchSessions(s.id, { archived: true }), t("toast.archived")) },
    // 收藏 (favorites.ts): one not archived, or one favoured to take it off.
    ...(!s.archived || isFavorite(s.id) ? [isFavorite(s.id) ? { icon: <BookmarkMinus size={15} />, label: t("menu.unfavorite"), run: () => setFavorite(s.id, false) } : { icon: <Bookmark size={15} />, label: t("menu.favorite"), run: () => setFavorite(s.id, true) }] : []),
    s.pinned ? { icon: <PinOff size={15} />, label: t("menu.unpin"), run: run(() => patchSessions(s.id, { pinned: false })) } : { icon: <Pin size={15} />, label: t("menu.pin"), run: run(() => patchSessions(s.id, { pinned: true })) },
    // 标为已读 (otae, 2026-11-30): what is unread in it, or names me there, read on every device.
    ...(unreadOf(s.id) > 0 || atOf(s.id) ? [{ icon: <CheckCheck size={15} />, label: t("menu.markRead"), run: run(() => markRead(s.id)) }] : []),
    { icon: <Moon size={15} />, label: t(isQuiet(s.id) ? "menu.unquiet" : "menu.quiet"), run: () => setQuiet(s.id, !isQuiet(s.id)) },
    { icon: <Pencil size={15} />, label: t("menu.rename"), run: rename },
    // A session is no chat (kumo, 2026-12-06): to talk to it, a channel made with it in it.
    ...(!s.channel && !s.subagent && !s.archived ? [{ icon: <MessageSquarePlus size={15} />, label: t("menu.continueInChannel"), run: run(() => continueInChannel(s)) }] : []),
    // 存为角色 (roles.tsx saveAsRole; kumo, 2026-12-08: in every agent's menu): an agent's own
    // session, a new role; one kept over a role from 编辑资料 or a channel's agent menu.
    ...(!s.channel && !s.subagent ? [{ icon: <Contact size={15} />, label: t("profile.roleSave"), run: () => void saveAsRole(s.id) }] : []),
    { icon: <Copy size={15} />, label: t("menu.copyId"), run: run(() => navigator.clipboard.writeText(s.id), t("toast.copied")) },
    ...(s.live && WORKING.has(s.status) ? [{ icon: <Square size={14} />, label: t("menu.stop"), run: run(() => api.stop(s.id), t("toast.stopped")) }] : []),
  ];
}

/** 重新检查: the folder of s looked at again now; still gone, said so. */
async function recheck(s: Session) {
  try {
    if ((await api.recheck(s.id)).gone) toast(t("channel.gone", { path: s.computer ? s.cwd : tilde(s.cwd) }));
  } catch (e) {
    toast(t("err.action"), { error: true, description: errText(e) });
  }
}

/** A channel made with session s in it, in its folder, under its name, opened (在新频道里继续). */
async function continueInChannel(s: Session) {
  const { id } = await api.create({ agent: "" as Agent, cwd: await api.place(s.computer, s.cwd), name: titleOf(s), members: { agents: [{ session: s.id }] } });
  openChat(id);
}

/** 全部已读 (otae, 2026-11-30): every channel I see read to its end, on every device; pressed twice
 *  (docs/前端设计规范.md "确认在原处"). In the top bar's ⋯, the chat's and the empty pane's. */
export function allReadItem(): MenuItem {
  return { icon: <CheckCheck size={15} />, label: t("menu.allRead"), sure: t("menu.allReadSure"), run: () => void markAllRead().catch((e) => toast(t("err.action"), { error: true, description: errText(e) })) };
}

/** A folder's row in a workspace: its name, the "+" for a session in it; its menu (right click,
 *  long-press): a session here, its path copied, open or folded, its sessions archived, its colour
 *  tag. */
function FolderRow({ f, depth, label, hung, open, prepare, onToggle, foldBack, newSub, plus, lane, place, pin, off }: { f: FolderNode; depth: number; label: ReactNode; hung: Session[]; open: boolean; prepare: () => void; onToggle: () => void; foldBack?: () => void; newSub?: () => void; plus: ReactNode; lane: string; place: (path: string, target: FolderNode, edge: Edge, lane: string) => void; pin: (path: string, on: boolean) => void; off?: boolean }) {
  const machines = useMachines();
  const me = useMe().data;
  // Dragged among the folders of its group (reorder.ts): the panels' and 本机's, as a group.
  const dim = useDragged("f", f.path);
  const real = manages(me);
  const dragging = real
    ? {
        draggable: fine(),
        onDragStart: (e: React.DragEvent) => {
          e.dataTransfer.setData("text/plain", f.path);
          e.dataTransfer.setData(PLACE_DRAG, JSON.stringify({ path: f.path, name: f.path.split("/").filter(Boolean).pop() ?? f.path }));
          e.dataTransfer.effectAllowed = "copyMove";
          startDrag({ kind: "f", id: f.path, lane }, e.currentTarget as HTMLElement);
        },
        onDragEnd: endDrag,
        ...dropTarget("f", f.path, lane, (d, edge) => place(d.id, f, edge, lane)),
      }
    : {};
  const [at, setAt] = useMenuAt();
  // Held and moved: dragged among the folders of its group, as with a mouse (reorder.ts touchDrag).
  const lp = useLongPress((p) => setAt({ x: p.x, y: p.y }), { onHeldMove: real ? (row, from, pid) => (setAt(null), touchDrag({ kind: "f", id: f.path, lane }, row, from, pid)) : undefined });
  const done = (what: string) => () => toast(what);
  const failed = (e: unknown) => toast(t("err.action"), { error: true, description: errText(e) });
  const color = useFolderColors()[f.path];
  const tags: Tags | undefined = real ? { value: color, set: (c) => void api.markFolder(f.path, { color: c as Color }).catch(failed) } : undefined;
  // Archive first, as in a session's menu (the user, 2026-11-06); those of the folders in it too
  // (the user, 2026-11-10).
  const all = folderSessions(f);
  const items = [
    ...(real && all.length
      ? [{ icon: <Archive size={15} />, label: t("menu.archiveHere", { n: all.length + hung.length }), sure: t("menu.archiveSure"), run: () => void patchSessions(all.map((s) => s.id), { archived: true }).then(done(t("toast.archived")), failed) }]
      : []),
    ...(foldBack ? [{ icon: <ListCollapse size={15} />, label: t("menu.foldSessions"), run: foldBack }] : []),
    ...(newSub ? [{ icon: <FolderPlus size={15} />, label: t("new.subFolder"), run: newSub }] : []),
    ...(real ? [{ icon: <Copy size={15} />, label: t("menu.copyPath"), run: () => void navigator.clipboard.writeText(shownPath(f.path, machines).real).then(done(t("toast.copied")), failed) }] : []),
    // Pinned: above the sessions at its group's root (reorder.ts).
    ...(real ? [f.pinned ? { icon: <PinOff size={15} />, label: t("menu.unpin"), run: () => pin(f.path, false) } : { icon: <Pin size={15} />, label: t("menu.pin"), run: () => pin(f.path, true) }] : []),
  ];
  const anchor = usePointAnchor(at);
  return (
    <>
      <Row
        depth={depth}
        flip={`f:${f.key}`}
        expanded={open}
        prepare={prepare}
        onClick={onToggle}
        // No chevron: the folder itself is open or shut (the user, 2026-11-06).
        icon={<FolderMark open={open} color={color} remote={remotePath(f.path)} m={remoteOf(f.path, machines)?.m} off={off} />}
        label={label}
        // Its group's computer not connected: greyed with it.
        faded={off}
        // Pinned: the pin a session's row has, where it has it (the user, 2026-11-09).
        end={
          (f.pinned || plus) && (
            <span className="flex items-center gap-1.5">
              {f.pinned && <Pin size={12} className="text-ink-4" aria-label={t("menu.pinned")} />}
              {plus && <span className="flex items-center" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>{plus}</span>}
            </span>
          )
        }
        dim={dim}
        extra={{ ...lp, onContextMenu: (e: React.MouseEvent) => !lp.onContextMenu(e) && own(e) && (e.preventDefault(), setAt({ x: e.clientX, y: e.clientY })), onClickCapture: lp.onClickCapture, ...dragging }}
      />
      <Menu.Root open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
        <MenuPortal>
          <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
            <MenuItems items={items} tags={tags} />
          </Menu.Positioner>
        </MenuPortal>
      </Menu.Root>
    </>
  );
}

function SessionMenu({ s, at, close, rename }: { s: Session; at: { x: number; y: number } | null; close: () => void; rename: () => void }) {
  const full = useManages();
  const items = sessionActions(s, rename, full);
  const anchor = usePointAnchor(at);
  return (
    <Menu.Root open={at !== null} onOpenChange={(o) => !o && close()}>
      <MenuPortal>
        <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
          <MenuItems items={items} tags={sessionTags(s, full)} />
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

/** One item of a menu: run, or a link (href, optional download). sure: what its words become once
 *  pressed, in red, the menu staying open: only a second press runs it (docs/前端设计规范.md
 *  "确认在原处"). No card is opened for it elsewhere: one under its row was out of sight below the
 *  fold for the last row of a list (kumo, 2026-11-19). */
export type MenuItem = { icon: ReactNode; label: string } & (
  | { run: () => void; sure?: string; href?: never; download?: never }
  | { href: string; download?: string; run?: never; sure?: never }
);

/** A menu's items; lead: before the children, at its top; foot: after the items, over the tags;
 *  label, finalFocus: on the popup itself (finalFocus defaults off). */
export function MenuItems({ lead = [], items, tags, children, foot, label, finalFocus = false, className, paged }: {
  lead?: MenuItem[];
  items: MenuItem[];
  tags?: Tags;
  children?: ReactNode;
  foot?: ReactNode;
  label?: string;
  finalFocus?: Menu.Popup.Props["finalFocus"];
  /** More of its surface's classes (the chat bar's ⋯: wider). */
  className?: string;
  /** A row of it opens a next level (pages.tsx Deeper): in the phone's layout its page here. */
  paged?: boolean;
}) {
  // The item pressed once that asks to be pressed again; the popup gone, so is this.
  const [armed, setArmed] = useState<string>();
  const item = (it: MenuItem, i: number) => {
    const asks = !!it.sure && armed !== it.label;
    const red = !!it.sure && armed === it.label;
    const props = {
      style: { "--i": i } as CSSProperties,
      className: cn(MENU_ITEM, red && "text-err"),
    };
    const label = (
      <>
        {it.icon != null && <span className={red ? "text-err" : "text-ink-2"}>{it.icon}</span>}
        <span className="min-w-0 truncate">{red ? it.sure : it.label}</span>
      </>
    );
    if (it.href !== undefined) {
      return <Menu.LinkItem key={it.label} closeOnClick href={it.href} download={it.download} {...props}>{label}</Menu.LinkItem>;
    }
    return (
      <Menu.Item key={it.label} closeOnClick={!asks} onClick={asks ? () => setArmed(it.label) : it.run} {...props}>
        {label}
      </Menu.Item>
    );
  };
  const list = (
    <div className="g-stagger flex flex-col">
      {lead.map(item)}
      {children}
      {items.map((it, i) => item(it, lead.length + i))}
      {foot}
      {tags && <TagDots tags={tags} i={lead.length + items.length + (foot ? 1 : 0)} />}
    </div>
  );
  return (
    <Menu.Popup aria-label={label} finalFocus={finalFocus} className={cn("g-unfold glass thick float no-bar max-h-(--available-height) max-w-[calc(100vw-16px)] min-w-48 overflow-y-auto rounded-lg p-1.5 text-ink outline-none", className)}>
      {paged ? <Paged>{list}</Paged> : list}
    </Menu.Popup>
  );
}

/** The list empty: no sessions, or none come yet because the stream is down (not that there are none). */
function Empty() {
  const listed = useList() !== undefined;
  const down = useLink().live === false;
  // The file browser to make one in: a non-guest's (docs/api.md "身份").
  const full = useManages();
  if (!listed && !down) return null;
  return (
    <div className="g-fade flex flex-col items-center gap-3 px-2 pt-10 text-center text-sm text-ink-3">
      {t(listed ? "nav.empty" : "nav.offline")}
      {/* No row to press a "+" on: the file browser, 在此新建 in it (kumo, 2026-11-25). */}
      {listed && full && (
        <FileBrowserTrigger place={{ path: "" }} className="g-press flex h-8 items-center gap-1.5 rounded-md px-3 text-sm text-ink-2 hover:g-picked hover:text-ink pointer-coarse:h-10">
          <FolderPlus size={15} />
          {t("browse.title")}
        </FileBrowserTrigger>
      )}
    </div>
  );
}

/** A group's or a folder's "+": seen while it is open, or while its row is hovered (a mouse only;
 *  kumo, 2026-11-16); kept while its popover is. Unseen, it takes no press, its place kept. */
const plusKey = (open: boolean) =>
  cn("g-press -mr-1 grid size-6 place-items-center rounded-sm text-ink-3 group-hover:text-ink-2 hover:g-picked data-popup-open:g-picked data-popup-open:text-ink-2 pointer-coarse:size-8", !open && "invisible group-hover:visible data-popup-open:visible");
