// The groups and channels the Iridiums linked here share (docs/node.md "目标"): carried directly
// over the event stream as "noderows" (prewarmed and maintained by the server), with fallback to
// Satori's guild.list and channel.list when connected to an older daemon that does not carry it.
import { useEffect, useMemo, useSyncExternalStore } from "react";
import { queryClient, sat } from "./api/client";
import { useQuery } from "./api/query";
import type { NodeRows, Session, Workspace } from "./api/types.gen";
import { keepQuery, keptQuery, canUseHost, useApps, useMe } from "./data";
import { nodeRowsFromDevice } from "./device/first";
import { isFar, NODE_TYPE } from "./node";
import { beginMaking, MAKING, onPending, overNodeRows, pendingVersion } from "./pending";
import { settled } from "./prefetch";
import { getCarried, setCarried, useCarried } from "./store";
import { events, type SatoriEvent } from "./stream";

/** What the nodes share here: their groups (Workspace, its id the number there, node its app's ID
 *  here) and their channels (Session rows, ids "<node>/<ID>", workspace the group's number there). */
export type { NodeRows };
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

/** The nodes' rows of guild.list and channel.list (fallback when the stream does not carry "noderows"). */
export async function readNodeRows(): Promise<NodeRows> {
  const [gs, cs] = await Promise.all([every<{ id: string; name?: string; _data?: Workspace }>("guild.list"), every<{ id: string; name?: string; _data?: Session }>("channel.list")]);
  return {
    guilds: gs.flatMap((g) => (g._data?.node ? [{ ...g._data, name: g._data.name || g.name || "" }] : [])),
    channels: cs.flatMap((c) => (c._data?.node ? [{ ...c._data, id: c._data.id || c.id }] : [])),
  };
}

export const nodeRowsQ = { queryKey: ["noderows"], staleTime: 30_000, ...keptQuery<NodeRows>("noderows", readNodeRows) };

/** The nodes and whether each is connected, as last seen (useNodeRows fallback). */
let nodesWere: string | undefined;

function useNodeAccess() {
  const me = useMe().data;
  const apps = useApps().data?.apps;
  return canUseHost(me) || !!apps?.some((a) => !!(a.linkGrant?.bash || a.linkGrant?.guilds?.length));
}

export function useNodeRows(): NodeRows {
  const full = useNodeAccess();
  const carried = useCarried<NodeRows>("noderows");
  const pv = useSyncExternalStore(onPending, pendingVersion, pendingVersion);
  // Fallback when connected to a daemon that does not carry "noderows" over the stream.
  const q = useQuery({ ...nodeRowsQ, enabled: false });
  const apps = useApps().data?.apps;
  const channels = useCarried<number>("channels");
  const nodes = (apps ?? [])
    .filter((a) => a.type === NODE_TYPE)
    .map((a) => `${a.id}:${a.online ? 1 : 0}:${JSON.stringify(a.linkGrant)}:${channels}`)
    .join(" ");
  useEffect(() => {
    if (carried !== undefined) return;
    if (full && !q.dataUpdatedAt) nodeRowsAhead();
  }, [full, carried !== undefined]);
  useEffect(() => {
    if (carried !== undefined) return;
    const was = nodesWere;
    nodesWere = nodes;
    if (full && was !== undefined && was !== nodes) readSoon(0);
  }, [full, nodes, carried !== undefined]);
  useEffect(() => {
    if (!full || carried !== undefined) return;
    events.add(heard);
    return () => void events.delete(heard);
  }, [full, carried !== undefined]);
  const fallback = useMemo(() => (q.data ? overNodeRows(q.data) : undefined), [q.data, pv]);
  if (!full) return NO_NODE_ROWS;
  return carried ?? fallback ?? NO_NODE_ROWS;
}

/** A node's channel's row as last read, drawn again as it is read again; none for this one's own. */
export function useNodeRow(id: string | null | undefined): Session | undefined {
  const full = useNodeAccess();
  const carried = useCarried<NodeRows>("noderows");
  const pv = useSyncExternalStore(onPending, pendingVersion, pendingVersion);
  const q = useQuery({ ...nodeRowsQ, enabled: false });
  const rows = useMemo(() => carried ?? (q.data ? overNodeRows(q.data) : undefined), [carried, q.data, pv]);
  return full && isFar(id) ? rows?.channels.find((c) => c.id === id) : undefined;
}

/** A node's channel's row as last read, at the time asked (a row dropped on a chat); none for this
 *  one's own. */
export const nodeRowOf = (id: string | null | undefined): Session | undefined => {
  if (!isFar(id)) return undefined;
  const rows = getCarried<NodeRows>("noderows") ?? queryClient.getQueryData<NodeRows>(nodeRowsQ.queryKey);
  return rows ? overNodeRows(rows).channels.find((c) => c.id === id) : undefined;
};

/** Whether the rows were read from the server here once (not only kept from before). */
export const nodeRowsRead = () =>
  (!nodeRowsFromDevice() && getCarried<NodeRows>("noderows") !== undefined) || (queryClient.getQueryState(nodeRowsQ.queryKey)?.dataUpdatedAt ?? 0) > 0;

/** How long after an event the rows are read again, at most: the events of a reply being written
 *  come many a second. */
export const READ_EVERY = 2_000;
let timer: ReturnType<typeof setTimeout> | undefined;
let inFlight: Promise<void> | undefined;
let again = false;

function fetchNodeRows(): Promise<void> {
  if (inFlight) return inFlight;
  if (timer) {
    clearTimeout(timer);
    timer = undefined;
  }
  inFlight = queryClient
    .fetchQuery({ ...nodeRowsQ, staleTime: 0 })
    .then(
      () => {},
      () => {},
    )
    .finally(() => {
      inFlight = undefined;
      if (again) {
        again = false;
        readSoon();
      }
    });
  return inFlight;
}

/** The rows read again soon: one read at a time, those asked meanwhile one more after it. */
export function readSoon(wait = READ_EVERY) {
  if (inFlight) return void (again = true);
  if (timer) {
    if (wait > 0) return;
    clearTimeout(timer);
  }
  timer = setTimeout(() => {
    timer = undefined;
    void fetchNodeRows();
  }, wait);
}

function persistNodeRows(rows: NodeRows): NodeRows {
  return keepQuery("noderows", {
    ...rows,
    channels: rows.channels.filter((c) => !c.id.startsWith(MAKING)),
  });
}

/** An event of a node's channel: its row (last words, time) read again; not each piece of a reply
 *  still being written. One of a node's group (guild-added, -updated: renamed, moved; -removed):
 *  the groups read again. */
export function heard(e: SatoriEvent) {
  const chId = e.channel?.id;
  if (isFar(chId)) {
    if (e.type === "message-updated" && e.message?._data?.writing) return;
    if (e.type === "message-created" && chId) {
      const at = e.message?.created_at || Date.now();
      queryClient.setQueryData<NodeRows>(nodeRowsQ.queryKey, (was) => {
        if (!was || !was.channels.some((c) => c.id === chId)) return was;
        const next = {
          ...was,
          channels: was.channels.map((c) => (c.id === chId && at > c.updatedAt ? { ...c, updatedAt: at } : c)),
        };
        persistNodeRows(next);
        return next;
      });
    }
    readSoon();
    return;
  }
  if (!e.channel && isFar(e.guild?.id) && e.type.startsWith("guild-")) readSoon();
}

function updateNodeChannels(fn: (channels: Session[]) => Session[]) {
  const carried = getCarried<NodeRows>("noderows");
  if (carried !== undefined) {
    setCarried("noderows", { ...carried, channels: fn(carried.channels) });
  }
  queryClient.setQueryData<NodeRows>(nodeRowsQ.queryKey, (was) => {
    const base = was ?? NO_NODE_ROWS;
    const next = { ...base, channels: fn(base.channels) };
    persistNodeRows(next);
    return next;
  });
}

/** Optimistically insert a created remote channel into the cached node rows so it renders at once. */
export function seedNodeChannel(row: Session) {
  updateNodeChannels((channels) => [row, ...channels.filter((c) => c.id !== row.id)]);
}

/** A remote channel being made in a node's group: stands in node rows at once under a temporary
 *  MAKING id (shared with pending.ts beginMaking for FLIP continuity), settles into the real id
 *  once channel.create answers, and drops on failure. */
export async function makingNode(row: Omit<Session, "id">, make: () => Promise<string | null>): Promise<string | null> {
  const { tempId, finish } = beginMaking();
  const temp = { ...row, id: tempId } as Session;
  seedNodeChannel(temp);
  let id: string | null = null;
  try {
    id = await make();
  } finally {
    finish(id);
    updateNodeChannels((channels) => {
      const rest = channels.filter((c) => c.id !== tempId);
      if (id && !rest.some((c) => c.id === id)) return [{ ...row, id } as Session, ...rest];
      return rest;
    });
  }
  return id;
}

/** Read once the page is idle (useNodeRows fallback), a non-guest's. */
export const nodeRowsAhead = () => void settled().then(() => { if (!nodeRowsRead()) void fetchNodeRows(); });
