// Linked Iridium peer cache preloading for cross-node member rights (peermembers.tsx).
// Each linked node keeps its own QueryClient (api/client.ts clientAt) so peer reads and writes
// never leak into the local server's cache.
import type { QueryKey } from "@tanstack/react-query";
import { clientAt } from "./api/client";
import type { Apps } from "./api/types.gen";
import { agentsQ, appsQ, farGuildsQ } from "./data";
import { confRows, confShelf } from "./device/store";
import { NODE_TYPE } from "./node";

/** Base peer queries cached per linked node for cross-node member/invite editing. */
const BASE = [appsQ, agentsQ, farGuildsQ];

const keyOf = (k: QueryKey) => JSON.stringify(k);
const KEPT = new Set(BASE.map((q) => keyOf(q.queryKey)));
const shelfOf = (node: string) => `far:${node}:`;

const read = new Map<string, Promise<void>>();
function restored(node: string): Promise<void> {
  let p = read.get(node);
  if (p) return p;
  const c = clientAt(node);
  const was = new Map<string, string>();
  p = confRows(shelfOf(node))
    .catch(() => [])
    .then((rows) => {
      for (const [k, raw] of rows) {
        was.set(k, raw);
        const key = JSON.parse(k) as QueryKey;
        if (c.getQueryData(key) === undefined) c.setQueryData(key, JSON.parse(raw), { updatedAt: 1 });
      }
      c.getQueryCache().subscribe((e) => {
        if (e.type !== "updated" || e.action.type !== "success") return;
        const k = keyOf(e.query.queryKey);
        if (!KEPT.has(k)) return;
        const raw = JSON.stringify(e.query.state.data);
        if (raw === undefined || was.get(k) === raw) return;
        was.set(k, raw);
        void confShelf(shelfOf(node) + k).put(raw).catch(() => {});
      });
    });
  read.set(node, p);
  return p;
}

/** Prefetch a linked node's base data into its isolated clientAt(node) cache. */
export async function serverAhead(node: string): Promise<void> {
  if (!node) return;
  await restored(node);
  const c = clientAt(node);
  await Promise.all(BASE.map((q) => c.prefetchQuery(q as never)));
}

/** Prefetch every manageable online linked node's base data. */
export function serversAhead(apps?: Apps | null) {
  for (const a of apps?.apps ?? []) if (a.type === NODE_TYPE && a.online && isMember(a) && !a.inOnly) void serverAhead(a.id);
}

/** This login is a Member (Admin+Bash) on the peer node by its Link row. */
export const isMember = (a: Apps["apps"][number]) => !!(a.linkGrant?.admin && a.linkGrant.bash);
