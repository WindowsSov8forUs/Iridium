// A conversation's scroller. What moves in it, and why, is engine.ts; this draws the pane, the key
// down to the newest, and tells the engine what was drawn. Everything in it is a row (Row, or
// lazyrows.tsx): nothing else there may have a height.
import { ArrowDown } from "lucide-react";
import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from "react";
import { flushSync } from "react-dom";
import { t } from "../../i18n";
import { useGlide } from "../../motion";
import { cn } from "../../ui";
import { Engine } from "./engine";

/** The turn over, the room left under the last row stays this long before it is given up: its last
 *  words, its keys and its thinking gone come one after another. */
const SETTLE = 600;

const InScroll = createContext<Engine | null>(null);
export const useScrollEngine = () => useContext(InScroll);

/** One row: drawn in it whatever, as tall as it comes out. Nothing in it: no row, no gap. */
export function Row({ className, children }: { className?: string; children: ReactNode }) {
  const engine = useScrollEngine();
  const box = useRef<HTMLDivElement>(null), inner = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => engine?.row(box.current!, inner.current!), [engine]);
  return (
    <div ref={box} data-box="" className={cn("relative min-w-0", className)}>
      <div ref={inner} className="flex min-w-0 flex-col">
        {children}
      </div>
    </div>
  );
}

/** Only the separate transcript viewer remembers its scroll position. */
type Place = { top: number | null };

/** tail: changes as new words come. draw: draws what older or ahead brought.
 *  ahead: what is held ends short of the newest (a channel gone far back, channel/log.ts hold): it
 *  brings the page after, read near the end, which is not followed; latest goes back to the newest,
 *  its key always shown meanwhile. snapshot: the server's rows took the kept ones' place. busy: an
 *  agent works in it. bottom: how high the composer stands. aside: a key of the page's beside the
 *  key down. */
export function Scroll({ tail, older, ahead, latest, draw, place, top = 0, bottom, foot = 20, children, aside, scroller, quiet, snapshot, busy = false, onFollow }: { tail: unknown; older: () => Promise<boolean>; ahead?: () => Promise<boolean>; latest?: () => void; draw: () => void; place?: Place; snapshot?: number; busy?: boolean; onFollow?: (on: boolean) => void; top?: CSSProperties["paddingTop"]; bottom: number; foot?: number; children: ReactNode; aside?: ReactNode; scroller?: RefObject<HTMLDivElement | null>; quiet?: boolean }) {
  const own = useRef<HTMLDivElement>(null);
  const list = scroller ?? own, under = useRef<HTMLDivElement>(null), keys = useRef<HTMLDivElement>(null);
  useGlide(keys);
  const [fresh, setFresh] = useState(false);
  const [away, setAway] = useState(false);
  const [, redraw] = useState(0);
  const now = useRef({ older, ahead, draw, onFollow });
  now.current = { older, ahead, draw, onFollow };
  const drawn = () => flushSync(() => (now.current.draw(), redraw((n) => n + 1)));
  const back = () => void engine.pages("back", () => now.current.older(), drawn).catch(() => {});
  const forth = () => void (now.current.ahead && engine.pages("ahead", async () => !!(await now.current.ahead?.()), drawn).catch(() => {}));
  const made = useRef<Engine>(null);
  const engine = (made.current ??= new Engine({
    follow: (on) => (on && setFresh(false), now.current.onFollow?.(on)),
    away: setAway,
    back: () => back(),
    ahead: () => forth(),
    held: () => !!now.current.ahead,
  }));
  const was = useRef<{ tail?: unknown; snapshot?: number; drawn: boolean }>({ snapshot, drawn: false }).current;

  // Before the draws below read it, and gone after them.
  useLayoutEffect(() => {
    const off = engine.attach(list.current!, under.current!, place?.top == null);
    return () => {
      if (place) place.top = engine.left();
      off();
    };
  }, []);
  useLayoutEffect(() => {
    const before = was.tail, synced = was.snapshot !== snapshot, first = !was.drawn;
    was.tail = tail;
    was.snapshot = snapshot;
    engine.drawn();
    if (first || synced) {
      was.drawn = !!list.current?.firstElementChild?.firstElementChild;
      engine.open(synced ? null : place?.top);
      if (before !== tail && engine.apart) setFresh(true);
    } else if (before === tail) return;
    else if (engine.came()) setFresh(true);
    // The page before is asked for near the top: opened, or read up there. Not at each draw while
    // it follows its end, where asking reads the layout the draw has just changed, once more a
    // frame (a stream drawn many times a second; scrolled up, the scroll asks).
    if (!engine.following || !before) back();
    forth();
  });
  const worked = useRef(false);
  // The composer taller or shorter, in the frame it is.
  useLayoutEffect(() => {
    if (was.drawn) engine.after(() => engine.settle("composer"));
  }, [top, bottom, foot]);
  // A turn begun keeps the room there is; over, it is given up a moment later.
  useEffect(() => {
    if (busy) return engine.work((worked.current = true));
    if (!worked.current) return;
    const id = setTimeout(() => engine.work(false), SETTLE);
    return () => clearTimeout(id);
  }, [busy]);

  return (
    <InScroll.Provider value={engine}>
      {/* A scrollbar that takes room has its width kept on the left too: the conversation stays
          centred, in line with the composer and the top bar (the user, 2026-11-06). */}
      {/* No bounce at its ends with a mouse or a trackpad (kumo, 2026-12-22). A touch screen keeps
          its own. */}
      {/* Never sideways: a line of work a little too wide for a narrow window had a bar come and go under it,
          and all of it up and down by its 8px. */}
      <div ref={list} role="log" aria-label={t("chat.log")} onScroll={engine.scrolled} className="gapless absolute inset-0 overflow-x-hidden overflow-y-auto [overflow-anchor:none] pointer-fine:overscroll-y-none [scrollbar-gutter:stable_both-edges]" style={{ paddingTop: top, paddingBottom: bottom + foot }}>
        {children}
        {/* The room under the last row, its height the engine's. An element, not a variable a
            pseudo-element takes from the scroller: WebKit does not draw that one anew. */}
        <div ref={under} data-room="" />
      </div>
      {/* The keys over the foot, in the middle together: one come or gone, the other slides. */}
      <div ref={keys} className="pointer-events-none absolute inset-x-0 z-10 flex items-center justify-center gap-2 *:pointer-events-auto" style={{ bottom: bottom + 10 }}>
        {!quiet && aside}
        {(fresh || away || !!latest) && !quiet && (
          <button
            type="button"
            onClick={() => (latest ? latest() : engine.toEnd("key"))}
            aria-label={latest ? t("chat.latest") : fresh ? t("chat.newer") : t("chat.bottom")}
            className={cn(
              "g-pop g-press glass thick float flex h-8 shrink-0 items-center justify-center rounded-full text-xs font-medium text-ink pointer-coarse:h-9",
              fresh || latest ? "gap-1.5 px-3" : "w-8 pointer-coarse:w-9",
            )}
          >
            {latest ? t("chat.latest") : fresh && t("chat.newer")}
            <ArrowDown size={fresh || latest ? 13 : 15} />
          </button>
        )}
      </div>
    </InScroll.Provider>
  );
}
