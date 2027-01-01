// Mobile permanent bottom dock (PHONE layout only): shares the exact geometry tokens of the chat
// composer and home bar (styles.css --phone-dock-*) so opening any sheet, settings page, or
// FileWindow never changes the bottom bar's width, height, position, corners, or controls.
// Strictly two mobile bottom states exist: the chat composer, or this fixed unified dock.
import { ArrowLeft, ArrowUp } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { Need, Status } from "./api/types.gen";
import { beginDockSwap, closeAllWindows, closeWindows, openWindows, useActiveWindows, type ActiveWindow } from "./file-window";
import { byHand, comes, Panel } from "./panel";
import { warmFileBrowser } from "./filebrowser-trigger";
import { openGame } from "./game/open";
import { t, useLang } from "./i18n";
import { MobileDockBar, useHomeDock, type DockActive, type DockExtras } from "./mobiledock";
import { createAt } from "./places";
import { openUsage, useRoute, type Route } from "./route";
import { throwDown } from "./sheet";
import { rowIn, useList } from "./store";
import { hideTerm, openTermAt, useTermOpen } from "./tty/open";
import { cn, IconKey, PHONE, useMedia } from "./ui";
import { fingersUp, wheelBegan } from "./wheelway";

/** px a swipe over it, or two fingers' push, goes to do anything. */
const SWIPE = 36;
/** px a ms: let go faster than this, a swipe down puts what is out away however far it went. */
const FLICK = 0.4;

export type CapsulePulse = {
  asks?: { count: number; who: string; label?: string; jump?: () => void };
  work?: { status: Status; who: string; stage: string; steps?: number; more?: number; jump?: () => void };
};

/** No-op compatibility export: the mobile bottom dock stays fixed and never gets hijacked by
 *  channel pulses or approval banners (kumo, 2026-12-13). */
export function setCapsulePulse(_channel: string, _pulse: CapsulePulse | null) {}

export type MobileCapsuleProps = {
  under: Route;
  onConfirm: (c: Need) => void;
  sheetOpen?: boolean;
  sheetView?: "sessions" | "inbox";
  onSheet?: () => void;
  onCloseSheet?: () => void;
  filesOpen?: boolean;
  onOpenFiles?: () => void;
  onCloseFiles?: () => void;
  dockExtras?: DockExtras;
};

export function MobileCapsule({ under, onConfirm: _onConfirm, sheetOpen = false, sheetView = "sessions", onSheet, onCloseSheet, filesOpen = false, onOpenFiles, onCloseFiles, dockExtras }: MobileCapsuleProps) {
  useLang();
  const phone = useMedia(PHONE);

  const wins = useActiveWindows();
  const topOpen = phone ? [...wins].reverse().find((w) => w.popup && w.host && !w.closing) : undefined;
  const hostWin = topOpen ?? (phone ? [...wins].reverse().find((w) => w.host) : undefined);
  const onHome = under.name === "home";
  // Over a terminal (useDockFold "key") the dock is folded to its menu key, which spreads it and
  // folds it again; folded anew each time one is opened. Over a file ("away") there is none.
  const topId = topOpen?.id;
  const [spread, setSpread] = useState<number | undefined>(undefined);
  useEffect(() => {
    if (topId !== undefined) setSpread(undefined);
  }, [topId]);

  // Hold wantOpen across direct dock-to-dock overlay swaps (Sheet <-> Usage <-> Terminal <-> Files)
  // so the dock never dips into data-ending-style or blinks across portal handoffs.
  const [swapHold, setSwapHold] = useState(false);
  const swapHoldTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const startSwap = useCallback(() => {
    beginDockSwap(260);
    setSwapHold(true);
    clearTimeout(swapHoldTimer.current);
    swapHoldTimer.current = setTimeout(() => setSwapHold(false), 220);
  }, []);
  useEffect(() => () => clearTimeout(swapHoldTimer.current), []);

  // In the page it is there always, seen as the sheet comes up (panel.ts comes); in a window, with that, over
  // the sheet's or the home page's own in the same place without a fade.
  const wantOpen = !!topOpen || sheetOpen || swapHold;
  const inWindow = !!hostWin;
  const was = useRef(false);
  const steady = onHome || was.current;
  useEffect(() => {
    was.current = wantOpen;
  });

  const r = useRoute();
  const list = useList();
  const { shut, shell, sums, version, newer } = useHomeDock();
  const termOpen = useTermOpen();

  const openId = under.name === "chat" ? under.id : null;
  const session = openId ? rowIn(list, openId) : undefined;

  const capsuleEl = useRef<HTMLDivElement | null>(null);
  const setEl = useCallback(
    (el: HTMLDivElement | null) => {
      capsuleEl.current = el;
      if (inWindow) return;
      const off = comes(el);
      return () => ((capsuleEl.current = null), off?.());
    },
    [inWindow],
  );

  const winRef = useRef<ActiveWindow | undefined>(topOpen);
  winRef.current = topOpen;
  const sheetRef = useRef({ open: sheetOpen, view: sheetView, toggle: onSheet, close: onCloseSheet });
  sheetRef.current = { open: sheetOpen, view: sheetView, toggle: onSheet, close: onCloseSheet };

  // On a computer (kumo #277): two fingers pushed up or pulled down over the dock while the sheet
  // is out (or a wheel turned either way), as far as a finger's swipe, do what that swipe does.
  // Not the gesture that brought the sheet out from the composer here, still going by its momentum.
  const openedAt = useRef(-Infinity);
  useEffect(() => {
    if (sheetOpen) openedAt.current = performance.now();
  }, [sheetOpen]);
  const spun = useRef({ began: -1, up: 0, done: false });
  const onWheel = (e: React.WheelEvent<HTMLDivElement>) => {
    const n = e.nativeEvent;
    const sheet = sheetRef.current;
    if (winRef.current || !sheet.open || !sheet.toggle || n.ctrlKey || wheelBegan() <= openedAt.current) return;
    const s = spun.current;
    if (s.began !== wheelBegan()) Object.assign(s, { began: wheelBegan(), up: 0, done: false });
    if (s.done) return;
    s.up += fingersUp(n);
    if (Math.abs(s.up) < SWIPE) return;
    s.done = true;
    // Up: from Inbox to the Sessions list, from the list away; down: away.
    if (s.up > 0) sheet.toggle();
    else (sheet.close ?? sheet.toggle)();
  };

  // A swipe over it. Down, what is out goes with the finger: a window back to what is under it, the sheet to
  // the chat or the home page. Up: from a window to the list of conversations, from the inbox to it, from it away.
  const upFrom = useRef(() => {});
  useEffect(
    () =>
      byHand((_x, _y, on) => {
        const win = winRef.current, sheet = sheetRef.current;
        if (!capsuleEl.current?.contains(on) || !(win || (sheet.open && sheet.toggle))) return null;
        const box = win ? win.popup : Panel.sheet?.box, p = box ? Panel.of(box) : undefined;
        let from = 0;
        return {
          slop: 6,
          is: (dx, dy) => Math.abs(dy) >= Math.abs(dx),
          start: () => void (from = p?.take() ?? 0),
          move: (up) => p?.put(from + Math.min(0, up), !!win),
          end(up) {
            if (up < 0 && (up <= -SWIPE || (p?.speed ?? 0) < -FLICK)) {
              if (!win) (sheet.close ?? sheet.toggle)?.();
              else if (box) throwDown(box, win.close);
              return;
            }
            p?.go(from, { sized: !!win, done: () => p.stand(true) });
            if (up >= SWIPE) upFrom.current();
          },
        };
      }),
    [],
  );

  if (!phone) return null;

  const over = topOpen ?? (sheetOpen ? undefined : hostWin);
  const away = over?.fold === "away";
  const foldable = over?.fold === "key";
  const folded = foldable && spread !== over.id;

  const closeTop = () => winRef.current?.close();
  const returnToList = (fallbackClose: () => void) => {
    if (!onSheet) {
      fallbackClose();
      return;
    }
    const prev = openWindows();
    startSwap();
    if (!sheetOpen || sheetView !== "sessions") onSheet();
    closeWindows(prev);
  };
  upFrom.current = () => (topOpen ? returnToList(closeTop) : onSheet?.());
  const activeDock: DockActive = filesOpen
    ? "files"
    : dockExtras?.newGroupOpen
      ? "newGroup"
      : r.name === "usage"
        ? "usage"
        : r.name === "settings"
          ? "settings"
          : termOpen
            ? "term"
            : sheetOpen && !topOpen && sheetView === "sessions"
              ? "sheet"
              : null;

  const dock = (
    <div key="dock" data-capsule-state="idle" className="relative flex min-w-0 flex-1 items-stretch overflow-hidden rounded-[inherit]">
      <MobileDockBar
        active={activeDock}
        quota={sums?.quota}
        inbox={dockExtras?.inbox}
        onAttach={
          dockExtras?.onAttach
            ? () => {
                // The chooser in the press itself (a browser opens none after it), then the chat it is for.
                dockExtras.onAttach?.();
                const prev = openWindows();
                if (sheetOpen) (onCloseSheet ?? onSheet)?.();
                closeWindows(prev);
              }
            : undefined
        }
        pickable={dockExtras?.pickable}
        onPickedChannel={
          dockExtras?.pickable
            ? (id) => {
                const prev = openWindows();
                if (sheetOpen) onSheet?.();
                closeWindows(prev);
                dockExtras.onPickedChannel?.(id);
              }
            : undefined
        }
        onNewGroup={
          dockExtras?.onNewGroup
            ? () => {
                if (dockExtras.newGroupOpen) {
                  returnToList(closeTop);
                  return;
                }
                const prev = openWindows();
                startSwap();
                dockExtras.onNewGroup?.();
                if (sheetOpen) onSheet?.();
                closeWindows(prev);
              }
            : undefined
        }
        onNewGroupAhead={dockExtras?.onNewGroupAhead}
        onSidebarMode={dockExtras?.onSidebarMode}
        searching={dockExtras?.searching}
        onSearch={
          dockExtras?.onSearch
            ? () => {
                if (topOpen) {
                  const prev = openWindows();
                  startSwap();
                  dockExtras.onSearch?.();
                  closeWindows(prev);
                  return;
                }
                dockExtras.onSearch?.();
              }
            : undefined
        }
        onSettings={
          dockExtras?.onSettings
            ? () => {
                if (r.name === "settings") {
                  returnToList(closeTop);
                  return;
                }
                const prev = openWindows();
                startSwap();
                dockExtras.onSettings?.();
                if (sheetOpen) onSheet?.();
                closeWindows(prev);
              }
            : undefined
        }
        onSettingsAhead={dockExtras?.onSettingsAhead}
        folded={folded}
        onFold={foldable ? () => setSpread(folded ? over.id : undefined) : undefined}
        onShut={() => {
          // All of what is out, a window and the sheet under it: back to the chat or the home page.
          const prev = openWindows();
          if (sheetOpen) (onCloseSheet ?? onSheet)?.();
          closeWindows(prev);
        }}
        onQuota={() => {
          if (r.name === "usage") {
            returnToList(closeTop);
            return;
          }
          const prev = openWindows();
          startSwap();
          openUsage();
          if (sheetOpen) onSheet?.();
          closeWindows(prev);
        }}
        onTerm={
          shell
            ? () => {
                if (termOpen) {
                  returnToList(hideTerm);
                  return;
                }
                const prev = openWindows();
                startSwap();
                void openTermAt("");
                if (sheetOpen) onSheet?.();
                closeWindows(prev);
              }
            : undefined
        }
        onFiles={
          !shut
            ? () => {
                if (filesOpen) {
                  returnToList(onCloseFiles ?? closeTop);
                  return;
                }
                const prev = openWindows();
                startSwap();
                if (onOpenFiles) onOpenFiles();
                else createAt({ path: "" });
                if (sheetOpen) onSheet?.();
                closeWindows(prev);
              }
            : undefined
        }
        onFilesAhead={() => warmFileBrowser({ machine: session?.computer ?? "", path: session?.cwd ?? "" })}
        onGame={() => {
          if (sheetOpen) onSheet?.();
          if (topOpen) closeAllWindows();
          openGame();
        }}
        version={version}
        newer={newer}
        onHistory={() => {
          if (sheetOpen) onSheet?.();
          if (topOpen) closeAllWindows();
        }}
      />
    </div>
  );

  const searchBar =
    sheetOpen && !topOpen && dockExtras?.searching && dockExtras.searchState ? (
      <div key="search" data-capsule-state="search" data-dock-search="" className="relative flex min-w-0 flex-1 items-center gap-0.5 overflow-hidden rounded-[inherit] px-2 py-1">
        <IconKey label={t("nav.back")} onClick={dockExtras.searchState.onBack}>
          <ArrowLeft size={17} />
        </IconKey>
        <input
          autoFocus
          role="combobox"
          aria-controls="jump-list"
          aria-label={t("nav.search")}
          placeholder={t("nav.search")}
          data-keep="jump"
          value={dockExtras.searchState.query}
          onChange={(e) => dockExtras.searchState!.onChange(e.target.value)}
          onKeyDown={dockExtras.searchState.onKeyDown}
          className="no-ring h-full min-w-0 flex-1 bg-transparent px-1 text-base text-ink placeholder:text-ink-3 pointer-coarse:text-md"
        />
        <button
          type="button"
          aria-label={t("nav.search")}
          disabled={!dockExtras.searchState.query.trim()}
          onClick={dockExtras.searchState.onSubmit}
          className="g-press grid size-8 shrink-0 place-items-center rounded-full bg-ink text-paper disabled:opacity-20 pointer-coarse:size-9"
        >
          <ArrowUp size={16} strokeWidth={2.2} />
        </button>
      </div>
    ) : null;

  return createPortal(
    <div
      ref={setEl}
      data-mobile-capsule=""
      data-in-window={inWindow || undefined}
      data-dock-steady={steady || undefined}
      data-held={swapHold || undefined}
      data-ending-style={inWindow && !wantOpen ? "" : undefined}
      data-fold={away ? "away" : foldable ? (folded ? "shut" : "out") : undefined}
      inert={!wantOpen || away || undefined}
      onWheel={onWheel}
      className={cn("mobile-capsule fixed flex items-stretch text-sm text-ink select-none touch-pan-x [-webkit-touch-callout:none]", inWindow ? "z-55" : "z-45")}
    >
      <span aria-hidden className="dock-ground float" />
      {searchBar ?? dock}
    </div>,
    hostWin?.host ?? document.body,
  );
}
