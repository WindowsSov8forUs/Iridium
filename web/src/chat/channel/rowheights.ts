// Per-channel persistent row height cache and remembered WorkLine step-row counts.
// Stored synchronously in memory and flushed (debounced) to localStorage so reopening or
// reloading a stable channel restores exact per-channel row heights and expanded tool counts
// on frame 0 without layout jumps.
const ROW_KEY = "ir:rowh1";
const ROW_CHANNELS = 64;
const ROW_PER_CHANNEL = 200;

const WORK_KEY = "ir:workrows1";
const WORK_MAX = 256;

export type ChannelRowHeights = {
  w: number;
  layout: string;
  at: number;
  rows: Record<string, [number, string]>;
};

let rowStore: Record<string, ChannelRowHeights> | null = null;
let workStore: Record<string, [number, number]> | null = null;
let rowTimer: ReturnType<typeof setTimeout> | undefined;
let workTimer: ReturnType<typeof setTimeout> | undefined;

function loadRows(): Record<string, ChannelRowHeights> {
  if (rowStore) return rowStore;
  rowStore = {};
  if (typeof localStorage === "undefined") return rowStore;
  try {
    const raw = JSON.parse(localStorage.getItem(ROW_KEY) ?? "{}") as unknown;
    if (raw && typeof raw === "object" && !Array.isArray(raw)) {
      for (const [id, v] of Object.entries(raw as Record<string, unknown>)) {
        if (!v || typeof v !== "object") continue;
        const r = v as Partial<ChannelRowHeights>;
        if (typeof r.w === "number" && r.w > 0 && typeof r.layout === "string" && r.rows && typeof r.rows === "object") {
          const rows: Record<string, [number, string]> = {};
          for (const [k, pair] of Object.entries(r.rows)) {
            if (Array.isArray(pair) && typeof pair[0] === "number" && pair[0] > 0 && typeof pair[1] === "string") {
              rows[k] = [pair[0], pair[1]];
            }
          }
          rowStore[id] = { w: r.w, layout: r.layout, at: typeof r.at === "number" ? r.at : 0, rows };
        }
      }
    }
  } catch {
    rowStore = {};
  }
  return rowStore;
}

function flushRows() {
  rowTimer = undefined;
  if (!rowStore || typeof localStorage === "undefined") return;
  const ids = Object.keys(rowStore).sort((a, b) => (rowStore![b]!.at ?? 0) - (rowStore![a]!.at ?? 0));
  for (const id of ids.slice(ROW_CHANNELS)) delete rowStore[id];
  try {
    localStorage.setItem(ROW_KEY, JSON.stringify(rowStore));
  } catch {
    // Trim oldest half if quota is tight.
    for (const id of ids.slice(Math.floor(ROW_CHANNELS / 2))) delete rowStore[id];
    try {
      localStorage.setItem(ROW_KEY, JSON.stringify(rowStore));
    } catch {
      // Unavailable or full storage: keep in-memory cache only.
    }
  }
}

function scheduleRowFlush() {
  if (rowTimer !== undefined) return;
  rowTimer = setTimeout(flushRows, 800);
}

/** Returns persisted row heights for channel if layout matches; undefined otherwise. */
export function persistedRowHeights(channel: string, layout: string): ChannelRowHeights | undefined {
  if (!channel) return undefined;
  const hit = loadRows()[channel];
  if (!hit || hit.layout !== layout || !(hit.w > 0)) return undefined;
  return hit;
}

/** Records a measured row height for channel under its width, layout key, and content signature. */
export function rememberRowHeight(channel: string, layout: string, w: number, key: string, h: number, sig: string): void {
  if (!channel || !(w > 0) || !(h > 0)) return;
  const all = loadRows();
  let rec = all[channel];
  const rw = Math.round(w * 100) / 100;
  const rh = Math.round(h * 100) / 100;
  if (!rec || rec.layout !== layout || Math.abs(rec.w - rw) > 0.5) {
    rec = { w: rw, layout, at: Date.now(), rows: {} };
    all[channel] = rec;
  }
  const prev = rec.rows[key];
  if (prev && Math.abs(prev[0] - rh) < 0.02 && prev[1] === sig) return;
  rec.rows[key] = [rh, sig];
  rec.at = Date.now();
  const keys = Object.keys(rec.rows);
  if (keys.length > ROW_PER_CHANNEL) {
    for (const k of keys.slice(0, keys.length - ROW_PER_CHANNEL)) delete rec.rows[k];
  }
  scheduleRowFlush();
}

/** Drops keys no longer in the channel's row list. */
export function pruneRowHeights(channel: string, keep: ReadonlySet<string>): void {
  if (!channel || !rowStore) return;
  const rec = rowStore[channel];
  if (!rec) return;
  let dirty = false;
  for (const k of Object.keys(rec.rows)) {
    if (!keep.has(k)) {
      delete rec.rows[k];
      dirty = true;
    }
  }
  if (dirty) scheduleRowFlush();
}

function loadWork(): Record<string, [number, number]> {
  if (workStore) return workStore;
  workStore = {};
  if (typeof localStorage === "undefined") return workStore;
  try {
    const raw = JSON.parse(localStorage.getItem(WORK_KEY) ?? "{}") as unknown;
    if (raw && typeof raw === "object" && !Array.isArray(raw)) {
      for (const [k, v] of Object.entries(raw as Record<string, unknown>)) {
        if (Array.isArray(v) && typeof v[0] === "number" && v[0] >= 0 && typeof v[1] === "number") {
          workStore[k] = [v[0], v[1]];
        }
      }
    }
  } catch {
    workStore = {};
  }
  return workStore;
}

function flushWork() {
  workTimer = undefined;
  if (!workStore || typeof localStorage === "undefined") return;
  const keys = Object.keys(workStore).sort((a, b) => (workStore![b]![1] ?? 0) - (workStore![a]![1] ?? 0));
  for (const k of keys.slice(WORK_MAX)) delete workStore[k];
  try {
    localStorage.setItem(WORK_KEY, JSON.stringify(workStore));
  } catch {
    // Full or private storage: keep in-memory cache only.
  }
}

/** Returns the remembered rendered step-row count (tools + thinking) for a WorkLine, if known. */
export function rememberedWorkRows(channel: string, n: number): number | undefined {
  const hit = loadWork()[`${channel} ${n}`];
  return hit ? hit[0] : undefined;
}

/** Records the exact rendered step-row count (tools + thinking) for a WorkLine. */
export function rememberWorkRows(channel: string, n: number, count: number): void {
  if (!channel || !Number.isInteger(count) || count < 0) return;
  const k = `${channel} ${n}`;
  const all = loadWork();
  const prev = all[k];
  if (prev && prev[0] === count) return;
  all[k] = [count, Date.now()];
  if (workTimer === undefined) workTimer = setTimeout(flushWork, 600);
}

/** Resets in-memory caches (for tests). */
export function resetRowHeights(): void {
  if (rowTimer !== undefined) clearTimeout(rowTimer);
  if (workTimer !== undefined) clearTimeout(workTimer);
  rowTimer = undefined;
  workTimer = undefined;
  rowStore = null;
  workStore = null;
}

if (typeof window !== "undefined") {
  window.addEventListener("pagehide", () => {
    flushRows();
    flushWork();
  });
}
