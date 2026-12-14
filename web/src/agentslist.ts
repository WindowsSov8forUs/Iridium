import type { ManagedAgent, Status } from "./api/types.gen";

export const BUSY = new Set<Status>(["running", "compacting", "starting"]);
export const WORKING = new Set<Status>([...BUSY, "waiting"]);

// Group by the reader's civil date. A local day across a clock change can be 23 or 25 hours.
const day = (d: Date) => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / 86_400_000;
const two = (n: number) => String(n).padStart(2, "0");
export const dateOf = (d: Date) => [d.getFullYear(), two(d.getMonth() + 1), two(d.getDate())].join("-");
export const timeOf = (d: Date) => two(d.getHours()) + ":" + two(d.getMinutes());

export type ItemGroup<T extends { id: string } = ManagedAgent> = { key: string; rows: T[] };
export type AgentGroup = ItemGroup<ManagedAgent>;

function dateGroupKey(updatedAt: number, today: number, now: Date): string {
  if (!updatedAt) return "undated";
  const date = new Date(updatedAt);
  const age = today - day(date);
  return age <= 0 ? "today" : age === 1 ? "yesterday"
    : age < 7 ? dateOf(date) : date.getFullYear() === now.getFullYear() ? dateOf(date).slice(0, 7) : String(date.getFullYear());
}

export function agentGroups(agents: ManagedAgent[], archived: boolean, search: string, now: Date): AgentGroup[] {
  const q = search.trim().toLowerCase();
  const groups = new Map<string, ManagedAgent[]>();
  const today = day(now);
  const rows = agents.filter((a) => !!a.archived === archived && (!q ||
    [a.name, a.agent, a.model, a.node, a.id].some((x) => x?.toLowerCase().includes(q)) ||
    a.in?.some((ch) => ch.name.toLowerCase().includes(q))));
  rows.sort((a, b) => b.updatedAt - a.updatedAt || a.id.localeCompare(b.id));
  const running: ManagedAgent[] = [];
  for (const a of rows) {
    if (!archived && WORKING.has(a.status)) {
      running.push(a);
      continue;
    }
    const key = dateGroupKey(a.updatedAt, today, now);
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key)!.push(a);
  }
  const out = Array.from(groups, ([key, rows]) => ({ key, rows }));
  if (running.length) out.unshift({ key: "working", rows: running });
  return out;
}

/** Splits selected agent IDs into channel-coherent chunks so agents sharing a channel are
 *  submitted together (allowing the server to auto-archive emptied channels cleanly). */
export function chunkAgents(selected: readonly string[], rows: readonly ManagedAgent[], maxChunk = 40): string[][] {
  if (selected.length <= maxChunk) return selected.length ? [[...selected]] : [];
  const byId = new Map(rows.map((r) => [r.id, r]));
  const picked = new Set(selected);
  const byChannel = new Map<string, string[]>();
  for (const id of selected) {
    for (const ch of byId.get(id)?.in ?? []) {
      const list = byChannel.get(ch.id);
      if (list) list.push(id);
      else byChannel.set(ch.id, [id]);
    }
  }
  const seen = new Set<string>();
  const components: string[][] = [];
  for (const id of selected) {
    if (seen.has(id)) continue;
    const comp: string[] = [];
    const queue = [id];
    seen.add(id);
    while (queue.length) {
      const cur = queue.shift()!;
      comp.push(cur);
      for (const ch of byId.get(cur)?.in ?? []) {
        for (const peer of byChannel.get(ch.id) ?? []) {
          if (picked.has(peer) && !seen.has(peer)) {
            seen.add(peer);
            queue.push(peer);
          }
        }
      }
    }
    components.push(comp);
  }
  const chunks: string[][] = [];
  let cur: string[] = [];
  for (const comp of components) {
    if (cur.length > 0 && cur.length + comp.length > maxChunk) {
      chunks.push(cur);
      cur = [];
    }
    cur.push(...comp);
    if (cur.length >= maxChunk) {
      chunks.push(cur);
      cur = [];
    }
  }
  if (cur.length) chunks.push(cur);
  return chunks;
}

/** Splits IDs into fixed-size chunks for progress reporting on large selections. */
export function chunkIds(ids: readonly string[], maxChunk = 50): string[][] {
  if (ids.length <= maxChunk) return ids.length ? [[...ids]] : [];
  const out: string[][] = [];
  for (let i = 0; i < ids.length; i += maxChunk) out.push(ids.slice(i, i + maxChunk));
  return out;
}

/** Shift applies the clicked checkbox's new value over the displayed range. */
export function pickRange(order: string[], picked: Set<string>, id: string, anchor?: string) {
  const from = anchor ? order.indexOf(anchor) : -1;
  const to = order.indexOf(id);
  const ids = from < 0 || to < 0 ? [id] : order.slice(Math.min(from, to), Math.max(from, to) + 1);
  const next = new Set(picked);
  for (const key of ids) picked.has(id) ? next.delete(key) : next.add(key);
  return next;
}

/** The preview includes attached descendants even if the search hid them. The
 * server computes the actual selection and checks every opener again. */
export function affectedAgents(rows: ManagedAgent[], picked: Set<string>, archived: boolean) {
  const children = new Map<string, ManagedAgent[]>();
  for (const row of rows) {
    if (!row.launcher) continue;
    if (!children.has(row.launcher)) children.set(row.launcher, []);
    children.get(row.launcher)!.push(row);
  }
  const seen = new Set(picked);
  for (const id of seen) {
    for (const child of children.get(id) ?? []) seen.add(child.id);
  }
  return rows.filter((r) => seen.has(r.id) && !!r.archived === archived);
}

export type ItemSection<T extends { id: string } = ManagedAgent> = ItemGroup<T> & { top: number; height: number; folded: boolean };
export type AgentSection = ItemSection<ManagedAgent>;

/** Virtual layout offsets for groups; folded groups keep their sticky header but collapse their
 *  list body height to 0 while remaining in the overall selection order. */
export function agentSections<T extends { id: string }>(groups: readonly ItemGroup<T>[], folded: ReadonlySet<string>, headHeight: number, rowHeight: number): ItemSection<T>[] {
  let offset = 0;
  return groups.map((g) => {
    const isFolded = folded.has(g.key);
    const top = offset + headHeight;
    const height = isFolded ? 0 : g.rows.length * rowHeight;
    offset = top + height;
    return { ...g, top, height, folded: isFolded };
  });
}

/** Selects all ids in target; if every id in target is already picked, deselects them instead. */
export function toggleBatch(picked: ReadonlySet<string>, target: readonly string[]): Set<string> {
  if (!target.length) return new Set(picked);
  const allPicked = target.every((id) => picked.has(id));
  const next = new Set(picked);
  for (const id of target) allPicked ? next.delete(id) : next.add(id);
  return next;
}

/** All row IDs from groupKey through the end of groups (empty for "working"). */
export function olderFromGroup<T extends { id: string }>(groups: readonly ItemGroup<T>[], groupKey: string): string[] {
  if (groupKey === "working") return [];
  const idx = groups.findIndex((g) => g.key === groupKey);
  if (idx < 0) return [];
  return groups.slice(idx).flatMap((g) => g.rows.map((a) => a.id));
}

/** All row IDs from row id through the end of groups (empty for rows in "working"). */
export function olderFromRow<T extends { id: string }>(groups: readonly ItemGroup<T>[], id: string): string[] {
  for (let i = 0; i < groups.length; i++) {
    const g = groups[i]!;
    const at = g.rows.findIndex((a) => a.id === id);
    if (at < 0) continue;
    if (g.key === "working") return [];
    return [
      ...g.rows.slice(at).map((a) => a.id),
      ...groups.slice(i + 1).flatMap((later) => later.rows.map((a) => a.id)),
    ];
  }
  return [];
}

/** Non-working row IDs whose entire suffix through the end of groups is currently picked.
 *  Scans backward from the tail and stops at the first unpicked row. */
export function olderPickedSet<T extends { id: string }>(groups: readonly ItemGroup<T>[], picked: ReadonlySet<string>): Set<string> {
  const out = new Set<string>();
  for (let i = groups.length - 1; i >= 0; i--) {
    const g = groups[i]!;
    if (g.key === "working") break;
    for (let j = g.rows.length - 1; j >= 0; j--) {
      const id = g.rows[j]!.id;
      if (!picked.has(id)) return out;
      out.add(id);
    }
  }
  return out;
}
