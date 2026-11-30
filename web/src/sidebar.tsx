// The one list (plan "网页", "风格"; web/sample's design): group → folder → session, a group the
// folder its sessions are in (no workspaces to make or delete: the user, 2026-11-08). No panel, no
// cards, no headings; groups split by space, chevrons in their own column, colour only in logos and
// lamps, the selected row only bolder. A session's row is one line (the user, 2026-11-08): its name
// (the title its agent gave it, plan "会话标题") and, where the tree does not say it, its folder; out
// of a turn, it ends with how long ago it was. 归档 folded at the bottom, its bin where a group's
// folder is. A group's row: its name a size up, a faint "+" at its end for a new session there. A
// row's menu (right click, long-press): pin, rename, stop, archive, and at its foot the colour tags
// (colors.ts); a group's: rename, its path. The mouse resting
// on a row fetches its chat ahead.
import { Menu } from "@base-ui/react/menu";
import { Archive, ArchiveRestore, Bookmark, BookmarkMinus, BookmarkX, Bot, Check, CheckCheck, ChevronRight, Copy, Ellipsis, Ungroup, Folder, FolderOpen, ListCollapse, Moon, Pencil, Pin, PinOff, Plus, Search, Square, FolderPlus } from "lucide-react";
import { ConfirmIcon, confirmName, confirmTitle } from "./confirmname";
import { Fragment, lazy, memo, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type ReactElement, type ReactNode, type RefObject } from "react";
import { api } from "./api/client";
import type { Agent, Color, Guilds, Need, Session, SidebarView } from "./api/types.gen";
import { NO_GUILDS, placesOf, withGroupOrder, withMark, type Places } from "./guilds";
import { colorVar, COLORS, useFolderColors } from "./colors";
import { ahead, behind } from "./chats";
import { t, useLang } from "./i18n";
import { useMoves } from "./motion";
import { allFolders, folderSessions, foldersHolding, foldMore, groupHolding, machineOf, nameSuffixes, remotePath, type Folder as FolderNode, type Tree, type WsNode } from "./tree";
import { setSidebarView, useSidebarView } from "./prefs";
import { createAt, onOpenPlace, type Place } from "./places";
import { FileBrowserTrigger } from "./filebrowser-trigger";
import { listKept } from "./chat/channel/adding";
import { LinkDot } from "./link";
import { errText, toast } from "./toast";
import { manages, useMachines, useMe, useSaidLine, useTrusted, useUpdate } from "./data";
import { agentName, ago, cn, fine, IconKey, IrMark, keep, kept, Lamp, lampOf, Logo, own, sessionStatusText, statusText, tilde, Tip, titleOf, useEver, untitled, useLongPress, useMenuAt, useMinute, usePointAnchor, MenuPortal, MENU_ITEM, MENU_LABEL, MENU_PICK } from "./ui";
import { AppName } from "./appkey";
import { MAKING, patchSessions } from "./pending";
import { clearFavorites, favoriteAt, inOpenFavorites, isFavorite, placeFavorite, setFavorite, setFavoritesColor, setFavoritesName, useFavorites, useFavoritesColor, useFavoritesName } from "./favorites";
import { crossAsk, crossOrder, favKey, keyId, keyServer, tellFavs, tellSide, useCross, type FavItem, type FavServer } from "./crossfav";
import { useApp } from "./irapp";
import { PLACE_DRAG, SESSION_DRAG } from "./chat/refs";
import { atOf, badge, isQuiet, markAllRead, markRead, onUnread, setQuiet, unreadOf, useAt, useQuiet, useUnread } from "./unread";
import { Face, FaceStack } from "./chat/channel/face";
import { CloudBadge, MachineFace, shownPath, useLate, useMachine, type Machine } from "./machines";
import { getCarried, setCarried, useCarried, useLink, useList, useListed } from "./store";
import { channelLamp, isMulti } from "./chat/channel/lib";
import { useVoiceItem, VoiceDock, VoiceMark } from "./voice/dock";
import { ANY, dropMark, dropTarget, endDrag, listDrop, pinFolder, placeFolder, placeGroup as placeGroupKey, placeSession, startDrag, touchDrag, useDragged, useOver, type Dragged, type Edge, type Over } from "./reorder";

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
const WIDTH = { min: 220, max: 640, start: 292 };
const WIDTH_KEY = "ir.sidebarWidth";
// Beside another page in the desktop app (crossfav.ts, part side) the page is the list alone, as
// wide as it: no share of the page's width to keep for the chat.
const clampWidth = (w: number) => Math.round(Math.min(WIDTH.max, document.documentElement.dataset.irPart === "side" ? Infinity : innerWidth * 0.6, Math.max(WIDTH.min, w)));

/** The line to the main pane, fading out toward its top and its foot; dragged, it sets how wide
 *  the sidebar is, within WIDTH; a double click puts it back; ← → by a step on the keyboard. */
function Divider({ width, setWidth }: { width: number; setWidth: (w: number) => void }) {
  const [dragging, setDragging] = useState(false);
  const from = useRef({ x: 0, w: 0 });
  const set = (w: number, done: boolean) => {
    const v = clampWidth(w);
    setWidth(v);
    if (done) keep(WIDTH_KEY, String(v));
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

export function Sidebar(p: Props) {
  const machines = useMachines();
  // A basic login's list is its channels, flat (app.tsx, tree.ts flatTree): no group's or folder's
  // row, no "+", nothing dragged into a new place (docs/api.md "身份").
  const trusted = useTrusted();
  saidNow = useSaidLine();
  const list = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(() => clampWidth(Number(kept(WIDTH_KEY)) || WIDTH.start));
  useLayoutEffect(() => void document.documentElement.style.setProperty("--sidebar-w", `${p.phone || p.shut ? 0 : width}px`), [width, p.phone, p.shut]);
  const [plusOpen, setPlusOpen] = useState<string | null>(null);
  // A confirmation an agent's ir asked for lights its session's lamp; one of no session listed
  // here is a row of its own at the top (no 需要你 group: the user, 2026-11-08). The sessions a
  // session launched are not rows (kumo, 2026-11-15): theirs, and one of them waiting on you,
  // light the launcher's.
  // A member spawned for a channel (tree.ts memberOf) is not a row either: theirs light the channel's.
  const hungAt = new Map([...[...p.tree.hung].flatMap(([at, ss]) => ss.map((s) => [s.id, at] as const)), ...p.tree.member]);
  const listed = new Set([...p.tree.workspaces.flatMap((w) => w.rows.flatMap((r) => (r.kind === "session" ? [r.s.id] : folderSessions(r.f).map((s) => s.id)))), ...hungAt.keys()]);
  const asked = new Set(p.confirms.flatMap((c) => (c.session && listed.has(c.session) ? [hungAt.get(c.session) ?? c.session] : [])));
  for (const [at, ss] of p.tree.hung) if (ss.some((s) => lampOf(s) === "waiting")) asked.add(at);
  const loose = p.confirms.filter((c) => !c.session || !listed.has(c.session));
  // Nested or flat (prefs.ts; the tree is built so): flat, same-named groups told apart by the
  // end of their parent folder's path after the name (tree.ts nameSuffixes).
  const view = useSidebarView();
  const suffixes = useMemo(
    () => (view === "flat" ? nameSuffixes(p.tree.workspaces, (path) => (remotePath(path) ? shownPath(path, machines).label : tilde(path))) : new Map<string, string>()),
    [view, p.tree.workspaces, machines],
  );
  const last = p.tree.top.at(-1);
  const lastOpen = last ? p.expanded(last.key) && last.rows.length > 0 : loose.length > 0;
  // A folder, or a group's root, with many sessions: the first few and a row for the rest (tree.ts
  // foldRest), opened by hand; one open, pinned, at work or waiting on you shown wherever it is.
  const stays = (s: Session) => !!s.pinned || s.id === p.selected || asked.has(s.id) || BUSY.has(lampOf(s)) || lampOf(s) === "waiting";
  // Opened a few at a time (tree.ts foldMore; the user, 2026-11-22: not all at once).
  const fold = (ss: Session[], key: string) => {
    const f = foldMore(ss, stays, p.more(key));
    return { list: f.shown, rest: f.rest, less: f.less };
  };
  const roots = (w: WsNode) => w.rows.flatMap((r) => (r.kind === "session" ? [r.s] : []));
  const tops = (w: WsNode) => w.rows.flatMap((r) => (r.kind === "folder" ? [r.f] : []));
  // The keys of what a group's or a folder's row folds: its folders and the groups drawn under it.
  const folderKeys = (fs: FolderNode[]): string[] => allFolders(fs).flatMap((f) => [f.key, ...(f.groups ?? []).flatMap(groupKeysOf)]);
  const groupKeysOf = (w: WsNode): string[] => [w.key, ...folderKeys(tops(w)), ...(w.groups ?? []).flatMap(groupKeysOf)];
  const foldShape = (ss: Session[], key: string) => {
    const f = fold(ss, key);
    return `${f.list.map((s) => s.id)}${f.rest ? `+${f.rest}` : f.less ? "-" : ""}`;
  };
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
  const everyone = useList();
  const favs = favIds.flatMap((id) => {
    const s = everyone?.find((x) => x.id === id);
    return s && !s.archived && !s.subagent ? [s] : [];
  });
  // In the desktop app, every Iridium's favorites in one order (crossfav.ts): this one's told to
  // the app, the others' drawn among them, each with its Iridium's face after its name.
  useTellFavs(favs);
  const cross = useCross();
  useEffect(() => void (cross && tellSide(width)), [width, !!cross]); // eslint-disable-line react-hooks/exhaustive-deps
  // Dragged by the app's own line while beside another page (its own line hidden then).
  useEffect(() => {
    const h = (e: Event) => {
      const v = clampWidth((e as CustomEvent<number>).detail);
      setWidth(v);
      keep(WIDTH_KEY, String(v));
    };
    window.addEventListener("ir-side-width", h);
    return () => window.removeEventListener("ir-side-width", h);
  }, []);
  type Fav = { key: string; s: Session; item?: never; srv?: never } | { key: string; s?: never; item: FavItem; srv: FavServer };
  const mixed: Fav[] | null = cross
    ? (() => {
        const own = new Map(favs.map((s) => [favKey(cross.self, s.id), s]));
        const others = new Map(Object.entries(cross.items).flatMap(([server, items]) => (server === cross.self || !cross.servers[server] ? [] : items.map((it) => [favKey(server, it.id), { item: it, srv: cross.servers[server]! }] as const))));
        const out: Fav[] = [];
        for (const k of cross.order) {
          const s = own.get(k);
          if (s) (out.push({ key: k, s }), own.delete(k));
          else if (others.has(k)) out.push({ key: k, ...others.get(k)! });
        }
        for (const [k, s] of own) out.push({ key: k, s });
        return out;
      })()
    : null;
  // A row dropped among them (one of them, or one of this Iridium's from anywhere): the order told
  // to the app, which has each Iridium put its own so; one not favoured yet is, here.
  const placeCross = useCallback(
    (dragged: string, target: string, edge: Edge) => {
      if (!cross || !mixed) return;
      const dk = dragged.includes("#") ? dragged : favKey(cross.self, dragged);
      if (!dragged.includes("#") && !isFavorite(dragged)) setFavorite(dragged, true);
      crossOrder(favoriteAt(mixed.map((f) => f.key), dk, target, edge));
    },
    [cross, mixed],
  );
  const favOpen = p.expanded(FAV);
  const shape = [favs.length ? `${favOpen}:${favOpen ? favs.map((s) => s.id).join(",") : ""}` : "", loose.map((c) => c.id).join(","), ...p.tree.workspaces.map((w) => `${w.key}:${p.expanded(w.key)}:${foldShape(roots(w), w.key)}:${allFolders(tops(w)).map((f) => `${f.key}${p.expanded(f.key)}${foldShape(f.sessions, f.key)}`).join(",")}`), view, [...p.tree.up].map(([k, up]) => `${k}<${up.at(-1)}`).join(","), archOpen, p.tree.archived.length, archShown].join("|");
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
  groupKeys.current = p.tree.workspaces.flatMap((w) => (w.id !== 0 ? [w.key] : []));
  const place = useCallback((id: string, target: Session, edge: Edge, lane: string) => {
    const sibs = lanes.current.get(lane) ?? [];
    const s = sibs.find((x) => x.id === id);
    if (!s) return;
    const at = placeSession(sibs, s, target, edge);
    void patchSessions(id, { order: at.order, ...(at.pinned !== !!s.pinned ? { pinned: at.pinned } : {}) }).catch((e: unknown) => toast(t("err.action"), { error: true, description: errText(e) }));
  }, []);
  // Among my favorites: one of them moved, or one from anywhere put there.
  const placeFav = useCallback((id: string, target: Session, edge: Edge) => placeFavorite(id, target.id, edge), []);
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
    void api.patchGuild(Number(key.slice(1)), { position: keys.indexOf(key) }).catch((e: unknown) => {
      if (getCarried("guilds") === shown) setCarried("guilds", was);
      toast(t("err.action"), { error: true, description: errText(e) });
    });
  }, []);
  const scrolled = useRef(0);
  useLayoutEffect(() => void (!p.searching && list.current && (list.current.scrollTop = scrolled.current)), [p.searching]);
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
        // One drawn under another group: that one and its folders opened too.
        for (const k of tree.up.get(w.key) ?? []) if (!expanded(k)) toggle(k);
        if (!expanded(w.key)) toggle(w.key);
        for (const x of fs) if (!expanded(x.key)) toggle(x.key);
        reveal?.();
        requestAnimationFrame(() => list.current?.querySelector(`[data-flip="${CSS.escape(f ? `f:${f.key}` : `w:${w.key}`)}"]`)?.scrollIntoView({ block: "nearest", behavior: "smooth" }));
      }),
    [],
  );
  // The open session's row in sight as it is opened, or first listed (one just started, say): its
  // group and folders opened, the list scrolled to it. A session in a group far down was opened
  // and nowhere to be seen (kumo, 2026-11-23). A row already in sight stays where it is.
  const selListed = listed.has(p.selected) && !hungAt.has(p.selected);
  // Opened from my favorites (in sight there): its row there in sight, its group left as it is.
  const selFav = inOpenFavorites(p.selected, favOpen, favs.map((s) => s.id));
  useEffect(() => {
    if (!selListed || p.searching) return;
    if (selFav) {
      requestAnimationFrame(() => list.current?.querySelector(`[data-flip="${CSS.escape(`fav:${p.selected}`)}"]`)?.scrollIntoView({ block: "nearest", behavior: "smooth" }));
      return;
    }
    const { tree, expanded, toggle } = now.current;
    const w = tree.workspaces.find((x) => x.rows.some((r) => (r.kind === "session" ? r.s.id === p.selected : folderSessions(r.f).some((s) => s.id === p.selected))));
    if (!w) return;
    for (const k of tree.up.get(w.key) ?? []) if (!expanded(k)) toggle(k);
    if (!expanded(w.key)) toggle(w.key);
    const fs = allFolders(w.rows.flatMap((r) => (r.kind === "folder" ? [r.f] : []))).filter((f) => folderSessions(f).some((s) => s.id === p.selected));
    for (const f of fs) if (!expanded(f.key)) toggle(f.key);
    // One just made from a row here: the list stays (chat/channel/adding.ts).
    if (listKept(p.selected)) return;
    requestAnimationFrame(() => list.current?.querySelector(`[data-flip="${CSS.escape(`s:${p.selected}`)}"]`)?.scrollIntoView({ block: "nearest", behavior: "smooth" }));
  }, [p.selected, selListed, p.searching]);
  // A session's row (its subagents have none: kumo, 2026-11-15). The sessions it started (ir new)
  // are not rows (kumo, 2026-11-15), nor the agents of its channel: those in its members key.
  // shown: its machine is said by the group above it (no cloud on its logo, no face after its name).
  // lane: the rows it may be dragged among (reorder.ts), none out of its place.
  // pinLine: at a group's root, a folder dropped on it is pinned, the line at the top of the first.
  const row = (s: Session, depth: number, shown = false, flip = `s:${s.id}`, lane?: string, pinLine?: string) => (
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
      />
    </Fragment>
  );
  // Those hung under sessions, all of them: what archiving those archives too (the server's
  // cascade, SessionPatch.archived).
  const hungOf = (ss: Session[]) => ss.flatMap((s) => p.tree.hung.get(s.id) ?? []);
  // The sessions of a folder or a group's root, those folded under one row: "还有 N 个" opens
  // FOLD_STEP more a press; all open, "收起" at their foot folds them again.
  const folded = (ss: Session[], key: string, depth: number, draw: (s: Session) => ReactNode) => {
    const f = fold(ss, key);
    return (
      <>
        {f.list.map(draw)}
        {(f.rest > 0 || f.less) && (
          <Row
            key={`more:${key}`}
            depth={depth}
            flip={`more:${key}`}
            expanded={!f.rest}
            onClick={() => (f.rest ? p.showMore(key) : p.foldBack([key]))}
            icon={<Ellipsis size={15} className="text-ink-3" />}
            label={<span className="text-ink-3">{f.rest ? t("nav.more", { n: f.rest }) : t("nav.less")}</span>}
          />
        )}
      </>
    );
  };

  // At a machine no longer paired: no "+" (nowhere to open it).
  const gone = (path: string) => !!machineOf(path) && !machines.some((m) => m.id === machineOf(path));
  // A group's row and what is in it. inside: drawn under another group (nested view), a step in at
  // that depth, as a folder there is, dragged among those beside it there (lane); none: at the top.
  const groupBody = (w: WsNode, inside?: { depth: number; lane: string }) => {
    const open = p.expanded(w.key);
    // Its rows a step in from its own: at the top, under its folder at the far left.
    const base = inside ? Math.min(inside.depth + 1, MAX_IN) : 0;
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
            label={level === 0 && w.id === 0 ? <FolderLabel path={f.path} /> : f.name}
            hung={hungOf(folderSessions(f))}
            open={fOpen}
            // Folding a folder folds any expanded sessions inside it too (otae-c, 2026-11-27).
            onToggle={() => (fOpen && p.foldBack(fKeys), p.toggle(f.key))}
            foldBack={foldBackOf(fKeys)}
            lane={lane}
            place={placeFolderAt}
            pin={pinFolderOn}
            // Not in the flat view: a subfolder made would be a row of its own elsewhere (kumo,
            // 2026-11-30); the "+"'s folder picker makes one there.
            newSub={gone(f.path) || view === "flat" ? undefined : () => setPlusOpen(f.key)}
            // As a workspace's: not its count, the "+" that opens a session in the folder
            // (the user, 2026-11-06).
            plus={!gone(f.path) && p.wsPlus(
              { ...w, key: f.key, root: f.path },
              <button type="button" onClick={(e) => e.stopPropagation()} aria-label={t("nav.newHere", { ws: f.name })} className={plusKey(fOpen)}>
                <Plus size={15} />
              </button>,
              plusOpen === f.key,
              (o) => setPlusOpen(o ? f.key : null),
            )}
          />
          {fOpen && (
            <>
              {f.children.flatMap((c) => (c.pinned ? [folderEl(c, f.key, level + 1)] : []))}
              {folded(f.sessions, f.key, at + 1, (s) => row(s, at + 1, !!w.machine, undefined, f.key, first && f.children.length > 0 ? dropMark({ kind: "s", id: first.id, lane: f.key }) : undefined))}
              {f.children.flatMap((c) => (c.pinned ? [] : [folderEl(c, f.key, level + 1)]))}
              {f.groups?.map((g) => nested(g, Math.min(level + 1, MAX_IN), f.key))}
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
          id={w.id}
          name={w.name}
          suffix={suffixes.get(w.key)}
          depth={inside?.depth}
          lane={inside?.lane ?? ""}
          view={view}
          sessions={w.rows.flatMap((r) => (r.kind === "session" ? [r.s] : folderSessions(r.f)))}
          hung={hungOf(w.rows.flatMap((r) => (r.kind === "session" ? [r.s] : folderSessions(r.f))))}
          root={w.root}
          folders={w.rows.some((r) => r.kind === "folder")}
          open={open}
          onToggle={() => (open && p.foldBack(wKeys), p.toggle(w.key))}
          foldBack={foldBackOf(wKeys)}
          newSub={w.id !== 0 && !gone(w.root) && view !== "flat" ? () => setPlusOpen(w.key) : undefined}
          wkey={w.key}
          place={placeGroup}
          // Not its count: the "+" that opens a session here, at the row's end (the user,
          // 2026-11-06), seen while the group is open or the row hovered (plusKey).
          end={
            w.id !== 0 &&
            !gone(w.root) && (
              <>
                {/* Who is in the group's voice; the way in is its menu. */}
                <VoiceMark guild={w.id} />
                {p.wsPlus(
                  w,
                  <button type="button" onClick={(e) => e.stopPropagation()} aria-label={t("nav.newHere", { ws: w.name })} className={plusKey(open)}>
                    <Plus size={15} />
                  </button>,
                  plusOpen === w.key,
                  (o) => setPlusOpen(o ? w.key : null),
                )}
              </>
            )
          }
        />
        {open && w.rows.flatMap((r) => (r.kind === "folder" && r.f.pinned ? [folderEl(r.f, w.key, base)] : []))}
        {open && folded(roots(w), w.key, base, (s) => row(s, base, !!w.machine, undefined, w.key, firstRoot && dropMark({ kind: "s", id: firstRoot.id, lane: w.key })))}
        {open && w.rows.flatMap((r) => (r.kind === "folder" && !r.f.pinned ? [folderEl(r.f, w.key, base)] : []))}
        {open && w.groups?.map((g) => nested(g, base, w.key))}
      </>
    );
  };
  // A group drawn under another's (nested view): at depth, dragged among those beside it in lane.
  const nested = (w: WsNode, depth: number, lane: string): ReactNode => (
    <div key={w.key} role="group">
      {groupBody(w, { depth, lane })}
    </div>
  );
  const group = (w: WsNode, i: number, ws: WsNode[]) => {
    // A gap after what is open above; folded groups one under another stay close (the user,
    // 2026-11-08).
    const prev = ws[i - 1];
    const apart = prev ? p.expanded(prev.key) && prev.rows.length > 0 : loose.length > 0 || (favs.length > 0 && favOpen);
    return (
      <div key={w.key} className={apart ? "mt-4" : "mt-1"} role="group">
        {groupBody(w)}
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

  const aside = (
    <aside className={cn("relative flex h-full flex-col select-none [-webkit-touch-callout:none]", p.phone ? "w-full" : "shrink-0 bg-rail [--row-bg:var(--rail)]")} style={p.phone ? undefined : { width }}>
      {!p.phone && <Divider width={width} setWidth={setWidth} />}
      {head}
      {/* While searching, the jump box in the tree's place; the tree stays mounted, hidden, and
          comes back scrolled as it was. */}
      {p.searching && <div className="flex min-h-0 flex-1 flex-col">{p.search}</div>}
      <div ref={list} {...listDrop()} hidden={p.searching} onScroll={(e) => void (scrolled.current = e.currentTarget.scrollTop)} className="relative min-h-0 flex-1 no-bar overflow-y-auto px-2 pb-3" role="tree" aria-label={t("nav.sessions")}>
        <DropLine list={list} />
        {/* My favorites, first (favorites.ts): there while it holds any. A session dragged from
            anywhere onto its row goes first in it, onto one of its rows beside that one. */}
        {mixed && mixed.length > 0 && (
          <div className="mt-1" role="group">
            <FavHead open={favOpen} onToggle={() => p.toggle(FAV)} first={favs[0]?.id ?? ""} />
            {favOpen &&
              mixed.map((f) =>
                f.s ? (
                  <SessionRow
                    key={`fav:${f.s.id}`}
                    s={f.s}
                    depth={0}
                    flip={`fav:${f.s.id}`}
                    selected={p.selected === f.s.id}
                    onSelect={p.onSelect}
                    chatCode={p.chatCode}
                    kidsAt={!!p.tree.kids.get(f.s.id)?.length || !!p.tree.runs.get(f.s.id)?.length}
                    asked={asked.has(f.s.id)}
                    lane={FAV}
                    anyLane
                    place={(id, target, edge) => placeCross(id, favKey(cross!.self, target.id), edge)}
                  />
                ) : (
                  <CrossRow key={`fav:${f.key}`} k={f.key} item={f.item} srv={f.srv} place={placeCross} />
                ),
              )}
          </div>
        )}
        {!mixed && favs.length > 0 && (
          <div className="mt-1" role="group">
            <FavHead open={favOpen} onToggle={() => p.toggle(FAV)} first={favs[0]!.id} />
            {favOpen &&
              favs.map((s) => (
                <SessionRow
                  key={`fav:${s.id}`}
                  s={s}
                  depth={0}
                  flip={`fav:${s.id}`}
                  selected={p.selected === s.id}
                  onSelect={p.onSelect}
                  chatCode={p.chatCode}
                  kidsAt={!!p.tree.kids.get(s.id)?.length || !!p.tree.runs.get(s.id)?.length}
                  asked={asked.has(s.id)}
                  lane={FAV}
                  anyLane
                  place={placeFav}
                />
              ))}
          </div>
        )}
        {/* 需要你's confirmations: lined up with the groups' folders, apart from the list as a group is. */}
        {loose.length > 0 && (
          <div className={favs.length > 0 && favOpen ? "mt-4" : "mt-1"} role="group">
            {loose.map((c) => (
              <Row
                key={`c:${c.id}`}
                depth={0}
                head
                flip={`c:${c.id}`}
                onClick={() => p.onConfirm(c)}
                icon={<ConfirmIcon c={c} size={15} className="text-need" />}
                label={
                  <>
                    {confirmTitle(c)}
                    {confirmName(c) && <span className="ml-1.5 text-ink-3">{confirmName(c)}</span>}
                  </>
                }
                end={<Lamp status="waiting" />}
                aria={`${confirmTitle(c)} ${confirmName(c) ?? ""}, ${t("status.needs")}`}
              />
            ))}
          </div>
        )}
        {trusted
          ? p.tree.top.map(group)
          : p.tree.top.map((w) => (
              <div key={w.key} className={loose.length > 0 || (favs.length > 0 && favOpen) ? "mt-4" : "mt-1"} role="group">
                {roots(w).map((s) => row(s, 0))}
              </div>
            ))}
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
        {!p.tree.top.length && !loose.length && <Empty />}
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

/** Search (Jump box, ⌘K / Ctrl+K) and the file browser. On a phone the keys stand right of the
 *  sheet's tabs. */
export function HeadKeys(p: Pick<Props, "filesKey" | "searching" | "onSearch" | "panelsCode">) {
  const tip = `${t("nav.search")} ${t("nav.searchKey")}`;
  return (
    <span className="flex shrink-0 items-center gap-0.5">
      <Tip label={tip}>
        <button
          type="button"
          data-search-key=""
          aria-label={t("nav.search")}
          aria-pressed={p.searching}
          onPointerEnter={p.panelsCode}
          onClick={p.onSearch}
          className={cn(
            "g-press grid size-8 shrink-0 place-items-center rounded-md text-ink-3 hover:g-picked hover:text-ink pointer-coarse:size-10",
            p.searching && "g-picked text-ink",
          )}
        >
          <Search size={17} />
        </button>
      </Tip>
      {p.filesKey}
    </span>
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

/** A folder shut or open: both drawn, cross-faded (motion.css "swap"); tagged, in its colour and
 *  faintly filled with it. */
function FolderMark({ open, color, remote, size = 15, className }: { open: boolean; color?: Color; remote?: boolean; size?: number; className?: string }) {
  const mark = (
    <span
      data-on={open || undefined}
      className={cn("g-swap transition-colors duration-(--dur-2)", color ? "[&_svg]:[fill:color-mix(in_oklch,currentColor_24%,transparent)]" : (className ?? "text-ink-3"))}
      style={color ? { color: colorVar(color) } : undefined}
      aria-hidden
    >
      <Folder size={size} />
      <FolderOpen size={size} />
    </span>
  );
  if (!remote) return mark;
  // At another machine: a cloud over the folder's lower corner (the user, 2026-11-08).
  return (
    <span className="relative grid">
      {mark}
      <CloudBadge label={t("nav.remoteFolder")} />
    </span>
  );
}

/** Its column is every row's, a chevron in it or not, so the names line up. onClick: a key of its
 *  own (a launcher's, folding those hung under it), the row's press still the row's. */
function Chevron({ state, onClick }: { state?: "open" | "closed"; onClick?: () => void }) {
  const mark = state && <ChevronRight size={13} strokeWidth={2.25} className="transition-transform duration-(--dur-2) ease-(--ease-out)" style={{ transform: state === "open" ? "rotate(90deg)" : undefined }} />;
  if (onClick)
    return (
      <button type="button" tabIndex={-1} aria-label={state === "open" ? t("menu.fold") : t("menu.unfold")} onClick={(e) => (e.stopPropagation(), onClick())} className="grid w-[18px] shrink-0 place-items-center self-stretch rounded-sm text-ink-4 hover:text-ink-2">
        {mark}
      </button>
    );
  return (
    <span className="grid w-[18px] shrink-0 place-items-center text-ink-4" aria-hidden>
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
};

function Row({ depth, flip, chevron, expanded, icon, label, end, selected, onClick, aria, extra, faded, sub, reveal, head, dim, onChevron, face }: RowProps) {
  const two = sub !== undefined;
  const top = reveal || head;
  return (
    <div
      data-flip={flip}
      role="treeitem"
      aria-selected={selected}
      aria-expanded={chevron ? chevron === "open" : expanded}
      aria-label={aria}
      tabIndex={0}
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
        face ? "items-center py-1.5 pointer-coarse:py-2" : two ? "items-start py-[5px] pointer-coarse:py-2" : "h-[30px] items-center pointer-coarse:h-10",
        faded && "opacity-60",
        dim && "opacity-40",
      )}
      // A group's folder under the Ir mark at the top, its name under "Iridium" (the user, 2026-11-08).
      style={{ paddingLeft: top ? 8 : depth * STEP } as CSSProperties}
      {...extra}
    >
      {!top && <Chevron state={chevron} onClick={onChevron} />}
      {icon && <span className={cn("grid shrink-0 place-items-center", face ? "mr-2.5 size-9" : top ? "mr-2 w-[18px]" : "mr-2 w-4", !face && two && "h-5 pointer-coarse:h-[23px]")}>{icon}</span>}
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-center">
          <span
            className={cn(
              "min-w-0 flex-1",
              reveal ? "text-md" : "text-base pointer-coarse:text-md",
              two ? "flex items-baseline leading-5 pointer-coarse:leading-[23px]" : "truncate",
              "text-ink",
            )}
          >
            {label}
          </span>
          {end && <span className="ml-2 flex shrink-0 items-center">{end}</span>}
        </span>
        {two && <span className="block truncate text-sm text-ink-3">{sub}</span>}
      </span>
    </div>
  );
}

/** The line where a dragged row goes (reorder.ts): one for the list, gliding from row to row as
 *  the mouse moves, fading in where it first shows and out where it was dropped, while the rows
 *  glide to their new places (useMoves). */
function DropLine({ list }: { list: RefObject<HTMLDivElement | null> }) {
  const over = useOver();
  const [at, setAt] = useState({ x: 0, y: 0, w: 0, glide: false });
  const was = useRef<Over | null>(null);
  useLayoutEffect(() => {
    const el = over && list.current?.querySelector<HTMLElement>(`[data-place="${CSS.escape(over.line)}"]`);
    if (el) {
      const pad = parseFloat(getComputedStyle(el).paddingLeft) || 0;
      setAt({ x: el.offsetLeft + pad, y: el.offsetTop + (over.edge === "bottom" ? el.offsetHeight : 0) - 1, w: el.offsetWidth - pad, glide: was.current !== null });
    }
    was.current = over;
  }, [over, list]);
  return (
    <div
      aria-hidden
      className={cn("pointer-events-none absolute top-0 left-0 z-10 h-0.5 rounded-full bg-ink-2 duration-(--dur-2) ease-(--ease-out) motion-reduce:transition-none", at.glide ? "transition-[transform,width,opacity]" : "transition-opacity")}
      style={{ transform: `translate(${at.x}px, ${at.y}px)`, width: at.w, opacity: over ? 1 : 0 }}
    />
  );
}

/** A group's row; its menu (right click, long-press): its sessions archived, as a folder's (the
 *  user, 2026-11-08: a group is a folder now), rename, its path copied, open or folded, and the
 *  sidebar's view (显示方式: 平铺, 层级; kumo, 2026-11-30). 未归类 itself (id 0): its sessions
 *  archived. suffix: after its name, in grey, what tells it from another of its name (flat view).
 *  depth: drawn under another group, a step in there as a folder is (nested view); lane: the rows
 *  it is dragged among ("" those at the top). */
function WsRow({ flip, id, name, suffix, depth, lane, view, root, sessions, hung, machine, remote, folders, open, onToggle, foldBack, newSub, end, wkey, place }: { flip: string; id: number; name: string; suffix?: string; depth?: number; lane: string; view: SidebarView; root: string; sessions: Session[]; hung: Session[]; machine?: Machine; remote?: boolean; folders?: boolean; open: boolean; onToggle: () => void; foldBack?: () => void; newSub?: () => void; end: ReactNode; wkey: string; place: (key: string, target: string, edge: Edge) => void }) {
  const machines = useMachines();
  const me = useMe().data;
  const real = id !== 0 && manages(me);
  const [at, setAt] = useMenuAt();
  const [renaming, setRenaming] = useState(false);
  // Held and moved: dragged among all groups' rows, as with a mouse (reorder.ts touchDrag).
  const movable = real && !renaming;
  const lp = useLongPress((p) => setAt({ x: p.x, y: p.y }), { onHeldMove: movable ? (row, from, pid) => (setAt(null), touchDrag({ kind: "ws", id: wkey, lane }, row, from, pid)) : undefined });
  const anchor = usePointAnchor(at);
  const failed = (e: unknown) => toast(t("err.action"), { error: true, description: errText(e) });
  // The group's voice, its way in (kumo, 2026-11-16).
  const voice = useVoiceItem(id);
  // Its colour tag, as a folder's (its folder's mark): here only, a colour going on a folder of
  // this machine (kumo, 2026-11-26).
  const color = useFolderColors()[root];
  const tags: Tags | undefined = id > 0 && !remote ? { value: color, set: (c) => void api.markFolder(root, { color: c as Color }).catch(failed) } : undefined;
  const items = [
    ...(id > 0 ? [voice] : []),
    // Those hung under its sessions go with them (the server's cascade): counted, not sent. The way
    // a group at another machine is no longer listed (the user, 2026-11-10).
    ...(sessions.length
      ? [{ icon: <Archive size={15} />, label: t("menu.archiveHere", { n: sessions.length + hung.length }), sure: t("menu.archiveSure"), run: () => void patchSessions(sessions.map((s) => s.id), { archived: true }).then(() => toast(t("toast.archived")), failed) }]
      : []),
    // What was opened of its folded sessions, folded again (the user, 2026-11-22).
    ...(foldBack ? [{ icon: <ListCollapse size={15} />, label: t("menu.foldSessions"), run: foldBack }] : []),
    ...(newSub ? [{ icon: <FolderPlus size={15} />, label: t("new.subFolder"), run: newSub }] : []),
    ...(real
      ? [
          { icon: <Pencil size={15} />, label: t("menu.rename"), run: () => setRenaming(true) },
          { icon: <Copy size={15} />, label: t("menu.copyPath"), run: () => void navigator.clipboard.writeText(shownPath(root, machines).real).then(() => toast(t("toast.copied")), failed) },
          // Taken apart at its folder, its subfolders groups of their own (the user, 2026-11-09).
          ...(folders ? [{ icon: <Ungroup size={15} />, label: t("menu.split"), run: () => void api.patchGuild(id, { split: true }).then(() => toast(t("toast.split", { ws: name })), failed) }] : []),
        ]
      : []),
  ];
  // The sidebar's view, mine (prefs.ts): one picked of two, no word after either, nothing said
  // as it changes (kumo, 2026-11-30).
  const viewPick = (
    <Menu.Group style={{ "--i": items.length } as CSSProperties} className={cn("flex flex-col", items.length > 0 && "mt-1.5 border-t border-edge pt-1.5")}>
      <Menu.GroupLabel className={MENU_LABEL}>{t("menu.view")}</Menu.GroupLabel>
      <Menu.RadioGroup value={view} onValueChange={(v) => setSidebarView(v as SidebarView)} className="flex flex-col">
        {(["flat", "nested"] as const).map((v) => (
          <Menu.RadioItem key={v} value={v} closeOnClick className={MENU_PICK}>
            <span className="flex-1">{t(v === "flat" ? "menu.viewFlat" : "menu.viewNested")}</span>
            <Menu.RadioItemIndicator className="text-ink">
              <Check size={14} />
            </Menu.RadioItemIndicator>
          </Menu.RadioItem>
        ))}
      </Menu.RadioGroup>
    </Menu.Group>
  );
  // Dragged among the groups' rows beside it (all at the top; those under the same group, nested),
  // by its key (tree.ts WsNode.key).
  const dim = useDragged("ws", wkey);
  const dragging = movable
    ? {
        draggable: fine(),
        onDragStart: (e: React.DragEvent) => {
          e.dataTransfer.setData("text/plain", name);
          // Dropped on a chat: the group named there (chat.tsx), so a copy too.
          if (id) e.dataTransfer.setData(PLACE_DRAG, JSON.stringify({ path: root, name }));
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
        depth={depth ?? 0}
        flip={flip}
        // No chevron, on a phone either (the user, 2026-11-08): its sessions shown under it, or not.
        expanded={open}
        // At the top: its folder at the far left, its name a size up; under another group, a step
        // in as a folder there is.
        reveal={depth === undefined}
        icon={<WsMark open={open} remote={!!remote} color={color} />}
        onClick={() => !renaming && onToggle()}
        label={
          renaming ? (
            <WsRename id={id} name={name} done={() => setRenaming(false)} />
          ) : (
            <span className="flex min-w-0 items-center">
              <span className="truncate font-medium">{name}</span>
              {suffix && <span className="ml-1.5 min-w-0 shrink-0 truncate text-sm text-ink-3">{suffix}</span>}
              {/* At another machine: its Bot's face after the name, its link said at the head. */}
              {machine && (
                <Tip label={machine.name} side="bottom">
                  <span className="ml-2 inline-flex shrink-0">
                    <MachineFace m={machine} size={16} className={cn(!machine.online && "opacity-50 grayscale")} />
                  </span>
                </Tip>
              )}
            </span>
          )
        }
        end={end && !renaming && <span className="flex items-center" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>{end}</span>}
        dim={dim}
        extra={{ ...lp, onContextMenu: (e: React.MouseEvent) => !lp.onContextMenu(e) && own(e) && (e.preventDefault(), setAt({ x: e.clientX, y: e.clientY })), onClickCapture: lp.onClickCapture, ...dragging }}
      />
      <Menu.Root open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
        <MenuPortal>
          <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
            {/* No 删除 (the user, 2026-11-08): a group is the folder its sessions are in; it goes
                once none is shown. */}
            <MenuItems items={items} foot={viewPick} tags={tags} />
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
  return <>{sp.m ? sp.label : tilde(path)}</>;
}

function WsMark({ open, remote, color }: { open: boolean; remote: boolean; color?: Color }) {
  return <FolderMark open={open} remote={remote} color={color} className="text-ink-2" />;
}

/** My favorites' row (favorites.ts): open or folded; a session dropped on it goes first among
 *  them; its menu (right click, long-press) its colour tag, mine alone (kumo, 2026-11-26), the
 *  bookmark tinted as a folder is. */
function FavHead({ open, onToggle, first }: { open: boolean; onToggle: () => void; first: string }) {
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
        extra={{
          ...lp,
          onContextMenu: (e: React.MouseEvent) => !lp.onContextMenu(e) && own(e) && (e.preventDefault(), setAt({ x: e.clientX, y: e.clientY })),
          onClickCapture: lp.onClickCapture,
          ...dropTarget("ws", FAV, FAV_HEAD, () => {}, { kind: "s", lane: ANY, line: dropMark({ kind: "ws", id: FAV, lane: FAV_HEAD }), edge: "bottom", drop: (d) => placeFavorite(d.id, first, "top") }),
        }}
      />
      <Menu.Root open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
        <MenuPortal>
          <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
            <MenuItems
              items={[
                { icon: <Pencil size={15} />, label: t("menu.rename"), run: () => setRenaming(true) },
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
      className="no-ring h-6 w-full min-w-0 rounded-sm bg-fill px-1.5 text-md font-medium"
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
      className="no-ring h-6 w-full min-w-0 rounded-sm bg-fill px-1.5 text-md font-medium"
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
 *  2026-11-27), 99+ past 99. */
function RowFace({ s, group, solo, unread, quiet }: { s: Session; group?: { id: string; agent: Agent }[]; solo?: { id: string; agent: Agent }; unread: number; quiet: boolean }) {
  const logo = group ? <FaceStack members={group} size={36} /> : solo ? <Face id={solo.id} agent={solo.agent} size={36} logo={20} low /> : <Logo agent={s.agent} size={20} />;
  return (
    <span className={cn("relative grid size-9 place-items-center rounded-full", !group && "g-disc")}>
      <Face id={s.id} agent={solo?.agent ?? s.agent} size={36} none={logo} className="place-items-center" low channel />
      {unread > 0 && (
        <span
          className={cn("g-pop absolute -top-1 -right-1.5 grid h-4 min-w-4 place-items-center rounded-full px-1 text-[10px] leading-none font-semibold tabular-nums", quiet ? "bg-ink-4" : "bg-err")}
          style={{ color: "rgb(255 255 255 / 0.92)", boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}
        >
          {badge(unread)}
        </span>
      )}
    </span>
  );
}

// Small data: URLs of this Iridium's favorited sessions' faces (by their versioned URL), so
// another Iridium's sidebar shows the channel's or agent's real face without cross-origin cookies.
const favFaceCache = new Map<string, string>();
const favFaceLoading = new Set<string>();
function readFavFace(src: string, done: () => void): string {
  const hit = favFaceCache.get(src);
  if (hit !== undefined) return hit;
  if (favFaceLoading.has(src) || typeof fetch !== "function" || typeof createImageBitmap !== "function") return "";
  favFaceLoading.add(src);
  void fetch(src)
    .then((r) => (r.ok ? r.blob() : null))
    .then(async (blob) => {
      if (!blob) return "";
      const bmp = await createImageBitmap(blob);
      try {
        const s = Math.min(bmp.width, bmp.height);
        const cv = document.createElement("canvas");
        cv.width = 72;
        cv.height = 72;
        cv.getContext("2d")?.drawImage(bmp, (bmp.width - s) / 2, (bmp.height - s) / 2, s, s, 0, 0, 72, 72);
        const out = cv.toDataURL("image/webp", 0.82);
        return out.startsWith("data:image/") ? out : cv.toDataURL("image/jpeg", 0.82);
      } finally {
        bmp.close();
      }
    })
    .then((data) => {
      favFaceCache.set(src, data);
      if (data) done();
    })
    .catch(() => favFaceCache.set(src, ""))
    .finally(() => favFaceLoading.delete(src));
  return "";
}

/** The versioned face URL of session s (channel's own, else solo agent's, else session's), or ""
 *  when the server says it has none. */
function favFaceUrl(s: Session, faces: Record<string, string> | undefined, count: number): string {
  const ch = faces?.[`c:${s.id}`];
  if (ch) return `/v1/internal/channels/${encodeURIComponent(s.id)}/avatar?of=channel&v=${ch}`;
  const soloId = s.bare && s.agents?.length === 1 ? s.agents[0]!.session : s.id;
  const own = faces?.[soloId];
  if (own) return `/v1/internal/channels/${encodeURIComponent(soloId)}/avatar?v=${own}`;
  if (ch === "" && own === "") return "";
  if (ch !== "") return `/v1/internal/channels/${encodeURIComponent(s.id)}/avatar?of=channel&v=n${count}`;
  return "";
}

/** This Iridium's favorites told to the desktop app (crossfav.ts), as their rows show them: again
 *  as they change, or what is unread does. Nothing in a browser. */
function useTellFavs(favs: Session[]) {
  const inApp = !!useApp();
  const faces = useCarried<Record<string, string>>("faces");
  const avatars = useCarried<number>("avatars") ?? 0;
  const [tick, setTick] = useState(0);
  useEffect(() => onUnread(() => setTick((n) => n + 1)), []);
  useEffect(() => {
    if (!inApp) return;
    const bump = () => setTick((n) => n + 1);
    tellFavs(
      favs.map((s) => {
        const speaker = s.last?.nick || s.agents?.find((a) => a.session === s.id)?.nick || agentName(s.agent);
        const at = atOf(s.id);
        const src = favFaceUrl(s, faces, avatars);
        const face = src ? readFavFace(src, bump) : "";
        return {
          id: s.id,
          title: titleOf(s),
          untitled: untitled(s) || undefined,
          agent: s.agent,
          status: lampOf(s),
          unread: unreadOf(s.id),
          quiet: isQuiet(s.id) || undefined,
          at: at ? (at.everyone ? "all" : "me") : undefined,
          line: s.last ? (s.last.role === "user" ? (saidNow(s.last, s) ?? "") : `${speaker}: ${s.last.text}`) : s.bare ? "" : agentName(s.agent),
          updatedAt: s.updatedAt,
          color: s.color || undefined,
          face: face || undefined,
        } satisfies FavItem;
      }),
    );
  });
  void tick;
}

/** Another Iridium's face, as a machine's is after a row's name (MachineFace): its own, else its
 *  name's first letter. */
function ServerFace({ srv, size = 14, className }: { srv: FavServer; size?: number; className?: string }) {
  return srv.face ? (
    <img src={srv.face} alt="" width={size} height={size} className={cn("shrink-0 rounded-full object-cover", className)} />
  ) : (
    <span className={cn("grid shrink-0 place-items-center rounded-full bg-fill-2 text-[9px] leading-none font-semibold text-ink-2", className)} style={{ width: size, height: size }}>
      {srv.local ? "Ir" : [...srv.title][0]?.toUpperCase()}
    </span>
  );
}

/** A favorite of another Iridium (crossfav.ts), as a session's row is drawn (SessionRow): its
 *  agent's mark, its unread count on it, its name with its Iridium's face after it, who said what
 *  last, its time or its lamp. Pressed, it is shown beside this list (the app's assemble.go);
 *  its menu: 打开, 在新窗口打开, 取消收藏 (taken off that Iridium's favorites). Dragged among the
 *  favorites, it moves there. */
function CrossRow({ k, item, srv, place }: { k: string; item: FavItem; srv: FavServer; place: (dragged: string, target: string, edge: Edge) => void }) {
  useLang();
  const now = useMinute();
  const [menuAt, setMenuAt] = useMenuAt();
  const anchor = usePointAnchor(menuAt);
  const server = keyServer(k);
  const id = keyId(k);
  const busy = BUSY.has(item.status);
  const fresh = item.unread > 0 && (!item.quiet || !!item.at) && item.status === "idle";
  const when = item.updatedAt > 0 && <span className={cn("text-xs whitespace-nowrap tabular-nums", fresh ? "font-medium text-ink" : "text-ink-4")}>{ago(item.updatedAt, now, true)}</span>;
  const dim = useDragged("s", k);
  const items: MenuItem[] = [
    { icon: <ChevronRight size={15} />, label: t("menu.openHere"), run: () => crossAsk("open", server, id) },
    { icon: <Copy size={15} />, label: t("menu.openWindow"), run: () => crossAsk("away", server, id) },
    { icon: <BookmarkMinus size={15} />, label: t("menu.unfavorite"), run: () => crossAsk("drop", server, id) },
  ];
  return (
    <>
      <Row
        depth={0}
        flip={`fav:${k}`}
        selected={false}
        onClick={() => crossAsk("open", server, id)}
        aria={`${item.title}, ${srv.title}${item.unread ? `, ${t("status.unreadCount", { n: badge(item.unread) })}` : ""}`}
        icon={
          <span className="relative grid size-9 place-items-center rounded-full g-disc">
            {item.face ? <img src={item.face} alt="" draggable={false} className="size-9 rounded-full object-cover" /> : <Logo agent={item.agent as Agent} size={20} />}
            {item.unread > 0 && (
              <span
                className={cn("g-pop absolute -top-1 -right-1.5 grid h-4 min-w-4 place-items-center rounded-full px-1 text-[10px] leading-none font-semibold tabular-nums", item.quiet && !item.at ? "bg-ink-4" : "bg-err")}
                style={{ color: "rgb(255 255 255 / 0.92)", boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}
              >
                {badge(item.unread)}
              </span>
            )}
          </span>
        }
        label={
          <span className="flex min-w-0 items-baseline">
            <Marked color={item.color}>{item.untitled ? <span className="text-ink-3">{item.title}</span> : item.title}</Marked>
            <Tip label={srv.title} side="bottom">
              <ServerFace srv={srv} className="ml-1.5 -translate-y-[1.5px] self-center" />
            </Tip>
          </span>
        }
        end={busy || item.status !== "idle" ? <Lamp status={item.status} /> : when || undefined}
        sub={item.at ? <><span className="text-err">{t(item.at === "all" ? "row.atAll" : "row.atMe")}</span>{item.line ? ` ${item.line}` : ""}</> : item.line}
        face
        dim={dim}
        extra={{
          onContextMenu: (e: React.MouseEvent) => {
            if (!own(e)) return;
            e.preventDefault();
            setMenuAt({ x: e.clientX, y: e.clientY });
          },
          draggable: fine(),
          onDragStart: (e: React.DragEvent) => {
            e.dataTransfer.setData("text/plain", item.title);
            e.dataTransfer.effectAllowed = "move";
            startDrag({ kind: "s", id: k, lane: FAV }, e.currentTarget as HTMLElement);
          },
          onDragEnd: endDrag,
          ...dropTarget("s", k, FAV, (d: Dragged, edge) => place(d.id, k, edge), undefined, true),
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

/** Drawn again only as its props change, not with every draw of the list: a page of the phone's
 *  sheet turned drew every row, its menu and its tip, again (the user, 2026-11-08). */
const SessionRow = memo(function SessionRow({ s, where, depth, flip, selected, onSelect, chatCode, kidsAt, asked, machineShown, lane, anyLane, place, pinLine, pinFolder }: { s: Session; where?: string; depth: number; flip: string; selected: boolean; onSelect: (id: string) => void; chatCode: () => void; kidsAt?: boolean; asked?: boolean; machineShown?: boolean; lane?: string; anyLane?: boolean; place?: (id: string, target: Session, edge: Edge, lane: string) => void; pinLine?: string; pinFolder?: (path: string, lane: string) => void }) {
  useLang();
  const machines = useMachines();
  const unread = useUnread(s.id);
  const quiet = useQuiet(s.id);
  // A message I have not read names me (docs/channels.md "有人 @ 我").
  const at = useAt(s.id);
  const now = useMinute();
  const title = titleOf(s);
  // A confirmation its agent asked for waits on you too, while it is not at work.
  // A channel's agents (one or several): its lamp is theirs, lit while any of them works.
  const ags = s.agents;
  const multi = isMulti(s) ? ags! : undefined;
  // Those of the list alone: the row is drawn again as one of them changes, not as any row does.
  const agIds = useMemo(() => ags?.map((a) => a.session), [ags]);
  const allMembers = useListed(agIds);
  const members = multi ? allMembers : undefined;
  const soloRow = s.bare && ags?.length === 1 ? ags[0] : undefined;
  const soloAgent = soloRow ? (allMembers?.[0]?.agent ?? soloRow.agent ?? s.agent) : undefined;
  const solo = soloRow && soloAgent ? { id: soloRow.session, agent: soloAgent } : undefined;
  // Its channel's other agents at work, or its subagents (no rows of their own, kumo 2026-11-15):
  // its lamp says so.
  const base = channelLamp(lampOf(s), [...(allMembers ?? []).flatMap((m) => (m && m.id !== s.id ? [lampOf(m)] : [])), ...(kidsAt ? (["running"] as const) : [])]);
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
  const when = s.updatedAt > 0 && !s.archived && (
    <span aria-hidden={busy || undefined} className={cn("text-xs whitespace-nowrap tabular-nums transition-colors duration-(--dur-2)", fresh ? "font-medium text-ink" : "text-ink-4")}>
      {ago(s.updatedAt, now, true)}
    </span>
  );
  // Under its name, who last spoke and what (the user, 2026-11-13): you, a person by name, its
  // agent by its nick, else its kind; nothing said yet, its agents.
  const nicks = multi?.map((a) => a.nick).filter(Boolean).join(" · ");
  // A channel of no agent of its own: the agent that spoke there, by its nick (s.last.nick).
  const speaker = s.last?.nick || s.agents?.find((a) => a.session === s.id)?.nick || agentName(solo?.agent ?? s.agent);
  const line = s.last ? (s.last.role === "user" ? saidNow(s.last, s) : `${speaker}: ${s.last.text}`) : nicks || (solo ? agentName(solo.agent) : s.bare ? "" : agentName(s.agent));
  const [menuAt, setMenuAt] = useMenuAt();
  // Its menu made as it is first opened (ui.tsx useEver), not shut with every row of the list.
  const menuEver = useEver(menuAt !== null);
  const [renaming, setRenaming] = useState(false);
  const rest = useRef<number | undefined>(undefined);
  // Held and moved: dragged among those beside it, as with a mouse (reorder.ts touchDrag).
  const lp = useLongPress((p) => setMenuAt({ x: p.x, y: p.y }), { onHeldMove: lane && place && !renaming ? (row, from, pid) => (setMenuAt(null), touchDrag({ kind: "s", id: s.id, lane }, row, from, pid)) : undefined });
  const hover = {
    onPointerMove: (e: React.PointerEvent) => {
      lp.onPointerMove(e);
      if (e.pointerType !== "mouse") return;
      clearTimeout(rest.current);
      rest.current = window.setTimeout(() => (chatCode(), ahead(s.id)), 100);
    },
    onPointerLeave: () => (clearTimeout(rest.current), behind()),
    onPointerDown: (e: React.PointerEvent) => {
      lp.onPointerDown(e);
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
  const trusted = useTrusted();
  const mark = s.archived && trusted ? (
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
  const machine = useMachine(s.machine);
  const remote = !!s.machine && !s.subagent && !machineShown;
  // Gone a moment (a proxy's cut, a Mac waking) is not shown as gone (machines.tsx useLate).
  const away = useLate(!!s.offline) && !busy;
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
        onClick={() => !renaming && !s.id.startsWith(MAKING) && onSelect(s.id)}
        faded={s.archived}
        aria={`${title}, ${told}${s.color ? `, ${t("color.tagged", { color: t(`color.${s.color}`) })}` : ""}${unread ? `, ${t("status.unreadCount", { n: badge(unread) })}` : ""}${at ? `, ${t(at.everyone ? "row.atAll" : "row.atMe")}` : ""}${quiet ? `, ${t("menu.quiet")}` : ""}`}
        icon={
          <Tip label={[multi ? multi.map((a, i) => `${agentName(members?.[i]?.agent ?? a.agent ?? s.agent)} ${a.nick ?? ""}`.trim()).join(", ") : agentName(solo?.agent ?? s.agent), machine?.name, s.subagent && t("row.subagent"), away ? t("status.offline") : status !== "idle" && told].filter(Boolean).join(" · ")} side="bottom">
            <span className="relative grid">
              <RowFace s={s} group={multi?.map((a, i) => ({ id: a.session, agent: members?.[i]?.agent ?? a.agent ?? s.agent }))} solo={solo} unread={unread} quiet={(quiet && !at) || !!s.archived} />
              {remote && <CloudBadge label={machine?.name ?? t("nav.remoteFolder")} />}
              {/* A subagent: no word for it, a small agent badge on the logo's corner (the user, 2026-11-06). */}
              {s.subagent && (
                <span role="img" aria-label={t("row.subagent")} className="absolute -right-0.5 -bottom-0.5 grid size-[13px] place-items-center rounded-full text-ink-2" style={{ background: "var(--row-bg, var(--paper))" }}>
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
              <Marked color={s.color}>{untitled(s) ? <span className="text-ink-3">{title}</span> : title}</Marked>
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
        sub={at ? <><span className="text-err">{t(at.everyone ? "row.atAll" : "row.atMe")}</span>{line ? ` ${line}` : ""}</> : line}
        face
        dim={dim}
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
      className={cn("no-ring h-6 w-full min-w-0 rounded-sm bg-fill px-1.5 text-base", className)}
    />
  );
}

/** A session's actions: pin, rename, stop its agent while it works, archive; restore an archived
 *  one. */
export function sessionActions(s: Session, rename: () => void, trusted = true): { icon: ReactNode; label: string; run: () => void }[] {
  const run = (f: () => Promise<unknown>, done?: string) => () =>
    void f().then(
      () => done && toast(done),
      (e) => toast(t("err.action"), { error: true, description: errText(e) }),
    );
  // A basic login changes nothing of a channel (docs/api.md "身份"): its own 收藏, 标为已读 and 免打扰,
  // the ID.
  if (!trusted)
    return [
      ...(!s.archived || isFavorite(s.id) ? [isFavorite(s.id) ? { icon: <BookmarkMinus size={15} />, label: t("menu.unfavorite"), run: () => setFavorite(s.id, false) } : { icon: <Bookmark size={15} />, label: t("menu.favorite"), run: () => setFavorite(s.id, true) }] : []),
      ...(unreadOf(s.id) > 0 || atOf(s.id) ? [{ icon: <CheckCheck size={15} />, label: t("menu.markRead"), run: run(() => markRead(s.id)) }] : []),
      { icon: <Moon size={15} />, label: t(isQuiet(s.id) ? "menu.unquiet" : "menu.quiet"), run: () => setQuiet(s.id, !isQuiet(s.id)) },
      { icon: <Copy size={15} />, label: t("menu.copyId"), run: run(() => navigator.clipboard.writeText(s.id), t("toast.copied")) },
    ];
  // Archive first, the one most used (the user, 2026-11-06).
  return [
    s.archived
      ? { icon: <ArchiveRestore size={15} />, label: t("menu.unarchive"), run: run(() => patchSessions(s.id, { archived: false })) }
      : { icon: <Archive size={15} />, label: t("menu.archive"), run: run(() => patchSessions(s.id, { archived: true }), t("toast.archived")) },
    // 收藏 (favorites.ts): one not archived, or one favoured to take it off.
    ...(!s.archived || isFavorite(s.id) ? [isFavorite(s.id) ? { icon: <BookmarkMinus size={15} />, label: t("menu.unfavorite"), run: () => setFavorite(s.id, false) } : { icon: <Bookmark size={15} />, label: t("menu.favorite"), run: () => setFavorite(s.id, true) }] : []),
    s.pinned ? { icon: <PinOff size={15} />, label: t("menu.unpin"), run: run(() => patchSessions(s.id, { pinned: false })) } : { icon: <Pin size={15} />, label: t("menu.pin"), run: run(() => patchSessions(s.id, { pinned: true })) },
    // 标为已读 (otae, 2026-11-30): what is unread in it, or names me there, read on every device.
    ...(unreadOf(s.id) > 0 || atOf(s.id) ? [{ icon: <CheckCheck size={15} />, label: t("menu.markRead"), run: run(() => markRead(s.id)) }] : []),
    { icon: <Moon size={15} />, label: t(isQuiet(s.id) ? "menu.unquiet" : "menu.quiet"), run: () => setQuiet(s.id, !isQuiet(s.id)) },
    { icon: <Pencil size={15} />, label: t("menu.rename"), run: rename },
    { icon: <Copy size={15} />, label: t("menu.copyId"), run: run(() => navigator.clipboard.writeText(s.id), t("toast.copied")) },
    ...(s.live && WORKING.has(s.status) ? [{ icon: <Square size={14} />, label: t("menu.stop"), run: run(() => api.stop(s.id), t("toast.stopped")) }] : []),
  ];
}

/** 全部已读 (otae, 2026-11-30): every channel I see read to its end, on every device; pressed twice
 *  (docs/前端设计规范.md "确认在原处"). In the top bar's ⋯, the chat's and the empty pane's. */
export function allReadItem(): MenuItem {
  return { icon: <CheckCheck size={15} />, label: t("menu.allRead"), sure: t("menu.allReadSure"), run: () => void markAllRead().catch((e) => toast(t("err.action"), { error: true, description: errText(e) })) };
}

/** A session's colour tag, set from its menu: a trusted person's (none for a basic login). */
export function sessionTags(s: Session, trusted = true): Tags | undefined {
  if (!trusted) return undefined;
  return { value: s.color, set: (c) => void patchSessions(s.id, { color: c as Color }).catch((e) => toast(t("err.action"), { error: true, description: errText(e) })) };
}

/** A folder's row in a workspace: its name, the "+" for a session in it; its menu (right click,
 *  long-press): a session here, its path copied, open or folded, its sessions archived, its colour
 *  tag. */
function FolderRow({ f, depth, label, hung, open, onToggle, foldBack, newSub, plus, lane, place, pin }: { f: FolderNode; depth: number; label: ReactNode; hung: Session[]; open: boolean; onToggle: () => void; foldBack?: () => void; newSub?: () => void; plus: ReactNode; lane: string; place: (path: string, target: FolderNode, edge: Edge, lane: string) => void; pin: (path: string, on: boolean) => void }) {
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
  const tags: Tags = { value: color, set: (c) => void api.markFolder(f.path, { color: c as Color }).catch(failed) };
  // Archive first, as in a session's menu (the user, 2026-11-06); those of the folders in it too
  // (the user, 2026-11-10).
  const all = folderSessions(f);
  const items = [
    ...(all.length
      ? [{ icon: <Archive size={15} />, label: t("menu.archiveHere", { n: all.length + hung.length }), sure: t("menu.archiveSure"), run: () => void patchSessions(all.map((s) => s.id), { archived: true }).then(done(t("toast.archived")), failed) }]
      : []),
    ...(foldBack ? [{ icon: <ListCollapse size={15} />, label: t("menu.foldSessions"), run: foldBack }] : []),
    ...(newSub ? [{ icon: <FolderPlus size={15} />, label: t("new.subFolder"), run: newSub }] : []),
    { icon: <Copy size={15} />, label: t("menu.copyPath"), run: () => void navigator.clipboard.writeText(shownPath(f.path, machines).real).then(done(t("toast.copied")), failed) },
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
        onClick={onToggle}
        // No chevron: the folder itself is open or shut (the user, 2026-11-06).
        icon={<FolderMark open={open} color={color} remote={remotePath(f.path)} />}
        label={label}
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
  const trusted = useTrusted();
  const items = sessionActions(s, rename, trusted);
  const anchor = usePointAnchor(at);
  return (
    <Menu.Root open={at !== null} onOpenChange={(o) => !o && close()}>
      <MenuPortal>
        <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
          <MenuItems items={items} tags={sessionTags(s, trusted)} />
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

/** A colour tag and how to set it ("" takes it off). */
export type Tags = { value?: Color; set: (c: Color | "") => void };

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
export function MenuItems({ lead = [], items, tags, children, foot, label, finalFocus = false, className }: {
  lead?: MenuItem[];
  items: MenuItem[];
  tags?: Tags;
  children?: ReactNode;
  foot?: ReactNode;
  label?: string;
  finalFocus?: Menu.Popup.Props["finalFocus"];
  /** More of its surface's classes (the chat bar's ⋯: wider). */
  className?: string;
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
  return (
    <Menu.Popup aria-label={label} finalFocus={finalFocus} className={cn("g-unfold glass thick float no-bar max-h-(--available-height) max-w-[calc(100vw-16px)] min-w-48 overflow-y-auto rounded-lg p-1.5 text-ink outline-none", className)}>
      <div className="g-stagger flex flex-col">
        {lead.map(item)}
        {children}
        {items.map((it, i) => item(it, lead.length + i))}
        {foot}
        {tags && <TagDots tags={tags} i={lead.length + items.length + (foot ? 1 : 0)} />}
      </div>
    </Menu.Popup>
  );
}

/** The menu's foot: a hairline, then the seven colour dots in a row. One press tags it and shuts
 *  the menu; the dot of its own colour is ringed and checked, and a press on it takes the tag off. */
function TagDots({ tags, i }: { tags: Tags; i: number }) {
  return (
    <div role="group" aria-label={t("color.tags")} style={{ "--i": i } as CSSProperties} className={cn("flex items-center justify-between gap-0.5 px-1", i > 0 ? "mt-1.5 border-t border-edge pt-1.5" : "py-0.5")}>
      {COLORS.map((c) => {
        const on = tags.value === c;
        const name = t(`color.${c}`);
        return (
          <Menu.Item
            key={c}
            onClick={() => tags.set(on ? "" : c)}
            aria-label={on ? t("color.off", { color: name }) : t("color.tagged", { color: name })}
            className="group/tag grid size-7 cursor-default place-items-center rounded-full outline-none select-none data-highlighted:g-picked-in pointer-coarse:size-9"
          >
            <span
              className={cn(
                "grid size-3.5 place-items-center rounded-full transition-[scale,box-shadow] duration-(--dur-2) ease-(--ease-spring) group-active/tag:scale-90 motion-safe:group-data-highlighted/tag:scale-115 pointer-coarse:size-4.5",
                on && "shadow-[0_0_0_1.5px_var(--paper),0_0_0_3px_currentColor]",
              )}
              style={{ background: colorVar(c), color: colorVar(c) }}
            >
              {on && <Check size={10} strokeWidth={3.5} className="g-pop text-on-ink" />}
            </span>
          </Menu.Item>
        );
      })}
    </div>
  );
}

/** A session's name, its colour tag a highlighter's stroke over it, the whole height of the
 *  letters, light (the user, 2026-11-06): drawn left to right as it is given, wiped back off in its
 *  colour as it is taken off (styles.css .tag-mark). */
export function Marked({ color, children }: { color?: Color; children: ReactNode }) {
  const last = useRef(color);
  if (color) last.current = color;
  const shown = color ?? last.current;
  return (
    <span data-on={color ? "" : undefined} className="tag-mark -mx-1 min-w-0 truncate px-1" style={shown ? ({ "--mark": `color-mix(in oklch,${colorVar(shown)} 32%,#0000)` } as CSSProperties) : undefined}>
      {children}
    </span>
  );
}

/** The list empty: no sessions, or none come yet because the stream is down (not that there are none). */
function Empty() {
  const listed = useList() !== undefined;
  const down = useLink().live === false;
  // The file browser to make one in: a trusted person's (docs/api.md "身份").
  const trusted = useTrusted();
  if (!listed && !down) return null;
  return (
    <div className="g-fade flex flex-col items-center gap-3 px-2 pt-10 text-center text-sm text-ink-3">
      {t(listed ? "nav.empty" : "nav.offline")}
      {/* No row to press a "+" on: the file browser, 在此新建 in it (kumo, 2026-11-25). */}
      {listed && trusted && (
        <FileBrowserTrigger place={{ path: "" }} className="g-press flex h-8 items-center gap-1.5 rounded-md bg-fill px-3 text-sm text-ink-2 hover:g-picked hover:text-ink pointer-coarse:h-10">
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
