// Where the page is, after the address's #: "#/" nothing open, "#/s/<id>" a channel, or a
// session's record (a session is no chat),
// "#/settings/<row>" the settings at a row. One main pane either way, the chat; the settings and the
// usage are windows over it, the chat under them the one open before.
import { useSyncExternalStore } from "react";

/** The settings' pages a row pushes (kumo, 2026-12-07: one column, the settings and 管理 in one
 *  window); "ir" (公网访问, the update) is the column itself, at its Iridium group. */
export const SETTINGS_TABS = ["me", "looks", "cache", "app", "ir", "requests", "machines", "computers", "agents", "managed", "roles", "names", "secrets", "links", "apps", "members"] as const;
export type SettingsTab = (typeof SETTINGS_TABS)[number];
/** The old parts' names (管理's, the settings' pages'), still in links and bookmarks: accounts, 管理
 *  itself, is the column. */
const OLD_TABS: Record<string, SettingsTab | undefined> = { accounts: undefined, terminals: "apps", public: "ir" };
const tabOf = (x?: string): SettingsTab | undefined => (x && x in OLD_TABS ? OLD_TABS[x] : (SETTINGS_TABS as readonly string[]).includes(x ?? "") ? (x as SettingsTab) : undefined);

export type Route = { name: "home" } | { name: "chat"; id: string; record?: boolean } | { name: "settings"; tab?: SettingsTab } | { name: "usage" };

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
  if (h.startsWith("/settings/usage")) return { name: "usage" };
  // 管理's addresses (#/manage/<part>) are the settings' too.
  const at = /^\/(?:settings|manage)(?:\/([a-z]+))?/.exec(h);
  if (at) {
    const tab = tabOf(at[1]);
    return tab ? { name: "settings", tab } : { name: "settings" };
  }
  return { name: "home" };
}

export const hashOf = (r: Route) => (r.name === "chat" ? `#/s/${encodeURIComponent(r.id)}${r.record ? "?record=1" : ""}` : r.name === "home" ? "#/" : r.name === "settings" ? `#/settings${r.tab ? `/${r.tab}` : ""}` : "#/settings/usage");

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

/** Where the usage was asked for: where the turns ran (node: an Iridium's ID), or where a session
 *  runs (session: another Iridium's, asked of it, as its quota is); none, everyone's here. */
export type UsageAt = { node?: string; session?: string };
const EVERYONE: UsageAt = {};
let usageAt = EVERYONE;
const atSubs = new Set<() => void>();
export const setUsageAt = (at: UsageAt = EVERYONE) => {
  const next = at.session ? { session: at.session } : at.node ? { node: at.node } : EVERYONE;
  if (next.session === usageAt.session && next.node === usageAt.node) return;
  usageAt = next;
  atSubs.forEach((f) => f());
};
export const useUsageAt = () =>
  useSyncExternalStore(
    (f) => (atSubs.add(f), () => void atSubs.delete(f)),
    () => usageAt,
  );
/** The usage: a window over the whole page, as the file browser is (app.tsx, kumo, 2026-11-25).
 *  Asked twice (a long press, then its contextmenu): once. at: a session's asks for where it
 *  runs (UsageAt). */
export function openUsage(at?: UsageAt) {
  if (current.name === "usage") return;
  setUsageAt(at);
  go({ name: "usage" }, over(current));
}
/** The settings and the usage: windows over the chat, not pages of their own. */
export const over = (r: Route) => r.name === "settings" || r.name === "usage";

/** The row of the settings where a need waits: a credential's under 凭据, the rest under 请求. */
export const needTab = (kind: string): SettingsTab => (kind.startsWith("secret_") ? "secrets" : "requests");

/** The settings, pushed to a row's page (none: the column): a window over the page; going from one
 *  page to another is no step of its own. */
export function openSettings(tab?: SettingsTab) {
  const r: Route = tab ? { name: "settings", tab } : { name: "settings" };
  if (current.name === "settings") return void (current.tab !== tab && go(r, true));
  go(r, over(current));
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
