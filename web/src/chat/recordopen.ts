// The way to a session's record from the channel (docs/route.md; kumo, 2026-12-04):
// 上下文 (查看会话 before 2026-12-06) on an agent's card and in its menu, a subagent's row under
// 工作 and its card, the row of a session in no channel (a favourite, 归档, the jump box's) open
// its record in a window over the page (recordwindow.tsx), as a forward opens, not the page of it
// (?record=1, still there for an address). One function for every key
// (docs/前端设计规范.md "入口可以有几处，实现只有一个"). What the window draws is fetched ahead:
// its newest page and what it was given, as its key is drawn (idle), pointed at and pressed; the
// window opens once they are here (WAIT at most), whole on its first frame.
import { useSyncExternalStore } from "react";
import { api, queryClient } from "../api/client";
import type { Block } from "../api/types.gen";
import { firstScreen, fresh, mayPrefetch, Messages, nodeStateAhead, type Chat } from "../chats";
import { isFar } from "../node";
import type { Step } from "./fold";

/** What a session was given (given.ts), asked as its record's last block given to it is:
 *  again as a message comes to it. */
export const injectionsQ = (id: string, lastIn: string) => ({ queryKey: ["injections", id, lastIn], queryFn: () => api.injections(id), retry: false, staleTime: 10_000 });
/** The id of the last block its agent was given (a user or Iridium system input). */
export const lastIn = (blocks: readonly Block[]) => blocks.findLast((b) => b.kind === "user" || (b.kind === "system" && b.event === "iridium" && !!b.id))?.id ?? "";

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

// A record window, a work line and the text key of a clipped step all
// refer to the same block. Keep the node in id. Share requests and let the
// query cache evict details instead of retaining all outputs on the page.
const blockKey = (id: string, at: string) => ["record-block", id, at] as const;
const cachedBlock = (id: string, at: string) => queryClient.getQueryData<Block>(blockKey(id, at)) ?? kept.get(id)?.log.blocks.find((b) => b.at === at && !b.length);
export const heldBlock = (id: string, at: string) => queryClient.getQueryData<Block>(blockKey(id, at));
export const wholeText = (b: Block) => (b.kind === "tool" ? b.input : b.text) ?? "";

export function wholeBlock(id: string, at: string): Promise<Block> {
  return queryClient.fetchQuery({
    queryKey: blockKey(id, at),
    staleTime: Infinity,
    initialData: () => kept.get(id)?.log.blocks.find((b) => b.at === at && !b.length),
    queryFn: () => api.block(id, at),
  });
}

function mergeStep(step: Step, b: Block, r?: Block): Step {
  const full: Step = { ...b, kind: step.kind, length: undefined };
  const at = step.result?.at || b.result?.at;
  if (at && r) {
    full.result = { at, text: r.text ?? "", time: r.time, error: r.error, images: r.images };
  }
  if (full.result && !full.result.images?.length && step.result?.images?.length) {
    full.result = { ...full.result, images: step.result.images };
  }
  return full;
}

/** Synchronous readStep when the block (and any detached/clipped result) is already in cache. */
export function heldStep(id: string, step: Step, brief = false): Step | undefined {
  const b = brief || step.length ? cachedBlock(id, step.at) : step;
  if (!b || b.at !== step.at || b.kind !== step.kind) return undefined;
  const at = step.result?.at || b.result?.at;
  if (at && (b.result?.at !== at || b.result.length)) {
    const r = cachedBlock(id, at);
    if (!r || r.at !== at || r.kind !== "result") return undefined;
    return mergeStep(step, b, r);
  }
  return mergeStep(step, b);
}

// Most results arrive on their tool. Only read one separately when it
// was clipped or arrived on a later page, possibly after we cached its call.
export async function readStep(id: string, step: Step, brief = false): Promise<Step> {
  const ready = heldStep(id, step, brief);
  if (ready) return ready;
  const b = brief || step.length ? await wholeBlock(id, step.at) : step;
  if (b.at !== step.at || b.kind !== step.kind) throw new Error("record changed");
  const at = step.result?.at || b.result?.at;
  if (at && (b.result?.at !== at || b.result.length)) {
    const r = await wholeBlock(id, at);
    if (r.at !== at || r.kind !== "result") throw new Error("record changed");
    return mergeStep(step, b, r);
  }
  return mergeStep(step, b);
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
  // A node's agent's ("<node>/<session>", who.ts recordID): its record and its state, read through
  // its node (block.list; chats.ts nodeStateAhead); what it was given too, asked of its node.
  const far = isFar(id);
  const page = far
    ? Promise.all([log.loaded && fresh(log.came) ? undefined : log.newer(), nodeStateAhead(id)])
    : log.loaded
      ? fresh(log.came)
        ? Promise.resolve()
        : log.newer()
      : firstScreen(id, it, { priority: "low" } as RequestInit, true);
  p = page
    .then(() => queryClient.prefetchQuery(injectionsQ(id, lastIn(log.blocks))))
    .catch(() => {})
    .finally(() => coming.delete(id));
  coming.set(id, p);
  return p;
}

/** How long a press waits for what is still coming before the window or card opens without it. */
export const OPEN_WAIT = 1_000;

/** Races work against OPEN_WAIT so popups and windows share one opening policy. */
export function waitOpen<T>(work: Promise<T>): Promise<{ done: true; value: T } | { done: false }> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return Promise.race([
    work.then((value) => ({ done: true as const, value })),
    new Promise<{ done: false }>((resolve) => {
      timer = setTimeout(() => resolve({ done: false }), OPEN_WAIT);
    }),
  ]).finally(() => clearTimeout(timer));
}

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
  void waitOpen(recordAhead(id)).then(() => {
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
