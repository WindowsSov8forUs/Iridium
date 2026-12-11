// The card a face or an @name opens (docs/next/group.md "资料卡"; the user, 2026-11-16): one
// for people, agents and apps. A banner (its face, large and out of focus: no background of its
// own, kumo 2026-11-25), the face on
// the banner's lower edge, then what it is called, what it runs as and its state, its intro (a
// person's signature), its keys.
import { FaceGlow } from "../../glow";
import type { Color } from "../../api/types.gen";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { useEffect, useRef, type ReactNode } from "react";
import { ahead, useAhead } from "../../prefetch";
import { useCarried } from "../../store";
import { cn } from "../../ui";
import { cardQ } from "./gate";

/** The popover a card is in: no padding of its own (the banner goes edge to edge). */
export const CARD_POP = "w-[min(calc(320px*var(--s)),calc(100vw-16px))] overflow-hidden p-0";

/** A member's card as the daemon has it (GET members/{who}): asked again as any card changes
 *  (the carried "cards"). who: its ID (who.ts). */
export function useCard(who: string) {
  // Again as any card changes (its name, face): "cards", not only "avatars".
  const seq = useCarried<number>("cards");
  const qc = useQueryClient();
  const q = useQuery(cardQ(who));
  const first = useRef(true);
  useEffect(() => {
    if (first.current) return void (first.current = false);
    void qc.invalidateQueries({ queryKey: cardQ(who).queryKey });
  }, [seq, who, qc]);
  return q.data;
}

/** A key of the card. tone: its colour (a removal asked again, red). ahead: what the page it turns
 *  the card into draws, fetched as the card opens and as the key is pointed at (prefetch.ts). */
export type CardKey = { icon: ReactNode; label: string; run: () => void; disabled?: boolean; tone?: string; key?: string; ahead?: () => void; solid?: boolean };

/** channel: a channel's card, its face and ring the channels' shape (faceshape.ts). face: 56
 *  across, round; glow: its colours blurred over the banner (false: a face of none, as a
 *  command's, whose glow would be a grey haze: the band's colour alone, FaceGlow). title: the name
 *  as drawn, where it is more than its words (an agent's under its colour's stroke); color: its
 *  colour tag, the banner's colour (FaceGlow). sub: the line under the name (what an agent runs as, a person's
 *  app); state: the line after it (an agent's lamp and state). more: what else it shows, before
 *  its keys; after: under that (a script's runs, script.tsx); its keys always last, at the bottom (kumo, 2026-12-08). */
export function ProfileCard({ channel, face, glow = true, name, title, color, sub, state, note, keys, more, after }: { channel?: boolean; face: ReactNode; glow?: boolean; name: string; title?: ReactNode; color?: Color; sub?: ReactNode; state?: ReactNode; note?: string; keys: CardKey[]; more?: ReactNode; after?: ReactNode }) {
  const aheads = keys.flatMap((k) => (k.ahead ? [k.ahead] : []));
  useAhead(aheads.length ? () => aheads.forEach((f) => f()) : undefined, [aheads.length]);
  return (
    <div className={cn("flex flex-col", channel && "face-c")}>
      <div className="relative h-19 shrink-0 overflow-hidden border-b border-edge">
        <FaceGlow seed={name} color={color}>
          {glow ? face : null}
        </FaceGlow>
      </div>
      <div className="flex flex-col px-3.5 pb-3.5">
        {/* On the banner's lower edge, ringed in the card's ground. The words under it set in as far as the rows below (ROW's px-2; kumo, 2026-12-08). */}
        <span className="relative -mt-8 grid size-15.5 shrink-0 place-items-center rounded-face bg-paper shadow-[0_1px_3px_var(--edge)]">{face}</span>
        {title ? <span className="mt-2 flex px-2 text-md leading-6 font-semibold">{title}</span> : <span className="mt-2 px-2 text-md leading-6 font-semibold [overflow-wrap:anywhere]">{name}</span>}
        {(sub || state) && (
          <span className="flex min-w-0 flex-wrap items-center gap-x-2 px-2 text-xs leading-5 text-ink-3">
            {sub && <span className="min-w-0 truncate">{sub}</span>}
            {state && <span className="flex shrink-0 items-center gap-1.5">{state}</span>}
          </span>
        )}
        {/* What comes after the card is shown (a person's signature) slides open, pushing nothing at once. */}
        <div className="g-reveal" data-open={note ? "" : undefined}>
          <div className="min-h-0 overflow-hidden">
            <p className="m-0 px-2 pt-2 text-sm leading-5 whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">{note}</p>
          </div>
        </div>
        {more}
        {after}
        {keys.length > 0 && <Keys keys={keys} />}
      </div>
    </div>
  );
}

/** A card's keys: the width of the card's column, sharing it equally; at rest no ground and no
 *  line between (kumo, 2026-12-08), pointed at, a key lit (g-picked). One row, however many (kumo, 2026-12-05); more than
 *  three, their marks alone, named to a reader. */
function Keys({ keys }: { keys: CardKey[] }) {
  return (
    <div className="mt-3.5 flex gap-1">
      {keys.map((k) => (
        <button
          key={k.key ?? k.label}
          type="button"
          disabled={k.disabled}
          onClick={k.run}
          {...(k.ahead ? ahead(k.ahead) : {})}
          className={cn(
            "g-press group/key flex h-9 min-w-0 flex-1 items-center justify-center gap-1.5 rounded-lg px-2 text-sm outline-none transition-[background-color,box-shadow] duration-(--dur-2) disabled:opacity-50 pointer-coarse:h-11",
            k.solid ? "bg-ink text-paper hover:bg-ink/85" : cn(k.tone ?? "text-ink-2", "hover:g-picked hover:text-ink focus-visible:g-picked focus-visible:text-ink"),
          )}
        >
          <span className={cn("shrink-0", k.solid ? "text-paper" : (k.tone ?? "text-ink-3 group-hover/key:text-ink-2"))}>{k.icon}</span>
          <span className={cn("truncate", keys.length > 3 && "sr-only")}>{k.label}</span>
        </button>
      ))}
    </div>
  );
}
