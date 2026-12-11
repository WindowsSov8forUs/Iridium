// Colour tags (the user, 2026-11-06): at the foot of a session's or a folder's menu, a row of
// six dots (TagDots); one press tags it, a press on its own colour takes the tag off. A session's
// is a highlighter's stroke over its name (Marked), a folder's tints the folder. Kept by the
// daemon: a session's on its row (Session.color), a folder's on its mark in the carried "guilds".
// An agent's colour is its session's tag (kumo, 2026-12-08): the stroke over its name wherever a
// channel shows it, the dots at the foot of its face's menu, so that agents of one model are told
// apart.
import { Menu } from "@base-ui/react/menu";
import { Check } from "lucide-react";
import { useRef, type CSSProperties, type ReactNode } from "react";
import type { Color, Session } from "./api/types.gen";
import { colorsOf, NO_GUILDS, useGuilds, type FolderColors } from "./guilds";
import { t } from "./i18n";
import { patchSessions } from "./pending";
import { useListRow, useSession } from "./store";
import { errText, toast } from "./toast";
import { cn } from "./ui";
import { localSession, recordID } from "./who";

export const COLORS: Color[] = ["red", "orange", "yellow", "green", "blue", "purple"];

export const colorVar = (c: Color) => `var(--tag-${c})`;

/** Every folder's colour tag, by path. */
export const useFolderColors = (): FolderColors => colorsOf(useGuilds() ?? NO_GUILDS);

/** A colour tag and how to set it ("" takes it off). */
export type Tags = { value?: Color; set: (c: Color | "") => void };

/** A session's colour tag, set from its menu (pending.ts: drawn at once); a guest's of a channel it
 *  is in (an archived one's none); another Iridium's set there. An agent's is its session's. */
export function sessionTags(s: Session, full = true): Tags | undefined {
  if (!full && s.archived) return undefined;
  return { value: s.color, set: (c) => void patchSessions(s.id, { color: c as Color }).catch((e) => toast(t("err.action"), { error: true, description: errText(e) })) };
}

/** An agent's colour: its session's tag as the list has it (a change drawn at once), or from its
 *  live session state when the list has no row for it or the session runs on another node (a far:
 *  session, a guest's view, or another Iridium's agent). A person, nothing, none. */
export function useAgentColor(a: { session: string; member: string; node?: string; person?: boolean } | undefined): Color | undefined {
  const here = a && !a.person ? localSession(a) : undefined;
  const row = useListRow(here);
  const st = useSession(a && !a.person ? (here ?? (a.node && a.session ? recordID(a.session, a.node) : null)) : null);
  return (row && !st?.node ? row.color : st?.color) || undefined;
}

/** A menu's foot: a hairline, then the six colour dots in a row. One press tags it and shuts the
 *  menu; the dot of its own colour is ringed and checked, and a press on it takes the tag off. i:
 *  its place among the menu's items (g-stagger). */
export function TagDots({ tags, i }: { tags: Tags; i: number }) {
  return (
    <div role="group" aria-label={t("color.tags")} style={{ "--i": i } as CSSProperties} className={cn("flex items-center justify-between gap-0.5 px-1", i > 0 ? "mt-1.5 border-t border-edge pt-1.5" : "py-0.5")}>
      {COLORS.map((c) => {
        const on = tags.value === c;
        const name = t(`color.${c}`);
        return (
          <Menu.Item
            key={c}
            onClick={() => tags.set(on ? "" : c)}
            aria-label={on ? t("color.off", { color: name }) : t("color.tagged", { color: name })}
            className="group/tag grid size-7 cursor-default place-items-center rounded-full outline-none select-none data-highlighted:g-picked-in pointer-coarse:size-9"
          >
            <span
              className={cn(
                "grid size-3.5 place-items-center rounded-full transition-[scale,box-shadow] duration-(--dur-2) ease-(--ease-spring) group-active/tag:scale-90 motion-safe:group-data-highlighted/tag:scale-115 pointer-coarse:size-4.5",
                on && "shadow-[0_0_0_1.5px_var(--paper),0_0_0_3px_currentColor]",
              )}
              style={{ background: colorVar(c), color: colorVar(c) }}
            >
              {on && <Check size={10} strokeWidth={3.5} className="g-pop text-on-ink" />}
            </span>
          </Menu.Item>
        );
      })}
    </div>
  );
}

/** A session's name (an agent's), its colour tag a highlighter's stroke over it, the whole height
 *  of the letters, light (the user, 2026-11-06): drawn left to right as it is given, wiped back off
 *  in its colour as it is taken off (styles.css .tag-mark). Its room is the name's: it moves
 *  nothing. A flex item: truncated, or wrapping anywhere (wrap: an @name among words);
 *  className, the name's own. */
export function Marked({ color, className, wrap, children }: { color?: Color; className?: string; wrap?: boolean; children: ReactNode }) {
  const last = useRef(color);
  if (color) last.current = color;
  const shown = color ?? last.current;
  return (
    <span data-on={color ? "" : undefined} className={cn("tag-mark -mx-1 min-w-0 px-1", wrap ? "[overflow-wrap:anywhere]" : "truncate", className)} style={shown ? ({ "--mark": `color-mix(in oklch,${colorVar(shown)} 32%,#0000)` } as CSSProperties) : undefined}>
      {children}
    </span>
  );
}
