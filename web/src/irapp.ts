// The desktop app (app/, docs/app.md): in its window this page has the app's bridge
// (window._wails). Through it the page learns it is in the app and its state (the Iridiums in its
// list, this computer's terms for this one, the app's own), and asks things of it; what would give
// this Iridium more of the computer the app asks the person in a dialog of its own, never here.
import { useSyncExternalStore } from "react";
import { aheadDone } from "./chats";
import { seek } from "./chat/channel/seek";
import { funOn, setFun } from "./fun";
import { langNow, setLang, t } from "./i18n";
import { openChat, openSettings, type SettingsTab } from "./route";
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
  wants?: boolean; // its join is on with nothing to come in by: its page gets it a join code
  status: string; // the join's state, short
  said?: string;
  shell: boolean;
  roots: string[]; // none: all
  agents?: { name: string; on: boolean }[];
  computer?: string; // this computer's name there
  nameNote?: string; // rename refusal reason
  alwaysAllow?: boolean;
  approvalReminder?: string; // popup | badge | silent
  mentionReminder?: string; // notification | badge | silent
  link?: AppServerLink;
};
export type AppState = {
  app: "ir-app";
  version: string;
  name: string; // this computer's
  hostName?: string; // this computer's host name
  servers: AppServer[];
  update: string; // a new version downloaded, waiting for a restart; "": none
  updatePct?: number; // the app's update downloading: how far
  updateError?: string; // its download, or putting it in place, failed
  updating?: boolean; // its restart pressed: being put in place (updatePct while fetched again)
  hasLocal?: boolean; // this computer's own Iridium is in the list
  server?: boolean; // this computer's own Iridium is on (ir server on|off)
  hideLocal?: boolean; // this computer hidden in the rail
  hideDock?: boolean; // macOS: hide Dock icon when all windows closed
  dnd?: boolean; // global do-not-disturb
  zoom?: number; // the pages' zoom factor
  shortcuts?: AppShortcuts;
  title?: string; // this Iridium's name in the app (its windows' titles); "": Iridium
  os?: string; // the app's system: darwin, windows, linux
  rail?: boolean; // the app's own key is its window's rail (internal/desktop/rail.go): none here
  error?: string; // what the last ask came to
  notice?: string;
  code?: string; // a browser login's code to check
};

type Bridge = { invoke: (msg: string) => void };
let state: AppState | null = null;
const told = new Set<() => void>();
const bridge = () => (window as unknown as { _wails?: Bridge })._wails;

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

type OpenSettingsIntent = { tab?: string; server?: string };
let pendingSettingsTarget: OpenSettingsIntent | null = null;
const settingsOpenSubs = new Set<(intent: OpenSettingsIntent) => void>();
const shortcutErrSubs = new Set<() => void>();

/** Subscribe to desktop requests to open the web Settings surface at a tab/server. */
export function onAppSettingsOpen(fn: (intent: OpenSettingsIntent) => void): () => void {
  settingsOpenSubs.add(fn);
  return () => void settingsOpenSubs.delete(fn);
}

/** Consume any pending desktop Settings target delivered before SettingsWindow mounted. */
export function takeAppSettingsTarget(): OpenSettingsIntent | null {
  const got = pendingSettingsTarget;
  pendingSettingsTarget = null;
  return got;
}

/** Subscribe to shortcut registration errors from desktop preferences.go. */
export function onShortcutError(fn: () => void): () => void {
  shortcutErrSubs.add(fn);
  return () => void shortcutErrSubs.delete(fn);
}

window.addEventListener("ir-app", (e) => {
  const d = (e as CustomEvent).detail as Partial<AppState> & {
    max?: boolean;
    download?: Download;
    theme?: string;
    fun?: boolean;
    lang?: string;
    look?: Look;
    goto?: string;
    seq?: number;
    openSettings?: OpenSettingsIntent;
    shortcutError?: boolean;
    shortcuts?: AppShortcuts;
  };
  if (d.download) return showDownload(d.download);
  // Desktop requested opening the web Settings page (e.g. rail App Settings button, Cmd+,, tray,
  // server menu "授权操作", or standalone Hub's requests row).
  if (d.openSettings && typeof d.openSettings === "object") {
    const intent: OpenSettingsIntent = {
      tab: typeof d.openSettings.tab === "string" ? d.openSettings.tab : "app",
      server: typeof d.openSettings.server === "string" ? d.openSettings.server : undefined,
    };
    pendingSettingsTarget = intent;
    openSettings((intent.tab as SettingsTab) || "app");
    for (const fn of settingsOpenSubs) fn(intent);
    return;
  }
  if (d.shortcutError) {
    for (const fn of shortcutErrSubs) fn();
    return;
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

type Look = { theme?: string; fun?: boolean; lang?: string; sidebarW?: number };

function takeLang(l: "zh" | "en") {
  if (l === langNow()) return;
  setLang(l);
  window.dispatchEvent(new CustomEvent("ir-app-lang", { detail: l }));
}

function takeLook(l: Look) {
  if (l.theme === "light" || l.theme === "dark" || l.theme === "auto") for (const f of themed) f(l.theme);
  if (typeof l.fun === "boolean" && l.fun !== funOn()) setFun(l.fun);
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
  // What this page can do, for the app: it hands a join code (appkey.tsx useGiveJoinCode).
  b.invoke("ir:hello:joincode");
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
