// The layout (plan "网页"): one main pane, the chat, on a computer and on a phone alike (the user,
// 2026-11-06). On a computer the sidebar always stands beside it, as wide as it is dragged; a window
// too narrow for both is a phone's, its sidebar a sheet from the foot in the composer's place
// (sheet.tsx), brought from the chat's ⋯ menu or by a swipe up. The settings are one window over the
// page, as the usage's (manage.tsx; kumo, 2026-12-07); on a computer a small panel rises from the me
// key at the sidebar's foot with what is changed often (settings.tsx). The jump box
// (⌘K) opens in the sidebar, not over the page. The chat, the settings and the jump box come only as
// they are opened, or the page is idle: the first screen stays light.
import { AppKey, AppName, AppTell, WinKeys } from "./appkey";
import { Dialog } from "@base-ui/react/dialog";
import { Menu } from "@base-ui/react/menu";
import { Toast } from "@base-ui/react/toast";
import { Tooltip } from "@base-ui/react/tooltip";
import { BarChart3, Ellipsis, Gamepad2, IdCard, Settings } from "lucide-react";
import { lazy, memo, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ComponentType, type CSSProperties } from "react";
import { queryClient } from "./api/client";
import type { Need, Workspace } from "./api/types.gen";
import { firstScreen } from "./chats";
import { NewHere } from "./create";
import { onCreateAt, type BrowseAt } from "./places";
import { listFromDevice } from "./device/first";
import { agentsQ, manages, NO_ME, type Me, secretsQ, selfQ, useApps, useGuestFollow, useHome, useManages, useMe, useSettings, useUpdate, useWorkspaces } from "./data";
import { FileWindow } from "./file-window";
import { FileBrowserHandle, loadFileBrowser } from "./filebrowser-trigger";
import { t, useLang } from "./i18n";
import { onAppTheme, painted } from "./irapp";
import { PageMenu } from "./pagemenu";
import { applyTheme, initialTheme, keepTheme, keepThemeHere, MeKey, useTellLang, type ThemePref } from "./me";
import { movesAhead, pageTurn, usePaced } from "./motion";
import { ahead, prefetch, settled } from "./prefetch";
import { rolesBoardAhead } from "./roles";
import { AgentsMount, agentsItem } from "./agentsopen";
import { closeRoles, openRoles, roleShown, showRole, useRolesOpen } from "./rolesopen";
import { quotaQ } from "./quota";
import { back as stepBack, go, onTurn, needTab, openChat, openSettings, openUsage, over, quietDialog, route, useRoute, type Route, type SettingsTab } from "./route";
import { atLeft, GRIP, Sheet } from "./sheet";
import { LinkDot } from "./link";
import { PhoneIrKey } from "./irkey";
import { allReadItem, HeadKeys, InboxKey, MenuItems, SideKey, Sidebar } from "./sidebar";
import { keepShut, shutKept } from "./sideshut";
import { useConfirms, useList } from "./store";
import { follow, opened } from "./stream";
import { ToastList, toasts } from "./toast";
import { buildTree, flat, guestTree, FOLD_STEP, scratchKeys, withNodes } from "./tree";
import { useNodeRows } from "./noderows";
import { usePlaces } from "./reorder";
import { SESSION_DROP } from "./chat/refs";
import { welcomeDue } from "./welcomedue";
import { reloadAgain } from "./upgrade";
import { Bars, cn, IconKey, kept, keep, params, PHONE, useEver, useMedia, useMinute, DialogPortal, MenuPortal } from "./ui";
import { loadTermWindow, termsQ, useShownTerm } from "./tty/open";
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
// The roles' page (roleboard.tsx; kumo, 2026-12-08), from the ⋯ menus' 角色, the empty channel's
// + card and openSettings("roles"): a large window. Esc on a role is back to the cards; on the
// cards, shut.
const RoleBoard = part(() => import("./roleboard").then((m) => m.RoleBoard));
function RolesMount() {
  return (
    <Dialog.Root
      open={useRolesOpen()}
      onOpenChange={(o, d) => {
        if (o) return;
        if (d.reason === "escape-key" && roleShown()) return (d.cancel(), showRole(""));
        closeRoles();
      }}
    >
      <FileWindow size="l" className="@container">
        <Suspense fallback={<Waiting />}>
          <RoleBoard />
        </Suspense>
      </FileWindow>
    </Dialog.Root>
  );
}
// The ⋯ menu's Game, over the pane (game/overlay.tsx): loaded as it is first opened.
const GameLayer = lazy(() => import("./game/overlay"));
// The welcome (welcome.tsx): a login just made on this device, over the whole window, its code
// fetched only then.
const Welcome = lazy(() => import("./welcome"));
function WelcomeMount() {
  const [on, setOn] = useState(welcomeDue);
  return on && (
    <Suspense fallback={<div className="fixed inset-0 z-[60] bg-paper" />}>
      <Welcome gone={() => setOn(false)} />
    </Suspense>
  );
}
// The home page (home/home.tsx): its own part of the code, asked for as the pane with nothing open is drawn.
const Home = lazy(() => import("./home/home").then((m) => ({ default: m.Home })));
function GameMount() {
  return useGameOpen() && (
    <Suspense fallback={null}>
      <GameLayer />
    </Suspense>
  );
}
// A terminal's window (tty/window.tsx): loaded as one is first opened, xterm.js with it.
const TermWindow = lazy(() => loadTermWindow() as Promise<{ default: ComponentType }>);
function TermMount() {
  const ever = useEver(!!useShownTerm());
  return ever && (
    <Suspense fallback={null}>
      <TermWindow />
    </Suspense>
  );
}
const FileBrowserKey = part(() => import("./filebrowser-key").then((m) => m.FileBrowserKey));
const FileBrowser = part(() => loadFileBrowser().then((m) => m.default));
/** The phone sheet's head, px: the row of the sessions' keys, all of it a handle that sizes it. */
// Its keys' row, low, no line under it (kumo, 2026-12-02): the keys keep a finger's size, over its edges.
const SHEET_HEAD = 34;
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
  // The quota, which the window's kinds of agent show (a non-guest's).
  if (manages(queryClient.getQueryData<Me>(["me"]))) void queryClient.prefetchQuery(quotaQ);
  // The cache's figures, which the window's 这个浏览器 shows.
  void import("./device/state").then((m) => m.ahead());
  void queryClient.prefetchQuery(agentsQ);
  void queryClient.prefetchQuery({ ...selfQ, staleTime: 30_000 });
  // The credentials' rows too: their page slid in empty and filled after. This machine's own way
  // in alone (docs/api.md "身份": GET secrets).
  if (queryClient.getQueryData<Me>(["me"])?.local) void queryClient.prefetchQuery(secretsQ);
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
const fullNow = () => manages(queryClient.getQueryData<Me>(["me"]));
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
  // Open unless folded, but the archive and the scratch folders' groups (临时; kumo, 2026-12-03):
  // they wait to be opened.
  const scratch = scratchKeys(ws);
  const shut = (k: string) => k === "archive" || scratch.has(k);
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
  const showMore = (k: string) => setMore((o) => ({ ...o, [k]: (o[k] ?? 0) + FOLD_STEP }));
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
  useMe();
  useGuestFollow(); // 访客模式 changed: who this is, and what was asked as the other, again
  useApps(); // a message's source shows its app's or login's avatar
  const confirms = useConfirms();
  const { expanded, toggle, more, showMore, foldBack } = useExpanded(ws.data);
  // Each minute too: a subagent long quiet is let go.
  const minute = useMinute();
  const places = usePlaces();
  // Non-guest, or a guest (docs/api.md "身份"): both by their groups and folders, a guest's
  // channels given one by one flat (tree.ts guestTree).
  const full = manages(useMe().data);
  // The groups the Iridiums linked here share, after this one's (noderows.ts): none for a guest.
  const far = useNodeRows();
  const treeNow = useMemo(() => {
    const tree = buildTree(list ?? [], ws.data ?? [], t("nav.unsorted"), Math.max(minute, Date.now()), undefined, places);
    return full ? withNodes(tree, far.guilds, far.channels, places) : guestTree(tree);
  }, [list, ws.data, t("nav.unsorted"), minute, places, full, far]);
  // The list reorders at most once a beat as sessions work (motion.ts usePaced); what you did
  // yourself (a row dragged, a session made) is drawn at once.
  const tree = usePaced(treeNow, flat(treeNow).map((s) => s.id).join());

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
  };

  // Chat to chat on a computer, the main pane swaps quickly, drifting the way the sidebar lists them.
  const now = useRef({ tree, phone });
  now.current = { tree, phone };
  useEffect(() => onTurn(pageTurn(() => flat(now.current.tree).map((s) => s.id), () => !now.current.phone)), []);
  // A session a finger dragged out of the phone's sheet onto the chat, named in its composer
  // (chat/channel/page.tsx): the sheet goes down, the composer and the link in it seen.
  useEffect(() => {
    const down = (e: Event) => void (e.defaultPrevented && now.current.phone && setSheetOut(false));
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
  const jumpingNow = useRef(jumping);
  jumpingNow.current = jumping;
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        const to = !jumpingNow.current;
        setJumping(to);
        if (to && now.current.phone) setSheet(true);
        if (to && shutNow.current) setShut(false);
      } else if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key === "\\" && now.current.phone) {
        e.preventDefault();
        setSheet(!sheetNow.current);
      } else if (e.altKey && !e.metaKey && !e.ctrlKey && (e.key === "ArrowUp" || e.key === "ArrowDown") && open && !e.defaultPrevented) {
        const all = flat(tree);
        const i = all.findIndex((s) => s.id === open);
        const next = all[i + (e.key === "ArrowDown" ? 1 : -1)];
        if (next) (e.preventDefault(), go({ name: "chat", id: next.id }, true));
      }
    };
    addEventListener("keydown", key);
    return () => removeEventListener("keydown", key);
  }, [tree, open]);
  const sheetNow = useRef(sheetIsOut);
  sheetNow.current = sheetIsOut;
  const setThemeKept = useCallback((v: ThemePref) => (setTheme(v), keepTheme(v)), []);
  // The chat's keys to the phone's sheet, the same each draw (the chat is drawn again only as its
  // props change).
  const sheetNowFn = useRef(setSheet);
  sheetNowFn.current = setSheet;
  // The home's [Ir] and the foot's list key: pressed again while it is out, it is put away.
  const onSheet = useCallback(() => sheetNowFn.current(!sheetNow.current), []);
  // The ⋯ menu's 设置 and the phone's key: the settings window (kumo, 2026-12-07).
  const onMe = useCallback(() => openSettings(), []);
  // The rows' own, the same each draw: a row is drawn again only as it changes (sidebar.tsx).
  const phoneNow = useRef(phone);
  phoneNow.current = phone;
  const onSelect = useCallback((id: string) => (openChat(id), phoneNow.current && setSheetOut(false)), []);
  const chatCode = useCallback(() => void loadChat().catch(() => {}), []);

  // The me key: on a computer the small panel rising from it; a phone has none, the window at once
  // (kumo, 2026-12-07).
  const me = <MeKey open={panel} onOpen={phone ? () => openSettings() : () => setPanel((p) => !p)} dot={!!update.data?.available || confirms.length > 0} code={loadPanels} settings={phone ? undefined : () => openSettings()} />;
  const session = open ? list?.find((s) => s.id === open) : undefined;
  // Sidebar key and chat folder links share one dialog; bumping filesRound remounts a fresh
  // browser on each open, even if reopened mid-exit.
  const [filesHandle] = useState(() => Dialog.createHandle<BrowseAt>());
  const [filesRound, setFilesRound] = useState(0);
  // The file browser and what is made from it (在此新建) are a non-guest's (docs/api.md
  // "身份"): a guest has neither key nor window.
  const filesAllowed = full;
  // A place no listed group holds, pressed (places.ts): the file browser there, 在此新建 in it.
  useEffect(() => onCreateAt((p) => filesAllowed && filesHandle.openWithPayload(p)), [filesAllowed, filesHandle]);
  const filesKey = filesAllowed ? (
    <FileBrowserHandle.Provider value={filesHandle}>
      <Suspense fallback={<span className="size-8 pointer-coarse:size-10" />}>
        <FileBrowserKey path={session?.cwd ?? ""} machine={session?.computer ?? ""} />
      </Suspense>
    </FileBrowserHandle.Provider>
  ) : undefined;
  const filesWindow = filesAllowed ? (
    <Dialog.Root handle={filesHandle} onOpenChange={(on) => { if (on) setFilesRound((round) => round + 1); }}>
      {({ payload }) => payload && (
        <FileWindow className="@container">
          <Suspense fallback={
            <>
              <Dialog.Title className="sr-only">{t("browse.title")}</Dialog.Title>
              <p role="status" className="m-auto text-sm text-ink-3">{t("msg.loading")}</p>
            </>
          }>
            <FileBrowser key={filesRound} machine={payload.machine ?? ""} path={payload.path} within={payload.within} workspace={payload.workspace} />
          </Suspense>
        </FileWindow>
      )}
    </Dialog.Root>
  ) : undefined;
  // A confirmation pressed (in 待办): at its session, else the settings' page it is of.
  const onConfirm = (c: Need) => (c.session && list?.some((s) => s.id === c.session) ? openChat(c.session) : openSettings(needTab(c.kind)));
  // A phone's 待办 in the chat's bar too (otae-c, 2026-12-08): drawn again only as what it opens changes.
  const barInbox = useMemo(() => <InboxKey selected={open ?? ""} onSelect={onSelect} onConfirm={onConfirm} chatCode={chatCode} />, [open, list]);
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
          <Jump close={() => setJumping(false)} tree={tree} open={open} chatCode={chatCode} />
        </Suspense>
      }
      onSearch={() => setJumping((j) => !j)}
      confirms={confirms}
      onConfirm={onConfirm}
      chatCode={chatCode}
      panelsCode={loadPanels}
      filesKey={filesKey}
      wsPlus={(w, trigger, o, setO) => <NewHere key={w.key} w={{ id: w.id, name: w.name, path: w.root }} trigger={trigger} open={o} setOpen={setO} opened={(id) => openChat(id)} sub={filesAllowed ? (at) => filesHandle.openWithPayload(at) : undefined} />}
      me={me}
      reveal={phone ? onSheet : undefined}
      shut={shut}
      onShut={phone ? undefined : onShut}
    />
  );

  const main = (
    // On a phone a tap on the chat puts the sheet away, the composer back (the user, 2026-11-06);
    // not one on its top bar: its ⋯ opens over the sheet (the user, 2026-11-06).
    <main className={cn("relative h-full min-w-0 flex-1 bg-paper", !phone && "g-turn")} onClickCapture={phone && sheetOut ? (e) => !(e.target as Element).closest?.("header") && setSheet(false) : undefined}>
      <FileBrowserHandle.Provider value={filesAllowed ? filesHandle : null}>
        <Suspense fallback={<Waiting />}>
          {under.name === "chat" ? (
            <ChatPage key={`${under.id}:${under.record ? "r" : "c"}`} id={under.id} record={under.record} sheet={below} onSheet={phone ? onSheet : undefined} onMe={phone || shut ? onMe : undefined} onSide={shut ? onUnshut : undefined} inbox={phone ? barInbox : undefined} />
          ) : (
            <Empty onSheet={phone ? onSheet : undefined} listOut={phone && sheetIsOut} onMe={phone || shut ? onMe : undefined} onSide={shut ? onUnshut : undefined} />
          )}
        </Suspense>
      </FileBrowserHandle.Provider>
      <GameMount />
      <RolesMount />
      <AgentsMount />
      <WelcomeMount />
      <TermMount />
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
  const usageWindow = (
    <Dialog.Root open={r.name === "usage"} onOpenChange={(o) => !o && route().name === "usage" && stepBack()}>
      <FileWindow className="@container">
        <Suspense fallback={<Waiting />}>
          <UsagePage />
        </Suspense>
      </FileWindow>
    </Dialog.Root>
  );
  // The settings: the usage's window, as tall (kumo, 2026-11-27; one with 管理, 2026-12-07).
  const settingsWindow = (
    <Dialog.Root open={r.name === "settings"} onOpenChange={(o) => !o && route().name === "settings" && stepBack()}>
      {/* As tall as the roles', slimmer (kumo, 2026-12-08). */}
      <FileWindow size="n" className="@container">
        <Suspense fallback={<Waiting />}>
          <SettingsWindow tab={r.name === "settings" ? r.tab : tabWas.current} theme={theme} setTheme={setThemeKept} />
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
        <AppTell />
        <PageMenu />
        <div className="flex h-full overflow-hidden" data-still={params.get("still") === "1" || undefined}>
          {!phone && sidebar}
          {main}
          {phone && (
            <Sheet open={sheetIsOut} setOpen={setSheet} size="half" raised={jumping} name="phone" head={GRIP + SHEET_HEAD} from={() => true} onPull={(x) => setPulled(atLeft(x) ? "me" : "sessions")} label={t("nav.sessions")} onHeight={setSheetH}>
              {/* Its head: the sessions' keys at the right; dragged, it sizes the sheet (kumo,
                  2026-12-01: the one tab, 会话, gone, and the room it took). The list's rows end
                  4px further right: its "+" in line with theirs (the user, 2026-11-08). At its
                  left, a phone's alone (kumo, 2026-12-05), the settings and the usage: each the
                  window the chat's ⋯ opens, the sheet put away as it comes. */}
              <div className="absolute inset-0 flex flex-col">
                <div className="flex shrink-0 items-end justify-between px-3" style={{ height: SHEET_HEAD }}>
                  <span className="-mb-1 -ml-1 flex gap-0.5">
                    <IconKey label={t("nav.me")} className="text-ink-3" {...ahead(loadPanels)} onClick={() => (setSheet(false), onMe())}>
                      <Settings size={17} />
                    </IconKey>
                    <IconKey label={t("usage.title")} className="text-ink-3" {...ahead(usageAhead)} onClick={() => (setSheet(false), openUsage())}>
                      <BarChart3 size={17} />
                    </IconKey>
                  </span>
                  <span className="-mr-1 -mb-1 flex">
                    <HeadKeys filesKey={filesKey} searching={jumping} onSearch={() => setJumping((j) => !j)} panelsCode={loadPanels} selected={open ?? ""} onSelect={onSelect} onConfirm={onConfirm} chatCode={chatCode} />
                  </span>
                </div>
                <div className="relative min-h-0 flex-1 overflow-hidden">{sidebar}</div>
              </div>
            </Sheet>
          )}
        </div>
        {settings}
        {filesWindow}
        {usageWindow}
        {settingsWindow}
        <Toast.Portal>
          <Toast.Viewport className={cn("fixed top-15 left-1/2 z-60 flex w-[min(calc(400px*var(--s)),calc(100vw-24px))] -translate-x-1/2 flex-col items-center gap-2 outline-none")}>
            <ToastList onJump={(id) => openChat(id)} />
          </Toast.Viewport>
        </Toast.Portal>
      </Tooltip.Provider>
    </Toast.Provider>
  );
}

/** The main pane with nothing open: the home page (home/home.tsx; kumo, 2026-12-07: no code
 *  band, no box), under the bar a chat has. */
function Empty({ onSheet, listOut, onMe, onSide }: { onSheet?: () => void; listOut?: boolean; onMe?: () => void; onSide?: () => void }) {
  // What ⋯ has with no chat open (kumo, 2026-11-25): the list, the settings, the usage (its 额度
  // too); the roles (a non-guest's).
  const full = useManages();
  const lead = [...(onSheet ? [{ icon: <Bars size={15} />, label: t("nav.sidebar"), run: onSheet }] : []), ...(onMe ? [{ icon: <Settings size={15} />, label: t("nav.me"), run: onMe }] : []), { icon: <BarChart3 size={15} />, label: t("usage.title"), run: () => openUsage() }, agentsItem(), ...(full ? [{ icon: <IdCard size={15} />, label: t("role.title"), run: () => openRoles() }] : []), allReadItem(), { icon: <Gamepad2 size={15} />, label: t("game.open"), run: openGame }];
  return (
    // The phone's sheet comes over the home page, which stays where it is (kumo, 2026-12-08: it was
    // shoved up as the list came); the sheet's foot key at the home's foot (home.tsx onList).
    <div className="relative flex h-full flex-col pt-12 pointer-coarse:pt-13">
      <Suspense fallback={null}>
        <Home onList={onSheet} />
      </Suspense>
      {/* The desktop app's keys where a chat's top bar has them (appkey.tsx); nothing in a browser.
          The strip they are in drags the window. A header, as a chat's bar is: a press on it is no
          tap on the page that puts the phone's sheet away (main's onClickCapture), else the [Ir]
          pressed with the sheet out put it away and brought it back at once. */}
      <header data-app-drag className="absolute inset-x-0 top-0 z-2 flex h-12 items-center justify-end pr-2 pointer-coarse:h-13">
        {/* A phone's [Ir], where a chat's bar has it: here the sheet, as a swipe up on the foot;
            pressed again while it is out, it is put away (irkey.tsx; in a chat it goes home). */}
        {onSheet && (
          <PhoneIrKey home listOut={listOut} onList={onSheet} className="mr-1.5 ml-2 flex items-center gap-2.5 p-2">
            <span className="text-base font-semibold">Iridium</span>
          </PhoneIrKey>
        )}
        {/* The link, as after a chat's name; ⋯ where a chat's bar has it, a computer's too (kumo,
            2026-11-25: its top bar's right was empty). */}
        {onSheet && <LinkDot className="mr-auto shrink-0" />}
        {/* A computer's with the sidebar shut: its head's, in a phone's order (kumo, 2026-11-26). */}
        {onSide && (
          <div className="mr-auto ml-4 flex min-w-0 items-center gap-2">
            <SideKey label={t("nav.unshut")} onClick={onSide} />
            <AppName />
            <LinkDot className="shrink-0" />
          </div>
        )}
        {(
          <Menu.Root>
            <Menu.Trigger render={<button type="button" aria-label={t("top.more")} className="g-press grid size-8 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked pointer-coarse:size-10" />}>
              <Ellipsis size={17} />
            </Menu.Trigger>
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
