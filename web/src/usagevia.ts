// The usage's sources by what they came by (kumo, 2026-12-03: 来源里面应该可以有应用，应用里面套二级):
// Iridium's own first (its face; under it each of its people, Iridium itself), then each app another's
// turns came by (a computer whose ir spoke as its owner; another Iridium linked, whose agents run
// here for it: its callers there), under it whose they were; a Bot alone, itself what it came by.
// Pure, for the page (usage.tsx) and tests.
import { SystemID, type Usage } from "./api/types.gen";
import { isBotLogin, selfNode } from "./who";

export type UsageScope = "agents" | "used";

/** Between the app or execution node and the login, in a list key. */
export const VIA = "\u0001";

/** The group of Iridium's own. */
export const IRIDIUM = "";

/** Keep the original login key for local rows and the login's metadata for each prefixed key. */
function keyedBy(u: Usage | undefined, field: "via" | "machine"): Usage | undefined {
  if (!u || !u.rows.some((r) => r[field])) return u;
  const terminals = { ...u.terminals };
  const rows = u.rows.map((r) => {
    const prefix = r[field];
    if (!prefix || isBotLogin(prefix)) return r;
    const key = prefix + VIA + r.terminal;
    const w = u.terminals[r.terminal];
    if (w) terminals[key] = w;
    return { ...r, terminal: key };
  });
  return { ...u, rows, terminals };
}

/** One source per app a login came by. */
export function byVia(u: Usage): Usage;
export function byVia(u: Usage | undefined): Usage | undefined;
export function byVia(u: Usage | undefined) {
  return keyedBy(u, "via");
}

/** One entry per execution node and login, even when the same login used several nodes. */
export function byNode(u: Usage): Usage;
export function byNode(u: Usage | undefined): Usage | undefined;
export function byNode(u: Usage | undefined) {
  return keyedBy(u, "machine");
}

export const loginOf = (key: string) => key.slice(key.indexOf(VIA) + 1);

/** The group source key is in: the app it came by; an app's own (its TOKEN, no login said), its
 *  own; Iridium's (IRIDIUM) for this node's people (UsageWho.app its node's ID), Iridium's own
 *  (SystemID), and one no longer known. In the used scope an unprefixed row always ran here.
 *  home: the node whose usage it is, this one or the linked one looked at. */
export function groupOf(u: Usage | undefined, key: string, scope: UsageScope = "agents", home = selfNode()): string {
  const i = key.indexOf(VIA);
  if (i >= 0) return key.slice(0, i);
  if (scope === "used") return IRIDIUM;
  const w = u?.terminals[key];
  if (!key || !w || w.app === SystemID || w.app === home) return IRIDIUM;
  return key;
}

/** Iridium first. Source groups follow their first login; execution nodes rank by the sum of
 *  their logins' full-range values, even while their displayed figures are for a single day. */
export function grouped<T extends { id: string; rangeValue: number }>(u: Usage | undefined, xs: readonly T[], scope: UsageScope, home = selfNode()): { id: string; xs: T[] }[] {
  const out = new Map<string, { id: string; xs: T[]; total: number }>();
  for (const x of xs) {
    const id = groupOf(u, x.id, scope, home);
    const g = out.get(id) ?? { id, xs: [], total: 0 };
    g.xs.push(x);
    if (scope === "used") g.total += x.rangeValue;
    out.set(id, g);
  }
  return [...out.values()].sort((a, b) => Number(b.id === IRIDIUM) - Number(a.id === IRIDIUM) || b.total - a.total);
}

