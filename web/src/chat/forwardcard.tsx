// A merged forward in what is said (forward.ts), drawn as a card (聊天记录 · N 条, a line per
// message, who and what; its rows are also a channel's context's new messages, context.tsx): its
// head line and its first messages, a line each, unopened (kumo, 2026-12-03: a preview); pressed,
// the whole of it in the usage's window (forwardpage.tsx, kumo 2026-12-03: as 用量 and 设置, its
// messages drawn as a channel's), a forward inside it opened over them there.
import { Dialog } from "@base-ui/react/dialog";
import { ChevronRight, MessagesSquare } from "lucide-react";
import { Suspense, useState, type ReactNode } from "react";
import { FileWindow } from "../file-window";
import { t } from "../i18n";
import { lazyAhead, useAhead } from "../prefetch";
import { cn, PHONE, useMedia } from "../ui";
import type { FileRef } from "../api/types.gen";
import { forwardCount, msgWords, type Fwd } from "./forward";

/** Where a forward is: the session whose files its message's are, and those files (a forwarded
 *  message's own are among them, by their refs). Without it a file is its name. */
export type FwdAt = { session: string; files: FileRef[] };

/** The window's body, a part of its own (it draws messages as said.tsx does, which draws these
 *  cards): asked for ahead, once the page is idle after a card is drawn and as one is pointed at
 *  or pressed, so the window is whole as it opens (kumo, 2026-12-04: the first one opened came
 *  empty and filled as it unfolded). */
const ForwardPage = lazyAhead(() => import("./forwardpage").then((m) => m.default));

/** A message of a forward as its line: who said it, its words (dim: an earlier one, faint).
 *  inline: who as written before the words, in one flow (a line of a channel's context, its head
 *  "#9 [who · time]: " as given). */
export function ForwardRow({ who, dim, clamp, inline, children }: { who: string; dim?: boolean; clamp?: boolean; inline?: boolean; children: ReactNode }) {
  if (inline)
    return (
      <div className={cn("min-w-0 text-sm whitespace-pre-wrap [overflow-wrap:anywhere]", dim && "text-ink-3")}>
        <span className={cn("font-medium", dim ? "text-ink-3" : "text-ink-2")}>{who}</span>
        {children}
      </div>
    );
  return (
    <div className={cn("flex min-w-0 gap-2 text-sm", dim && "text-ink-3")}>
      <span className={cn("shrink-0 font-medium", dim ? "text-ink-3" : "text-ink-2")}>{who}</span>
      <div className={cn("min-w-0 flex-1 whitespace-pre-wrap [overflow-wrap:anywhere]", clamp ? "line-clamp-3" : "flex flex-col gap-1")}>{children}</div>
    </div>
  );
}

/** The card's ground: a forward's, a relay's. */
export const FORWARD_CARD = "flex max-w-[min(560px,100%)] min-w-0 flex-col rounded-xl bg-fill px-3.5 py-2.5";

/** Its head's mark and words: 聊天记录 · N 条. */
export function ForwardHead({ n }: { n: number }) {
  return (
    <>
      <MessagesSquare size={12} className="shrink-0" />
      <span className="min-w-0 flex-1 truncate">{t("channel.forward", { n })}</span>
    </>
  );
}

const stop = (e: { stopPropagation: () => void }) => e.stopPropagation();

/** How many of its messages a card shows unopened. */
const PREVIEW = 3;

/** A message of a forward in a line: who, its words on one line (a forward inside: its head). */
function PreviewLine({ m }: { m: Fwd["msgs"][number] }) {
  const words = [m.text.replace(/\s+/g, " ").trim(), ...(m.files ?? []).map((x) => `[${x.name}]`)].filter(Boolean).join(" ") || (m.forwards.length ? t("channel.forward", { n: forwardCount(m.forwards[0]!) }) : "");
  return (
    <div className="flex min-w-0 gap-1.5 text-sm text-ink-3">
      <span className="min-w-0 max-w-[40%] shrink-0 truncate font-medium text-ink-2">{m.who || "?"}</span>
      <span className="min-w-0 truncate">{words}</span>
    </div>
  );
}

/** A forward's card: its head and its first messages; pressed, all of it in a window over the
 *  page (open: in the one it is in, over what it shows). */
export function ForwardCard({ f, inner, right, open: openIn, at }: { f: Fwd; inner?: boolean; right?: boolean; open?: (f: Fwd) => void; at?: FwdAt }) {
  const [open, setOpen] = useState(false);
  const phone = useMedia(PHONE);
  const more = f.msgs.length - PREVIEW;
  const ahead = useAhead(openIn ? undefined : ForwardPage.ahead, []);
  return (
    <>
      <button
        type="button"
        // Picked (多选), on its grey plate: the paper of a chosen row, as a bubble is there
        // (styles.css [data-picked] [data-pick-paper]): grey on the grey plate it was not seen.
        data-pick-paper=""
        {...ahead}
        aria-haspopup={openIn ? undefined : "dialog"}
        onClick={() => (openIn ? openIn(f) : setOpen(true))}
        className={cn(FORWARD_CARD, "g-press gap-1 text-left hover:bg-fill-2", right ? "self-end rounded-tr-sm" : "self-start rounded-tl-sm", inner && "w-full rounded-lg px-3 py-2")}
      >
        <span className="flex min-w-0 items-center gap-1.5 text-xs text-ink-3">
          <ForwardHead n={forwardCount(f)} />
          <ChevronRight size={12} className="shrink-0 text-ink-4" />
        </span>
        {f.msgs.slice(0, PREVIEW).map((m, i) => (
          <PreviewLine key={`${m.id}:${i}`} m={m} />
        ))}
        {more > 0 && <span className="text-xs text-ink-4">{t("channel.forwardMore", { n: more })}</span>}
      </button>
      {!openIn && (
        <Dialog.Root open={open} onOpenChange={setOpen}>
          <FileWindow className={cn("@container", phone ? "h-[min(640px,86dvh)]" : "h-[min(720px,90dvh)]")}>
            {/* Presses in it are its own: not the message's under it in React's tree (its
                double click answering, its long press). */}
            <div className="contents" onClick={stop} onDoubleClick={stop} onContextMenu={stop} onPointerDown={stop} onMouseDown={stop} onTouchStart={stop}>
              <Suspense fallback={<Dialog.Title className="sr-only">{t("channel.forward", { n: forwardCount(f) })}</Dialog.Title>}>
                <ForwardPage f={f} at={at} />
              </Suspense>
            </div>
          </FileWindow>
        </Dialog.Root>
      )}
    </>
  );
}

/** The forwards of a message, each its card, under its words. */
export function Forwards({ fs, right, at }: { fs?: Fwd[]; right?: boolean; at?: FwdAt }) {
  if (!fs?.length) return null;
  return (
    <div className="flex min-w-0 max-w-full flex-col gap-1.5">
      {fs.map((f, i) => (
        <ForwardCard key={i} f={f} right={right} at={at} />
      ))}
    </div>
  );
}

/** A message as a quote of it shows it: its words, or the forward it is (聊天记录 · N 条). */
export function quoteText(m: { text: string }): string {
  const w = msgWords(m);
  return w.words || (w.forwards.length ? t("channel.forward", { n: forwardCount(w.forwards[0]!) }) : "");
}
