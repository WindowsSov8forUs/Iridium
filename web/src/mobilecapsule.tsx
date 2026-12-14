// Mobile permanent bottom dock (PHONE layout only): shares the exact geometry tokens of the chat
// composer and home bar (styles.css --phone-dock-*) so opening any sheet, settings page, or
// FileWindow never changes the bottom bar's width, height, position, corners, or controls.
// Strictly two mobile bottom states exist: the chat composer, or this fixed unified dock.
import { Archive, ArchiveRestore, ArrowLeft, ArrowUp } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { Need, Status } from "./api/types.gen";
import { beginDockSwap, closeAllWindows, closeWindows, openWindows, useActiveWindows, type ActiveWindow } from "./file-window";
import { warmFileBrowser } from "./filebrowser-trigger";
import { openGame } from "./game/open";
import { t, useLang } from "./i18n";
import { MobileDockBar, useHomeDock, type DockActive, type DockExtras } from "./mobiledock";
import { createAt } from "./places";
import { openUsage, useRoute, type Route } from "./route";
import { useList } from "./store";
import { hideTerm, openTermAt, useTermOpen } from "./tty/open";
import { cn, IconKey, PHONE, useMedia, usePresence, useSure } from "./ui";

export const SWIPE_CLOSE_PX = 36;
const DRAG_SLOP_PX = 6;

/** Damped 1:1 upward travel: exact 1:1 up to the 36px threshold, rubber-band damped past it. */
export const dampedUp = (up: number) => (up <= SWIPE_CLOSE_PX ? up : SWIPE_CLOSE_PX + (up - SWIPE_CLOSE_PX) * 0.45);

export type CapsulePulse = {
  asks?: { count: number; who: string; label?: string; jump?: () => void };
  work?: { status: Status; who: string; stage: string; steps?: number; more?: number; jump?: () => void };
};

export type CapsuleBatch = {
  selectionKey: string;
  picked: number;
  affected: number;
  channels: number;
  archived: boolean;
  busy: boolean;
  progress?: { done: number; total: number };
  cancel: () => void;
  apply: () => void;
};

/** No-op compatibility exports: the mobile bottom dock stays fixed and never gets hijacked by
 *  channel pulses, approval banners, or multi-select footers (kumo, 2026-12-13). */
export function setCapsulePulse(_channel: string, _pulse: CapsulePulse | null) {}
export function setCapsuleBatch(_batch: CapsuleBatch | null) {}
export const useCapsuleMounted = () => false;

/** Shared multi-select action bar rendered inline in AgentsBoard on desktop and inside MobileCapsule on PHONE. */
export function AgentBatchActions({ batch, capsule, phone }: { batch: CapsuleBatch; capsule?: boolean; phone?: boolean }) {
  const { armed, disarm, press } = useSure(batch.apply, batch.archived, batch.selectionKey);
  const btn = capsule
    ? "g-press min-h-10 shrink-0 rounded-full px-3 text-sm font-medium"
    : "g-press h-10 shrink-0 rounded-lg px-3 text-[15px] font-medium pointer-coarse:h-11";
  const pct = batch.progress && batch.progress.total > 0 ? Math.min(100, Math.round((batch.progress.done / batch.progress.total) * 100)) : 0;
  const busyText =
    batch.progress && batch.progress.total > 0
      ? `${t(batch.archived ? "managed.restoring" : "managed.archiving")} ${batch.progress.done}/${batch.progress.total}`
      : t(batch.archived ? "managed.restoring" : "managed.archiving");
  return (
    <div
      data-agent-actions=""
      data-capsule-state={capsule ? "batch" : undefined}
      className={
        capsule
          ? "g-pop flex min-w-0 flex-1 items-center gap-1.5 px-2.5 py-1"
          : "flex min-h-16 shrink-0 flex-col justify-center gap-1.5 py-2 text-sm"
      }
    >
      {batch.busy && !capsule && (
        <div
          role="progressbar"
          aria-valuemin={0}
          aria-valuemax={batch.progress?.total ?? 100}
          aria-valuenow={batch.progress?.done ?? 0}
          aria-label={busyText}
          className="h-1 w-full overflow-hidden rounded-full bg-edge"
        >
          <div
            className={cn("h-full rounded-full bg-ink transition-[width] duration-200 ease-out", !batch.progress?.done && "animate-pulse")}
            style={{ width: `${Math.max(pct, batch.progress?.done ? pct : 12)}%` }}
          />
        </div>
      )}
      <div className={cn("flex min-w-0 items-center", capsule ? "flex-1 gap-1.5" : "flex-wrap gap-x-3 gap-y-2")}>
        <span aria-live="polite" className={cn("mr-auto min-w-0 truncate text-ink-2 tabular-nums", capsule && "pl-1.5 text-sm font-medium")}>
          {t("managed.picked", { n: batch.picked })}
        </span>
        <button type="button" disabled={batch.busy} onClick={batch.cancel} className={cn(btn, "text-ink-2 hover:g-picked hover:text-ink disabled:opacity-40")}>
          {t("me.cancel")}
        </button>
        <button
          type="button"
          disabled={batch.busy}
          onBlur={disarm}
          onClick={press}
          className={cn(
            btn,
            "g-picked flex items-center justify-center text-ink disabled:opacity-40",
            capsule ? "max-w-[62%] gap-1.5 px-3.5" : cn("gap-2", phone && "w-full"),
            armed && "text-err! hover:text-err!",
          )}
        >
          {batch.archived ? <ArchiveRestore size={capsule ? 15 : 16} aria-hidden className="shrink-0" /> : <Archive size={capsule ? 15 : 16} aria-hidden className="shrink-0" />}
          <span className="truncate tabular-nums">
            {batch.busy
              ? busyText
              : batch.archived
                ? t("menu.unarchive")
                : armed
                  ? t("managed.confirm", { n: batch.affected })
                  : t("managed.archive")}
          </span>
          {armed && !batch.busy && batch.channels > 0 && <span className="shrink-0 text-xs font-normal">{t("managed.impact", { n: batch.channels })}</span>}
        </button>
      </div>
    </div>
  );
}

const prefersReducedMotion = () => typeof matchMedia !== "undefined" && matchMedia("(prefers-reduced-motion: reduce)").matches;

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

  const wantOpen = !!topOpen || (phone && (sheetOpen || swapHold));
  const presence = usePresence(wantOpen);
  const wasShownRef = useRef(false);
  useEffect(() => {
    wasShownRef.current = presence.shown;
  }, [presence.shown]);
  const steady = onHome || swapHold || (wantOpen && wasShownRef.current);

  const r = useRoute();
  const list = useList();
  const { shut, shell, sums, version, newer } = useHomeDock();
  const termOpen = useTermOpen();

  const openId = under.name === "chat" ? under.id : null;
  const session = openId ? list?.find((s) => s.id === openId) : undefined;

  const capsuleEl = useRef<HTMLDivElement | null>(null);
  const setRefs = useCallback(
    (el: HTMLDivElement | null) => {
      capsuleEl.current = el;
      presence.ref(el);
    },
    [presence],
  );

  const winRef = useRef<ActiveWindow | undefined>(topOpen);
  winRef.current = topOpen;
  const sheetRef = useRef({ open: sheetOpen, view: sheetView, toggle: onSheet, close: onCloseSheet });
  sheetRef.current = { open: sheetOpen, view: sheetView, toggle: onSheet, close: onCloseSheet };

  // Clean up any active drag listeners and post-drag timers if the capsule unmounts.
  const dragCleanup = useRef<(() => void) | null>(null);
  const postCleanups = useRef(new Set<() => void>());
  useEffect(() => () => {
    dragCleanup.current?.();
    for (const fn of postCleanups.current) fn();
    postCleanups.current.clear();
  }, []);

  const onPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    const win = winRef.current;
    const sheetDismiss = !win && sheetRef.current.open && !!sheetRef.current.toggle;
    if (!win && !sheetDismiss) return;
    dragCleanup.current?.();

    const startX = e.clientX;
    const startY = e.clientY;
    const pointerId = e.pointerId;
    let moved = false;
    let up = 0;
    let down = 0;

    const resetInline = (clearTransform: boolean) => {
      const popup = win?.popup;
      const backdrop = win?.backdrop;
      popup?.style.removeProperty("transition");
      if (backdrop) backdrop.style.transition = "";
      if (clearTransform) {
        if (popup) {
          popup.style.transform = "";
          popup.style.opacity = "";
        }
        if (backdrop) backdrop.style.opacity = "";
      }
    };

    let dir: "up" | "down" | null = null;
    const onMove = (ev: PointerEvent) => {
      if (ev.pointerId !== pointerId) return;
      const dx = ev.clientX - startX;
      const dy = ev.clientY - startY;
      if (!moved) {
        if (Math.hypot(dx, dy) < DRAG_SLOP_PX) return;
        // Both vertical directions work on the mobile bottom capsule:
        // - Over a FileWindow: swipe-up returns to the Sessions list (or dismisses if no Sheet);
        //   swipe-down dismisses back to Chat/Home.
        // - Over a Sheet: swipe-up returns Inbox -> Sessions or toggles Sessions closed;
        //   swipe-down closes Sheet back to Chat/Home.
        if (Math.abs(dx) > Math.abs(dy)) {
          off();
          return;
        }
        dir = dy < 0 ? "up" : "down";
        moved = true;
      }
      if (ev.cancelable) ev.preventDefault();

      const calm = prefersReducedMotion();
      // The bottom dock itself stays strictly stationary during vertical swipes; only the
      // overlying FileWindow (when applicable) tracks gesture feedback.
      if (dir === "up") {
        up = Math.max(0, -dy);
        down = 0;
        const lift = dampedUp(up);
        if (win && !sheetRef.current.toggle) {
          const popup = win.popup;
          const backdrop = win.backdrop;
          if (popup) {
            popup.style.setProperty("transition", "none", "important");
            popup.style.opacity = String(Math.max(0.35, 1 - up / 220));
            if (!calm) popup.style.transform = `translateY(${-lift}px) scale(${Math.max(0.95, 1 - up / 1400)})`;
          }
          if (backdrop) {
            backdrop.style.transition = "none";
            backdrop.style.opacity = String(Math.max(0.15, 1 - up / 180));
          }
        }
      } else {
        down = Math.max(0, dy);
        up = 0;
        const drop = dampedUp(down);
        if (win?.popup && !calm) {
          win.popup.style.setProperty("transition", "none", "important");
          win.popup.style.transform = `translateY(${drop}px)`;
        }
      }
    };

    const finish = (ev: PointerEvent) => {
      if (ev.pointerId !== pointerId) return;
      off();
      if (!moved) return;

      const cap = capsuleEl.current;
      const ok = ev.type !== "pointercancel";
      if (!win) {
        resetInline(true);
        if (ok && dir === "up" && up >= SWIPE_CLOSE_PX) {
          // From Inbox: switches to Sessions list; from Sessions list: closes back to Chat/Home.
          sheetRef.current.toggle?.();
        } else if (ok && dir === "down" && down >= SWIPE_CLOSE_PX) {
          (sheetRef.current.close ?? sheetRef.current.toggle)?.();
        }
      } else if (dir === "up") {
        const shouldAct = ok && up >= SWIPE_CLOSE_PX;
        if (!shouldAct) {
          resetInline(true);
        } else if (sheetRef.current.toggle) {
          // Swipe-up from any FileWindow (Settings / Usage / Terminal / Files / New Group)
          // seamlessly switches back to the Sessions list sheet in place.
          resetInline(true);
          const prev = openWindows();
          startSwap();
          if (!sheetRef.current.open || sheetRef.current.view !== "sessions") sheetRef.current.toggle();
          closeWindows(prev);
        } else {
          const calm = prefersReducedMotion();
          const lift = dampedUp(up);
          resetInline(false);
          if (win.popup) {
            if (!calm) win.popup.style.transform = `translateY(${-Math.max(lift + 16, SWIPE_CLOSE_PX)}px) scale(0.96)`;
            win.popup.style.opacity = "0";
          }
          if (win.backdrop) win.backdrop.style.opacity = "0";
          win.close();
          // Safety reset if the dialog's onOpenChange canceled dismissal.
          const clearSafety = () => {
            clearTimeout(safetyId);
            postCleanups.current.delete(clearSafety);
          };
          const safetyId = setTimeout(() => {
            postCleanups.current.delete(clearSafety);
            if (win.popup?.isConnected && !win.closing) resetInline(true);
          }, 260);
          postCleanups.current.add(clearSafety);
        }
      } else {
        const shouldClose = ok && down >= SWIPE_CLOSE_PX;
        resetInline(true);
        if (shouldClose) win.close();
      }

      // Swallow any trailing synthetic click originating inside the capsule after a drag.
      const swallow = (ce: MouseEvent) => {
        if (cap && !cap.contains(ce.target as Node)) return;
        ce.preventDefault();
        ce.stopPropagation();
      };
      addEventListener("click", swallow, { capture: true });
      const clearSwallow = () => {
        clearTimeout(swallowId);
        postCleanups.current.delete(clearSwallow);
        if (typeof removeEventListener !== "undefined") removeEventListener("click", swallow, true);
      };
      const swallowId = setTimeout(clearSwallow, 80);
      postCleanups.current.add(clearSwallow);
    };

    const off = () => {
      removeEventListener("pointermove", onMove);
      removeEventListener("pointerup", finish);
      removeEventListener("pointercancel", finish);
      if (dragCleanup.current === off) dragCleanup.current = null;
    };
    dragCleanup.current = off;
    addEventListener("pointermove", onMove, { passive: false });
    addEventListener("pointerup", finish);
    addEventListener("pointercancel", finish);
  };

  const portalTarget = hostWin?.host ?? (presence.shown ? document.body : null);
  const inWindow = !!hostWin?.host;
  if (!phone || !presence.shown || !portalTarget) return null;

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
    <div key="dock" data-capsule-state="idle" className="flex min-w-0 flex-1 items-stretch">
      <MobileDockBar
        active={activeDock}
        homeTint={onHome}
        quota={sums?.quota}
        inbox={dockExtras?.inbox}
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
        onList={
          onSheet
            ? () => {
                if (topOpen) {
                  const prev = openWindows();
                  startSwap();
                  onSheet();
                  closeWindows(prev);
                  return;
                }
                onSheet();
              }
            : undefined
        }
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
      <div key="search" data-capsule-state="search" data-dock-search="" className="flex min-w-0 flex-1 items-center gap-0.5 px-2 py-1">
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
      ref={setRefs}
      {...presence.attrs}
      data-mobile-capsule=""
      data-dock-steady={steady ? "" : undefined}
      inert={!wantOpen || undefined}
      onPointerDown={onPointerDown}
      className={cn(
        "mobile-capsule float fixed flex items-stretch overflow-hidden bg-paper text-sm text-ink select-none touch-pan-x [-webkit-touch-callout:none]",
        inWindow ? "z-55" : "z-45",
      )}
    >
      {searchBar ?? dock}
    </div>,
    portalTarget,
  );
}
