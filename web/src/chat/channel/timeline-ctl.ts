// Bridge between ChannelPage and the persistent top Bar for semantic timeline zoom (matching
// workkey.tsx lendWork): the mounted channel lends its toggle & prefetch hooks to the bar.
import { useSyncExternalStore } from "react";

export type TimelineLent = {
  open: boolean;
  toggle: () => void;
  prefetch: () => void;
};

const lent = new Map<string, TimelineLent>();
const subs = new Set<() => void>();
const tell = () => subs.forEach((f) => f());

export function lendTimeline(channel: string, ctl: TimelineLent) {
  const was = lent.get(channel);
  if (was && was.open === ctl.open && was.toggle === ctl.toggle && was.prefetch === ctl.prefetch) return;
  lent.set(channel, ctl);
  tell();
}

export function unlendTimeline(channel: string) {
  if (lent.delete(channel)) tell();
}

const sub = (f: () => void) => (subs.add(f), () => void subs.delete(f));

export function useTimelineCtl(channel: string | undefined): TimelineLent | undefined {
  return useSyncExternalStore(
    sub,
    () => (channel ? lent.get(channel) : undefined),
    () => undefined,
  );
}
