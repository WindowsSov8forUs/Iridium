// The way to a session's record from the channel (docs/relay.md "要改成的样子" 3; kumo,
// 2026-12-04): 查看会话 on an agent's card and in its menu, a subagent's row under 工作 and its
// card open its record in a window over the page (recordwindow.tsx), as a forward opens, not the
// page of it (?record=1, still there for an address). One function for every key
// (docs/前端设计规范.md "入口可以有几处，实现只有一个"). What the window draws is fetched ahead:
// its newest page and what it was given, as its key is drawn (idle), pointed at and pressed; the
// window opens once they are here (WAIT at most), whole on its first frame.
import { useSyncExternalStore } from "react";
import { api, queryClient } from "../api/client";
import type { Block } from "../api/types.gen";
import { firstScreen, fresh, mayPrefetch, Messages, type Chat } from "../chats";

/** What a session was given (given.ts), asked as its record's last block given to it is:
 *  again as a message comes to it. */
export const injectionsQ = (id: string, lastIn: string) => ({ queryKey: ["injections", id, lastIn], queryFn: () => api.injections(id), retry: false, staleTime: 10_000 });
/** The id of the last block its agent was given (a message's input). */
export const lastIn = (blocks: readonly Block[]) => blocks.findLast((b) => b.kind === "user")?.id ?? "";

/** The records read for the window, the least lately opened going past KEPT: apart from the
 *  chats the pages keep (chats.ts chatOf), whose room a member's record read ahead does not
 *  take. */
const KEPT = 8;
const kept = new Map<string, Chat>();
export function recordChat(id: string): Chat {
  const it = kept.get(id) ?? { log: new Messages(id), place: { top: null } };
  kept.delete(id);
  kept.set(id, it);
  for (const k of kept.keys()) {
    if (kept.size <= KEPT) break;
    kept.delete(k);
  }
  return it;
}

/** Session id's record and what it was given, fetched ahead: its newest page (none read in the
 *  last moments), then its injections by its last block given. Resolves as they came, or failed. */
const coming = new Map<string, Promise<void>>();
export function recordAhead(id: string): Promise<void> {
  if (!mayPrefetch()) return Promise.resolve();
  let p = coming.get(id);
  if (p) return p;
  const it = recordChat(id);
  const log = it.log;
  const page = log.loaded ? (fresh(log.came) ? Promise.resolve() : log.newer()) : firstScreen(id, it, { priority: "low" } as RequestInit, true);
  p = page
    .then(() => queryClient.prefetchQuery(injectionsQ(id, lastIn(log.blocks))))
    .catch(() => {})
    .finally(() => coming.delete(id));
  coming.set(id, p);
  return p;
}

/** How long a press waits for what is still coming before the window opens without it. */
const WAIT = 1_000;

/** The record open, or opening: the session, its name as the key's place calls it. */
export type Shown = { id: string; name?: string };
let shown: Shown | null = null;
let asked = 0;
const heard = new Set<() => void>();
const tell = () => heard.forEach((f) => f());

/** Opens session id's record in the window, once what it draws is here. name: as the key's
 *  place calls it (an agent's nick, a subagent's task). */
export function showRecord(id: string, name?: string): void {
  const n = ++asked;
  void Promise.race([recordAhead(id), new Promise((r) => setTimeout(r, WAIT))]).then(() => {
    if (n !== asked) return;
    shown = { id, ...(name ? { name } : {}) };
    tell();
  });
}

/** Puts the window away. */
export function hideRecord(): void {
  asked++;
  if (!shown) return;
  shown = null;
  tell();
}

const hear = (f: () => void) => (heard.add(f), () => void heard.delete(f));
/** The record the window shows, null with none. */
export const useShownRecord = () => useSyncExternalStore(hear, () => shown);
