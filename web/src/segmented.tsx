// Segmented's look, shared by settings controls and the desktop app's small window: the pill, a key,
// a key chosen.
import type { ReactNode } from "react";
import { cn, Tip } from "./ui";

export const SEG_BOX = "flex rounded-md p-0.5";
export const SEG_KEY = "g-press grid h-7 min-w-8 place-items-center rounded-[calc(5px*var(--s))] px-1.5 pointer-coarse:h-9";
export const SEG_ON = "bg-paper text-ink shadow-[0_0_0_0.5px_var(--edge),0_1px_2px_var(--edge)]";

export function Segmented({
  label,
  value,
  onChange,
  items,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  items: { v: string; label: string; icon: ReactNode }[];
}) {
  return (
    <div role="radiogroup" aria-label={label} className={SEG_BOX}>
      {items.map((it) => (
        <Tip key={it.v} label={it.label}>
          <button
            type="button"
            role="radio"
            aria-checked={value === it.v}
            aria-label={it.label}
            onClick={() => onChange(it.v)}
            className={cn(SEG_KEY, value === it.v ? SEG_ON : "text-ink-3 hover:text-ink")}
          >
            {it.icon}
          </button>
        </Tip>
      ))}
    </div>
  );
}
