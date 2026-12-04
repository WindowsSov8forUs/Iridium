// Where the page is, after the address's #: "#/" nothing open, "#/s/<id>" a session's chat,
// "#/settings" the settings. One main pane either way, the chat; the settings and the terminals are
// a dialog over it (the user, 2026-11-06), the chat under it the one open before.
import { useSyncExternalStore } from "react";

/** The 管理 window's parts (kumo, 2026-11-27): one window over the page, as the usage is. */
export const MANAGE_TABS = ["ir", "public", "accounts", "apps", "computers", "agents", "roles", "secrets"] as const;
export type ManageTab = (typeof MANAGE_TABS)[number];

export type Route = { name: "home" } | { name: "chat"; id: string; record?: boolean } | { name: "settings" } | { name: "manage"; tab: ManageTab } | { name: "cache" } | { name: "usage" };

export function parse(hash: string): Route {
  const h = hash.replace(/^#/, "");
  const chat = /^\/s\/([^/?]+)(?:\?(.*))?/.exec(h);
  if (chat) {
    // A link cut short ("%E4") is no address of a chat: home, not a page that draws nothing.
    try {
      const id = decodeURIComponent(chat[1]!);
      const record = new URLSearchParams(chat[2] ?? "").get("record") === "1";
      return record ? { name: "chat", id, record: true } : { name: "chat", id };
    } catch {
      return { name: "home" };
    }
  }
  const manage = /^\/manage\/([a-z]+)/.exec(h);
  if (manage) return { name: "manage", tab: (MANAGE_TABS as readonly string[]).includes(manage[1]!) ? (manage[1] as ManageTab) : "accounts" };
  // The addresses of the pages it took the place of.
  if (h.startsWith("/settings/apps") || h.startsWith("/settings/terminals")) return { name: "manage", tab: "apps" };
  if (h.startsWith("/settings/secrets")) return { name: "manage", tab: "secrets" };
  if (h.startsWith("/settings/roles")) return { name: "manage", tab: "roles" };
  if (h.startsWith("/settings/cache")) return { name: "cache" };
  if (h.startsWith("/settings/usage")) return { name: "usage" };
  if (h.startsWith("/settings")) return { name: "settings" };
  return { name: "home" };
}

export const hashOf = (r: Route) => (r.name === "chat" ? `#/s/${encodeURIComponent(r.id)}${r.record ? "?record=1" : ""}` : r.name === "home" ? "#/" : r.name === "manage" ? `#/manage/${r.tab}` : r.name === "cache" ? "#/settings/cache" : r.name === "usage" ? "#/settings/usage" : `#/${r.name}`);

/** The sessions opened lately in this tab, the latest first, for the jump box. */
export function recent(): string[] {
  try {
    return JSON.parse(sessionStorage.getItem("recent") ?? "[]");
  } catch {
    return [];
  }
}
function visited(r: Route) {
  if (r.name !== "chat") return;
  try {
    sessionStorage.setItem("recent", JSON.stringify([r.id, ...recent().filter((x) => x !== r.id)].slice(0, 20)));
  } catch {}
}

let current = parse(location.hash);
/** The route the views draw: current once its turn draws it. A turn to a chat may wait a moment
 *  for its page (motion.ts pageTurn); a draw of the app meanwhile (the list, a minute) drew the next
 *  chat early, outside the turn, still empty, and the turn then faded that same chat out and in: a
 *  blink. */
let shown = current;
visited(current);
const subs = new Set<() => void>();

/** How the page goes from one place to the next: draw is what shows the new one (the views told,
 *  synchronously). The app sets a page turn here; by default it is drawn at once. */
export type Turn = (from: Route, to: Route, draw: () => void) => void;
let turn: Turn = (_from, _to, draw) => draw();
export const onTurn = (t: Turn) => void (turn = t);

/** Told at once whenever the route changes, by the address or by go (pushState fires no
 *  hashchange): unread.ts reads a chat as it opens. */
const movers = new Set<() => void>();
export const onMove = (f: () => void) => (movers.add(f), () => void movers.delete(f));

const moved = (from: Route) => {
  const to = current;
  visited(to);
  movers.forEach((f) => f());
  turn(from, to, () => ((shown = to), subs.forEach((f) => f())));
};
addEventListener("hashchange", () => {
  const from = current;
  steps = [];
  current = parse(location.hash);
  moved(from);
});

/** With the sidebar shown the settings dialog's steps are kept here, not in the address: every
 *  change of the address (pushState, replaceState, the hash) makes some browsers spin the tab's
 *  icon as if the page loaded (the user, 2026-11-08). A phone keeps them in the history, for its
 *  back key. */
let quiet = false;
let steps: Route[] = [];
export const quietDialog = (on: boolean) => void (quiet = on);
/** Out of the dialog kept here: the page the address names. */
function leave() {
  const from = current;
  steps = [];
  current = parse(location.hash);
  // The address itself names the dialog (the page was loaded at it): out of it is home, not the
  // dialog again, shut only by a second press.
  if (over(current)) {
    history.replaceState({ ir: true, depth: 0 }, "", "#/");
    current = { name: "home" };
  }
  moved(from);
}

export const route = () => current;

/** The computer the usage was asked for at (a session's there: an executor's app ID), "" everyone's. */
let usageMachine = "";
const machineSubs = new Set<() => void>();
export const setUsageMachine = (m = "") => {
  if (m === usageMachine) return;
  usageMachine = m;
  machineSubs.forEach((f) => f());
};
export const useUsageMachine = () =>
  useSyncExternalStore(
    (f) => (machineSubs.add(f), () => void machineSubs.delete(f)),
    () => usageMachine,
  );
/** The usage: a window over the whole page, as the file browser is (app.tsx, kumo, 2026-11-25).
 *  Asked twice (a long press, then its contextmenu): once. machine: a session's at another
 *  computer asks for that one's. */
export function openUsage(machine?: string) {
  if (current.name === "usage") return;
  setUsageMachine(machine);
  go({ name: "usage" }, over(current));
}
/** The settings and the terminals: a dialog over the chat, not a page of their own. */
export const over = (r: Route) => r.name === "settings" || r.name === "manage" || r.name === "cache" || r.name === "usage";

/** The part of 管理 where a need waits: credentials', apps', computers', else the accounts'. */
export const needTab = (kind: string): ManageTab =>
  kind.startsWith("secret_") ? "secrets" : kind.startsWith("app_") || kind === "login_join" ? "apps" : kind === "machine_grant" ? "computers" : "accounts";

/** 管理 at tab: a window over the page; going from one part to another is no step of its own. */
export function openManage(tab: ManageTab = "accounts") {
  if (current.name === "manage") return void (current.tab !== tab && go({ name: "manage", tab }, true));
  go({ name: "manage", tab }, over(current));
}
export const useRoute = () =>
  useSyncExternalStore(
    (f) => (subs.add(f), () => void subs.delete(f)),
    () => shown,
  );

/** Goes to r, a step of its own unless replace. The step's state marks it as the page's own, so the
 *  phone's back key knows it may go back rather than leave. */
export function go(r: Route, replace = false) {
  if (quiet && over(r)) {
    const from = current;
    if (replace && steps.length) steps[steps.length - 1] = r;
    else steps.push(r);
    current = r;
    moved(from);
    return;
  }
  const hash = hashOf(r);
  const here = hash === location.hash || (hash === "#/" && location.hash === "");
  if (steps.length) {
    if (here) return leave();
    steps = [];
  }
  if (here) return;
  // depth: how many of the dialog's steps lie above the page under it, for closing it at once.
  const depth = !over(r) ? 0 : replace ? (history.state?.depth ?? 0) : over(current) ? (history.state?.depth ?? 0) + 1 : 1;
  if (replace) history.replaceState({ ir: true, depth }, "", hash);
  else history.pushState({ ir: true, depth }, "", hash);
  const from = current;
  current = parse(hash);
  moved(from);
}

/** Back to the list: the step before if this page made it, else in place. */
export function back() {
  if (steps.length > 1) {
    const from = current;
    steps.pop();
    current = steps[steps.length - 1]!;
    return moved(from);
  }
  if (steps.length) return leave();
  if (history.state?.ir) history.back();
  else go({ name: "home" }, true);
}

/** The dialog closed: back past its steps to the page under it, else that page in its place. */
export function close(under: Route) {
  if (steps.length) return leave();
  const d = history.state?.ir ? (history.state.depth ?? 0) : 0;
  if (d > 0) history.go(-d);
  else go(under, true);
}

export const openChat = (id: string) => go({ name: "chat", id }, route().name === "chat");
