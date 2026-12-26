// The first screen from this device (docs/web.md "本机缓存"; kumo, 2026-11-23: the faces came
// late at each start of the app, the cache there but unused): the carried states the sidebar is
// drawn from, kept here as the stream brings them and put back before the first frame, so a start
// draws the rows with their faces at once (their versions known, the pictures the cache's), not
// after the stream's four round trips. The stream's own replace them as they come. The sessions
// ("list", "guilds") only while chats are kept (the 缓存 page); the faces' versions always.
//
// Kept in the device's database (store.ts "conf", key "first"), not localStorage (2026-12-18): the
// macOS WebKit keeps every localStorage write in its WAL till the app is opened again (it never
// checkpoints one while open), and this snapshot, megabytes rewritten every few seconds, grew one
// Mac's to 20 GB in two days. The database there checkpoints as any SQLite does.
import { getCarried, onCarried, setCarried } from "../store";
import { confShelf, takeLegacy, type Shelf } from "./store";

//
// The archived sessions, most of a long list and seldom changed, are kept apart (key
// "first-archived") and written only as one of them changes: with the rest, 1600 of them were
// written again every 2s for as long as any session worked.

// The appearance packs too (key "first-packs"), small and seldom changed, written as they change: a
// pack turned off was drawn again at the next start, till the stream came, while the snapshot was
// still the minute's before (kumo, 2026-12-24); what is written as a page unloads may not be kept.

/** Their keys in the database's "conf" store. */
const KEY = "first";
const ARCHIVED_KEY = "first-archived";
const PACKS_KEY = "first-packs";
const PACKS = "packs";
/** Where it was kept before 2026-12-18: moved into the database at the next start, and let go. */
const LEGACY = "ir-first";
const CHATS = "ir-first-chats";
const FACES = ["faces", "avatars"];
const ROWS = ["list", "guilds", "noderows"];

let shelf = confShelf(KEY);
let archivedShelf = confShelf(ARCHIVED_KEY);
let packsShelf = confShelf(PACKS_KEY);
/** The shelves used from now on (tests). */
export const setShelf = (s: Shelf, archived: Shelf, packs?: Shelf) => void ((shelf = s), (archivedShelf = archived), packs && (packsShelf = packs));

type Row = { archived?: boolean };
const isArchived = (r: unknown) => !!(r as Row | null)?.archived;
/** The archived rows as last kept: a row that did not change is the object it was (store.ts
 *  sharedRows), so the same objects are the same rows. */
let lastArchived: unknown[] = [];
const sameRows = (a: unknown[], b: unknown[]) => a.length === b.length && a.every((x, i) => x === b[i]);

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

/** How long the first frame waits for the snapshot (main.tsx): read from the device's database in
 *  a few milliseconds; past this the page is drawn from the stream, and the snapshot put in as it
 *  comes for what the stream has not brought yet. */
export const RESTORE_WAIT = 150;

/** Puts back what was kept, before the page is first drawn; a state already there is left. */
export async function restore() {
  const legacy = takeLegacy(LEGACY);
  let raw: string | undefined, rawArchived: string | undefined, rawPacks: string | undefined;
  try {
    [raw, rawArchived, rawPacks] = await Promise.all([shelf.get(), archivedShelf.get(), packsShelf.get()]);
  } catch {
    // Not readable (a private window, a broken database): drawn from the stream as before.
  }
  if (rawPacks !== undefined && !gone && getCarried(PACKS) === undefined)
    try {
      const parsed = JSON.parse(rawPacks) as { packs?: unknown; worn?: unknown } | null;
      if (parsed && typeof parsed === "object" && Array.isArray(parsed.packs) && parsed.worn && typeof parsed.worn === "object") setCarried(PACKS, parsed);
    } catch {
      // A broken entry: drawn from the stream.
    }
  if (raw === undefined && legacy !== undefined) {
    raw = legacy;
    void shelf.put(legacy).catch(() => {});
  }
  if (raw === undefined || gone) return;
  try {
    const kept = JSON.parse(raw) as Record<string, unknown> | null;
    if (!kept) return;
    lastSaved ??= raw;
    if (rawArchived !== undefined && Array.isArray(kept.list)) {
      lastArchived = JSON.parse(rawArchived) as unknown[];
      kept.list = [...kept.list.filter((x) => !isArchived(x)), ...lastArchived];
    }
    for (const k of chatsKept() ? [...FACES, ...ROWS] : FACES) if (kept[k] !== undefined && getCarried(k) === undefined) setCarried(k, kept[k]);
    if (getCarried("list") === kept.list) restored = kept.list;
    if (getCarried("noderows") === kept.noderows) restoredNodeRows = kept.noderows;
  } catch {
    // A broken entry: drawn from the stream as before.
  }
}

/** How long to wait before persisting sidebar state (docs/web.md "本机缓存": a minute after
 *  changes, and as the page hides or unloads). It is the whole of what the sidebar draws, written
 *  again as any session's last words change, 0.7 MB each time: every 10s it was 6 GB a day to the
 *  disk while agents worked, for a copy only a page killed outright reads that late. */
export const SAVE_DELAY = 60_000;
/** Sidebar rows truncate last.text to a single line: the stored preview is capped, so hundreds of
 *  sessions with long prompts are not kept whole. */
const MAX_LAST_TEXT = 200;

function slimList(list: unknown): unknown {
  if (!Array.isArray(list)) return list;
  let changed = false;
  const next: unknown[] = [];
  for (const item of list) {
    const s = item as { last?: { text?: unknown } } | null;
    if (s && typeof s === "object" && s.last && typeof s.last.text === "string" && s.last.text.length > MAX_LAST_TEXT) {
      changed = true;
      next.push({ ...s, last: { ...s.last, text: s.last.text.slice(0, MAX_LAST_TEXT) } });
    } else {
      next.push(item);
    }
  }
  return changed ? next : list;
}

const liveOf = (list: unknown) => (Array.isArray(list) ? list.filter((x) => !isArchived(x)) : list);

function saveArchived(list: unknown) {
  if (!Array.isArray(list)) return;
  const rows = list.filter(isArchived);
  if (sameRows(rows, lastArchived)) return;
  lastArchived = rows;
  void archivedShelf.put(JSON.stringify(slimList(rows))).catch(() => lastArchived === rows && (lastArchived = []));
}

function slimNodeRows(nr: unknown): unknown {
  if (!nr || typeof nr !== "object") return nr;
  const obj = nr as Record<string, unknown>;
  const channels = obj.channels;
  const slim = slimList(channels);
  if (slim === channels && !("nodes" in obj)) return nr;
  const { nodes: _drop, ...rest } = obj;
  return { ...rest, channels: slim };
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
  const out: Record<string, unknown> = {};
  for (const k of chatsKept() ? [...FACES, ...ROWS] : FACES) {
    const v = getCarried(k);
    if (v !== undefined) out[k] = k === "list" ? slimList(liveOf(v)) : k === "noderows" ? slimNodeRows(v) : v;
  }
  if ("list" in out) saveArchived(getCarried("list"));
  let raw: string;
  try {
    raw = JSON.stringify(out);
  } catch {
    return;
  }
  if (raw === lastSaved) return;
  lastSaved = raw;
  // Not written (the database full or closed): the next change writes it again; a start waits for the stream.
  void shelf.put(raw).catch(() => lastSaved === raw && (lastSaved = undefined));
}

/** Keeps them as they change: written SAVE_DELAY after (not at each of a turn's many), and as the
 *  page hides or unloads. */
export function watch() {
  const keys = new Set([...FACES, ...ROWS]);
  onCarried((k) => {
    if (k === PACKS && !gone) void packsShelf.put(JSON.stringify(getCarried(PACKS) ?? null)).catch(() => {});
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
  takeLegacy(LEGACY);
  lastArchived = [];
  void shelf.drop().catch(() => {});
  void archivedShelf.drop().catch(() => {});
  void packsShelf.drop().catch(() => {});
}
