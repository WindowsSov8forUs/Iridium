import type { ManagedAgent, Status } from "./api/types.gen";

export const BUSY = new Set<Status>(["running", "compacting", "starting"]);
export const WORKING = new Set<Status>([...BUSY, "waiting"]);

// Group by the reader's civil date. A local day across a clock change can be 23 or 25 hours.
const day = (d: Date) => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / 86_400_000;
const two = (n: number) => String(n).padStart(2, "0");
export const dateOf = (d: Date) => [d.getFullYear(), two(d.getMonth() + 1), two(d.getDate())].join("-");
export const timeOf = (d: Date) => two(d.getHours()) + ":" + two(d.getMinutes());

export type AgentGroup = { key: string; rows: ManagedAgent[] };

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
    const date = new Date(a.updatedAt);
    const age = today - day(date);
    const key = !a.updatedAt ? "undated" : age <= 0 ? "today" : age === 1 ? "yesterday"
      : age < 7 ? dateOf(date) : date.getFullYear() === now.getFullYear() ? dateOf(date).slice(0, 7) : String(date.getFullYear());
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key)!.push(a);
  }
  const out = Array.from(groups, ([key, rows]) => ({ key, rows }));
  if (running.length) out.unshift({ key: "working", rows: running });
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
