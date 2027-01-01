// The session's system prompt in the 上下文 window (recordwindow.tsx), verbatim, with its size
// (said.tsx GivenSize). What a channel gave (<iridium>, <channel>) is drawn there as it was given,
// a block of text (said.tsx GivenText; kumo, 2026-12-06: its own sections, 频道上下文, no more).
import { ChevronRight } from "lucide-react";
import { useState } from "react";
import { t } from "../i18n";
import { cn } from "../ui";
import type { GivenRec } from "./given";
import { clock, GivenSize } from "./said";

const MONO = "m-0 font-mono text-xs leading-5 whitespace-pre-wrap [overflow-wrap:anywhere]";

/** The session's system prompt, verbatim: at the top of its record (collapsible while earlier
 *  pages have not been loaded yet), and inline where a restart or role/prompt change updated it. */
export function SystemPrompt({ rec, at, updated, collapsible }: { rec: GivenRec; at?: number; updated?: boolean; collapsible?: boolean }) {
  const [open, setOpen] = useState(!collapsible);
  const title = updated && at ? `${t("channel.systemPrompt")} · ${clock(at)}` : t("channel.systemPrompt");
  if (collapsible) {
    return (
      <div className="flex min-w-0 flex-col rounded-xl border border-edge px-3.5 py-2">
        <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex w-full items-center gap-1.5 text-left text-xs font-medium text-ink-2 hover:text-ink">
          <ChevronRight size={13} className={cn("shrink-0 text-ink-3 transition-transform duration-(--dur-2)", open && "rotate-z-90")} />
          <span className="truncate">{title}</span>
          <span className="ml-auto shrink-0 font-normal text-ink-4 tabular-nums">{t("given.chars", { n: rec.chars.toLocaleString("en-US") })}</span>
        </button>
        {open && (
          <div className="mt-2 flex min-w-0 flex-col gap-1.5">
            <pre className={cn(MONO, "text-ink-2")}>{rec.text}</pre>
            <GivenSize rec={rec} />
            <p className="m-0 text-xs text-ink-4">{t("channel.systemPromptNote")}</p>
          </div>
        )}
      </div>
    );
  }
  return (
    <div className="flex min-w-0 flex-col gap-1.5 rounded-xl border border-edge px-3.5 py-2.5">
      <div className="text-xs font-medium text-ink-2">{title}</div>
      <pre className={cn(MONO, "text-ink-2")}>{rec.text}</pre>
      <GivenSize rec={rec} />
      {!updated && <p className="m-0 text-xs text-ink-4">{t("channel.systemPromptNote")}</p>}
    </div>
  );
}
