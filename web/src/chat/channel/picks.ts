// The empty channel's cards picked (hand.tsx), a channel's each: what the composer's send takes,
// let go as an agent is brought in by the + (invite.tsx useAdd).
import { useSyncExternalStore } from "react";
import type { Card } from "./hand";

// The cards picked, a channel's each; what the composer's send takes.
const picks = new Map<string, Card[]>();
const focused = new Map<string, string>();
const subs = new Set<() => void>();
const tell = () => subs.forEach((f) => f());
const NONE: Card[] = [];
const sub = (f: () => void) => (subs.add(f), () => void subs.delete(f));

/** The cards picked in channel ch. */
export const usePicks = (ch: string) => useSyncExternalStore(sub, () => picks.get(ch) ?? NONE);

/** The currently focused picked card key in channel ch (target for right-side decor cards). */
export const useFocusPick = (ch: string) => useSyncExternalStore(sub, () => focused.get(ch) ?? "");

export function setFocusPick(ch: string, key: string) {
  if (focused.get(ch) === key) return;
  if (key) focused.set(ch, key);
  else focused.delete(ch);
  tell();
}

/** Card c, if it is picked in ch, as it is now (its effort changed on the card). */
export function repick(ch: string, c: Card) {
  const now = picks.get(ch);
  if (!now?.some((x) => x.key === c.key)) return;
  picks.set(ch, now.map((x) => (x.key === c.key ? c : x)));
  tell();
}

/** The cards picked in ch let go: an agent brought in by the + while they were (the hand goes
 *  with it), they are not the composer's to send. */
export function dropPicks(ch: string) {
  const a = picks.delete(ch);
  const b = focused.delete(ch);
  if (a || b) tell();
}

export function toggle(ch: string, c: Card) {
  const now = picks.get(ch) ?? [];
  const exists = now.some((x) => x.key === c.key);
  const next = exists ? now.filter((x) => x.key !== c.key) : [...now, c];
  picks.set(ch, next);
  if (!exists) {
    focused.set(ch, c.key);
  } else if (focused.get(ch) === c.key) {
    const tail = next[next.length - 1]?.key ?? "";
    if (tail) focused.set(ch, tail);
    else focused.delete(ch);
  }
  tell();
}

// The channels whose cards were just played: the hand goes at once (not when the first agent is
// in); played in vain (refused), it comes back.
const dealt = new Set<string>();
export const useDealt = (ch: string) => useSyncExternalStore(sub, () => dealt.has(ch));
export const undeal = (ch: string) => void (dealt.delete(ch) && tell());

/** The cards picked in ch, taken as the composer sends: none picked after, the hand going. */
export function takePicks(ch: string): Card[] {
  const out = picks.get(ch) ?? [];
  if (out.length) {
    picks.delete(ch);
    focused.delete(ch);
    dealt.add(ch);
    tell();
  }
  return out;
}
