// 唤醒's list (docs/channels.md "唤醒"; members.tsx WakePick): whose words wake an agent, one row
// each, no line between them and no page under them (kumo, 2026-12-08). First what always does
// (被 @ 时, ticked, not to be pressed); then 全体成员, the people, the other agents; then each Bot
// and each Link by its own name and face. A Bot of several logins in the channel unfolds them in
// place under its row, the rows under it gliding down; any other press moves its tick alone: no
// row comes, goes or moves, nothing changes size (the drawer's logins are drawn from the first,
// shut, so the menu is as wide as it will be).
import { Menu } from "@base-ui/react/menu";
import { AtSign, Check, ChevronDown } from "lucide-react";
import { useState, type CSSProperties, type ReactNode } from "react";
import { t } from "../../i18n";
import { nodeName, useNode } from "../../nodebadge";
import { cn, MENU_ITEM as ITEM } from "../../ui";
import type { RecvApp, RecvOption } from "./recv";

/** A row of it: its tick (room kept for it unticked), its face, its name; run: what a press does
 *  (none: not to be pressed, read as any ticked row, not greyed). */
function Row({ on, face, label, run, i, entry, inner, member }: { on: boolean; face: ReactNode; label: string; run?: () => void; i?: number; entry?: string; inner?: boolean; member?: boolean }) {
  const node = useNode(member && entry && entry !== "*" && !entry.endsWith("/*") ? entry : undefined);
  const shown = node ? (label.startsWith("@") ? `@${nodeName(label.slice(1), node)}` : nodeName(label, node)) : label;
  return (
    <Menu.Item
      closeOnClick={false}
      disabled={!run}
      onClick={run}
      data-wake={entry}
      data-on={on || undefined}
      style={i === undefined ? undefined : ({ "--i": i } as CSSProperties)}
      className={cn(ITEM, inner && "pl-8.5", !run && "data-disabled:opacity-100!")}
    >
      <span className="grid size-3.5 shrink-0 place-items-center text-ink">{on && <Check size={14} />}</span>
      {face}
      <span className="min-w-0 flex-1 truncate">{shown}</span>
    </Menu.Item>
  );
}

/** A Bot of several logins here: its row (ticked when any of them is) and, under it, its logins
 *  (its all first when it is in whole), unfolded by a press on it (motion.css g-reveal). */
function Fold({ app, from, flip, i }: { app: RecvApp; from: string[]; flip: (entry: string) => () => void; i: number }) {
  const [open, setOpen] = useState(false);
  const hit = (!!app.all && from.includes(app.all)) || app.logins.some((l) => from.includes(l.entry));
  return (
    <div style={{ "--i": i } as CSSProperties} className="flex flex-col" data-fold={app.id}>
      <Menu.Item closeOnClick={false} onClick={() => setOpen(!open)} aria-expanded={open} data-on={hit || undefined} className={ITEM}>
        <span className="grid size-3.5 shrink-0 place-items-center text-ink">{hit && <Check size={14} />}</span>
        {app.face}
        <span className="min-w-0 flex-1 truncate">{app.name}</span>
        <ChevronDown size={14} className={cn("shrink-0 text-ink-4 transition-transform duration-(--move) ease-(--ease-out)", open && "rotate-180")} />
      </Menu.Item>
      {/* Unfolded at the list's foot, what came is scrolled into sight once it is whole. */}
      <div
        className="g-reveal"
        data-open={open ? "" : undefined}
        inert={!open || undefined}
        aria-hidden={!open || undefined}
        onTransitionEnd={(e) => open && e.target === e.currentTarget && e.currentTarget.parentElement?.scrollIntoView({ block: "nearest", behavior: "smooth" })}
      >
        <div className="flex flex-col overflow-hidden">
          {app.all && <Row on={from.includes(app.all)} face={app.face} label={t("channel.everyone")} run={flip(app.all)} entry={app.all} inner />}
          {app.logins.map((l) => (
            <Row key={l.entry} on={from.includes(l.entry)} face={l.face} label={l.label} run={flip(l.entry)} entry={l.entry} inner />
          ))}
        </div>
      </div>
    </div>
  );
}

/** Optional top item shown above main/apps (defaults to the fixed 被 @ 时 row in WakePick). */
export type WakeTop = { entry: string; label: string; face: ReactNode; on: boolean; run?: () => void };

/** The list: main (全体成员, people, agents) and apps (Bots, Links) as useRecvGroups gives them;
 *  from: what is ticked; flip(entry): a press on its row; top: custom top row (false hides it). */
export function WakeList({ main, apps, from, flip, top }: { main: RecvOption[]; apps: RecvApp[]; from: string[]; flip: (entry: string) => () => void; top?: WakeTop | false }) {
  const head: WakeTop | null = top === false ? null : (top ?? { entry: "@", label: t("on.at"), face: <AtSign size={15} className="shrink-0 text-ink-2" />, on: true });
  const off = head ? 1 : 0;
  return (
    <div className="g-stagger flex flex-col">
      {head && <Row on={head.on} face={head.face} label={head.label} run={head.run} i={0} entry={head.entry} />}
      {main.map((o, j) => (
        <Row key={o.entry} on={from.includes(o.entry)} face={o.face} label={o.label} run={flip(o.entry)} i={j + off} entry={o.entry} member />
      ))}
      {apps.map((app, j) =>
        app.direct ? (
          <Row key={app.direct} on={from.includes(app.direct)} face={app.face} label={app.name} run={flip(app.direct)} i={main.length + off + j} entry={app.direct} />
        ) : (
          <Fold key={app.id} app={app} from={from} flip={flip} i={main.length + off + j} />
        ),
      )}
    </div>
  );
}
