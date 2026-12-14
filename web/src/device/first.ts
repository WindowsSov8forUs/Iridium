// The first screen from this device (docs/plan.md "本机缓存"; kumo, 2026-11-23: the faces came
// late at each start of the app, the cache there but unused): the carried states the sidebar is
// drawn from, kept here as the stream brings them and put back before the first frame, so a start
// draws the rows with their faces at once (their versions known, the pictures the cache's), not
// after the stream's four round trips. The stream's own replace them as they come. The sessions
// ("list", "guilds") only while chats are kept (the 缓存 page); the faces' versions always.
import { getCarried, onCarried, setCarried } from "../store";

const KEY = "ir-first";
const CHATS = "ir-first-chats";
const FACES = ["faces", "avatars"];
const ROWS = ["list", "guilds", "noderows"];

const chatsKept = () => {
  try {
    return localStorage.getItem(CHATS) !== "0";
  } catch {
    return false;
  }
};

// The list and remote node rows as put back, till the stream's own take their place.
let restored: unknown;
let restoredNodeRows: unknown;
/** Whether the sessions' list is still this device's, not yet the server's: what reads a turn
 *  ending from it (unread, turns' ends, chats let go) waits for the server's. */
export const listFromDevice = () => restored !== undefined && getCarried("list") === restored;
/** Whether carried "noderows" is still this device's restored copy, not yet from the server stream. */
export const nodeRowsFromDevice = () => restoredNodeRows !== undefined && getCarried("noderows") === restoredNodeRows;

/** Puts back what was kept, before the page is first drawn; a state already there is left. */
export function restore() {
  try {
    const raw = localStorage.getItem(KEY);
    if (raw !== null) lastSaved = raw;
    const kept = JSON.parse(raw ?? "null") as Record<string, unknown> | null;
    if (!kept) return;
    for (const k of chatsKept() ? [...FACES, ...ROWS] : FACES) if (kept[k] !== undefined && getCarried(k) === undefined) setCarried(k, kept[k]);
    if (getCarried("list") === kept.list) restored = kept.list;
    if (getCarried("noderows") === kept.noderows) restoredNodeRows = kept.noderows;
  } catch {
    // Not readable (private mode, a broken entry): drawn from the stream as before.
  }
}

/** How long to wait before persisting sidebar state (docs/plan.md "本机缓存": 2s after changes,
 *  and immediately on pagehide / beforeunload / visibilitychange). */
export const SAVE_DELAY = 2_000;
/** Sidebar rows truncate last.text to a single line: cap the stored preview so hundreds of
 *  sessions with long prompts never overflow localStorage's 5 MB quota and drop faces/rows. */
const MAX_LAST_TEXT = 200;

function slimList(list: unknown, activeOnly = false): unknown {
  if (!Array.isArray(list)) return list;
  let changed = false;
  const next: unknown[] = [];
  for (const item of list) {
    if (!item || typeof item !== "object") {
      next.push(item);
      continue;
    }
    const s = item as { archived?: boolean; subagent?: boolean; last?: { text?: unknown } };
    if (activeOnly && (s.archived || s.subagent)) {
      changed = true;
      continue;
    }
    if (s.last && typeof s.last.text === "string" && s.last.text.length > MAX_LAST_TEXT) {
      changed = true;
      next.push({ ...item, last: { ...s.last, text: s.last.text.slice(0, MAX_LAST_TEXT) } });
    } else {
      next.push(item);
    }
  }
  return changed ? next : list;
}

function slimNodeRows(nr: unknown, activeOnly = false): unknown {
  if (!nr || typeof nr !== "object") return nr;
  const channels = (nr as { channels?: unknown }).channels;
  const slim = slimList(channels, activeOnly);
  return slim === channels ? nr : { ...(nr as Record<string, unknown>), channels: slim };
}

let due: ReturnType<typeof setTimeout> | undefined;
let lastSaved: string | undefined;
// Let go (forgetFirst): nothing written again till the page is loaded anew.
let gone = false;
export function flushFirst() {
  if (due !== undefined) {
    clearTimeout(due);
    due = undefined;
  }
  save();
}
function save() {
  due = undefined;
  if (gone) return;
  const keepRows = chatsKept();
  const out: Record<string, unknown> = {};
  for (const k of keepRows ? [...FACES, ...ROWS] : FACES) {
    const v = getCarried(k);
    if (v !== undefined) out[k] = k === "list" ? slimList(v) : k === "noderows" ? slimNodeRows(v) : v;
  }
  let raw: string;
  try {
    raw = JSON.stringify(out);
  } catch {
    return;
  }
  if (raw === lastSaved) return;
  try {
    localStorage.setItem(KEY, raw);
    lastSaved = raw;
  } catch {
    // Quota tight: first drop archived/subagent rows so active sidebar & favorite rows survive;
    // only if even active rows do not fit fall back to faces and guilds alone.
    if (!keepRows || (out.list === undefined && out.noderows === undefined)) return;
    try {
      const compact: Record<string, unknown> = { ...out };
      if (compact.list !== undefined) compact.list = slimList(compact.list, true);
      if (compact.noderows !== undefined) compact.noderows = slimNodeRows(compact.noderows, true);
      const activeRaw = JSON.stringify(compact);
      localStorage.setItem(KEY, activeRaw);
      lastSaved = activeRaw;
      return;
    } catch {}
    try {
      const { list: _list, noderows: _nr, ...essential } = out;
      const fallback = JSON.stringify(essential);
      localStorage.setItem(KEY, fallback);
      lastSaved = fallback;
    } catch {}
  }
}

/** Trims an oversized ir-first entry in localStorage so small essential keys (e.g. favorites)
 *  can always be persisted even when localStorage is near its 5 MB quota. */
export function shrinkFirst(): boolean {
  try {
    const raw = localStorage.getItem(KEY);
    if (!raw) return false;
    const kept = JSON.parse(raw) as Record<string, unknown> | null;
    if (!kept || (kept.list === undefined && kept.noderows === undefined)) return false;
    const compact: Record<string, unknown> = { ...kept };
    if (compact.list !== undefined) compact.list = slimList(compact.list, true);
    if (compact.noderows !== undefined) compact.noderows = slimNodeRows(compact.noderows, true);
    const activeRaw = JSON.stringify(compact);
    if (activeRaw.length < raw.length) {
      localStorage.setItem(KEY, activeRaw);
      lastSaved = activeRaw;
      return true;
    }
    const { list: _list, noderows: _nr, ...essential } = kept;
    const fallback = JSON.stringify(essential);
    localStorage.setItem(KEY, fallback);
    lastSaved = fallback;
    return true;
  } catch {
    return false;
  }
}

/** Keeps them as they change: written 2s after (not at each of a turn's many), and as the
 *  page hides or unloads. */
export function watch() {
  const keys = new Set([...FACES, ...ROWS]);
  onCarried((k) => {
    if (keys.has(k) && due === undefined) due = setTimeout(save, SAVE_DELAY);
  });
  addEventListener("pagehide", () => due !== undefined && flushFirst());
  addEventListener("beforeunload", () => due !== undefined && flushFirst());
  document.addEventListener("visibilitychange", () => document.visibilityState === "hidden" && due !== undefined && flushFirst());
}

/** Whether the sessions are kept too (the 缓存 page's 在本机保存会话内容); off, they are let go. */
export function keepChats(on: boolean) {
  try {
    localStorage.setItem(CHATS, on ? "1" : "0");
  } catch {}
  save();
}

/** All of it let go (the login ended). */
export function forgetFirst() {
  gone = true;
  lastSaved = undefined;
  if (due !== undefined) clearTimeout(due), (due = undefined);
  try {
    localStorage.removeItem(KEY);
  } catch {}
}
