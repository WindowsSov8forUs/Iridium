// A popover to pick from a list (新建频道's groups, a Link's 更多): PopSurface, its name if it has
// one, a field to search, and rows that are a menu's own (MENU_ITEM, no size of their own). One
// implementation for all of them (docs/前端设计规范.md "复用"); each gives its items and what a
// row holds.
import { Search, X } from "lucide-react";
import { useDeferredValue, useMemo, useState, type ComponentProps, type CSSProperties, type ReactNode } from "react";
import { cn, MENU_ITEM, PopSurface, Scrolled } from "./ui";

/** find: the words it is found by. */
export type PickItem<T> = { key: string; find: string; it: T };

/** A row: a menu's item, pressed (a button) or only read (onPick absent). */
export const PICK_ROW = cn(MENU_ITEM, "w-full min-w-0 text-left");
export function PickRow({ onPick, className, ...rest }: Omit<ComponentProps<"button">, "onClick" | "type"> & { onPick: () => void }) {
  return <button type="button" onClick={onPick} className={cn(PICK_ROW, "hover:g-picked-in focus-visible:g-picked-in disabled:pointer-events-none disabled:opacity-40", className)} {...rest} />;
}

/** The list, within a popover. Its height is its rows' (total, whatever is searched: it does not
 *  shrink under the words typed), as far as LIST and the window let it; past that it scrolls. The
 *  rows keep their height always: the box gives way, never they. */
export function PickList<T>({
  title,
  label,
  search,
  items,
  lead,
  clearLabel = "关闭",
  emptyLabel = "无匹配项",
  children,
}: {
  title?: string;
  label: string;
  search: string;
  items: readonly PickItem<T>[];
  lead?: ReactNode;
  clearLabel?: string;
  emptyLabel?: string;
  children: (it: T) => ReactNode;
}) {
  const [query, setQuery] = useState("");
  const needle = useDeferredValue(query).trim().toLowerCase();
  const shown = useMemo(() => (needle ? items.filter((x) => x.find.toLowerCase().includes(needle)) : items), [items, needle]);
  return (
    <div role="dialog" aria-label={label} className="face-c flex max-h-(--available-height) flex-col pt-1.5">
      {title && <h2 className="m-0 flex h-8 shrink-0 items-center truncate px-4 text-sm font-semibold">{title}</h2>}
      <label className="g-field mx-1.5 mb-1.5 flex h-8 min-w-0 shrink-0 items-center gap-2.5 rounded-md px-2.5 text-ink-3 pointer-coarse:h-9">
        <Search size={15} aria-hidden className="shrink-0" />
        <input
          type="text"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={search}
          aria-label={search}
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          className="no-ring min-w-0 flex-1 bg-transparent text-base text-ink outline-none placeholder:text-ink-3"
        />
        {query && (
          <button type="button" onClick={() => setQuery("")} aria-label={clearLabel} className="grid size-5 shrink-0 place-items-center rounded-sm text-ink-3 hover:text-ink">
            <X size={13} aria-hidden />
          </button>
        )}
      </label>
      <div data-pick-list="" role="group" aria-label={label} style={{ "--rows": Math.max(items.length, 2) + (lead ? 1 : 0) } as CSSProperties} className="pick-list flex min-h-0 flex-col">
        <Scrolled className="min-h-0 flex-1 px-1.5 pb-1.5">
          {!needle && lead}
          {shown.map((x) => children(x.it))}
          {!shown.length && <p className="m-0 flex h-16 items-center justify-center text-sm text-ink-3">{emptyLabel}</p>}
        </Scrolled>
      </div>
    </div>
  );
}

/** The popover a PickList is in, of one width: where it opens is PopSurface's to say. */
export function PickPop({ children, ...at }: Pick<ComponentProps<typeof PopSurface>, "anchor" | "side" | "align" | "positionerClassName" | "children">) {
  return (
    <PopSurface {...at} className="w-[min(calc(300px*var(--s)),calc(100vw-16px))] overflow-hidden">
      {children}
    </PopSurface>
  );
}
