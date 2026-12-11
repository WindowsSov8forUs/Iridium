// The usage's sources by what they came by (kumo, 2026-12-03: 来源里面应该可以有应用，应用里面套二级):
// Iridium's own first (its face; under it each of its people, Iridium itself), then each app another's
// turns came by (a computer whose ir spoke as its owner, an app whose logins spoke: Satori's
// users; another Iridium linked, whose agents run here for it: its callers there), under it whose
// they were. Pure, for the page (usage.tsx) and tests.
import { SystemID, type Usage } from "./api/types.gen";
import { selfNode } from "./who";

/** Between the app a row came by and whose it was, in a source's key. */
export const VIA = "\u0001";

/** The group of Iridium's own. */
export const IRIDIUM = "";

/** usage with each row that came by an app (api.UsageRow.via) a source of its own, keyed
 *  "<via>\u0001<terminal>", named as whose it was: the page tells one login's own from what it
 *  did by a computer. */
export function byVia(u: Usage): Usage;
export function byVia(u: Usage | undefined): Usage | undefined;
export function byVia(u: Usage | undefined): Usage | undefined {
  if (!u || !u.rows.some((r) => r.via)) return u;
  const terminals = { ...u.terminals };
  const rows = u.rows.map((r) => {
    if (!r.via) return r;
    const key = r.via + VIA + r.terminal;
    const w = u.terminals[r.terminal];
    if (w) terminals[key] = w;
    return { ...r, terminal: key };
  });
  return { ...u, rows, terminals };
}

/** The group source key is in: the app it came by; an app's own (its TOKEN, no login said), its
 *  own; Iridium's (IRIDIUM) for this node's people (UsageWho.app its node's ID), Iridium's own
 *  (SystemID), and one no longer known. */
export function groupOf(u: Usage | undefined, key: string): string {
  const i = key.indexOf(VIA);
  if (i >= 0) return key.slice(0, i);
  const w = u?.terminals[key];
  if (!key || !w || w.app === SystemID || w.app === selfNode()) return IRIDIUM;
  return key;
}

/** Sources (in their order) in their groups: Iridium's first, the rest as their sources come
 *  (the order is by the measure: the group of the most first). */
export function grouped<T extends { id: string }>(u: Usage | undefined, xs: readonly T[]): { id: string; xs: T[] }[] {
  const out = new Map<string, T[]>([[IRIDIUM, []]]);
  for (const x of xs) {
    const g = groupOf(u, x.id);
    const list = out.get(g) ?? [];
    list.push(x);
    out.set(g, list);
  }
  return [...out].filter(([, list]) => list.length > 0).map(([id, list]) => ({ id, xs: list }));
}

