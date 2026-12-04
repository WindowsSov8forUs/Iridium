// The desktop app (app/, docs/app.md): in its window this page has the app's bridge
// (window._wails). Through it the page learns it is in the app and its state (the Iridiums in its
// list, this computer's terms for this one, the app's own), and asks things of it; what would give
// this Iridium more of the computer the app asks the person in a dialog of its own, never here.
import { useSyncExternalStore } from "react";
import { t } from "./i18n";
import { toast, toasts } from "./toast";

/** An Iridium in the app's list, with this computer as joined to it. */
export type AppServer = {
  url: string;
  host: string;
  current: boolean;
  local?: boolean; // this computer's own Iridium: never joined, its state in status
  joined: boolean;
  wants?: boolean; // its join is on with nothing to come in by: its page gets it a join code
  status: string; // the join's state, short
  shell: boolean;
  roots: string[]; // none: all
  agents: { name: string; on: boolean }[];
};
export type AppState = {
  app: "ir-app";
  version: string;
  name: string; // this computer's
  servers: AppServer[];
  update: string; // a new version downloaded, waiting for a restart; "": none
  updatePct?: number; // the app's update downloading: how far
  updateError?: string; // its download failed
  hasLocal?: boolean; // this computer's own Iridium is in the list
  server?: boolean; // this computer's own Iridium is on (ir server on|off)
  public?: boolean; // it is on the internet (公网访问)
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

window.addEventListener("ir-app", (e) => {
  const d = (e as CustomEvent).detail as Partial<AppState> & {
    max?: boolean;
    download?: Download;
    theme?: string;
  };
  if (d.download) return showDownload(d.download);
  // The day or night chosen on another Iridium's page in the app (gui.go tellTheme): this one too.
  if (!d.app && (d.theme === "light" || d.theme === "dark" || d.theme === "auto")) {
    for (const f of themed) f(d.theme);
    return;
  }
  // Favorites and the pages side by side: crossfav.ts's, not the app's state.
  if ("favs" in d || "favput" in d || "favdrop" in d || "assemble" in d || "sidebarW" in d) return;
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

/** The bridge comes once the page has loaded (wails:runtime-config-ready), or is there already. */
let greeted = false;
function greet() {
  const b = bridge();
  if (greeted || !b || typeof b.invoke !== "function") return;
  greeted = true;
  b.invoke("wails:runtime:ready");
  // What this page can do, for the app: it hands a join code (appkey.tsx useGiveJoinCode).
  b.invoke("ir:hello:joincode");
}
window.addEventListener("wails:runtime-config-ready", greet);
greet();

/** The day or night chosen here (me.tsx keepTheme; auto: the system's) told to the app: its own
 *  pages, and every Iridium it shows, open in it (kumo, 2026-11-22). Only a choice made is told:
 *  the page as it opens follows what the app gave it. */
export function tellTheme(pref: "auto" | "light" | "dark") {
  if (greeted) ask("theme", pref);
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
