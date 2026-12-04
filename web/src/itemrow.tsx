// A row of a list in a login's detail in 管理 (its devices, its passkeys, its authenticator): the
// sidebar's row, as 管理's own lists and FoldRow are (manage.tsx; kumo, 2026-12-02): a face as
// tall as its two lines, its name, one faint line, its keys at the right.
import { Plus } from "lucide-react";
import type { ReactNode } from "react";
import { Row } from "./sidebar";
import { cn } from "./ui";

/** A row's face, as 管理's lists have it: a mark on a disc as tall as the row's two lines. */
export function Disc({ children, faint }: { children: ReactNode; faint?: boolean }) {
  return <span className={cn("g-disc grid size-9 place-items-center rounded-full", faint ? "text-ink-3" : "text-ink-2")}>{children}</span>;
}

/** A row of a list in a login's detail: the sidebar's row, as 管理's FoldRow is (face, name, one
 *  faint line, its keys at the right). */
/** extra: the row's own props besides (a key's fetches ahead, prefetch.ts ahead). */
export function ItemRow({ id, face, name, line, end, faded, onClick, extra }: { id: string; face: ReactNode; name: ReactNode; line?: ReactNode; end?: ReactNode; faded?: boolean; onClick?: () => void; extra?: Record<string, unknown> }) {
  return (
    <Row
      depth={0}
      bare
      flip={`item:${id}`}
      face
      faded={faded}
      icon={face}
      label={<span className="flex min-w-0 items-baseline gap-2">{name}</span>}
      sub={line === undefined ? undefined : <span className="inline-flex max-w-full items-center gap-1.5 align-top whitespace-pre tabular-nums">{line}</span>}
      end={end}
      onClick={onClick}
      extra={extra}
    />
  );
}

/** The + of a list in a login's detail: a faint row, its face a + on a disc. */
export function AddItemRow({ id, label, onClick, extra }: { id: string; label: string; onClick: () => void; extra?: Record<string, unknown> }) {
  return <ItemRow id={id} face={<Disc faint><Plus size={20} /></Disc>} name={<span className="text-ink-3">{label}</span>} onClick={onClick} extra={extra} />;
}

