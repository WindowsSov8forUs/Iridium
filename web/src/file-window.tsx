// The centered window shared by the file previews (chat/files.tsx), the file browser, the usage,
// 管理, a forward, a session's record and a terminal: one backdrop, centering and unfold animation.
//
// On a computer, a press beside the window (the backdrop, Base UI's; the window's gap at each
// side, styles.css .win) or Esc (where the window lets it) shuts it, with no close key. On a phone it
// is one of the bottom panels (panel.ts): sized by its handle, thrown down by it or shut from the
// dock (mobilecapsule.tsx), its own pages keeping their ‹ back keys.
import { Dialog } from "@base-ui/react/dialog";
import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type KeyboardEventHandler, type ReactNode } from "react";
import { PhoneDragHandle, sizedAsPanel, standing, usePhonePanelDrag } from "./sheet";
import { cn, DialogPortal, PHONE, useMedia } from "./ui";

/** Mounted FileWindow portal instance tracked for MobileCapsule hosting and swipe-up dismissal. */
export type ActiveWindow = {
  id: number;
  host: HTMLDivElement | null;
  popup: HTMLDivElement | null;
  backdrop: HTMLDivElement | null;
  closing: boolean;
  /** What it shows uses its foot (useDockFold). */
  fold?: DockFold;
  close: () => void;
};

/** What the phone's dock does over a window that uses its foot: folds to its menu key (a terminal,
 *  the key in its row of keys), or goes away whole (a file, read: nothing over its words). */
export type DockFold = "key" | "away";

let nextWinId = 1;
let windows: ActiveWindow[] = [];
const winSubs = new Set<() => void>();
const bumpWindows = () => {
  windows = [...windows];
  winSubs.forEach((f) => f());
};
const subscribeWindows = (f: () => void) => (winSubs.add(f), () => void winSubs.delete(f));
const getWindows = () => windows;

/** Subscribes to the stack of portal-mounted FileWindow instances (topmost opened last). */
export const useActiveWindows = () => useSyncExternalStore(subscribeWindows, getWindows, getWindows);

/** Snapshot of currently open (non-closing) windows, used when swapping directly to another panel. */
export const openWindows = (): ActiveWindow[] => windows.filter((w) => !w.closing);

/** Closes a specific list of previously captured windows. */
export function closeWindows(list: readonly ActiveWindow[]) {
  for (let i = list.length - 1; i >= 0; i--) {
    const w = list[i]!;
    if (!w.closing) w.close();
  }
}

/** Closes every currently open FileWindow through its canonical Dialog.Close path. */
export function closeAllWindows() {
  closeWindows(windows);
}

let swapTimer: ReturnType<typeof setTimeout> | undefined;
/** Marks a direct PHONE dock swap (Sheet / Usage / Terminal / Files) so the incoming panel
 *  replaces the outgoing one cleanly without backdrop flash or scale-bounce pumping. */
export function beginDockSwap(ms = 260) {
  if (typeof document === "undefined") return;
  document.documentElement.setAttribute("data-dock-swap", "");
  clearTimeout(swapTimer);
  swapTimer = setTimeout(() => {
    document.documentElement.removeAttribute("data-dock-swap");
    swapTimer = undefined;
  }, ms);
}

const Fold = createContext<((fold: DockFold | undefined) => void) | null>(null);
/** The phone's dock (mobilecapsule.tsx) folded over the window this is in, while fold is given:
 *  what is shown there needs the window's foot. */
export function useDockFold(fold: DockFold | undefined) {
  const set = useContext(Fold);
  useLayoutEffect(() => {
    if (!fold || !set) return;
    set(fold);
    return () => set(undefined);
  }, [fold, set]);
}

/** The foot a phone's window keeps for the dock, px; 0 on a computer. For what is padded by a
 *  number (chat/scroll/scroll.tsx); the rest by styles.css .win-foot. */
export function useDockFoot(): number {
  const phone = useMedia(PHONE);
  return useMemo(() => {
    if (!phone) return 0;
    const el = document.createElement("i");
    el.style.cssText = "position:fixed;visibility:hidden;height:var(--phone-stage-foot)";
    document.body.append(el);
    const h = el.offsetHeight;
    el.remove();
    return h;
  }, [phone]);
}

/** A large window's size, its kind (styles.css .win): s a board or home panel, m (the default) the
 *  file browser and the windows like it, l the roles, n the settings (upright: narrower, taller), fit
 *  m's width as tall as its content. Width and height are the kind's alone, never a caller's: every one keeps its gap to the
 *  screen's edges and the safe areas (docs/前端设计规范.md 大窗口). */
export type WindowSize = "s" | "m" | "l" | "n" | "fit";

/** Centered dialog shell for a file preview, the file browser and the windows like it; callers set
 *  its kind and layout. keepMounted preserves rendered panel DOM while hidden for instant switching. */
export function FileWindow({ size = "m", keepMounted, above, className, children, onKeyDown }: { size?: WindowSize; keepMounted?: boolean; above?: boolean; className?: string; children: ReactNode; onKeyDown?: KeyboardEventHandler<HTMLDivElement> }) {
  const phone = useMedia(PHONE);
  // On a phone, one of the bottom panels (panel.ts), but for one as tall as what is in it.
  const panel = phone && size !== "fit";
  const closeBtn = useRef<HTMLButtonElement | null>(null);
  const popupEl = useRef<HTMLDivElement | null>(null);
  const moRef = useRef<MutationObserver | null>(null);
  const unsize = useRef<(() => void) | undefined>(undefined);

  const entryRef = useRef<ActiveWindow | null>(null);
  if (!entryRef.current) {
    entryRef.current = {
      id: nextWinId++,
      host: null,
      popup: null,
      backdrop: null,
      closing: false,
      close: () => {
        const cur = entryRef.current;
        if (!cur || cur.closing) return;
        cur.closing = true;
        // Under the page's own foot at once, as it is while it goes (data-closed:z-39): a page of the
        // route goes a moment later, once the browser is back a step, and with its dock gone before
        // it, it lay over the foot till then (kumo, 2026-12-23).
        cur.popup?.style.setProperty("z-index", "39");
        bumpWindows();
        closeBtn.current?.click();
      },
    };
  }
  usePhonePanelDrag(popupEl, panel, () => entryRef.current?.close());
  const [fold, putFold] = useState<DockFold>();
  const setFold = useCallback((to: DockFold | undefined) => {
    const cur = entryRef.current!;
    cur.fold = to;
    putFold(to);
    if (windows.includes(cur)) bumpWindows();
  }, []);

  const setHost = useCallback((el: HTMLDivElement | null) => {
    const cur = entryRef.current!;
    if (cur.host === el) return;
    cur.host = el;
    if (windows.includes(cur)) bumpWindows();
  }, []);

  // Only register in the active window stack while Dialog.Popup is actually visible (closed
  // Dialog.Root siblings and hidden keepMounted portals stay out of the active stack).
  const setPopup = useCallback((el: HTMLDivElement | null) => {
    popupEl.current = el;
    const cur = entryRef.current!;
    if (cur.popup === el) return;
    moRef.current?.disconnect();
    moRef.current = null;
    unsize.current?.();
    unsize.current = el ? sizedAsPanel(el) : undefined;
    cur.popup = el;
    if (el) {
      const sync = () => {
        const hidden = el.hidden;
        const shut = el.hasAttribute("data-closed") || el.hasAttribute("data-ending-style");
        if (hidden || !shut) {
          standing(el);
          el.style.removeProperty("z-index");
        }
        if (hidden) {
          cur.closing = false;
          if (windows.includes(cur)) {
            windows = windows.filter((w) => w !== cur);
            winSubs.forEach((f) => f());
          }
          return;
        }
        const had = windows.includes(cur);
        if (!had) {
          cur.closing = shut;
          windows = [...windows, cur];
          winSubs.forEach((f) => f());
        } else if (shut !== cur.closing) {
          cur.closing = shut;
          bumpWindows();
        }
      };
      sync();
      const mo = new MutationObserver(sync);
      mo.observe(el, { attributes: true, attributeFilter: ["data-closed", "data-ending-style", "hidden"] });
      moRef.current = mo;
    } else {
      cur.closing = false;
      if (windows.includes(cur)) {
        windows = windows.filter((w) => w !== cur);
        winSubs.forEach((f) => f());
      }
    }
  }, []);

  const setBackdrop = useCallback((el: HTMLDivElement | null) => {
    const cur = entryRef.current!;
    cur.backdrop = el;
  }, []);

  useEffect(
    () => () => {
      const cur = entryRef.current;
      moRef.current?.disconnect();
      moRef.current = null;
      if (cur && windows.includes(cur)) {
        windows = windows.filter((w) => w !== cur);
        winSubs.forEach((f) => f());
      }
    },
    [],
  );

  return (
    <DialogPortal keepMounted={keepMounted}>
      <Dialog.Backdrop
        ref={setBackdrop}
        data-window-shade=""
        className={cn(
          "fixed inset-0 overflow-hidden overscroll-contain transition-opacity duration-(--dur-2) data-closed:pointer-events-none data-closed:z-39 data-ending-style:z-39 data-ending-style:opacity-0 data-starting-style:opacity-0 [&[hidden]]:hidden!",
          above ? "z-70" : "z-50",
          phone ? "bg-transparent" : "bg-paper/70 backdrop-blur-sm",
        )}
      />
      {/* Opened on a phone, the focus is the window's own: on its first key, the handle, it drew the
          handle's ring, cut to a dark line under it (kumo, 2026-12-23). */}
      <Dialog.Popup ref={setPopup} initialFocus={phone ? popupEl : undefined} onKeyDown={onKeyDown} data-win={size} className={cn("win g-unfold group/win flex flex-col text-ink outline-none data-closed:pointer-events-none data-closed:z-39 data-ending-style:z-39 [&[hidden]]:hidden!", panel && "panel", above ? "z-70" : "z-50", className)}>
        <div className={cn("relative flex min-h-0 flex-1 flex-col overflow-hidden bg-paper", phone ? "panel-in" : "rounded-xl shadow-(--shadow-float)")}>
          {panel && <PhoneDragHandle />}
          {/* A phone's keeps its foot for the dock; what scrolls goes on under it (styles.css
              .win-reach), fading out there. */}
          <div data-dock-foot={phone ? (fold ?? "") : undefined} className={cn("relative flex min-h-0 flex-1 flex-col overflow-hidden", phone && "pb-(--phone-stage-foot)")}>
            <Fold.Provider value={setFold}>{children}</Fold.Provider>
            {phone && !fold && <span aria-hidden className="sheet-veil" />}
            {/* Kept last inside the window so opening focus still lands on the content's own first control.
                Windows dismiss via backdrop / Esc / drag handle without a visible top-right × (docs/前端设计规范.md "不放 ×"). */}
            <Dialog.Close ref={closeBtn} hidden aria-hidden tabIndex={-1} />
          </div>
        </div>
      </Dialog.Popup>
      {phone && <div ref={setHost} data-base-ui-portal="" className="contents" />}
    </DialogPortal>
  );
}
