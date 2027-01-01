// The page's queries: TanStack's useQuery with one check (docs/前端设计规范.md
// "弹窗、页面打开时就是完整的"). What a popup draws (a menu, a popover, a card, the settings, a
// sheet's page: drawn under InPopup, which ui.tsx's surfaces set) is fetched before it opens. A
// query first drawn in a popup with no data yet, and no fetch of it out, would start its first
// fetch as the popup opens, and the popup would change as it comes: that is told, in development on
// the console, in tests as an error, in a built page only with window.__popcheck set
// (web/scripts/motion/pop.mjs); each one into window.__late. A query on what is picked or typed
// inside the popup says so with meta.inside, and its place in the popup is kept by design.
// Nothing else imports useQuery from TanStack (web/test/popdata.test.ts).
import { hashKey, notifyManager, QueryObserver, useInfiniteQuery as useInfiniteQueryOf, useQueries as useQueriesOf, useQuery as useQueryOf, useQueryClient, skipToken, type QueryClient, type QueryKey, type QueryObserverOptions } from "@tanstack/react-query";
import { use, useEffect, useState, useSyncExternalStore } from "react";
import { InPopup } from "./inpopup";

/** Set by the shared popup surfaces (ui.tsx) round what is in them. */
export { InPopup };

export type Asked = { queryKey: QueryKey; queryFn?: unknown; enabled?: unknown; initialData?: unknown; placeholderData?: unknown; meta?: Record<string, unknown> };
const late = (globalThis as { __late?: string[] }).__late ?? [];
(globalThis as { __late?: string[] }).__late = late;

/** Whether a query is about to start its first fetch: no data, none in flight, nothing standing in
 *  for it, enabled. */
export function fetchesFirst(o: Asked, client: QueryClient): boolean {
  if (o.meta?.inside || o.enabled === false || o.queryFn === skipToken || o.initialData !== undefined || o.placeholderData !== undefined) return false;
  const q = client.getQueryCache().find({ queryKey: o.queryKey, exact: true });
  return !q || (q.state.data === undefined && q.state.fetchStatus !== "fetching");
}

function look(qs: Asked[], client: QueryClient) {
  const on = import.meta.env.DEV || (globalThis as { __popcheck?: boolean }).__popcheck;
  if (!on) return;
  for (const o of qs) {
    if (!fetchesFirst(o, client)) continue;
    const what = `drawn in a popup before its data, fetched as it opens: ${JSON.stringify(o.queryKey)}`;
    late.push(JSON.stringify(o.queryKey));
    if (import.meta.env.MODE === "test") throw new Error(what);
    console.error(what);
  }
}

/** As the first draw of a popup's content: its queries looked at once, as it mounts. */
export function useLook(qs: () => Asked[], client?: QueryClient) {
  const inside = use(InPopup);
  const c = useQueryClient(client);
  useState(() => inside && look(qs(), c));
}

export const useQuery = ((options: Asked, client?: QueryClient) => {
  useLook(() => [options], client);
  return useQueryOf(options as never, client);
}) as typeof useQueryOf;

export const useInfiniteQuery = ((options: Asked, client?: QueryClient) => {
  useLook(() => [options], client);
  return useInfiniteQueryOf(options as never, client);
}) as typeof useInfiniteQueryOf;

export const useQueries = ((options: { queries: readonly Asked[] }, client?: QueryClient) => {
  useLook(() => [...options.queries], client);
  return useQueriesOf(options as never, client);
}) as typeof useQueriesOf;

type Shared = { at: QueryObserver; listen: (f: () => void) => () => void; data: () => unknown };
const shared = /* @__PURE__ */ new WeakMap<QueryClient, Map<string, Shared>>();
function sharedOf(client: QueryClient, options: QueryObserverOptions): Shared {
  const hash = hashKey(options.queryKey), key = options.enabled === false ? `off:${hash}` : hash;
  let all = shared.get(client);
  if (!all) shared.set(client, (all = new Map()));
  let s = all.get(key);
  // Its query was let go (unread for long, the cache emptied): on the one there is now.
  if (!s || s.at.getCurrentQuery() !== client.getQueryCache().get(hash)) {
    const at = new QueryObserver(client, options);
    s = {
      at,
      listen: (f) => at.subscribe(notifyManager.batchCalls(f)),
      data: () => (at.hasListeners() || at.updateResult(), at.getCurrentResult().data),
    };
    all.set(key, s);
  }
  return s;
}

/** The data alone of a query the whole page reads (who I am, the apps), as useQuery gives it, by one
 *  observer for all who read it: one each, with its options worked out and two effects run at every
 *  draw, was a tenth of what a channel opened allocated. How the asking goes: useQuery. */
export function useShared<T>(options: { queryKey: QueryKey; queryFn?: unknown; staleTime?: number; enabled?: boolean }): { data: T | undefined } {
  const client = useQueryClient();
  const { at, listen, data } = sharedOf(client, options as QueryObserverOptions);
  // One more drawn asks again for what is old, as each useQuery does.
  useEffect(() => {
    if (at.options.enabled !== false && at.getCurrentQuery().isStaleByTime(at.options.staleTime as number)) void at.refetch({ cancelRefetch: false });
  }, [at]);
  return { data: useSyncExternalStore(listen, data, data) as T | undefined };
}

/** Max time refreshQuery waits for an active fetch before abandoning it and refetching. */
export const REFRESH_WAIT = 5_000;

type RefreshState = { running?: Promise<void>; again: boolean; timedOut?: boolean; lastInv?: Promise<void> };
const refreshes = /* @__PURE__ */ new WeakMap<QueryClient, Map<string, RefreshState>>();

function waitWithCap(p: Promise<void>, maxWait: number): Promise<boolean> {
  return new Promise<boolean>((resolve) => {
    let done = false;
    const timer = setTimeout(() => {
      if (done) return;
      done = true;
      resolve(false);
    }, maxWait);
    const finish = () => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      resolve(true);
    };
    p.then(finish, finish);
  });
}

/** Coalesces concurrent invalidations for the same query key: waits for any active fetch to
 *  finish up to maxWait (never stalling indefinitely on a hung request), and queues at most one
 *  trailing refetch when additional calls arrive while a refresh is already running. */
export function refreshQuery(client: QueryClient, queryKey: QueryKey, maxWait = REFRESH_WAIT): Promise<void> {
  const hash = hashKey(queryKey);
  let all = refreshes.get(client);
  if (!all) refreshes.set(client, (all = new Map()));
  let st = all.get(hash);
  if (!st) all.set(hash, (st = { again: false }));
  if (st.running) {
    st.again = true;
    return st.running;
  }
  const run = (async () => {
    if (client.isFetching({ queryKey }) > 0) {
      if (st.timedOut) {
        st.timedOut = false;
      } else {
        await new Promise<void>((resolve) => {
          let done = false;
          let unsub = () => {};
          const finish = () => {
            if (done) return;
            done = true;
            clearTimeout(timer);
            unsub();
            resolve();
          };
          const timer = setTimeout(finish, maxWait);
          unsub = client.getQueryCache().subscribe(() => {
            if (client.isFetching({ queryKey }) === 0) finish();
          });
          if (client.isFetching({ queryKey }) === 0) finish();
        });
      }
    }
    do {
      st.again = false;
      st.timedOut = false;
      const inv = client.invalidateQueries({ queryKey });
      st.lastInv = inv;
      void inv.finally(() => {
        if (st.lastInv === inv) st.timedOut = false;
      });
      const finished = await waitWithCap(inv, maxWait);
      if (!finished && !st.again) {
        st.timedOut = true;
        break;
      }
    } while (st.again);
  })().finally(() => {
    st.running = undefined;
  });
  st.running = run;
  return run;
}
