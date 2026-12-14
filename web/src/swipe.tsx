// Mobile session row swipe-to-reveal (native CSS Scroll Snap, no touchmove/pointermove hijacking):
// wraps a row and its trailing action buttons in a two-column horizontal snap container (.swipe-reveal).
// Only one row stays open at a time; tapping outside, scrolling the list, tapping the open row's
// content, or activating an action closes it cleanly.
import { useCallback, useEffect, useRef, useState, type FocusEvent, type MouseEvent, type ReactNode } from "react";
import { t } from "./i18n";
import { reduced } from "./motion";

export type SwipeTone = "done" | "read" | "pin" | "archive" | "restore";

export type SwipeAction = {
  key: string;
  icon: ReactNode;
  label: string;
  tone: SwipeTone;
  run: () => void;
};

const TONE_BG: Record<SwipeTone, string> = {
  done: "var(--swipe-done)",
  read: "var(--swipe-read)",
  pin: "var(--swipe-pin)",
  archive: "var(--swipe-archive)",
  restore: "var(--swipe-restore)",
};

type SwipeHandle = {
  el: HTMLDivElement;
  close: (instant?: boolean) => void;
};

type SnapEvent = Event & { snapTargetInline?: Element | null };

let active: SwipeHandle | null = null;
let detach: (() => void) | null = null;

function findVerticalScroller(el: HTMLElement): HTMLElement | null {
  for (let p = el.parentElement; p; p = p.parentElement) {
    if (/(auto|scroll)/.test(getComputedStyle(p).overflowY)) return p;
  }
  return null;
}

function unbind() {
  detach?.();
  detach = null;
}

function claim(handle: SwipeHandle) {
  if (active && active !== handle) active.close();
  active = handle;
  unbind();
  const onPointerDown = (e: PointerEvent) => {
    if (!active) return;
    if (e.target instanceof Node && active.el.contains(e.target)) return;
    active.close();
  };
  document.addEventListener("pointerdown", onPointerDown, { capture: true, passive: true });
  const scroller = findVerticalScroller(handle.el);
  const startTop = scroller?.scrollTop ?? 0;
  const onListScroll = () => {
    if (!active || !scroller) return;
    if (Math.abs(scroller.scrollTop - startTop) > 4) active.close();
  };
  scroller?.addEventListener("scroll", onListScroll, { passive: true });
  detach = () => {
    document.removeEventListener("pointerdown", onPointerDown, true);
    scroller?.removeEventListener("scroll", onListScroll);
  };
}

function release(handle: SwipeHandle) {
  if (active !== handle) return;
  active = null;
  unbind();
}

/** Close whichever row currently has its swipe actions revealed (before opening a menu or drag). */
export function closeAnySwipe(instant = false) {
  active?.close(instant);
}

/** Reset module-level swipe state (for tests). */
export function resetSwipe() {
  active = null;
  unbind();
}

/** Swipe-to-reveal wrapper for a mobile session row: column 1 is the row content (snaps start),
 *  column 2 is the trailing action strip (snaps end). */
export function SwipeRow({
  flip,
  label,
  actions,
  children,
}: {
  flip?: string;
  label: string;
  actions: readonly SwipeAction[];
  children: ReactNode;
}) {
  const boxRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const openRef = useRef(false);
  openRef.current = open;
  const closingRef = useRef(false);

  const handleRef = useRef<SwipeHandle | null>(null);

  const commitOpen = useCallback((next: boolean) => {
    if (openRef.current !== next) {
      openRef.current = next;
      setOpen(next);
    }
    const h = handleRef.current;
    if (!h) return;
    if (next) claim(h);
    else release(h);
  }, []);

  const close = useCallback(
    (instant = false) => {
      const box = boxRef.current;
      if (handleRef.current) release(handleRef.current);
      if (openRef.current) {
        openRef.current = false;
        setOpen(false);
      }
      if (!box || box.scrollLeft <= 0) {
        closingRef.current = false;
        return;
      }
      if (instant || reduced() || typeof box.scrollTo !== "function") {
        closingRef.current = false;
        box.scrollLeft = 0;
      } else {
        closingRef.current = true;
        box.scrollTo({ left: 0, behavior: "smooth" });
      }
    },
    [],
  );

  useEffect(() => {
    const box = boxRef.current;
    if (!box) return;
    const handle: SwipeHandle = { el: box, close };
    handleRef.current = handle;

    const isPastHalf = () => {
      const w = panelRef.current?.offsetWidth ?? 0;
      return w > 0 ? box.scrollLeft >= w / 2 : box.scrollLeft > 24;
    };

    const onPointerDown = () => {
      closingRef.current = false;
    };
    box.addEventListener("pointerdown", onPointerDown, { passive: true });

    if ("onscrollsnapchange" in HTMLElement.prototype) {
      const onSnapChanging = (e: Event) => {
        if (closingRef.current) return;
        const target = (e as SnapEvent).snapTargetInline;
        if (target === panelRef.current) claim(handle);
      };
      const onSnapChange = (e: Event) => {
        closingRef.current = false;
        const target = (e as SnapEvent).snapTargetInline;
        commitOpen(target === panelRef.current);
      };
      box.addEventListener("scrollsnapchanging", onSnapChanging);
      box.addEventListener("scrollsnapchange", onSnapChange);
      return () => {
        box.removeEventListener("pointerdown", onPointerDown);
        box.removeEventListener("scrollsnapchanging", onSnapChanging);
        box.removeEventListener("scrollsnapchange", onSnapChange);
        release(handle);
        handleRef.current = null;
      };
    }

    // Fallback for browsers without Scroll Snap Events (Safari, Firefox): passive scroll + rAF +
    // scrollend / short debounce timer to keep revealed state and action tabIndex synchronized.
    let raf = 0;
    let timer = 0;
    const settle = () => {
      clearTimeout(timer);
      if (closingRef.current && box.scrollLeft <= 4) closingRef.current = false;
      if (closingRef.current) {
        closingRef.current = false;
        commitOpen(false);
        return;
      }
      commitOpen(isPastHalf());
    };
    const onScroll = () => {
      if (closingRef.current) {
        if (box.scrollLeft <= 4) closingRef.current = false;
        clearTimeout(timer);
        timer = window.setTimeout(settle, 100);
        return;
      }
      if (!raf) {
        raf = requestAnimationFrame(() => {
          raf = 0;
          if (!closingRef.current && box.scrollLeft > 4) claim(handle);
        });
      }
      clearTimeout(timer);
      timer = window.setTimeout(settle, 100);
    };
    box.addEventListener("scroll", onScroll, { passive: true });
    box.addEventListener("scrollend", settle);
    return () => {
      if (raf) cancelAnimationFrame(raf);
      clearTimeout(timer);
      box.removeEventListener("pointerdown", onPointerDown);
      box.removeEventListener("scroll", onScroll);
      box.removeEventListener("scrollend", settle);
      release(handle);
      handleRef.current = null;
    };
  }, [close, commitOpen]);

  const onContentClickCapture = (e: MouseEvent) => {
    if (!openRef.current && (closingRef.current || (boxRef.current?.scrollLeft ?? 0) <= 4)) return;
    e.preventDefault();
    e.stopPropagation();
    close();
  };

  // Tabbing back into the row content closes the revealed action panel without affecting pointers.
  const onContentFocus = (e: FocusEvent) => {
    if (!openRef.current) return;
    if (e.target instanceof Element && e.target.matches(":focus-visible")) {
      contentRef.current?.scrollIntoView({ block: "nearest", inline: "start" });
    }
  };

  return (
    <div
      ref={boxRef}
      data-flip={flip}
      data-swipe-row=""
      data-swipe-open={open || undefined}
      className="swipe-reveal -mx-2"
    >
      <div
        ref={contentRef}
        className="swipe-reveal-content px-2"
        onClickCapture={onContentClickCapture}
        onFocus={onContentFocus}
      >
        {children}
      </div>
      <div
        ref={panelRef}
        role="group"
        data-swipe-actions=""
        aria-label={t("swipe.actions", { name: label })}
        className="swipe-reveal-panel flex items-stretch py-0.5 pr-2 pl-1"
      >
        <div className="flex items-stretch overflow-hidden rounded-md">
          {actions.map((act) => (
            <button
              key={act.key}
              type="button"
              tabIndex={open ? 0 : -1}
              aria-label={`${act.label}: ${label}`}
              data-swipe-action={act.key}
              onClick={(e) => {
                e.stopPropagation();
                close(act.tone === "archive");
                act.run();
              }}
              style={{ background: TONE_BG[act.tone], color: "var(--swipe-ink)" }}
              className="g-press flex min-w-17.5 shrink-0 cursor-pointer flex-col items-center justify-center gap-1 px-2.5 text-[11px] leading-none font-medium whitespace-nowrap select-none active:brightness-90"
            >
              <span aria-hidden className="grid place-items-center">
                {act.icon}
              </span>
              <span>{act.label}</span>
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}
