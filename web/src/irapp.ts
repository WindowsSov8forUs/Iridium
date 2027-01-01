// The desktop app (app/, docs/app.md): in its window this page has the app's bridge
// (window._wails). Through it the page learns it is in the app and its state (the Iridiums in its
// list, this computer's terms for this one, the app's own), and asks things of it; what would give
// this Iridium more of the computer the app asks the person in a dialog of its own, never here.
import { useSyncExternalStore } from "react";
import { aheadDone } from "./chats";
import { seek } from "./chat/channel/seek";
import { funOn, setFun } from "./fun";
import { langNow, setLang, t } from "./i18n";
import { openChat, openHome, openSettings, route, type SettingsTab } from "./route";
import { chosenTint, isTint, setTint } from "./tint";
import { frameNow, setFrame } from "./frame";
import { railTintNow, setRailTint } from "./railtint";
import { isColor } from "./tagcolor";
import { toast, toasts } from "./toast";

export type AppShortcuts = { global?: string; previous: string; next: string; digits: string };
export type AppServerLink = { up: boolean; rtt?: number; since: string };

/** An Iridium in the app's list, with this computer as joined to it. */
export type AppServer = {
  url: string;
  host: string;
  current: boolean;
  local?: boolean; // this computer's own Iridium: never joined, its state in status
  loggedIn?: boolean;
  title?: string; // its name in the app
  name?: string; // signed-in account name there
  avatar?: string; // signed-in account avatar data URL
  face?: string; // the Iridium's own avatar data URL
  joined: boolean;
  given?: boolean; // any desktop capability (files/shell, CU, link) granted to this server
  standby?: boolean; // 0-privilege keepalive standby active
  wants?: boolean; // its join is on with nothing to come in by: its page gets it a join code
  status: string; // the join's state, short
  said?: string;
  shell: boolean;
  cu?: boolean; // Computer Use enabled for this server
  agent?: boolean; // Link (Agent) enabled for this server
  modShell?: boolean; // global Shell/Files module on in Desktop App
  modCU?: boolean; // global Computer Use module on in Desktop App
  modAgent?: boolean; // global Link (Agent) module on in Desktop App
  roots: string[]; // none: all
  agents?: { name: string; on: boolean }[];
  computer?: string; // this computer's name there
  nameNote?: string; // rename refusal reason
  alwaysAllow?: boolean;
  approvalReminder?: string; // popup | badge | silent
  mentionReminder?: string; // notification | badge | silent
  link?: AppServerLink;
  asks?: number; // the sessions waiting on this person there (side.go), for the phone's rail
  running?: boolean;
};
export type AppState = {
  todo?: number; // what waits on this person at all of them (收件箱与收藏), for the phone's rail
  app: "ir-app";
  version: string;
  name: string; // this computer's
  hostName?: string; // this computer's host name
  servers: AppServer[];
  beta?: boolean; // published builds expose the app's own update channel
  canRestart?: boolean; // desktop bridge supports restarting without an update
  update: string; // a new version downloaded, waiting for a restart; "": none
  updatePct?: number; // the app's update downloading: how far
  updateError?: string; // its download, or putting it in place, failed
  updating?: boolean; // its restart pressed: being put in place (updatePct while fetched again)
  hasLocal?: boolean; // this computer's own Iridium is in the list
  server?: boolean; // this computer's own Iridium is on (ir server on|off)
  hideDock?: boolean; // macOS: hide Dock icon when all windows closed
  railTilt?: "left" | "straight" | "right";
  railAt?: "left" | "top"; // where the rail is in the app's windows
  menuBarIcon?: boolean;
  menuBarBadge?: "" | "number" | "dot" | "off";
  dnd?: boolean; // global do-not-disturb
  zoom?: number; // the pages' zoom factor
  shortcuts?: AppShortcuts;
  title?: string; // this Iridium's name in the app (its windows' titles); "": Iridium
  os?: string; // the app's system: darwin, windows, linux, android
  rights?: { key: string; name: string; ok: boolean }[]; // macOS system permissions (Screen Recording, Accessibility)
  rail?: boolean; // the app's own key is its window's rail (internal/desktop/rail.go): none here
  error?: string; // what the last ask came to
  notice?: string;
  code?: string; // a browser login's code to check
};

type Bridge = { invoke: (msg: string) => void };
type IrAppCall = (method: string, ...args: unknown[]) => Promise<unknown>;
export type SelfComputerInfo = { name: string; alwaysAllow: boolean };
export type PreapproveGrantReq = {
  shell?: boolean;
  path?: string;
  paths?: string[];
  all?: boolean;
  always?: boolean;
};
export type AuthorizeComputerReq = {
  code?: string;
  shell: boolean;
  path?: string;
};
export type AuthorizeComputerRes = {
  ok: boolean;
  name?: string;
  canceled?: boolean;
  error?: string;
};

let state: AppState | null = null;
// Only pre-console clients request this tab. A WebView keeps the same client for its lifetime.
// Set this before openSettings so the route change renders the upgrade page. A URL alone
// must not label a current client as outdated.
let legacySettings = false;
export const needsAppUpgrade = () => legacySettings;
const told = new Set<() => void>();
const bridge = () => (window as unknown as { _wails?: Bridge })._wails;
const appCall = () => (window as unknown as { _irAppCall?: IrAppCall })._irAppCall;

/** This computer's desktop-managed join for the current server, when the page runs inside that
 *  computer's desktop app; null outside the app or when no join is active for this server. */
export async function selfComputer(): Promise<SelfComputerInfo | null> {
  const fn = appCall();
  if (!fn) return null;
  try {
    const r = (await fn("SelfComputer")) as Partial<SelfComputerInfo> | null | undefined;
    if (!r || typeof r.name !== "string" || !r.name) return null;
    return { name: r.name, alwaysAllow: !!r.alwaysAllow };
  } catch {
    return null;
  }
}

/** Records a short-lived one-shot preapproval in the desktop app before answering a grant for this
 *  same computer, so the local executor does not open a duplicate #ask window. */
export async function preapproveGrant(req: PreapproveGrantReq): Promise<boolean> {
  const fn = appCall();
  if (!fn) return false;
  try {
    const r = (await fn("PreapproveGrant", req)) as { ok?: boolean } | null | undefined;
    return !!r?.ok;
  } catch {
    return false;
  }
}

/** Enables and scopes this computer's join for the calling page's configured server when the user
 *  clicks the authorization button on a computer_connect approval card inside the desktop app. */
export async function authorizeComputer(req: AuthorizeComputerReq): Promise<AuthorizeComputerRes> {
  const fn = appCall();
  if (!fn) return { ok: false };
  try {
    const r = (await fn("AuthorizeComputer", req)) as { ok?: boolean; name?: string; canceled?: boolean } | null | undefined;
    return {
      ok: !!r?.ok,
      name: typeof r?.name === "string" ? r.name : undefined,
      canceled: !!r?.canceled,
    };
  } catch (e) {
    return { ok: false, error: e instanceof Error ? e.message : String(e) };
  }
}

/** Whether this page is in the desktop app's window (its bridge there). */
export const inApp = () => !!bridge();

/** Asks the app: verb, and what it is about. A function declaration, not a const: the module's
 *  own first lines ask already (tellTheme), before a const below them would be set, and that threw
 *  on the page's load, leaving it blank (kumo, 2026-11-22). */
export function ask(verb: string, arg = "") {
  return bridge()?.invoke(`ir:${verb}${arg ? ":" + arg : ""}`);
}

/** A download the app tells of (bridge.go guard): its toast, by the download's id, as it goes. The
 *  web view shows none of its own (QGI, 2026-11-23: a download went on unseen). App-fetched ones
 *  report bytes and percentage and can be canceled from the toast. */
type Download = {
  id: string;
  name: string;
  state: "start" | "progress" | "done" | "failed" | "canceled" | "gone";
  pct?: number;
  got?: number;
  total?: number;
  cancellable?: boolean;
};
const downloads = new Map<string, { toastId: string; cancel?: () => void }>();
function showDownload(d: Download) {
  const was = downloads.get(d.id);
  if (d.state === "start") {
    if (was) toasts.close(was.toastId);
    const cancel = d.cancellable ? () => ask("cancel-download", d.id) : undefined;
    const toastId = toast(d.name, {
      progress: { got: d.cancellable ? 0 : undefined, cancel },
      timeout: 0,
    });
    downloads.set(d.id, { toastId, cancel });
    return;
  }
  if (d.state === "progress") {
    // Ring percentage and byte counts come from fetch (download.go); web-view downloads do not report progress.
    if (was)
      toasts.update(was.toastId, {
        data: { progress: { pct: d.pct, got: d.got, total: d.total, cancel: was.cancel } },
      });
    return;
  }
  downloads.delete(d.id);
  if (d.state === "gone") return void (was && toasts.close(was.toastId));
  const title = t(d.state === "done" ? "app.downloaded" : d.state === "canceled" ? "app.downloadCanceled" : "app.downloadFailed");
  const description = d.state === "failed" ? t("app.inBrowser") : d.name;
  const timeout = d.state === "failed" ? 8000 : 2500;
  const data = { mark: d.state === "done" ? "download" as const : undefined, error: d.state === "failed", file: d.state !== "failed" };
  if (was) toasts.update(was.toastId, { title, description, timeout, data });
  else toast(title, { description, timeout, ...data });
}

window.addEventListener("ir-app", (e) => {
  const d = (e as CustomEvent).detail as Partial<AppState> & {
    max?: boolean;
    download?: Download;
    theme?: string;
    fun?: boolean;
    lang?: string;
    tint?: string;
    frame?: string;
    railtint?: string;
    look?: Look;
    goto?: string;
    seq?: number;
    openSettings?: { tab?: string; toggle?: boolean };
    goHome?: boolean;
    shortcuts?: AppShortcuts;
  };
  if (d.download) return showDownload(d.download);
  if (d.goHome) return openHome();
  if (typeof d.openSettings?.tab === "string") {
    if (d.openSettings.tab === "app") {
      const current = route();
      if (d.openSettings.toggle && current.name === "settings" && current.tab === "app") return openHome();
      legacySettings = true;
    }
    return openSettings(d.openSettings.tab as SettingsTab);
  }
  if (!d.app && d.shortcuts) {
    if (state) {
      state = { ...state, shortcuts: d.shortcuts };
      for (const f of told) f();
    }
    return;
  }
  // The app's look as it is now (gui.go "look"), asked as this page comes back from hidden: what
  // was told while it was hidden it did not take (otae-c #156, #450).
  if (!d.app && d.look) return takeLook(d.look);
  // The day or night chosen on another Iridium's page in the app (gui.go tellTheme): this one too.
  if (!d.app && (d.theme === "light" || d.theme === "dark" || d.theme === "auto")) {
    for (const f of themed) f(d.theme);
    return;
  }
  // 风味装饰 and the language, the app's (gui.go setLook): chosen on another Iridium's page, this one the same.
  if (!d.app && typeof d.fun === "boolean") return setFun(d.fun);
  if (!d.app && isTint(d.tint)) return takeTint(d.tint);
  if (!d.app && typeof d.frame === "string") return takeFrame(d.frame);
  if (!d.app && typeof d.railtint === "string") return takeRailTint(d.railtint);
  if (!d.app && (d.lang === "zh" || d.lang === "en")) return takeLang(d.lang);
  if (!d.app && d.lang === "") return;
  // The sidebar's width, the app's (gui.go sidebarw): dragged on another Iridium's page.
  if (!d.app && typeof (d as { sidebarW?: unknown }).sidebarW === "number") {
    window.dispatchEvent(new CustomEvent("ir-side-width", { detail: (d as { sidebarW: number }).sidebarW }));
    return;
  }
  // A channel opened here from the standalone Hub window, a mention notification, or an approval card.
  if (typeof d.goto === "string" && d.goto) {
    switching();
    if (typeof d.seq === "number" && d.seq > 0) seek(d.goto, d.seq);
    settleAfter(aheadDone(d.goto));
    openChat(d.goto);
    return;
  }
  // Coming in under the page shown (internal/desktop/mainwin.go bringIn): drawn as it is to be
  // shown, it says so, and is shown then.
  if ((d as { settle?: boolean }).settle) {
    switching();
    // What it is to show ready first (a chat read ahead), 300 ms at most; then drawn: two
    // frames, or 60 ms where frames are held back (a web view under another).
    const wait = Promise.race([settling, new Promise((r) => setTimeout(r, 300))]);
    settling = Promise.resolve();
    void wait.then(() => {
      let said = false;
      const say = () => void (said || ((said = true), ask("settled")));
      requestAnimationFrame(() => requestAnimationFrame(say));
      setTimeout(say, 60);
    });
    return;
  }
  // Where the window's keys are, and the room its own take at the top bar's left end
  // (internal/desktop/chrome.go winChrome, kumo #185): told as the window's rail or size changes.
  const ch = (d as { chrome?: Partial<AppChrome> }).chrome;
  if (ch && typeof ch === "object") {
    chrome = {
      keys: typeof ch.keys === "string" ? ch.keys : "right",
      inset: typeof ch.inset === "number" ? ch.inset : 0,
      rail: ch.rail === true,
    };
    for (const f of told) f();
    return;
  }
  // The window maximised or not (chrome.go followMax): its key's look alone.
  if (typeof d.max === "boolean") {
    max = d.max;
    for (const f of told) f();
    return;
  }
  // A full state, or only what an ask came to.
  state = d.app
    ? (d as AppState)
    : state && { ...state, error: d.error, notice: d.notice, code: d.code };
  for (const f of told) f();
});

/** Shown in place of another Iridium's page (the rail pressed: this page was hidden, and is shown
 *  again), or sent to one of its rows from another's (side.ts goto): for a moment nothing moves
 *  or fades, the page as it is at once (otae-c #88: rows slid, panes faded as one switched).
 *  data-ir-switching on the root, styles.css and motion.ts reduced. */
/** What a page coming in waits for before it says it is drawn (settle): told by what it is sent to
 *  show (side.ts goto). */
let settling: Promise<unknown> = Promise.resolve();
export function settleAfter(p: Promise<unknown>) {
  settling = p.catch(() => {});
}

let settle = 0;
export function switching() {
  document.documentElement.dataset.irSwitching = "";
  clearTimeout(settle);
  settle = window.setTimeout(() => delete document.documentElement.dataset.irSwitching, 400);
}
if (typeof document !== "undefined")
  document.addEventListener("visibilitychange", () => {
    if (!inApp() || document.hidden) return;
    switching();
    if (greeted) ask("look");
  });

type Look = { theme?: string; fun?: boolean; lang?: string; sidebarW?: number; tint?: string; frame?: string; railTint?: string };

/** 侧栏 as the app has it (gui.go lookOf: "wave" 流动 till one is chosen). */
function takeRailTint(v: string) {
  const t = isTint(v) ? v : "wave";
  if (t !== railTintNow()) setRailTint(t);
}

/** 图标边框 as the app has it: "" the theme's, or a colour. */
function takeFrame(v: string) {
  const c = isColor(v) ? v : "";
  if (c !== frameNow()) setFrame(c);
}

/** 颜色 as the app has it (gui.go setLook): chosen on another Iridium's page, this one the same. */
function takeTint(v: string) {
  if (isTint(v) && v !== chosenTint()) setTint(v);
}

function takeLang(l: "zh" | "en") {
  if (l === langNow()) return;
  setLang(l);
  window.dispatchEvent(new CustomEvent("ir-app-lang", { detail: l }));
}

function takeLook(l: Look) {
  if (l.theme === "light" || l.theme === "dark" || l.theme === "auto") for (const f of themed) f(l.theme);
  if (typeof l.fun === "boolean" && l.fun !== funOn()) setFun(l.fun);
  if (typeof l.tint === "string") takeTint(l.tint);
  if (typeof l.frame === "string") takeFrame(l.frame);
  if (typeof l.railTint === "string") takeRailTint(l.railTint);
  if (l.lang === "zh" || l.lang === "en") takeLang(l.lang);
  if (typeof l.sidebarW === "number" && l.sidebarW > 0) window.dispatchEvent(new CustomEvent("ir-side-width", { detail: l.sidebarW }));
}

/** Drawn (app.tsx, its first frames): the app's cover over this page while it loaded fades
 *  (internal/desktop/rail.go coverView). Once; said as the bridge comes, if it comes later. */
let paintedState: "" | "drawn" | "said" = "";
export function painted() {
  if (paintedState === "") paintedState = "drawn";
  sayPainted();
}
function sayPainted() {
  if (paintedState !== "drawn" || !greeted) return;
  paintedState = "said";
  requestAnimationFrame(() => requestAnimationFrame(() => ask("painted")));
}

/** The bridge comes once the page has loaded (wails:runtime-config-ready), or is there already. */
let greeted = false;
function greet() {
  const b = bridge();
  if (greeted || !b || typeof b.invoke !== "function") return;
  greeted = true;
  b.invoke("wails:runtime:ready");
  // What this page can do, for the app: it hands a join code (appkey.tsx useGiveJoinCode), it has
  // the servers over its list on a phone (serverrail.tsx).
  b.invoke("ir:hello:joincode servers");
  // The look as the app has it now: the address's (?theme=&fun=&lang=&sw=) is as it was when the
  // page was made, and a reload (刷新) keeps it.
  b.invoke("ir:look");
  sayPainted();
}
window.addEventListener("wails:runtime-config-ready", greet);
greet();

/** The day or night chosen here (me.tsx keepTheme; auto: the system's) told to the app: its own
 *  pages, and every Iridium it shows, open in it (kumo, 2026-11-22). Only a choice made is told:
 *  the page as it opens follows what the app gave it. */
export function tellTheme(pref: "auto" | "light" | "dark") {
  if (greeted) ask("theme", pref);
}

/** 风味装饰 and the language chosen here, told to the app as the theme is: its settings, and every
 *  Iridium's page in it, the same (otae-c, 2026-12-07). */
export function tellFun(on: boolean) {
  if (greeted) ask("fun", on ? "1" : "0");
}

/** 颜色 chosen here, told as 风味装饰 is: every page's, and the app's rail (internal/desktop/tint.go). */
export function tellTint(v: string) {
  if (greeted) ask("tint", v);
}

/** A colour turned to on the wheel, shown on the app's rail as it is turned, kept nowhere (kumo #544):
 *  what (tint, frame) and the colour; "" the colour: back to the one chosen. */
export function previewLook(what: "rail" | "frame", c: string) {
  if (greeted) ask("preview", `${what}:${c}`);
}

/** 侧栏 chosen here, told as 颜色 is: the rail's own colour (kumo #564). */
export function tellRailTint(v: string) {
  if (greeted) ask("railtint", v);
}

/** 图标边框 chosen here ("" the theme's), told as 颜色 is: the rim round the Iridium shown in the rail. */
export function tellFrame(v: string) {
  if (greeted) ask("frame", v);
}
export function tellAppLang(lang: "zh" | "en") {
  if (greeted) ask("lang", lang);
}
/** The sidebar's width as dragged here: every Iridium's page in the app the same. */
export function tellSidebarW(w: number) {
  if (greeted) ask("sidebarw", String(Math.round(w)));
}

const themed = new Set<(pref: "auto" | "light" | "dark") => void>();
/** Told the day or night chosen on another Iridium's page in the app. Returns what stops it. */
export function onAppTheme(fn: (pref: "auto" | "light" | "dark") => void): () => void {
  themed.add(fn);
  return () => void themed.delete(fn);
}

/** Where the page's own window keys go (right, close: close alone at the right, "": none, the
 *  window's own are the system's), and the room at its top bar's left end (inset) the window's own
 *  take over it (CSS pixels): internal/desktop/chrome.go pageChrome. */
/** rail: the phone app's rail stands beside the page (unfolded). */
export type AppChrome = { keys: string; inset: number; rail?: boolean };
let chrome: AppChrome | null = null;
/** The window's keys as the app tells them; null: an app of before (keys at the right). */
export const useChrome = () =>
  useSyncExternalStore(
    (f) => (told.add(f), () => void told.delete(f)),
    () => chrome,
    () => null,
  );

let max = false;
/** Is the window maximised? */
export const useWinMax = () =>
  useSyncExternalStore(
    (f) => (told.add(f), () => void told.delete(f)),
    () => max,
    () => false,
  );

/** The app's state; null: not in the app. */
export const useApp = () =>
  useSyncExternalStore(
    (f) => (told.add(f), () => void told.delete(f)),
    () => state,
    () => null,
  );
