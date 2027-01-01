// Bridge between ChannelPage and the persistent top Bar for semantic timeline zoom (matching
// workkey.tsx lendWork): the mounted channel lends its toggle & prefetch hooks to the bar, while
// open/anchor state lives in an external store so toggling the timeline never re-renders ChannelPage
// or Bar.
import { useSyncExternalStore } from "react";

export type TimelineLent = {
  toggle: () => void;
  prefetch: () => void;
};

export type TimelineState = {
  open: boolean;
  anchor?: number;
};

const CLOSED: TimelineState = { open: false };

const lent = new Map<string, TimelineLent>();
const lentSubs = new Set<() => void>();
const tellLent = () => lentSubs.forEach((f) => f());

let activeChannel: string | null = null;
let activeState: TimelineState = CLOSED;
const stateSubs = new Set<() => void>();
const tellState = () => stateSubs.forEach((f) => f());

export function lendTimeline(channel: string, ctl: TimelineLent) {
  const was = lent.get(channel);
  if (was && was.toggle === ctl.toggle && was.prefetch === ctl.prefetch) return;
  lent.set(channel, ctl);
  tellLent();
}

export function unlendTimeline(channel: string) {
  if (activeChannel === channel) {
    activeChannel = null;
    activeState = CLOSED;
    tellState();
  }
  if (lent.delete(channel)) tellLent();
}

export function isTimelineOpen(channel: string | undefined): boolean {
  return !!channel && activeChannel === channel && activeState.open;
}

export function openTimelineState(channel: string, anchor?: number) {
  if (activeChannel === channel && activeState.open && activeState.anchor === anchor) return;
  activeChannel = channel;
  activeState = { open: true, anchor };
  tellState();
}

export function closeTimelineState(channel?: string) {
  if (activeChannel === null) return;
  if (channel !== undefined && activeChannel !== channel) return;
  activeChannel = null;
  activeState = CLOSED;
  tellState();
}

const subLent = (f: () => void) => (lentSubs.add(f), () => void lentSubs.delete(f));
const subState = (f: () => void) => (stateSubs.add(f), () => void stateSubs.delete(f));

export function useTimelineCtl(channel: string | undefined): TimelineLent | undefined {
  return useSyncExternalStore(
    subLent,
    () => (channel ? lent.get(channel) : undefined),
    () => undefined,
  );
}

export function useTimelineOpen(channel: string | undefined): boolean {
  return useSyncExternalStore(
    subState,
    () => !!channel && activeChannel === channel && activeState.open,
    () => false,
  );
}

export function useTimelineState(channel: string): TimelineState {
  return useSyncExternalStore(
    subState,
    () => (activeChannel === channel ? activeState : CLOSED),
    () => CLOSED,
  );
}
