// What is under a finger moves with it, a frame at a time, and glides from it as it is let go: what else
// draws by itself (the home's planet and stage, the drifting colour) stands still meanwhile, and what
// comes from the server waits: the phone's frames are the panel's.

/** A finger that has not moved for this long (ms) holds nothing up. */
const STILL = 120;

let held = false;
let timer: ReturnType<typeof setTimeout> | undefined;
const subs = new Set<() => void>();
let waits: (() => void)[] = [];
function set(on: boolean) {
  if (held === on) return;
  held = on;
  subs.forEach((f) => f());
  if (on) return;
  const all = waits;
  waits = [];
  for (const f of all) f();
}

/** A panel moves now, and for ms yet. */
export function moving(ms = STILL) {
  set(true);
  clearTimeout(timer);
  timer = setTimeout(() => set(false), ms);
}
export const isInHand = () => held;
/** f as one begins to move, and as it is still again. */
export const onHand = (f: () => void) => (subs.add(f), () => void subs.delete(f));
/** f now, or once what moves is still: each in its order. */
export const whenStill = (f: () => void) => (held ? void waits.push(f) : f());
