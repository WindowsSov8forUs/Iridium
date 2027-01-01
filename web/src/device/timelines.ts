// Dedicated device cache for channel lightweight timelines (kumo #148): stored in the existing
// ir-device "chats" object store under "timeline:<channel>" and tracked in "entries" with
// cat: "timeline" so Settings › 缓存 displays, clears, and sweeps timelines independently.
// Respects conf.chats ("在本机保存会话内容"): when disabled, timelines stay in tab memory only
// and are neither read from nor written to IndexedDB.
import type { ChannelTimeline } from "../api/types.gen";
import { asked, db, done, drop, getConf } from "./store";

export const TIMELINE_FORMAT = 2;

type KeptTimeline = {
  key: string;
  v: number;
  tz: number;
  at: number;
  data: ChannelTimeline;
};

const keyOf = (id: string) => `timeline:${id}`;
const mem = new Map<string, { tz: number; data: ChannelTimeline }>();
const currentTZ = () => new Date().getTimezoneOffset();

/** Synchronous in-memory peek for zero-frame-delay rendering on repeat opens or after prefetch. */
export function peekTimeline(id: string): ChannelTimeline | undefined {
  const hit = mem.get(id);
  if (!hit || hit.tz !== currentTZ()) return undefined;
  return hit.data;
}

/** Clears the in-memory mirror when the user clears the "timeline" cache or disables chat caching. */
export function clearTimelineMem(id?: string) {
  if (id === undefined) mem.clear();
  else mem.delete(id);
}

/** Loads the cached timeline for channel id from IndexedDB (only when conf.chats is enabled). */
export async function loadTimeline(id: string): Promise<ChannelTimeline | undefined> {
  const tz = currentTZ();
  const hit = mem.get(id);
  if (hit && hit.tz === tz) return hit.data;
  const conf = await getConf();
  if (!conf.chats) return undefined;
  const d = await db();
  if (!d) return undefined;
  const row = await asked(
    d.transaction("chats").objectStore("chats").get(keyOf(id)) as IDBRequest<KeptTimeline | undefined>,
  ).catch(() => undefined);
  if (!row) return undefined;
  if (row.v !== TIMELINE_FORMAT || row.tz !== tz || !row.data || !Array.isArray(row.data.buckets)) {
    void drop([keyOf(id)]);
    return undefined;
  }
  mem.set(id, { tz, data: row.data });
  void touch(row.key);
  return row.data;
}

/** Saves a channel's timeline in tab memory, and persists to IndexedDB only when conf.chats is on. */
export async function saveTimeline(id: string, data: ChannelTimeline): Promise<void> {
  const tz = currentTZ();
  mem.set(id, { tz, data });
  const conf = await getConf();
  if (!conf.chats) return;
  const d = await db();
  if (!d) return;
  const now = Date.now();
  const row: KeptTimeline = { key: keyOf(id), v: TIMELINE_FORMAT, tz, at: now, data };
  let size = 0;
  try {
    size = JSON.stringify(row).length * 2;
  } catch {
    return;
  }
  const t = d.transaction(["chats", "entries"], "readwrite");
  t.objectStore("chats").put(row);
  t.objectStore("entries").put({ key: row.key, cat: "timeline", size, used: now });
  await done(t).catch(() => {});
}

async function touch(key: string) {
  const d = await db();
  if (!d) return;
  const t = d.transaction("entries", "readwrite");
  const s = t.objectStore("entries");
  const e = await asked(s.get(key) as IDBRequest<{ key: string; cat: string; size: number; used: number } | undefined>).catch(() => undefined);
  if (e) s.put({ ...e, used: Date.now() });
  await done(t).catch(() => {});
}
