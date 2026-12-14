// A settings list's rows (settings.tsx, device/page.tsx, apps.tsx, roleboard.tsx, manage.tsx): a
// group under its small title, a setting with its control, 管理's line and what it unfolds. Apart
// from the settings so that 管理 and the cache page, which use them, do not pull the settings in.
import { ChevronRight } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { cn, intoView } from "./ui";

/** fold: shut till its title is pressed (the approval modes, the user, 2026-11-06). */
export function Group({ title, children, fold, action }: { title: string; children: ReactNode; fold?: boolean; action?: ReactNode }) {
  const [open, setOpen] = useState(!fold);
  if (!fold)
    return (
      <section className="flex flex-col">
        <h2 className="m-0 mb-1 flex h-4 items-center text-xs font-medium text-ink-3">
          <span className="min-w-0 flex-1 truncate">{title}</span>
          {action}
        </h2>
        {children}
      </section>
    );
  return (
    <section className="flex flex-col">
      <h2 className="m-0 mb-1 text-xs font-medium text-ink-3">
        <button type="button" onClick={() => setOpen(!open)} aria-expanded={open} className="-mx-1 flex items-center gap-1 rounded-sm px-1 hover:text-ink-2">
          {title}
          <ChevronRight size={12} className="transition-transform duration-(--dur-2) ease-(--ease-out)" style={{ transform: open ? "rotate(90deg)" : undefined }} />
        </button>
      </h2>
      {open && <div className="g-fade flex flex-col">{children}</div>}
    </section>
  );
}

/** below: its control under the words, the whole width (a select whose options are long). */
export function Item({ label, hint, children, below }: { label: ReactNode; hint?: ReactNode; children: ReactNode; below?: boolean }) {
  if (below)
    return (
      <div className="flex flex-col gap-1.5 py-1.5">
        <div>
          <div className="text-sm">{label}</div>
          {hint && <div className="text-xs text-ink-3">{hint}</div>}
        </div>
        {children}
      </div>
    );
  return (
    <div className="flex min-h-10 items-center gap-3 py-1">
      <div className="min-w-0 flex-1">
        <div className="text-sm">{label}</div>
        {hint && <div className="text-xs text-ink-3">{hint}</div>}
      </div>
      <div className="flex shrink-0 items-center">{children}</div>
    </div>
  );
}

/** A setting's line: its name at the left, its value or control at the right, one line (kumo,
 *  2026-11-27: no column of names beside the values); pressed (onClick), what
 *  is under it unfolds below (kumo, 2026-11-27: nothing inside goes to a page of its own; there is
 *  room), its chevron turned down while open. Under the pointer it is raised as a row of the
 *  sidebar is (g-picked-row: two pixels of air above and below, the lines touching); out of room,
 *  the name and the value each end in an ellipsis, nothing cut off (kumo, 2026-12-02). Its paper
 *  is the column's width, its edges on the hairlines and the small titles, never out past them;
 *  its words in it by px-2, a line with no press too, so the names stand in one column (kumo,
 *  2026-12-03, said five times). No name carries an icon: none of the lines beside it has one. */
export const FIELD_LINE = "g-press relative flex min-h-10 min-w-0 items-center gap-3 rounded-md px-2.5 text-left hover:g-picked-row pointer-coarse:min-h-11";
/** extra: the line's own props besides (a press's fetches ahead, prefetch.ts ahead). */
export function Field({ label, children, onClick, open, extra }: { label: ReactNode; children: ReactNode; onClick?: () => void; open?: boolean; extra?: Record<string, unknown> }) {
  const body = (
    <>
      <span className="shrink-0 whitespace-nowrap text-sm">{label}</span>
      <span className="flex min-w-0 flex-1 items-center justify-end gap-2 overflow-hidden text-sm text-ink-2">{children}</span>
      {onClick && <ChevronRight size={15} className={cn("shrink-0 text-ink-4 transition-transform duration-(--dur-2) ease-(--ease-out)", open && "rotate-90")} />}
    </>
  );
  return onClick ? (
    <button type="button" onClick={onClick} aria-expanded={open} className={cn(FIELD_LINE, "w-full")} {...extra}>
      {body}
    </button>
  ) : (
    <div className="flex min-h-10 min-w-0 items-center gap-3 px-2.5 pointer-coarse:min-h-11">{body}</div>
  );
}

/** What a line opens, unfolding under it (its height slides; shut, it stays drawn till folded),
 *  scrolled into sight as it opens. bleed: what is in it reaches 8px out at each side, as a line's
 *  pressed ground does (-mx-2), not cut off where it unfolds. */
export function Unfold({ open, bleed, children }: { open: boolean; bleed?: boolean; children: ReactNode }) {
  const [shown, setShown] = useState(open);
  if (open && !shown) setShown(true);
  return (
    <div
      aria-hidden={!open || undefined}
      inert={!open || undefined}
      onTransitionEnd={(e) => e.target === e.currentTarget && (open ? intoView(e.currentTarget) : setShown(false))}
      className={cn("grid transition-[grid-template-rows,opacity] duration-(--dur-3) ease-(--ease-out)", open ? "grid-rows-[1fr]" : "grid-rows-[0fr] opacity-0", bleed && "-mx-2")}
    >
      {/* Its clip a little wider than what it holds: a lifted row's hairline and shadow at either
          edge were cut off by it (kumo, 2026-12-02). */}
      <div className="-mx-2 min-h-0 overflow-hidden px-2">{shown && <div className={cn("pb-2", bleed && "flex flex-col px-2")}>{children}</div>}</div>
    </div>
  );
}

/** What takes a detail's thing away (删除电脑, 移除, 撤销): a key in the error's colour; first
 *  press arms confirmation immediately (no 1 s lock), second press runs it; blur or 10 s resets. */
export function SureFoot({ label, sure, run }: { label: string; sure: string; run: () => void }) {
  const [asking, setAsking] = useState(false);
  useEffect(() => {
    if (!asking) return;
    const t = setTimeout(() => setAsking(false), 10000);
    return () => clearTimeout(t);
  }, [asking]);
  return (
    <div className="flex justify-end pt-4">
      <button
        type="button"
        onClick={() => (asking ? (setAsking(false), run()) : setAsking(true))}
        onBlur={() => setAsking(false)}
        className={cn("g-press flex h-8 items-center gap-1.5 rounded-md px-3 text-sm text-err pointer-coarse:h-10", asking ? "g-picked" : "hover:g-picked")}
      >
        {asking ? sure : label}
      </button>
    </div>
  );
}
