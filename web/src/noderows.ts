// The groups and channels the Iridiums linked here share (docs/node.md "目标"): Satori's guild.list
// and channel.list, of which the rows a node's (_data.node) are kept; this one's own come with the
// carried states as always. Read once the page is idle (so the sidebar is whole as drawn, kept by
// this browser for the next start), and again, a few seconds at most apart, as an event of a node's
// channel comes or a node goes or comes back (useNodeRows). Not for a guest: it sees nothing of a
// node.
import { useEffect } from "react";
import { queryClient, sat } from "./api/client";
import { useQuery } from "./api/query";
import type { Session, Workspace } from "./api/types.gen";
import { keptQuery, manages, useApps, useMe } from "./data";
import { isFar, NODE_TYPE } from "./node";
import { settled } from "./prefetch";
import { events, type SatoriEvent } from "./stream";

/** What the nodes share here: their groups (Workspace, its id the number there, node its app's ID
 *  here) and their channels (Session rows, ids "<node>/<ID>", workspace the group's number there). */
export type NodeRows = { guilds: Workspace[]; channels: Session[] };
export const NO_NODE_ROWS: NodeRows = { guilds: [], channels: [] };

type Listed<T> = { data: T[]; next?: string };

/** Every page of Satori list method. */
async function every<T>(method: string): Promise<T[]> {
  const out: T[] = [];
  let next: string | undefined;
  do {
    const l = await sat<Listed<T>>(method, next ? { next } : {});
    out.push(...(l.data ?? []));
    next = l.next || undefined;
  } while (next);
  return out;
}

/** The nodes' rows of guild.list and channel.list. */
export async function readNodeRows(): Promise<NodeRows> {
  const [gs, cs] = await Promise.all([every<{ id: string; name?: string; _data?: Workspace }>("guild.list"), every<{ id: string; name?: string; _data?: Session }>("channel.list")]);
  return {
    guilds: gs.flatMap((g) => (g._data?.node ? [{ ...g._data, name: g._data.name || g.name || "" }] : [])),
    channels: cs.flatMap((c) => (c._data?.node ? [{ ...c._data, id: c._data.id || c.id }] : [])),
  };
}

export const nodeRowsQ = { queryKey: ["noderows"], staleTime: 30_000, ...keptQuery<NodeRows>("noderows", readNodeRows) };

/** The nodes and whether each is connected, as last seen (useNodeRows). */
let nodesWere: string | undefined;

/** The nodes' rows as last read; none for a guest. */
export function useNodeRows(): NodeRows {
  const full = manages(useMe().data);
  // Read by nodeRowsAhead and readSoon alone, not as the page first draws: kept from before till then.
  const q = useQuery({ ...nodeRowsQ, enabled: false });
  const apps = useApps().data?.apps;
  // A node gone or back: its rows read again at once (offline, as last known, or as they are now;
  // #953: 已断开 stayed a while after it was back).
  const nodes = (apps ?? [])
    .filter((a) => a.type === NODE_TYPE)
    .map((a) => `${a.id}:${a.online ? 1 : 0}`)
    .join(" ");
  useEffect(() => {
    if (full && !q.dataUpdatedAt) nodeRowsAhead();
  }, [full]);
  useEffect(() => {
    const was = nodesWere;
    nodesWere = nodes;
    if (full && was !== undefined && was !== nodes) readSoon(0);
  }, [full, nodes]);
  useEffect(() => {
    if (!full) return;
    events.add(heard);
    return () => void events.delete(heard);
  }, [full]);
  return (full && q.data) || NO_NODE_ROWS;
}

/** A node's channel's row as last read, drawn again as it is read again; none for this one's own. */
export function useNodeRow(id: string | null | undefined): Session | undefined {
  const full = manages(useMe().data);
  const q = useQuery({ ...nodeRowsQ, enabled: false });
  return full && isFar(id) ? q.data?.channels.find((c) => c.id === id) : undefined;
}

/** A node's channel's row as last read, at the time asked (a row dropped on a chat); none for this
 *  one's own, nor for a guest (no node's rows are read for it). */
export const nodeRowOf = (id: string | null | undefined): Session | undefined =>
  isFar(id) ? queryClient.getQueryData<NodeRows>(nodeRowsQ.queryKey)?.channels.find((c) => c.id === id) : undefined;

/** Whether the rows were read from the server here once (not only kept from before). */
export const nodeRowsRead = () => (queryClient.getQueryState(nodeRowsQ.queryKey)?.dataUpdatedAt ?? 0) > 0;

/** How long after an event the rows are read again, at most: the events of a reply being written
 *  come many a second. */
export const READ_EVERY = 2_000;
let timer: ReturnType<typeof setTimeout> | undefined;
let reading = false;
let again = false;

/** The rows read again soon: one read at a time, those asked meanwhile one more after it. */
export function readSoon(wait = READ_EVERY) {
  if (reading) return void (again = true);
  if (timer) return;
  timer = setTimeout(() => {
    timer = undefined;
    reading = true;
    void queryClient
      .fetchQuery({ ...nodeRowsQ, staleTime: 0 })
      .catch(() => {})
      .finally(() => {
        reading = false;
        if (again) (again = false), readSoon();
      });
  }, wait);
}

/** An event of a node's channel: its row (last words, time) read again; not each piece of a reply
 *  still being written. One of a node's group (guild-added, -updated: renamed, moved; -removed):
 *  the groups read again. */
export function heard(e: SatoriEvent) {
  if (isFar(e.channel?.id) ? !(e.type === "message-updated" && e.message?._data?.writing) : !e.channel && isFar(e.guild?.id) && e.type.startsWith("guild-")) readSoon();
}

/** Read once the page is idle (useNodeRows), a non-guest's. */
export const nodeRowsAhead = () => void settled().then(() => queryClient.prefetchQuery(nodeRowsQ).catch(() => {}));
