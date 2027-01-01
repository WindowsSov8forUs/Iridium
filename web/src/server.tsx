// A linked Iridium's settings drawn in this page (docs/link.md "管对方的设置"; kumo, 2026-12-22: a
// switch of server changes the data alone). Each server's answers are a client of their own
// (api/client.ts clientAt); in a ServerScope what is drawn reads that client, that server's carried
// states (store.ts) and asks of that server (api/useapi.ts). What every page of the settings starts from
// is asked ahead for every server that may be picked, and kept on this device.
import { QueryClientProvider, type QueryKey } from "@tanstack/react-query";
import { useEffect, type ReactNode } from "react";
import { actorsQ } from "./actors";
import { ServerCtx } from "./at";
import { clientAt } from "./api/client";
import type { Apps } from "./api/types.gen";
import { agentsQ, appsQ, farGuildsQ, farNeedsQ, meQ, secretsQ, settingsQ, updateQ } from "./data";
import { confRows, confShelf } from "./device/store";
import { NODE_TYPE } from "./node";
import { publicQ } from "./publicaccess";
import { rolesAheadAt } from "./libraries";
import { storageQ } from "./storage";

/** What the settings of any server are drawn from first, and is kept. */
const BASE = [meQ, appsQ, settingsQ, agentsQ, farGuildsQ, farNeedsQ, updateQ];
/** What each of its pages counts or draws besides. */
const PAGES = [secretsQ, actorsQ(), storageQ, publicQ];

const keyOf = (k: QueryKey) => JSON.stringify(k);
const KEPT = new Set(BASE.map((q) => keyOf(q.queryKey)));
const shelfOf = (node: string) => `far:${node}:`;

const read = new Map<string, Promise<void>>();
/** What this device kept of node's, put in its client; its later answers are kept as they change. */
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
        // Older than any answer: asked afresh all the same.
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

/** Node's base asked ahead; pages: what its pages draw too. Resolves once the base has come. */
export async function serverAhead(node: string, pages = false): Promise<void> {
  if (!node) return;
  await restored(node);
  const c = clientAt(node);
  await Promise.all(BASE.map((q) => c.prefetchQuery(q as never)));
  if (!pages) return;
  for (const q of PAGES) void c.prefetchQuery(q as never);
  rolesAheadAt(c);
}

/** Every server that may be picked (serverswitch.tsx), its base asked ahead. */
export function serversAhead(apps?: Apps | null) {
  for (const a of apps?.apps ?? []) if (a.type === NODE_TYPE && a.online && isMember(a) && !a.inOnly) void serverAhead(a.id);
}
/** This login is a Member there, by its Link row. */
export const isMember = (a: Apps["apps"][number]) => !!(a.linkGrant?.admin && a.linkGrant.bash);

/** Node's settings may be drawn at once: who this login is there and its apps are known. */
export const isServerReady = (node: string) => !node || (!!clientAt(node).getQueryData(meQ.queryKey) && !!clientAt(node).getQueryData(appsQ.queryKey));

/** No stream tells of another server: what is shown of it is asked again this often. */
const EVERY = 15_000;

/** What is in it is server node's ("" this one's). */
export function ServerScope({ node, children }: { node: string; children: ReactNode }) {
  useEffect(() => {
    if (!node) return;
    void serverAhead(node, true);
    const c = clientAt(node);
    const id = setInterval(() => {
      void c.invalidateQueries({ refetchType: "active" });
      void c.fetchQuery(farGuildsQ).catch(() => {});
      void c.fetchQuery(farNeedsQ).catch(() => {});
    }, EVERY);
    return () => clearInterval(id);
  }, [node]);
  return (
    <ServerCtx value={node}>
      <QueryClientProvider client={clientAt(node)}>{children}</QueryClientProvider>
    </ServerCtx>
  );
}
