// The layout (plan "网页"): one main pane, the chat, on a computer and on a phone alike (the user,
// 2026-11-06). On a computer the sidebar always stands beside it, as wide as it is dragged; a window
// too narrow for both is a phone's, its sidebar a sheet from the foot in the composer's place
// (sheet.tsx), brought from the chat's ⋯ menu or by a swipe up. The settings are one window over the
// page, as the usage's (manage.tsx; kumo, 2026-12-07); on a computer a small panel rises from the me
// key at the sidebar's foot with what is changed often (settings.tsx). The jump box
// (⌘K) opens in the sidebar, not over the page. The chat, the settings and the jump box come only as
// they are opened, or the page is idle: the first screen stays light.
import { AppKey, AppLead, AppName, AppTell, WinKeys } from "./appkey";
import { Dialog } from "@base-ui/react/dialog";
import { Menu } from "@base-ui/react/menu";
import { Toast } from "@base-ui/react/toast";
import { Tooltip } from "@base-ui/react/tooltip";
import { BarChart3, Ellipsis, Gamepad2, Settings, VenetianMask } from "lucide-react";
import { lazy, memo, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ComponentType, type CSSProperties } from "react";
import { queryClient } from "./api/client";
import { programsQ } from "./programs";
import type { Need, Workspace } from "./api/types.gen";
import { firstScreen, mayPrefetch} from "./chats";
import { NewHere } from "./create";
import { onCreateAt, type BrowseAt } from "./places";
import { listFromDevice } from "./device/first";
import { adminBash, agentsQ, canUseHost, NO_ME, type Me, secretsQ, selfQ, useApps, useGuestFollow, useHome, useHostAccess, useMe, useSettings, useUpdate, useWorkspaces } from "./data";
import { beginDockSwap, closeWindows, FileWindow, openWindows } from "./file-window";
import { ChangelogMount } from "./home/version";
import { MobileCapsule } from "./mobilecapsule";
import type { DockExtras } from "./mobiledock";
import type { JumpBridge } from "./jump";
import { FileBrowserHandle, loadFileBrowser, warmFileBrowser } from "./filebrowser-trigger";
import { t, useLang } from "./i18n";
import { onAppTheme, painted } from "./irapp";
import { PageMenu } from "./pagemenu";
import { applyTheme, initialTheme, keepTheme, keepThemeHere, MeKey, useTellLang, type ThemePref } from "./me";
import { movesAhead, pageTurn, usePaced } from "./motion";
import { prefetch, settled } from "./prefetch";
import { rolesBoardAhead } from "./roles";
import { AgentsMount, agentsItem } from "./agentsopen";
import { openRoles, roleShown, showRole } from "./rolesopen";
import { quotaQ } from "./quota";
import { publicQ } from "./publicaccess";
import { back as stepBack, go, onTurn, needTab, openChat, openSettings, openUsage, over, quietDialog, route, useRoute, type Route, type SettingsTab } from "./route";
import { atLeft, GRIP, Sheet } from "./sheet";
import { LinkDot } from "./link";
import { PhoneIrKey } from "./irkey";
import { allReadItem, InboxKey, InboxList, MenuItems, SideKey, Sidebar } from "./sidebar";
import { keepShut, shutKept } from "./sideshut";
import { useConfirms, useList } from "./store";
import { follow, opened } from "./stream";
import { ToastList, toasts } from "./toast";
import { buildTree, flat, flatRecent, guestTree, FOLD_STEP, scratchKeys, withNodes } from "./tree";
import { sidebarMode } from "./sidebarmode";
import { useFavorites } from "./favorites";
import { NewChannelPick, usePickableGroups } from "./newchannel";
import { useNodeRows } from "./noderows";
import { usePlaces } from "./reorder";
import { SESSION_DROP } from "./chat/refs";
import { reloadAgain } from "./upgrade";
import { cn, kept, keep, params, PHONE, Tip, useEver, useMedia, useMinute, usePresence, DialogPortal, MenuPortal } from "./ui";
import TermWindow from "./tty/frame";
import { loadTermWindow, termsQ, useTermOpen } from "./tty/open";
import { watchUnread } from "./unread";
import { tellRail } from "./railstatus";
import { useOver } from "./keepover";
import { openGame, useGameOpen } from "./game/open";

/** A part that comes only as it is opened, or the page is idle. Once its code came it is drawn
 *  straight, not through lazy, whose first draw shows the fallback even with the code at hand
 *  (Rhodium #386); which of the two is picked as it mounts, for good. load fetches and runs it.
 *  Drawn again only as its props change, not with every draw of the page: a page of the phone's
 *  sheet turned drew the chat, the usage and the settings all again, and stuttered. */
function part<P extends object>(get: () => Promise<ComponentType<P>>) {
  let code: ComponentType<P> | undefined;
  let coming: Promise<ComponentType<P>> | undefined;
  // Its code not come (the server a moment away: restarting for a new build, the network gone)
  // is asked for again, a little later each time; left at the first failure the pane stayed empty
  // for good, the sidebar drawn beside it (kumo, 2026-11-24). Still not there: the page loads
  // itself again (upgrade.ts: the build may have gone, its files with it), once in 10 s.
  const again = async (): Promise<ComponentType<P>> => {
    for (let i = 0; ; i++) {
      try {
        return await get();
      } catch (e) {
        if (i >= 4) throw (reloadAgain(), e);
        await new Promise((r) => setTimeout(r, 400 * 2 ** i));
      }
    }
  };
  const load = () => (coming ??= again().then((c) => (code = memo(c) as unknown as ComponentType<P>)).catch((e) => ((coming = undefined), Promise.reject(e))));
  const Lazy = lazy(() => load().then((c) => ({ default: c })));
  function Part(p: P) {
    const [C] = useState(() => code ?? Lazy);
    return <C {...p} />;
  }
  return Object.assign(Part, { load });
}
const ChatPage = part(() => import("./chat/chat").then((m) => m.ChatPage));
// A session's record in a window over the page (上下文), whatever page
// is under it: its code comes with the chat's (chat/recordopen.ts).
const RecordWindow = part(() => import("./chat/recordwindow").then((m) => m.RecordWindow));
const SettingsPanel = part(() => import("./settings").then((m) => m.SettingsPanel));
const SettingsWindow = part(() => import("./manage").then((m) => m.SettingsWindow));
const UsagePage = part(() => import("./usage").then((m) => m.UsagePage));
const GroupEdit = part(() => import("./groupedit").then((m) => m.GroupEdit));
// The ⋯ menu's Game, over the pane (game/overlay.tsx): loaded as it is first opened.
const GameLayer = lazy(() => import("./game/overlay"));
// The home page (home/home.tsx): its own part of the code, asked for as the pane with nothing open is drawn.
const Home = lazy(() => import("./home/home").then((m) => ({ default: m.Home })));
function GameMount() {
  return useGameOpen() && (
    <Suspense fallback={null}>
      <GameLayer />
    </Suspense>
  );
}
function TermMount() {
  return useEver(useTermOpen()) && <TermWindow />;
}
const FileBrowser = part(() => loadFileBrowser().then((m) => m.default));
/** The phone sheet's top drag zone, px: covers the 28px handle strip plus top breathing room. */
const SHEET_HEAD = 56;
const Jump = part(() => import("./jump").then((m) => m.Jump));
export const loadChat = ChatPage.load;
// The address names a chat: its code and its first screen are asked for now, ahead of the first
// draw, the list and the sidebar's faces (chats.ts firstScreen).
// Not one: its code all the same, the first press not waiting for it (kumo, 2026-11-23).
{
  const at = route();
  void loadChat().catch(() => {});
  void RecordWindow.load().catch(() => {});
  if (at.name === "chat") void firstScreen(at.id);
}
/** The settings and the jump box, their code run, the settings' answers asked: once idle, or a
 *  pointer on their key. */
const loadPanels = () => {
  for (const p of [SettingsPanel, SettingsWindow, UsagePage, Jump]) void p.load().catch(() => {});
  const me = queryClient.getQueryData<Me>(["me"]);
  rolesBoardAhead();
  // The quota, which the window's kinds of agent show (host admins and above).
  if (me?.admin || canUseHost(me)) void queryClient.prefetchQuery(quotaQ);
  if (adminBash(me)) {
    void queryClient.prefetchQuery(programsQ);
    void import("./storage").then(({ storageQ }) => queryClient.prefetchQuery(storageQ));
  }
  if (me?.local && me?.admin) void queryClient.prefetchQuery(publicQ);
  // The cache's figures, which the window's 这个浏览器 shows.
  void import("./device/state").then((m) => m.ahead());
  void queryClient.prefetchQuery(agentsQ);
  void queryClient.prefetchQuery({ ...selfQ, staleTime: 30_000 });
  // The credentials' rows too: their page slid in empty and filled after. This machine's own way
  // in alone (docs/api.md "身份": GET secrets).
  if (canUseHost(me)) void queryClient.prefetchQuery(secretsQ);
};
/** The usage's key pointed at or pressed: its code, and the figures it first draws. */
const usageAhead = () => (loadPanels(), void import("./usage").then((m) => m.usageAhead()).catch(() => {}));

// Once idle, the later parts' files into the cache (vite.config.ts LATER); then their code runs from
// it, so a turn that ends fetches its chat on the list too, and the settings and the jump box open at
// once. Not after one failed: a module that failed to load stays failed in the browser.
// What the "+" popover draws (its roles), asked for once idle, apart from the files: drawn
// whole as it opens, nothing pushed in after (docs/前端设计规范.md "后到的不撑开").
// The settings' own page and what it draws too, not after every later file has come (a slow link
// took seconds for those): the me key's dialog opens at its height, not the room's and then its own.
// The quota asked again as the page is come back to and as its stream opens again (kumo,
// 2026-11-25: back after a while it showed the old windows, full ones still red, for up to a
// minute; asked each minute only while the page is in front).
if (typeof document !== "undefined") document.addEventListener("visibilitychange", () => !document.hidden && void queryClient.invalidateQueries({ queryKey: quotaQ.queryKey }));
opened.add(() => void queryClient.invalidateQueries({ queryKey: quotaQ.queryKey }));
// The roles and the quota: a non-guest's (docs/api.md "身份"), not asked for a guest.
const fullNow = () => canUseHost(queryClient.getQueryData<Me>(["me"]));
void settled().then(() => (fullNow() && (rolesBoardAhead(), void queryClient.prefetchQuery(quotaQ)), movesAhead(), void queryClient.prefetchQuery(agentsQ), void SettingsPanel.load().catch(() => {}), void queryClient.prefetchQuery({ ...selfQ, staleTime: 30_000 }), void queryClient.prefetchQuery(termsQ)));
// This device's cookie kept fresh by its key (devicekey.ts), from the start: it lasts minutes.
void import("./devicekey").then((m) => m.keepFresh());
// The device's own cache: its worker, its sweeps (device/boot.ts), after the first screen.
void settled().then(() => import("./device/boot"));
void prefetch().then((all) => {
  if (!all) return;
  void loadChat().catch(() => {});
  loadPanels();
});

/** A record kept on this device by name; {} when there is none or it does not read. */
const keptRecord = <T,>(name: string): Record<string, T> => {
  try {
    return JSON.parse(kept(name) ?? "{}");
  } catch {
    return {};
  }
};

/** Whether a sidebar group is open, as this device left it: all are, but 归档. more: how many of
 *  a folder's folded sessions (tree.ts foldMore) were opened beyond the first few, by its key;
 *  showMore opens FOLD_STEP more, foldBack folds those of the keys given again. */
function useExpanded(ws: Workspace[] | null | undefined) {
  // "more:<key>" was once here too, all of a folder's rest opened at once: no longer read.
  const [over, setOver] = useState(() => Object.fromEntries(Object.entries(keptRecord<boolean>("expanded")).filter(([k]) => !k.startsWith("more:"))));
  const [opened, setOpened] = useState(() => keptRecord<number>("more"));
  // Open unless folded, but the archive, my hidden groups (已隐藏, kumo #428) and the scratch
  // folders' groups (临时; kumo, 2026-12-03): they wait to be opened.
  const scratch = scratchKeys(ws);
  const shut = (k: string) => k === "archive" || k === "hidden" || scratch.has(k);
  const expanded = (k: string) => over[k] ?? !shut(k);
  const toggle = (k: string) =>
    setOver((o) => {
      const n = { ...o, [k]: !(o[k] ?? !shut(k)) };
      keep("expanded", JSON.stringify(n));
      return n;
    });
  const setMore = (f: (o: Record<string, number>) => Record<string, number>) =>
    setOpened((o) => {
      const n = f(o);
      if (n === o) return o;
      keep("more", JSON.stringify(n));
      return n;
    });
  const more = (k: string) => opened[k] ?? 0;
  const showMore = (k: string, by = FOLD_STEP) => setMore((o) => ({ ...o, [k]: (o[k] ?? 0) + by }));
  const foldBack = (keys: string[]) => setMore((o) => (keys.some((k) => o[k]) ? Object.fromEntries(Object.entries(o).filter(([k]) => !keys.includes(k))) : o));
  return { expanded, toggle, more, showMore, foldBack };
}

export function App() {
  useLang();
  const phone = useMedia(PHONE);
  // The settings' steps out of the address with the sidebar shown (route.ts quietDialog).
  quietDialog(!phone);
  // On a phone, whether the sidebar's sheet is out, and how tall it is: the chat keeps its newest
  // above it while it is out.
  // Come to with nothing open, a phone shows the home pane first, the sheet down (kumo, 2026-11-25).
  const [sheetOut, setSheetOut] = useState(false);
  const [sheetH, setSheetH] = useState(0);
  const systemDark = useMedia("(prefers-color-scheme: dark)");
  const [theme, setTheme] = useState<ThemePref>(initialTheme);
  useEffect(() => applyTheme(theme, systemDark), [theme, systemDark]);
  // Chosen on another Iridium's page in the app: this one follows, as the rail beside it does.
  useEffect(() => onAppTheme((v) => (setTheme(v), keepThemeHere(v))), []);
  // Drawn: the desktop app's cover over the page loading goes (irapp.ts painted).
  useEffect(painted, []);
  const r = useRoute();
  // Under the settings' dialog, the page open before it.
  const [under, setUnder] = useState<Route>(over(r) ? { name: "home" } : r);
  if (!over(r) && r !== under) setUnder(r);
  const open = under.name === "chat" ? under.id : null;
  // The settings window keeps the row it showed while it goes (its route already left).
  const tabWas = useRef<SettingsTab | undefined>(undefined);
  if (r.name === "settings") tabWas.current = r.tab;
  // The small panel from the me key (a computer's): put away as the window comes.
  const [panel, setPanel] = useState(false);
  if (panel && (r.name === "settings" || phone)) setPanel(false);
  const sheetIsOut = sheetOut;
  const below = phone && sheetIsOut ? sheetH : 0;
  // The panel's page drawn once the sheet has been out: the finger may drag it into sight.
  const [seen, setSeen] = useState(false);
  if (phone && sheetIsOut && !seen) setSeen(true);
  // And once the page is idle, before it is ever pulled: drawn first at the finger's first move,
  // that move stuttered (kumo, 2026-11-25).
  useEffect(() => void (phone && settled().then(() => setSeen(true))), [phone]);
  const list = useList();
  const ws = useWorkspaces();
  const update = useUpdate();
  useSettings(); // asked early: the chat's quota bars read it
  useTellLang(); // hosted agents are told the user's language
  useHome(); // paths show ~ for it
  const mayUpdate = adminBash(useMe().data); // a newer release told to who may install it (routes_update.go)
  useGuestFollow(); // 访客模式 changed: who this is, and what was asked as the other, again
  useApps(); // a message's source shows its app's or login's avatar
  const confirms = useConfirms();
  const { expanded, toggle, more, showMore, foldBack } = useExpanded(ws.data);
  // Each minute too: a subagent long quiet is let go.
  const minute = useMinute();
  const places = usePlaces();
  // Non-guest, or a guest (docs/api.md "身份"): both by their groups and folders, a guest's
  // channels given one by one flat (tree.ts guestTree).
  const full = canUseHost(useMe().data);
  // The groups the Iridiums linked here share, after this one's (noderows.ts): none for a guest.
  const far = useNodeRows();
  const treeNow = useMemo(() => {
    const tree = buildTree(list ?? [], ws.data ?? [], t("nav.unsorted"), Math.max(minute, Date.now()), undefined, places);
    return full ? withNodes(tree, far.guilds, far.channels, places) : guestTree(tree);
  }, [list, ws.data, t("nav.unsorted"), minute, places, full, far]);
  const recent = sidebarMode.use() === "recent";
  const favIds = useFavorites();
  const orderOf = (tr: typeof treeNow, isRecent: boolean) => {
    if (!isRecent) return flat(tr);
    const all = flatRecent(tr);
    if (!favIds.length) return all;
    const byId = new Map(all.map((s) => [s.id, s] as const));
    const favSet = new Set<string>();
    const head = favIds.flatMap((id) => {
      const s = byId.get(id);
      if (!s) return [];
      favSet.add(id);
      return [s];
    });
    return [...head, ...all.filter((s) => !favSet.has(s.id))];
  };
  // The list reorders at most once a beat as sessions work (motion.ts usePaced); what you did
  // yourself (a row dragged, a session made) is drawn at once.
  const tree = usePaced(treeNow, orderOf(treeNow, recent).map((s) => s.id).join());

  useEffect(() => follow(open), [open]);
  // Unread.
  const meNow = useMe().data;
  const unread = useRef<ReturnType<typeof watchUnread>>(undefined);
  useEffect(() => {
    unread.current = watchUnread();
    return () => unread.current?.stop();
  }, []);
  useEffect(() => {
    // The list as this device kept it (device/first.ts): no turn is read as ended from it.
    if (!list || listFromDevice()) return;
    // Not those the list leaves out (a group at another machine no one opened): no count for them.
    unread.current?.take(list.filter((s) => !tree.unlisted.has(s.id)), meNow ?? NO_ME);
    tellRail(list.filter((s) => !tree.unlisted.has(s.id)));
  }, [list, meNow?.id]);

  // On a phone a chat opened from the sheet puts it away, and with nothing open it is out, to stay:
  // there is nothing else to see.
  // In the same draw as the chat, not an effect's after: else the sheet, still out for a draw, took
  // the chat's size first and went down shrinking.
  const [sheetFor, setSheetFor] = useState(`${open} ${phone}`);
  if (sheetFor !== `${open} ${phone}`) {
    setSheetFor(`${open} ${phone}`);
    // A chat opened puts the sheet away; the home pane come to shows itself, the sheet down as
    // at the first screen (kumo, 2026-11-25).
    if (phone) setSheetOut(false);
  }
  // Out by a swipe up from the left quarter (x), on the 终端 page; else on the sessions' (the user,
  // 2026-11-06). Put away, or brought to the sessions, the panel's route is left.
  // A swipe up from the left shows the 终端 page from its first px, not the sessions' turning to it
  // as it is let go (the user, 2026-11-08).
  const [pulled, setPulled] = useState<"me" | "sessions" | null>(null);
  // Drawn as it is first pulled too: dragged up before it had ever been out, it came up empty.
  if (phone && pulled && !seen) setSeen(true);
  const setSheet = (o: boolean) => {
    setPulled(null);
    setSheetOut(o);
    if (!o) setJumping(false);
  };

  const onPhone = useRef(phone);
  onPhone.current = phone;
  useEffect(() => onTurn(pageTurn(() => !onPhone.current)), []);
  // A session a finger dragged out of the phone's sheet onto the chat, named in its composer
  // (chat/channel/page.tsx): the sheet goes down, the composer and the link in it seen.
  useEffect(() => {
    const down = (e: Event) => void (e.defaultPrevented && onPhone.current && setSheetOut(false));
    addEventListener(SESSION_DROP, down);
    return () => removeEventListener(SESSION_DROP, down);
  }, []);

  // On a computer the sidebar shut (sideshut.ts): the main pane's top bar has [Ir], pressed to open it.
  const [shutOn, setShutOn] = useState(shutKept);
  const shut = !phone && shutOn;
  const shutNow = useRef(shut);
  shutNow.current = shut;
  const setShut = useCallback((v: boolean) => (setShutOn(v), keepShut(v)), []);
  const onShut = useCallback(() => setShut(true), [setShut]);
  const onUnshut = useCallback(() => setShut(false), [setShut]);

  // The jump box, in the sidebar (the user, 2026-11-06); on a phone ⌘K brings the sheet out too, and
  // ⌘\ brings it out or puts it away; on a computer with the sidebar shut, it opens it.
  const [jumping, setJumping] = useOver("jumping", params.get("open") === "jump");
  const [jumpQuery, setJumpQuery] = useOver("jump", "");
  const jumpBridge = useRef<JumpBridge | null>(null);
  const jumpingNow = useRef(jumping);
  jumpingNow.current = jumping;
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        const to = !jumpingNow.current;
        setJumping(to);
        if (to && onPhone.current) setSheet(true);
        if (to && shutNow.current) setShut(false);
      } else if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key === "\\" && onPhone.current) {
        e.preventDefault();
        setSheet(!sheetNow.current);
      } else if (e.altKey && !e.metaKey && !e.ctrlKey && (e.key === "ArrowUp" || e.key === "ArrowDown") && open && !e.defaultPrevented) {
        const all = orderOf(tree, recent);
        const i = all.findIndex((s) => s.id === open);
        const next = all[i + (e.key === "ArrowDown" ? 1 : -1)];
        if (next) (e.preventDefault(), go({ name: "chat", id: next.id }, true));
      }
    };
    addEventListener("keydown", key);
    return () => removeEventListener("keydown", key);
  }, [tree, open, recent, favIds]);
  const sheetNow = useRef(sheetIsOut);
  sheetNow.current = sheetIsOut;
  const [sheetView, setSheetView] = useState<"sessions" | "inbox">("sessions");
  const sheetViewNow = useRef(sheetView);
  sheetViewNow.current = sheetView;
  const setThemeKept = useCallback((v: ThemePref) => (setTheme(v), keepTheme(v)), []);
  // The chat's keys to the phone's sheet, the same each draw (the chat is drawn again only as its
  // props change).
  const sheetNowFn = useRef(setSheet);
  sheetNowFn.current = setSheet;
  // The home's [Ir] and the foot's list key: switches from Inbox back to Sessions in place when
  // Inbox is open, otherwise opens/closes the Sessions sheet.
  const onSheet = useCallback(() => {
    if (sheetNow.current && sheetViewNow.current === "inbox") {
      setSheetView("sessions");
      return;
    }
    if (!sheetNow.current) setSheetView("sessions");
    sheetNowFn.current(!sheetNow.current);
  }, []);
  // Mobile Inbox trigger shared by top-right Chat Inbox and bottom dock Inbox: slides up the
  // unified bottom Sheet on the Inbox view and transitions the bottom bar into the permanent dock.
  const onInboxSheet = useCallback(() => {
    const prev = openWindows();
    if (prev.length) {
      beginDockSwap(260);
      setSheetView("inbox");
      setJumping(false);
      sheetNowFn.current(true);
      closeWindows(prev);
      return;
    }
    if (sheetNow.current && sheetViewNow.current === "inbox") {
      setSheetView("sessions");
      return;
    }
    setSheetView("inbox");
    setJumping(false);
    if (!sheetNow.current) sheetNowFn.current(true);
  }, []);
  // The ⋯ menu's 设置 and the phone's key: the settings window (kumo, 2026-12-07).
  const onMe = useCallback(() => openSettings(), []);
  // The rows' own, the same each draw: a row is drawn again only as it changes (sidebar.tsx).
  const phoneNow = useRef(phone);
  phoneNow.current = phone;
  const onSelect = useCallback((id: string) => (openChat(id), phoneNow.current && setSheetOut(false)), []);
  const chatCode = useCallback(() => void loadChat().catch(() => {}), []);

  // The me key: on a computer the small panel rising from it; a phone has none, the window at once
  // (kumo, 2026-12-07).
  const me = <MeKey open={panel} onOpen={phone ? () => openSettings() : () => setPanel((p) => !p)} dot={(mayUpdate && !!update.data?.available) || confirms.length > 0} code={loadPanels} settings={phone ? undefined : () => openSettings()} />;
  const session = open ? list?.find((s) => s.id === open) : undefined;
  // The dock and chat folder links share one dialog; bumping filesRound remounts a fresh
  // browser on each open, even if reopened mid-exit.
  const [filesHandle] = useState(() => Dialog.createHandle<BrowseAt>());
  const [filesRound, setFilesRound] = useState(0);
  const [filesOpen, setFilesOpen] = useState(false);
  const [filesEver, setFilesEver] = useState(false);
  const lastFilesPayload = useRef<BrowseAt | undefined>(undefined);
  // The file browser and what is made from it (在此新建) are a non-guest's (docs/api.md
  // "身份"): a guest has neither key nor window.
  const filesAllowed = full;
  // A place no listed group holds, pressed (places.ts): the file browser there, 在此新建 in it.
  useEffect(() => onCreateAt((p) => filesAllowed && filesHandle.openWithPayload(p)), [filesAllowed, filesHandle]);
  const filesMachine = session?.computer ?? "";
  const filesPath = session?.cwd ?? "";
  useEffect(() => {
    if (!filesAllowed || (!phone && open)) return;
    let current = true;
    void settled().then(() => current && mayPrefetch() && warmFileBrowser({ machine: filesMachine, path: filesPath }));
    return () => { current = false; };
  }, [filesAllowed, filesMachine, filesPath, phone, open]);
  // On touch / PHONE layouts there is no hover prefetch before a dock tap: warm Usage data and
  // the Terminal chunk once idle so switching Sheet <-> Usage <-> Terminal <-> Files never flashes.
  useEffect(() => {
    if (!phone) return;
    let current = true;
    void settled().then(() => {
      if (!current || !mayPrefetch()) return;
      usageAhead();
      void loadTermWindow().catch(() => {});
    });
    return () => { current = false; };
  }, [phone]);
  const openFiles = filesAllowed ? () => filesHandle.openWithPayload({ machine: filesMachine, path: filesPath }) : undefined;
  const filesWindow = filesAllowed ? (
    <Dialog.Root
      handle={filesHandle}
      onOpenChange={(on) => {
        setFilesOpen(on);
        if (on) {
          setFilesEver(true);
          setFilesRound((round) => round + 1);
        }
      }}
    >
      {({ payload }) => {
        if (payload) lastFilesPayload.current = payload;
        const active = payload ?? (phone && filesEver ? lastFilesPayload.current : undefined);
        if (!active) return null;
        const browserKey = phone && !active.pick ? `${active.machine ?? ""}\0${active.path}\0${active.within ?? ""}\0${active.workspace ?? ""}` : filesRound;
        return (
          <FileWindow keepMounted={phone && filesEver} above={!!active.pick} className="@container">
            <Suspense fallback={
              <>
                <Dialog.Title className="sr-only">{t("browse.title")}</Dialog.Title>
                <p role="status" className="m-auto text-sm text-ink-3">{t("msg.loading")}</p>
              </>
            }>
              <FileBrowser key={browserKey} machine={active.machine ?? ""} path={active.path} within={active.within} workspace={active.workspace} pick={active.pick} />
            </Suspense>
          </FileWindow>
        );
      }}
    </Dialog.Root>
  ) : undefined;
  // A confirmation pressed (in 待办): at its session, else the settings' page it is of.
  const onConfirm = (c: Need) => (c.session && list?.some((s) => s.id === c.session) ? openChat(c.session) : openSettings(needTab(c.kind)));
  // A phone's 待办, from ⋯ in the chat's top bar or the dock, is the bottom Sheet's inbox view.
  const inboxActive = sheetIsOut && sheetView === "inbox";
  const onDockSearch = useCallback(() => {
    setSheetView("sessions");
    if (sheetNow.current && sheetViewNow.current === "sessions") {
      setJumping((j) => !j);
    } else {
      setSheetOut(true);
      setJumping(true);
    }
  }, []);
  const pickable = usePickableGroups(tree);
  const [newChannelOpen, setNewChannelOpen] = useState(false);
  const onNewChannel = useCallback(() => setNewChannelOpen(true), []);
  const [newGroupOpen, setNewGroupOpen] = useState(false);
  const [newGroupRound, setNewGroupRound] = useState(0);
  const onNewGroup = useCallback(() => {
    setNewGroupRound((n) => n + 1);
    setNewGroupOpen(true);
  }, []);
  const onSidebarMode = useCallback(() => {
    sidebarMode.set(sidebarMode.now() === "recent" ? "groups" : "recent");
  }, []);
  const dockExtras: DockExtras | undefined = phone
    ? {
        inbox: <InboxKey dock selected={open ?? ""} onSelect={onSelect} onConfirm={onConfirm} chatCode={chatCode} active={inboxActive} onToggleSheet={onInboxSheet} />,
        newChannelOpen,
        onNewChannel: pickable.count > 0 ? onNewChannel : undefined,
        newGroupOpen,
        onNewGroup: full ? onNewGroup : undefined,
        onNewGroupAhead: full ? () => void GroupEdit.load().catch(() => {}) : undefined,
        onSidebarMode,
        searching: jumping,
        searchState: {
          query: jumpQuery,
          onChange: setJumpQuery,
          onBack: () => setJumping(false),
          onSubmit: () => jumpBridge.current?.submit(),
          onKeyDown: (e) => jumpBridge.current?.keyDown(e),
        },
        onSearch: onDockSearch,
        onSettings: onMe,
        onSettingsAhead: loadPanels,
      }
    : undefined;
  const sidebar = (
    <Sidebar
      tree={tree}
      expanded={expanded}
      toggle={toggle}
      more={more}
      showMore={showMore}
      foldBack={foldBack}
      selected={open ?? ""}
      onSelect={onSelect}
      noFoot={phone}
      phone={phone}
      searching={jumping}
      search={
        <Suspense>
          <Jump
            phone={phone}
            query={phone ? jumpQuery : undefined}
            onQuery={phone ? setJumpQuery : undefined}
            bridgeRef={phone ? jumpBridge : undefined}
            close={() => setJumping(false)}
            tree={tree}
            open={open}
            chatCode={chatCode}
          />
        </Suspense>
      }
      onSearch={() => setJumping((j) => !j)}
      confirms={confirms}
      onConfirm={onConfirm}
      chatCode={chatCode}
      panelsCode={loadPanels}
      wsPlus={(w, trigger, o, setO) => <NewHere key={w.key} w={{ id: w.id, name: w.name, path: w.root, node: w.node }} trigger={trigger} open={o} setOpen={setO} opened={(id) => openChat(id)} sub={filesAllowed ? (at) => filesHandle.openWithPayload(at) : undefined} />}
      me={me}
      reveal={phone ? onSheet : undefined}
      shut={shut}
      onShut={phone ? undefined : onShut}
    />
  );

  const main = (
    // On a phone a tap on the chat/home puts the sheet away (the user, 2026-11-06);
    // not one on its top bar.
    <main className={cn("relative h-full min-w-0 flex-1 bg-paper", !phone && "g-turn")} onClickCapture={phone && sheetOut ? (e) => !(e.target as Element).closest?.("header") && setSheet(false) : undefined}>
      <Suspense fallback={<Waiting />}>
        {under.name === "chat" ? (
          <ChatPage id={under.id} record={under.record} sheet={below} onSheet={phone ? onSheet : undefined} onMe={phone || shut ? onMe : undefined} onSide={shut ? onUnshut : undefined} onInbox={phone ? onInboxSheet : undefined} />
        ) : (
          <Empty onSheet={phone ? onSheet : undefined} listOut={phone && sheetIsOut} onMe={phone || shut ? onMe : undefined} onSide={shut ? onUnshut : undefined} dockExtras={dockExtras} />
        )}
      </Suspense>
      <GameMount />
      <AgentsMount />
      <TermMount />
      <ChangelogMount />
      <Suspense fallback={null}>
        <RecordWindow />
      </Suspense>
    </main>
  );

  // The small panel: a dialog as wide as the me popover, right above its key at the sidebar's
  // foot, rising out of it (the user, 2026-11-06). As the me popover is: no shade over the page,
  // which stays live; a press outside puts it away, but one on its own key, which does that itself.
  const settingsAt = useSettingsAt(panel);
  // As tall as what is in it, up to that room (the user, 2026-11-08: no empty foot).
  const [setsBox, setSetsBox] = useState<HTMLDivElement | null>(null);
  const fit = useFit(setsBox, panel);
  const room = settingsAt?.height;
  const settingsStyle: CSSProperties | undefined = settingsAt && fit.h !== undefined && room !== undefined ? { ...settingsAt, height: `min(${fit.h}px, ${typeof room === "number" ? `${room}px` : room})` } : settingsAt;
  // The usage: the file browser's own window over the page (kumo, 2026-11-25), in a portrait
  // layout as tall as it is there. One height whatever is chosen in it, room enough, more scrolling
  // within (kumo, 2026-11-25: never taller or shorter for a choice). Closed, the step that opened it
  // is gone back.
  const [usageEver, setUsageEver] = useState(false);
  if (r.name === "usage" && !usageEver) setUsageEver(true);
  const usageWindow = (
    <Dialog.Root open={r.name === "usage"} onOpenChange={(o) => !o && route().name === "usage" && stepBack()}>
      <FileWindow keepMounted={phone && usageEver} className="@container">
        <Suspense fallback={<Waiting />}>
          <UsagePage />
        </Suspense>
      </FileWindow>
    </Dialog.Root>
  );
  // Desktop uses the full-pane 2-column Settings workspace; mobile uses the exact same shared
  // bottom FileWindow as Usage / Terminal / Files so the chat stays live behind it while pages
  // flip between the Settings overview list and details in place.
  const [settingsEver, setSettingsEver] = useState(false);
  if (r.name === "settings" && !settingsEver) setSettingsEver(true);
  const [settingsRound, setSettingsRound] = useState(0);
  const [wasSettings, setWasSettings] = useState(r.name === "settings");
  if ((r.name === "settings") !== wasSettings) {
    setWasSettings(r.name === "settings");
    if (r.name === "settings") setSettingsRound((n) => n + 1);
  }
  const closeSettings = useCallback(() => {
    if (route().name === "settings") stepBack();
  }, []);
  const settingsWindow = phone ? (
    <Dialog.Root
      open={r.name === "settings"}
      onOpenChange={(o, d) => {
        if (o) return;
        if (d.reason === "escape-key" && roleShown()) return (d.cancel(), showRole(""));
        if (route().name === "settings") stepBack();
      }}
      onOpenChangeComplete={(o) => {
        if (!o && route().name !== "settings") showRole("");
      }}
    >
      <FileWindow keepMounted={settingsEver} className="@container">
        <Suspense fallback={<Waiting />}>
          <SettingsWindow key={settingsRound} tab={r.name === "settings" ? r.tab : tabWas.current} theme={theme} setTheme={setThemeKept} onClose={closeSettings} />
        </Suspense>
      </FileWindow>
    </Dialog.Root>
  ) : (
    <SettingsSurface
      open={r.name === "settings"}
      tab={r.name === "settings" ? r.tab : tabWas.current}
      theme={theme}
      setTheme={setThemeKept}
      onClose={closeSettings}
    />
  );
  const newChannelWindow = phone && pickable.count > 0 && (
    <Dialog.Root open={newChannelOpen} onOpenChange={setNewChannelOpen}>
      <FileWindow className="@container">
        <NewChannelPick
          groups={pickable}
          mobile
          done={() => setNewChannelOpen(false)}
          opened={(id) => {
            setNewChannelOpen(false);
            openChat(id);
          }}
        />
      </FileWindow>
    </Dialog.Root>
  );
  const newGroupWindow = phone && full && (
    <Dialog.Root open={newGroupOpen} onOpenChange={(o) => { if (!o && filesOpen) return; setNewGroupOpen(o); }}>
      <FileWindow className="@container">
        <Suspense fallback={<Waiting />}>
          <GroupEdit
            key={newGroupRound}
            mobile
            done={() => {
              beginDockSwap();
              setNewGroupOpen(false);
              setSheetOut(true);
            }}
          />
        </Suspense>
      </FileWindow>
    </Dialog.Root>
  );
  const settings = !phone && (
    <Dialog.Root
      open={panel}
      modal={false}
      onOpenChange={(o, d) => {
        if (o) return;
        const e = d.event as (Event & { relatedTarget?: EventTarget | null }) | undefined;
        const key = (x?: EventTarget | null) => !!(x as Element | null)?.closest?.("[data-settings-key]");
        if ((d.reason === "outside-press" || d.reason === "focus-out") && (key(e?.target) || key(e?.relatedTarget))) return d.cancel();
        setPanel(false);
      }}
    >
      <DialogPortal>
        <Dialog.Popup
          ref={setSetsBox}
          data-settings-dialog
          aria-label={t("nav.me")}
          style={settingsStyle}
          className={cn("g-dialog glass thick float fixed z-50 w-[min(calc(288px*var(--s)),calc(100vw-16px))] overflow-hidden rounded-lg text-ink outline-none")}
        >
          <Suspense fallback={<Waiting />}>
            <div className="h-full">
              <SettingsPanel theme={theme} setTheme={setThemeKept} done={() => setPanel(false)} />
            </div>
          </Suspense>
        </Dialog.Popup>
      </DialogPortal>
    </Dialog.Root>
  );

  return (
    <Toast.Provider toastManager={toasts}>
      <Tooltip.Provider delay={450} closeDelay={60}>
        <FileBrowserHandle.Provider value={filesAllowed ? filesHandle : null}>
        <AppTell />
        <PageMenu />
        <div className="flex h-full overflow-hidden" data-still={params.get("still") === "1" || undefined}>
          {!phone && sidebar}
          {main}
          {phone && (
            <Sheet
              open={sheetIsOut}
              setOpen={setSheet}
              size="half"
              raised={jumping}
              name="phone"
              head={GRIP + SHEET_HEAD}
              from={() => true}
              onPull={(x) => {
                setSheetView("sessions");
                setPulled(atLeft(x) ? "me" : "sessions");
              }}
              label={sheetView === "inbox" ? t("nav.inbox") : t("nav.sessions")}
              onHeight={setSheetH}
            >
              {/* Top drag handle is rendered by Sheet itself; body holds Inbox or Sidebar directly. */}
              <div className="absolute inset-0 flex flex-col">
                <div className="relative min-h-0 flex-1 overflow-hidden">
                  {sheetView === "inbox" ? (
                    <InboxList
                      sheet
                      selected={open ?? ""}
                      onSelect={onSelect}
                      onConfirm={onConfirm}
                      chatCode={chatCode}
                      close={() => setSheet(false)}
                    />
                  ) : (
                    sidebar
                  )}
                </div>
              </div>
            </Sheet>
          )}
        </div>
        {settings}
        {filesWindow}
        {usageWindow}
        {settingsWindow}
        {newChannelWindow}
        {newGroupWindow}
        <MobileCapsule
          under={under}
          onConfirm={onConfirm}
          sheetOpen={sheetIsOut}
          sheetView={sheetView}
          onSheet={onSheet}
          onCloseSheet={() => setSheet(false)}
          filesOpen={filesOpen}
          onOpenFiles={openFiles}
          onCloseFiles={() => filesHandle.close()}
          dockExtras={dockExtras}
        />
        <Toast.Portal>
          <Toast.Viewport className={cn("fixed top-15 left-1/2 z-60 flex w-[min(calc(400px*var(--s)),calc(100vw-24px))] -translate-x-1/2 flex-col items-center gap-2 outline-none")}>
            <ToastList onJump={(id) => openChat(id)} />
          </Toast.Viewport>
        </Toast.Portal>
        </FileBrowserHandle.Provider>
      </Tooltip.Provider>
    </Toast.Provider>
  );
}

/** Full-pane Settings surface for desktop: shares the sidebar + paper workspace shell. */
function SettingsSurface({
  open,
  tab,
  theme,
  setTheme,
  onClose,
}: {
  open: boolean;
  tab?: SettingsTab;
  theme: ThemePref;
  setTheme: (v: ThemePref) => void;
  onClose: () => void;
}) {
  const presence = usePresence(open);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const [round, setRound] = useState(0);
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) setRound((n) => n + 1);
  }

  const wasShown = useRef(presence.shown);
  useEffect(() => {
    if (wasShown.current && !presence.shown && !open) showRole("");
    wasShown.current = presence.shown;
  }, [presence.shown, open]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      if (document.querySelector('[role="menu"], [role="listbox"], [role="dialog"]')) return;
      e.preventDefault();
      if (roleShown()) return showRole("");
      closeRef.current();
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, [open]);

  if (!presence.shown) return null;

  return (
    <div
      ref={presence.ref}
      {...presence.attrs}
      data-settings-surface=""
      inert={!open || undefined}
      className="settings-backdrop fixed inset-0 z-46 flex h-full bg-paper text-ink outline-none"
    >
      <Suspense fallback={<Waiting />}>
        <SettingsWindow
          key={round}
          fullPage
          tab={tab}
          theme={theme}
          setTheme={setTheme}
          onClose={onClose}
        />
      </Suspense>
    </div>
  );
}

/** The main pane with nothing open: the home page (home/home.tsx; kumo, 2026-12-07: no code
 *  band, no box), under the bar a chat has. */
function Empty({ onSheet, listOut, onMe, onSide, dockExtras }: { onSheet?: () => void; listOut?: boolean; onMe?: () => void; onSide?: () => void; dockExtras?: DockExtras }) {
  // What ⋯ has on desktop with no chat open: settings (when sidebar is shut), usage (its 额度 too),
  // agents, roles (a non-guest's), mark all read, and the game.
  const full = useHostAccess();
  const lead = [
    ...(onMe ? [{ icon: <Settings size={15} />, label: t("nav.me"), run: onMe }] : []),
    { icon: <BarChart3 size={15} />, label: t("usage.title"), run: () => openUsage() },
    agentsItem(),
    ...(full ? [{ icon: <VenetianMask size={15} />, label: t("settings.roles"), ahead: rolesBoardAhead, run: () => openRoles() }] : []),
    allReadItem(),
    { icon: <Gamepad2 size={15} />, label: t("game.open"), run: openGame },
  ];
  return (
    // The phone's sheet comes over the home page, which stays where it is (kumo, 2026-12-08: it was
    // shoved up as the list came); the sheet's foot key at the home's foot (home.tsx onList).
    <div className="relative flex h-full flex-col pt-12 pointer-coarse:pt-13">
      <Suspense fallback={null}>
        <Home onList={onSheet} dockExtras={dockExtras} />
      </Suspense>
      {/* The desktop app's keys where a chat's top bar has them (appkey.tsx); nothing in a browser.
          The strip they are in drags the window. A header, as a chat's bar is: a press on it is no
          tap on the page that puts the phone's sheet away (main's onClickCapture), else the [Ir]
          pressed with the sheet out put it away and brought it back at once. */}
      <header data-app-drag className={cn("absolute inset-x-0 top-0 z-2 flex h-12 items-center justify-end pointer-coarse:h-13", onSheet ? "px-1.5" : "pr-2")}>
        {/* At the window's left edge (a phone's, the sidebar shut): what of the window stands
            over it in the app (appkey.tsx AppLead). */}
        {(onSheet || onSide) && <AppLead />}
        {/* A phone's [Ir], where a chat's bar has it: here the sheet, as a swipe up on the foot;
            pressed again while it is out, it is put away (irkey.tsx; in a chat it goes home). */}
        {onSheet && (
          <PhoneIrKey home listOut={listOut} onList={onSheet} className="mr-1 ml-0.5 flex items-center gap-2 p-1.5">
            <span className="text-base font-semibold">Iridium</span>
          </PhoneIrKey>
        )}
        {/* The link, as after a chat's name; ⋯ stays desktop-only now that the mobile dock owns
            all navigation controls. */}
        {onSheet && <LinkDot className="mr-auto shrink-0" />}
        {/* A computer's with the sidebar shut: its head's, in a phone's order (kumo, 2026-11-26). */}
        {onSide && (
          <div className="mr-auto ml-4 flex min-w-0 items-center gap-2">
            <SideKey label={t("nav.unshut")} onClick={onSide} />
            <AppName />
            <LinkDot className="shrink-0" />
          </div>
        )}
        {!onSheet && (
          <Menu.Root>
            <Tip label={t("top.more")} side="bottom">
              <Menu.Trigger
                render={
                  <button type="button" aria-label={t("top.more")} className="g-press grid size-8 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked pointer-coarse:size-10">
                    <Ellipsis size={17} />
                  </button>
                }
              />
            </Tip>
            <MenuPortal>
              <Menu.Positioner side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
                <MenuItems lead={lead} items={[]} className="min-w-56" />
              </Menu.Positioner>
            </MenuPortal>
          </Menu.Root>
        )}
        <AppKey />
        <WinKeys />
      </header>
    </div>
  );
}

/** While a part's code comes: the top bar's place, frosted and empty. */
function Waiting() {
  return <div className="glass absolute inset-x-0 top-0 h-12 shadow-[0_0.5px_0_var(--edge)] pointer-coarse:h-13" />;
}

/** The settings' dialog as tall as the page in it would stand: its scroller's whole content and
 *  what is around it. Measured before the first paint as it opens, then as the page or what is in it
 *  changes: at once, in the frame it changed (a popup's box is not animated, docs/动画.md; what is
 *  in it is there as it opens, fetched ahead, and a row opened in it opens its own room). */
function useFit(el: HTMLElement | null, open: boolean) {
  const [h, setH] = useState<number>();
  useLayoutEffect(() => {
    if (!open || !el) return;
    const ro = new ResizeObserver(() => measure());
    let watched: Element[] = [];
    const measure = () => {
      const root = el.firstElementChild?.firstElementChild as HTMLElement | null | undefined;
      if (!root) return;
      const sc = root.querySelector<HTMLElement>(".overflow-y-auto");
      const want = [root, sc, sc?.firstElementChild].filter(Boolean) as Element[];
      if (want.some((x, i) => x !== watched[i]) || want.length !== watched.length) {
        ro.disconnect();
        want.forEach((x) => ro.observe(x));
        watched = want;
      }
      if (!sc) return setH(Math.ceil(root.scrollHeight));
      // What the scroller holds, to its last child's foot and its padding under it (its
      // scrollHeight is never less than itself: no measure of a page shorter than the dialog).
      // In layout px: the dialog may be scaled as it unfolds.
      const last = sc.lastElementChild;
      // The dialog's scale as its rects show it, read at once with them: its width on screen over its
      // layout width, unrounded (offsetHeight, rounded, was off by up to a pixel mid-unfold). Not the
      // computed transform: as it opens that says the unfold's 0.96 while the rects are not scaled
      // yet, and the dialog stood 4% too tall for a frame (kumo, 2026-11-25).
      const box = sc.getBoundingClientRect();
      const lw = parseFloat(getComputedStyle(el).width);
      const scale = lw > 0 ? el.getBoundingClientRect().width / lw : 1;
      const inner = last ? (last.getBoundingClientRect().bottom - box.top) / scale + sc.scrollTop + parseFloat(getComputedStyle(sc).paddingBottom) : 0;
      setH(Math.ceil(root.offsetHeight - sc.clientHeight + inner));
    };
    measure();
    // A page put in (another page, its code come): measured again.
    const mo = new MutationObserver(() => measure());
    mo.observe(el, { childList: true, subtree: true });
    return () => (ro.disconnect(), mo.disconnect());
  }, [open, el]);
  return { h };
}

/** Where the 终端 panel stands, open: above the me key (me.tsx data-settings-key), its left edge on
 *  the key's, as tall as fits there up to 600px; with too little room or no key in sight, at the
 *  window's bottom left. */
function useSettingsAt(open: boolean): CSSProperties | undefined {
  const [at, setAt] = useState<CSSProperties>();
  // The window made another size: placed again, not left where the key was.
  const [size, setSize] = useState(0);
  useEffect(() => {
    if (!open) return;
    const again = () => setSize((n) => n + 1);
    addEventListener("resize", again);
    return () => removeEventListener("resize", again);
  }, [open]);
  useLayoutEffect(() => {
    if (!open) return;
    const w = Math.min(288, innerWidth - 16);
    const k = document.querySelector("[data-settings-key]");
    // The sidebar shut (inert, sideshut.ts): its key out of sight.
    const b = k && !k.closest("[inert]") ? k.getBoundingClientRect() : undefined;
    const seen = b && b.width > 0 && b.right > 0 && b.left < innerWidth && b.bottom <= innerHeight;
    const room = seen ? b.top - 16 : 0;
    if (!seen || room < 360) {
      setAt({ left: 8, bottom: "max(8px, env(safe-area-inset-bottom))", height: "min(600px, calc(100dvh - 16px))" });
      return;
    }
    setAt({ left: Math.max(8, Math.min(innerWidth - w - 8, b.left)), bottom: innerHeight - b.top + 8, height: Math.min(600, room) });
  }, [open, size]);
  return at;
}
