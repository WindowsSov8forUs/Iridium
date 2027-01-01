// Bare harness logo toggles shared by UsagePage (额度统计) and the empty-channel hand:
// tap toggles a harness on/off (faint & grey when off); right-click or touch long-press
// isolates that one (and a second isolate restores all).
import { useEffect, useRef, type MouseEvent, type PointerEvent } from "react";
import type { Agent } from "./api/types.gen";
import { t } from "./i18n";
import { AGENTS, Logo, Tip, agentName, cn } from "./ui";

/** Tap vs press-and-hold (touch: 450 ms, cancelled on move; Android fires contextmenu on hold
 *  while iOS does not). A tap right after a hold is ignored. */
export function useHold(onTap: () => void, onHold: () => void) {
  const timer = useRef(0);
  const at = useRef<{ x: number; y: number } | null>(null);
  const held = useRef(false);
  const hold = () => {
    clearTimeout(timer.current);
    if (held.current) return;
    held.current = true;
    navigator.vibrate?.(10);
    onHold();
  };
  const cancel = () => {
    clearTimeout(timer.current);
    at.current = null;
  };
  useEffect(() => () => clearTimeout(timer.current), []);
  return {
    onPointerDown: (e: PointerEvent) => {
      held.current = false;
      cancel();
      if (e.pointerType === "mouse") return;
      at.current = { x: e.clientX, y: e.clientY };
      timer.current = window.setTimeout(hold, 450);
    },
    onPointerMove: (e: PointerEvent) => {
      if (at.current && Math.hypot(e.clientX - at.current.x, e.clientY - at.current.y) > 8) cancel();
    },
    onPointerUp: cancel,
    onPointerCancel: cancel,
    // A touch's own context menu (Android) is the hold; a mouse's right click is one at once.
    onContextMenu: (e: MouseEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (at.current) hold();
      else if (!held.current) onHold();
    },
    onClick: (e: MouseEvent) => {
      e.stopPropagation();
      if (held.current) held.current = false;
      else onTap();
    },
  };
}

/** Pressed keys: no text selected, no callout over the mark. */
export const PRESS = "touch-manipulation select-none [-webkit-touch-callout:none]";

/** The harnesses as a row of their bare marks (no box: kumo, 2026-11-08), each pressed in
 *  or out, faint and grey when out, or dimly disabled when unavailable on the chosen host. */
export function Harnesses({
  agents = AGENTS,
  on,
  available,
  onToggle,
  onOnly,
  className,
}: {
  agents?: readonly Agent[];
  on: (a: Agent) => boolean;
  available?: (a: Agent) => boolean;
  onToggle: (a: Agent) => void;
  onOnly: (a: Agent) => void;
  className?: string;
}) {
  return (
    <div role="group" data-harness-filter="" aria-label={t("usage.harness")} className={cn("flex shrink-0 items-center", className)}>
      {agents.map((a) => (
        <HarnessKey
          key={a}
          a={a}
          available={available ? available(a) : true}
          on={on(a)}
          onToggle={() => onToggle(a)}
          onOnly={() => onOnly(a)}
        />
      ))}
    </div>
  );
}

function HarnessKey({
  a,
  available,
  on,
  onToggle,
  onOnly,
}: {
  a: Agent;
  available: boolean;
  on: boolean;
  onToggle: () => void;
  onOnly: () => void;
}) {
  const hold = useHold(
    () => available && onToggle(),
    () => available && onOnly(),
  );
  return (
    <Tip label={agentName(a)}>
      <button
        type="button"
        disabled={!available}
        aria-pressed={available && on}
        aria-label={agentName(a)}
        data-harness-key={a}
        {...hold}
        className={cn(
          "g-press grid size-7 shrink-0 place-items-center rounded-full transition-[opacity,filter,background-color] duration-(--dur-2) outline-none focus-visible:ring-2 focus-visible:ring-ink/25 pointer-coarse:size-9",
          PRESS,
          !available
            ? "pointer-events-none opacity-15 grayscale"
            : on
              ? "cursor-pointer hover:g-picked"
              : "cursor-pointer opacity-30 grayscale hover:opacity-60",
        )}
      >
        <Logo agent={a} size={15} />
      </button>
    </Tip>
  );
}
