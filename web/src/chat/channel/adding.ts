import { useSyncExternalStore } from "react";
import { keep, kept } from "../../ui";

/** Tab id of the History tab at the left end of the + invite panel. */
export const HISTORY_TAB = "\u0000history";
export type InviteHistoryScope = "me" | "all";
export type CardSort = "default" | "recent";

const LAST_TAB_KEY = "invite.lastTab";
const HISTORY_SCOPE_KEY = "invite.historyScope";
const CARD_SORT_KEY = "invite.cardSort";
const BOT_OPEN_KEY = "invite.botOpen";

/** Last tab in the + panel from which the user added an agent: HISTORY_TAB, "" (local), or a peer node id. */
export function rememberedInviteTab(): string | undefined {
  const raw = kept(LAST_TAB_KEY);
  if (raw === null) return undefined;
  if (raw === "history") return HISTORY_TAB;
  if (raw === "local") return "";
  return raw.startsWith("node:") ? raw.slice(5) : undefined;
}
export function rememberInviteTab(tab: string): void {
  const encoded = tab === HISTORY_TAB ? "history" : tab === "" ? "local" : `node:${tab}`;
  keep(LAST_TAB_KEY, encoded);
}

export const inviteHistoryScope = (): InviteHistoryScope => (kept(HISTORY_SCOPE_KEY) === "all" ? "all" : "me");
export const setInviteHistoryScope = (scope: InviteHistoryScope): void => keep(HISTORY_SCOPE_KEY, scope === "all" ? "all" : null);

export const cardSortMode = (): CardSort => (kept(CARD_SORT_KEY) === "recent" ? "recent" : "default");
export const setCardSortMode = (mode: CardSort): void => keep(CARD_SORT_KEY, mode === "recent" ? "recent" : null);

/** Whether the Bot section at the foot of the + panel is expanded (default collapsed). */
export const inviteBotOpen = (): boolean => kept(BOT_OPEN_KEY) === "1";
export const setInviteBotOpen = (open: boolean): void => keep(BOT_OPEN_KEY, open ? "1" : null);

// A channel just made with no agent yet (create.tsx): the + beside its members' key opens on it
// by itself, once (top.tsx): adding its agents is what there is to do in it.
let asked: string | null = null;
const heard = new Set<() => void>();

/** Where a channel's agents are to be added: at node (another Iridium linked here), in its
 *  folder cwd (filebrowser.tsx 在此新建 at a node; docs/node.md "目标"). */
export type AddAt = { node: string; cwd: string };
const addAt = new Map<string, AddAt>();
/** Where channel id's agents are to be added; none: as any. */
export const addingAt = (id: string) => addAt.get(id);

/** Per-channel working directory overrides picked in the file browser for the + invite panel
 *  (keyed by channel + target node id; "" for the local host). Kept outside the menu popup so
 *  the picked directory survives closing the menu while the file browser dialog is open. */
export type PickedDir = { display: string; place: string };
const inviteDirs = new Map<string, PickedDir>();
const dirSubs = new Set<() => void>();
const dirKey = (ch: string, node = "") => `${ch}\0${node}`;
const subDir = (f: () => void) => (dirSubs.add(f), () => void dirSubs.delete(f));
export function useInviteDir(ch: string, node = ""): PickedDir | undefined {
  return useSyncExternalStore(subDir, () => inviteDirs.get(dirKey(ch, node)));
}
export function setInviteDir(ch: string, node: string, dir: PickedDir): void {
  inviteDirs.set(dirKey(ch, node), dir);
  dirSubs.forEach((f) => f());
}
export function clearInviteDirs(ch?: string): void {
  if (ch === undefined) inviteDirs.clear();
  else for (const k of inviteDirs.keys()) if (k.startsWith(`${ch}\0`)) inviteDirs.delete(k);
  dirSubs.forEach((f) => f());
}

/** Tab in the + panel to reopen on after picking a folder in the file browser. */
const reopenTabs = new Map<string, string>();
export const setReopenTab = (ch: string, tab: string) => void reopenTabs.set(ch, tab);
export function takeReopenTab(ch: string): string | undefined {
  const tab = reopenTabs.get(ch);
  reopenTabs.delete(ch);
  return tab;
}

/** The + of channel id is to open once its bar is drawn (at: on that node's tab, adding there in
 *  that folder). */
export function askAdd(id: string, at?: AddAt): void {
  made.add(id);
  if (at) addAt.set(id, at);
  asked = id;
  heard.forEach((f) => f());
}

/** Whether channel id's + was asked to open: true once, then no more. */
export function takeAdd(id: string): boolean {
  if (asked !== id) return false;
  asked = null;
  return true;
}

/** Told as one is asked. Returns what stops it. */
export function onAskAdd(fn: () => void): () => void {
  heard.add(fn);
  return () => void heard.delete(fn);
}

// Made from a row of the list (a group's "+", a subfolder of it): the list stays where it is as
// the channel opens, not scrolled to its row (a subfolder's is at the group's foot: kumo, 2026-11-25).
const still = new Set<string>();
export const keepList = (id: string) => void still.add(id);
export const listKept = (id: string) => still.has(id);

// Made in this page: nothing is said in it yet, known before its log has come (the splash is
// there from its first draw, the empty pane's own going on in it: splash/).
const made = new Set<string>();
export const justMade = (id: string) => made.has(id);
/** Channel id made in this page with no agent: its hand of cards shows from its first draw
 *  (hand.tsx), the + not opened by itself over it (kumo, 2026-12-07). */
export const madeHere = (id: string) => void made.add(id);

// The phone's ⋯ 添加 Agent (kumo, 2026-11-26): the panel the computer's + opens, at the bar's right.
const pressed = new Set<(id: string) => void>();
/** Open channel id's 添加 Agent panel. */
export const pressAdd = (id: string) => pressed.forEach((f) => f(id));
/** Told as one is pressed. Returns what stops it. */
export function onPressAdd(fn: (id: string) => void): () => void {
  pressed.add(fn);
  return () => void pressed.delete(fn);
}
