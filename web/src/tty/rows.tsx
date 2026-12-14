// A computer's terminals in its detail (docs/term.md; manage.tsx ComputerDetail): a line each,
// what runs in it at the left, who opened it and how it stands at the right; pressed, its window
// (tty/open.ts showTerm). The + at the title's right opens a new shell there. The list is here
// before the detail is (fetched as the page settles, kept by the stream) and slides open when a
// terminal comes later.
import { Plus } from "lucide-react";
import { t, useLang } from "../i18n";
import { FIELD_LINE } from "../rows";
import { cn, IconKey } from "../ui";
import { openShell, showTerm, termAhead, termName, termState, useTerms } from "./open";

/** computer: its ID (the host's: "local", its terminals' ""; docs/node.md). may: a shell may be opened there by who looks. */
export function TermRows({ computer, may }: { computer: string; may: boolean }) {
  useLang();
  const list = useTerms().filter((x) => !x.ended && (x.computer || "local") === computer);
  const any = may || list.length > 0;
  return (
    <div className={cn("grid transition-[grid-template-rows,opacity] duration-(--dur-3) ease-(--ease-out)", any ? "grid-rows-[1fr]" : "grid-rows-[0fr] opacity-0")}>
      <div className="min-h-0 overflow-hidden">
        <section className="flex flex-col py-2">
          <div className="flex min-h-7 items-center">
            <span className="pt-1 text-[length:calc(11px*var(--s))] leading-4 text-ink-4">{t("tty.title")}</span>
            {may && (
              <IconKey label={t("tty.new")} onPointerEnter={termAhead} onFocus={termAhead} onPointerDown={termAhead} onClick={() => void openShell(computer === "local" ? "" : computer)} className="ml-auto size-7">
                <Plus size={14} />
              </IconKey>
            )}
          </div>
          {list.map((x) => (
            <button key={x.id} type="button" onPointerEnter={termAhead} onFocus={termAhead} onPointerDown={termAhead} onClick={() => showTerm(x.id, "row")} className={FIELD_LINE}>
              <span className={cn("min-w-0 flex-1 truncate text-sm", x.line && "font-mono text-[length:calc(13px*var(--s))]")}>{termName(x)}</span>
              <span className="flex shrink-0 items-center gap-3 text-sm text-ink-2 tabular-nums">
                <span className="max-w-32 truncate">{x.by}</span>
                <span>{termState(x)}</span>
              </span>
            </button>
          ))}
        </section>
      </div>
    </div>
  );
}
