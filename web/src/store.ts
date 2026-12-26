// The carried states (docs/api.md "携带状态"): each the whole of a small thing, by key, as the event
// stream last brought it, and what else the page keeps live in memory (the stream's own state, the
// round trip). Components read them with useCarried; each is held whole.
import { replaceEqualDeep } from "@tanstack/react-query";
import { useRef, useSyncExternalStore } from "react";
import { carriedAt, useServer } from "./at";
import type { Needs, Context, Session, SessionState, UpdateState } from "./api/types.gen";

export type LiveLamps = ReadonlyMap<string, Pick<Session, "status" | "workChannel" | "offline" | "needs" | "background">>;

const states = /* @__PURE__ */ new Map<string, unknown>();
const subs = /* @__PURE__ */ new Map<string, Set<() => void>>();
const any = /* @__PURE__ */ new Set<(key: string) => void>();

export function getCarried<T>(key: string): T | undefined {
  return states.get(key) as T | undefined;
}

/** Sets key's whole value; null or undefined drops it. Equal by reference is no change. */
export function setCarried(key: string, value: unknown) {
  const was = states.get(key);
  if (value === null || value === undefined) {
    if (!states.has(key)) return;
    states.delete(key);
  } else {
    if (was === value) return;
    states.set(key, value);
  }
  subs.get(key)?.forEach((f) => f());
  any.forEach((f) => f(key));
}

/** Tells f the key of each state that changes; returns what stops it. */
export function onCarried(f: (key: string) => void): () => void {
  any.add(f);
  return () => void any.delete(f);
}

const listeners = /* @__PURE__ */ new Map<string, (f: () => void) => () => void>();
/** The subscribe of key, one function per key, so a component drawn again keeps its subscription. */
function listen(key: string) {
  let l = listeners.get(key);
  if (!l)
    listeners.set(
      key,
      (l = (f: () => void) => {
        let s = subs.get(key);
        if (!s) subs.set(key, (s = new Set()));
        s.add(f);
        return () => void s.delete(f);
      }),
    );
  return l;
}

/** here: this Iridium's, in a linked one's settings (at.ts) too, where it is that one's. */
export function useCarried<T>(name: string | null, here = false): T | undefined {
  const server = useServer();
  const key = name && carriedAt(here ? "" : server, name);
  return useSyncExternalStore(
    key ? listen(key) : noop,
    () => (key ? (states.get(key) as T | undefined) : undefined),
    () => undefined,
  );
}
const noop = () => () => {};

export const useList = () => useCarried<Session[]>("list");

const byIds = /* @__PURE__ */ new WeakMap<readonly Session[], ReadonlyMap<string, Session>>();
/** The rows of list by id, worked out once for each list that comes: what looks one up for each
 *  agent of a channel at each word an agent writes must not go through the list's 2000 rows. */
export function byIdOf(list: readonly Session[]): ReadonlyMap<string, Session> {
  let at = byIds.get(list);
  if (!at) byIds.set(list, (at = new Map(list.map((s) => [s.id, s]))));
  return at;
}
/** Session id's row in list (none: not in it). */
export const rowIn = (list: readonly Session[] | undefined, id: string | null | undefined): Session | undefined => (list && id ? byIdOf(list).get(id) : undefined);
const subsIn = /* @__PURE__ */ new WeakMap<readonly Session[], Session[]>();
/** The subagents' rows of list, worked out once for each list: seldom any among its 2000. */
export function subagentsIn(list: readonly Session[]): Session[] {
  let at = subsIn.get(list);
  if (!at) subsIn.set(list, (at = list.filter((s) => s.subagent)));
  return at;
}
const listedByID = () => {
  const all = getCarried<Session[]>("list");
  return all && byIdOf(all);
};
const rowOf = (id: string) => listedByID()?.get(id);

/** Whether two of what JSON gives are alike, nothing made on the way. */
function alike(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (typeof a !== "object" || typeof b !== "object" || !a || !b || Array.isArray(a) !== Array.isArray(b)) return false;
  const x = a as Record<string, unknown>, y = b as Record<string, unknown>;
  for (const k in x) if (!(k in y) || !alike(x[k], y[k])) return false;
  for (const k in y) if (!(k in x)) return false;
  return true;
}

/** The list as it is now, each row that is as it was the object it was: matched by id, so rows
 *  that only moved keep their references and their subscribers do not redraw. */
export function sharedRows(next: Session[]): Session[] {
  const was = listedByID();
  if (!was) return next;
  return next.map((row) => {
    const old = was.get(row.id);
    return old && alike(old, row) ? old : replaceEqualDeep(old, row);
  });
}

/** Session id's row of the list (none: not listed, or no id): what reads one row is drawn again as
 *  that row changes, not as any row of the list does (a long channel's every message read the
 *  list, and was drawn again at each change of any session). */
export function useListRow(id: string | null | undefined): Session | undefined {
  return useSyncExternalStore(
    id ? listen("list") : noop,
    () => (id ? rowOf(id) : undefined),
    () => undefined,
  );
}
/** Subscribe to one scalar field of a list row, including row removal. */
export function useRowField<T extends string | number | boolean | undefined>(id: string | null | undefined, pick: (row: Session | undefined) => T): T {
  return useSyncExternalStore(
    id ? listen("list") : noop,
    () => pick(id ? rowOf(id) : undefined),
    () => pick(undefined),
  );
}
/** pick of key's state (a string, a number, a boolean): drawn again as that changes, not as
 *  anything else of the state does. */
export function useCarriedPick<T, V extends string | number | boolean | undefined>(name: string | null, pick: (v: T | undefined) => V): V {
  const server = useServer();
  const key = name && carriedAt(server, name);
  return useSyncExternalStore(
    key ? listen(key) : noop,
    () => pick(key ? (states.get(key) as T | undefined) : undefined),
    () => pick(undefined),
  );
}
/** These sessions as the list has them (none: not listed), the same array while each is the same
 *  row: a row drawn from a few of the list's rows is drawn again as one of those changes, not as
 *  any does. No ids: undefined, and nothing listened to. */
export function useListed(ids: readonly string[] | undefined): (Session | undefined)[] | undefined {
  const last = useRef<(Session | undefined)[] | undefined>(undefined);
  const on = !!ids?.length;
  return useSyncExternalStore(
    on ? listen("list") : noop,
    () => {
      if (!on) return undefined;
      const was = last.current;
      if (was && was.length === ids!.length && ids!.every((id, i) => was[i] === rowOf(id))) return was;
      return (last.current = ids!.map(rowOf));
    },
    () => undefined,
  );
}
/** A list made at each draw, the same array while each of its items is the one it was: what is worked
 *  out from it, and what is drawn from that, stands. */
export function useItems<T>(now: T[]): T[] {
  const last = useRef(now);
  if (now.length !== last.current.length || now.some((x, i) => x !== last.current[i])) last.current = now;
  return last.current;
}
export const useSession = (id: string | null) => useCarried<SessionState>(id ? `session:${id}` : null);
export const useContextState = (id: string | null) => useCarried<Context>(id ? `context:${id}` : null);
/** Who is in each folder group's voice (voice/state.ts Rooms), by the group's id. */
export const useVoiceRooms = () => useCarried<Record<string, { id: number; name: string }[]>>("voice");
/** Whether a newer Iridium is out, and how installing it goes. */
export const useUpdateState = () => useCarried<UpdateState>("update");
/** What agents' ir asked a panel for (invites, tokens); none for a terminal that may not answer. */
export const useConfirms = () => useCarried<Needs>("needs")?.pending ?? NONE;
/** The applications (申请账号, 申请连接) waiting: those in useConfirms, or with 允许申请 off those told
 *  of nowhere else, which can only be deleted (api.Needs applied). */
export function useApplied(): { list: Needs["pending"]; closed: boolean } {
  const n = useCarried<Needs>("needs");
  if (n?.applied?.length) return { list: n.applied, closed: true };
  return { list: n?.pending.filter((c) => c.kind === "connect") ?? NONE, closed: false };
}
const NONE: Needs["pending"] = [];
/** Pairing: whether apps may ask to pair (on till turned off). */

/** The stream: null before it first opens, then whether it is open; rtt, the last round trip in ms;
 *  starting, down while the daemon answers as starting (an update: 503 "starting"). */
export type Link = { live: boolean | null; rtt: number | null; starting?: boolean };
export const useLink = () => useCarried<Link>("link") ?? { live: null, rtt: null };
