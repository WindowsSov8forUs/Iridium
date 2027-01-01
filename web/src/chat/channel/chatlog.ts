// 聊天记录 of a channel (docs/channels.md "聊天记录"; kumo, 2027-01-02): what was said in it, looked
// through by words, who, what it carries and what it is, all together; its panel
// (chatlogpanel.tsx) drops from the top bar, its key, or ⋯; a message pressed is gone to in the
// conversation behind it, the way back to the panel kept as it was. And the messages the one looking
// marked (书签).
import { infiniteQueryOptions, keepPreviousData } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";
import { api, queryClient, seenLog, type LogAsk } from "../../api/client";
import type { Agent } from "../../api/types.gen";
import { openChat } from "../../route";
import { seedSpans } from "../spans";
import { msgOf, type Msg } from "./lib";
import { seek } from "./seek";

export const HAS = ["image", "video", "file", "link", "change"] as const;
export const IS = ["reply", "wait", "chosen", "marked"] as const;
export type Has = (typeof HAS)[number];
export type Is = (typeof IS)[number];
/** What the panel is narrowed by: any of by, any of has, all of is. */
export type Narrow = { q: string; by: string[]; has: Has[]; is: Is[] };
export const WHOLE: Narrow = { q: "", by: [], has: [], is: [] };

/** m: of its words the part to know it by; links: the addresses in all of them. */
export type LogRow = { m: Msg; links?: string[]; chosen?: string };
export type LogPage = { rows: LogRow[]; count?: number; next?: number };

/** x put among a, or taken out of it. */
export const flip = <T,>(a: T[], x: T) => (a.includes(x) ? a.filter((y) => y !== x) : [...a, x]);

export const PAGE = 24;
const askOf = (n: Narrow): LogAsk => ({ ...(n.q ? { q: n.q } : {}), ...(n.by.length ? { by: n.by } : {}), ...(n.has.length ? { has: n.has } : {}), is: ["said", ...n.is] });
/** What was found stays (gcTime): shown at once the next time it is asked for, and asked again
 *  behind (renew). */
export const logQ = (channel: string, n: Narrow) =>
  infiniteQueryOptions({
    queryKey: ["chatlog", channel, n.q, n.by, n.has, n.is] as const,
    initialPageParam: undefined as number | undefined,
    queryFn: async ({ pageParam, signal }): Promise<LogPage> => {
      const p = await api.channelRecords(channel, askOf(n), { before: pageParam, limit: PAGE, signal });
      const rows = p.data.flatMap((x): LogRow[] => {
        const m = msgOf(x, false);
        return m ? [{ m, ...(x._data?.links ? { links: x._data.links } : {}), ...(x._data?.chosen ? { chosen: x._data.chosen } : {}) }] : [];
      });
      return { rows: rows.reverse(), ...(p.count !== undefined ? { count: p.count } : {}), ...(p.more ? { next: p.start } : {}) };
    },
    getNextPageParam: (p) => p.next,
    staleTime: Infinity,
    gcTime: 60 * 60_000,
    retry: false,
    // What is picked or typed in it asks anew: what stood there stands a moment (chatlogpanel.tsx Found).
    placeholderData: keepPreviousData,
    meta: { inside: true },
  });

/** What is kept of n in channel asked for again, its first page alone, where it is not just read. */
function renew(channel: string, n: Narrow) {
  const { queryKey } = logQ(channel, n), had = queryClient.getQueryState(queryKey);
  if (!had?.data || had.fetchStatus !== "idle" || Date.now() - had.dataUpdatedAt < 5_000) return;
  queryClient.setQueryData(queryKey, (d) => d && { pages: d.pages.slice(0, 1), pageParams: d.pageParams.slice(0, 1) }, { updatedAt: had.dataUpdatedAt });
  void queryClient.invalidateQueries({ queryKey, exact: true });
}

/** The files changed by what a page's rows did, asked for as 改动 is picked (fold.ts reads them). */
export const changesQ = (channel: string, n: Narrow, before?: number) => ({
  queryKey: ["chatlog-work", channel, n.q, n.by, n.has, n.is, before ?? 0] as const,
  queryFn: async () => {
    const work = await api.channelWork(channel, { limit: PAGE, ask: askOf(n), ...(before !== undefined ? { before } : {}) });
    if (work?.length) seedSpans(work);
    return work?.length ?? 0;
  },
  staleTime: 60_000,
  retry: false,
  meta: { inside: true },
});

/** Who said something in it, as far as it is read: kept, so that one picked stays among those to pick
 *  from while nothing of theirs is shown. */
export type Who = { id: string; name: string; avatar?: string; agent?: Agent; node?: string };
/** The panel: open on channel; n, what it is narrowed by; away, one of it is being looked at in the
 *  conversation: at, which of the list's rows (k), and how far down it stood. */
export type Log = { channel: string; open: boolean; n: Narrow; away: boolean; at?: { k: string; y: number }; who: Map<string, Who> };
let log: Log | null = null;
const subs = new Set<() => void>();
const put = (l: Log | null) => {
  log = l;
  for (const f of subs) f();
};
const hear = (f: () => void) => (subs.add(f), () => void subs.delete(f));
/** What f reads of it, drawn again as that changes alone. */
export const useLog = <T,>(f: (l: Log | null) => T): T => useSyncExternalStore(hear, () => f(log));

export const now = () => log;

/** What the panel draws first, asked for as its key is pointed at, pressed or focused. */
export function logAhead(channel: string) {
  renew(channel, WHOLE);
  void queryClient.prefetchInfiniteQuery(logQ(channel, WHOLE));
  // Who may be picked (gate.ts useMembers).
  void queryClient.prefetchQuery({ queryKey: ["members", channel], queryFn: () => api.members(channel), staleTime: 5_000, retry: false });
}

/** Opens channel's 聊天记录, under the top bar of its conversation, which is gone to. */
export function showLog(channel: string) {
  logAhead(channel);
  put({ channel, open: true, n: WHOLE, away: false, who: new Map() });
  openChat(channel);
}
export const hideLog = () => void (log?.open && put({ ...log, open: false }));
export function narrow(n: Partial<Narrow>) {
  if (!log) return;
  const to = { ...log.n, ...n };
  renew(log.channel, to);
  put({ ...log, n: to, at: undefined });
}

/** To message n in the conversation, from row k of the list, y down it; stay: the panel stays (a
 *  computer's), else it is put away with its way back. */
export function goLog(n: number, k: string, y: number, stay: boolean) {
  if (!log) return;
  put({ ...log, open: stay, away: true, at: { k, y } });
  seek(log.channel, n);
}
/** Back to the panel as it was. */
export const backToLog = () => log && put({ ...log, open: true });
/** The one looked at let go; the conversation left, the panel too. */
export const leaveLog = (channel: string, gone = false) => void (log?.channel === channel && (log.away || (gone && log.open)) && put({ ...log, away: false, ...(gone ? { open: false } : {}) }));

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
    void queryClient.invalidateQueries({ queryKey: ["chatlog", channel], predicate: (q) => (q.queryKey[5] as Is[]).includes("marked") });
  } catch (e) {
    to(!on);
    throw e;
  }
}
