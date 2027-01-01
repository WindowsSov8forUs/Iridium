// 聊天记录 of a channel (docs/channels.md "聊天记录"; kumo, 2027-01-02): what was said in it, looked
// through by words, who, what it carries and what it is, all together; its window
// (chatlogwindow.tsx), one for the page, opened from the top bar, a channel's menu and ⋯; a message
// pressed is gone to in its conversation, the way back to the window kept as it was. And the
// messages the one looking marked (书签).
import { infiniteQueryOptions, keepPreviousData } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";
import { api, queryClient, seenLog, type LogAsk } from "../../api/client";
import type { Agent } from "../../api/types.gen";
import { openChat } from "../../route";
import { waitOpen } from "../recordopen";
import { seedSpans } from "../spans";
import { msgOf, type Msg } from "./lib";
import { seek } from "./seek";

export const HAS = ["image", "video", "file", "link", "change"] as const;
export const IS = ["reply", "wait", "chosen", "marked"] as const;
export type Has = (typeof HAS)[number];
export type Is = (typeof IS)[number];
/** What the window is narrowed by: any of by, any of has, all of is. */
export type Narrow = { q: string; by: string[]; has: Has[]; is: Is[] };
export const WHOLE: Narrow = { q: "", by: [], has: [], is: [] };

export type LogRow = { m: Msg; chosen?: string };
export type LogPage = { rows: LogRow[]; count?: number; next?: number };

export const PAGE = 40;
const askOf = (n: Narrow): LogAsk => ({ ...(n.q ? { q: n.q } : {}), ...(n.by.length ? { by: n.by } : {}), ...(n.has.length ? { has: n.has } : {}), is: ["said", ...n.is] });
/** round: each opening asks anew; gone back to, what it had is shown again. */
export const logQ = (channel: string, round: number, n: Narrow) =>
  infiniteQueryOptions({
    queryKey: ["chatlog", channel, round, n.q, n.by, n.has, n.is] as const,
    initialPageParam: undefined as number | undefined,
    queryFn: async ({ pageParam, signal }): Promise<LogPage> => {
      const p = await api.channelRecords(channel, askOf(n), { before: pageParam, limit: PAGE, signal });
      const rows = p.data.flatMap((x): LogRow[] => {
        const m = msgOf(x);
        return m ? [{ m, ...(x._data?.chosen ? { chosen: x._data.chosen } : {}) }] : [];
      });
      return { rows: rows.reverse(), ...(p.count !== undefined ? { count: p.count } : {}), ...(p.more ? { next: p.start } : {}) };
    },
    getNextPageParam: (p) => p.next,
    staleTime: Infinity,
    gcTime: 10 * 60_000,
    retry: false,
    // What is picked or typed in it asks anew: what stood there stands till the answer is in.
    placeholderData: keepPreviousData,
    meta: { inside: true },
  });

/** The files changed by what a page's rows did, asked for as 改动 is picked (fold.ts reads them). */
export const changesQ = (channel: string, round: number, n: Narrow, before?: number) => ({
  queryKey: ["chatlog-work", channel, round, n.q, n.by, n.has, n.is, before ?? 0] as const,
  queryFn: async () => {
    const work = await api.channelWork(channel, { limit: PAGE, ask: askOf(n), ...(before !== undefined ? { before } : {}) });
    if (work?.length) seedSpans(work);
    return work?.length ?? 0;
  },
  staleTime: Infinity,
  retry: false,
  meta: { inside: true },
});

/** Who said something in it, as far as it is read: kept, so that one picked stays among those to pick
 *  from while nothing of theirs is shown. */
export type Who = { id: string; name: string; avatar?: string; agent?: Agent; node?: string };
/** The window: open on channel; n, what it is narrowed by; top, how far it is scrolled; away, one of it
 *  is being looked at in the conversation. */
export type Log = { channel: string; round: number; open: boolean; n: Narrow; top: number; away: boolean; who: Map<string, Who> };
let log: Log | null = null;
let round = 1;
let asked = 0;
const subs = new Set<() => void>();
const put = (l: Log | null) => {
  log = l;
  for (const f of subs) f();
};
const hear = (f: () => void) => (subs.add(f), () => void subs.delete(f));
export const useLog = () => useSyncExternalStore(hear, () => log);

/** What the window draws first, asked for as its key is pointed at, pressed or focused. */
const fresh = new Map<string, { round: number; at: number }>();
function ahead(channel: string) {
  let f = fresh.get(channel);
  if (!f || Date.now() - f.at > 10_000) fresh.set(channel, (f = { round: ++round, at: Date.now() }));
  return { round: f.round, came: Promise.all([
      queryClient.prefetchInfiniteQuery(logQ(channel, f.round, WHOLE)),
      // Who may be picked (gate.ts useMembers).
      queryClient.prefetchQuery({ queryKey: ["members", channel], queryFn: () => api.members(channel), staleTime: 5_000, retry: false }),
    ]) };
}
export const logAhead = (channel: string) => void ahead(channel);

/** Opens channel's 聊天记录, once its newest are here. */
export function showLog(channel: string) {
  const n = ++asked, a = ahead(channel);
  void waitOpen(a.came).then(() => n === asked && put({ channel, round: a.round, open: true, n: WHOLE, top: 0, away: false, who: new Map() }));
}
export function hideLog() {
  asked++;
  if (log?.open) put({ ...log, open: false });
}
export const narrow = (n: Partial<Narrow>) => log && put({ ...log, n: { ...log.n, ...n }, top: 0 });
/** How far it is scrolled: kept, telling no one. */
export const scrolled = (top: number) => void (log && (log.top = top));

/** To message n in the conversation, the window put away with its way back. */
export function goLog(n: number) {
  if (!log) return;
  const { channel } = log;
  put({ ...log, open: false, away: true });
  openChat(channel);
  seek(channel, n);
}
/** Back to the window as it was. */
export const backToLog = () => log && put({ ...log, open: true, away: false });
export const leaveLog = (channel: string) => void (log?.away && log.channel === channel && put({ ...log, away: false }));

// ---- 书签 ----

const marked = new Map<string, Set<number>>();
const markSubs = new Set<() => void>();
const marksOf = (channel: string) => marked.get(channel) ?? marked.set(channel, new Set()).get(channel)!;
seenLog.add((channel, ms) => {
  let moved = false;
  for (const m of ms) {
    const n = Number(m.id), s = marksOf(channel), on = !!m._data?.marked;
    if (on === s.has(n)) continue;
    on ? s.add(n) : s.delete(n);
    moved = true;
  }
  if (moved) for (const f of markSubs) f();
});
export const useMarked = (channel: string, n?: number) =>
  useSyncExternalStore(
    (f) => (markSubs.add(f), () => void markSubs.delete(f)),
    () => n !== undefined && !!marked.get(channel)?.has(n),
  );
/** Marks message n of channel, or takes the mark off: at once here, undone if it is not taken. */
export async function mark(channel: string, n: number, on: boolean) {
  const s = marksOf(channel);
  const to = (x: boolean) => {
    x ? s.add(n) : s.delete(n);
    for (const f of markSubs) f();
  };
  to(on);
  try {
    await api.mark(channel, n, on);
  } catch (e) {
    to(!on);
    throw e;
  }
}
