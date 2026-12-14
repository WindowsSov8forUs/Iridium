// The members an @ may name in a channel (agents, people, apps: peers, the user, 2026-11-13), over the composer as what an @ names is
// elsewhere (composer.tsx AtList): a row each, its face (an agent's own, as beside its words; a person's avatar), its
// name (prefixed with "<node>/" when non-local), what it runs as (a person's app) faint at the end, its lamp. ↑↓ and Enter or Tab on a keyboard, a tap on a phone.
import { Bot, Users } from "lucide-react";
import type { CSSProperties } from "react";
import { t } from "../../i18n";
import { useNodeName } from "../../nodebadge";
import { cn, Lamp, OwnPopup } from "../../ui";
import { Face, MemberPic } from "./face";
import type { AgentRow } from "./lib";
import { localSession } from "../../who";

function NickRow({ r, i, active, pick, point }: { r: AgentRow; i: number; active: boolean; pick: (r: AgentRow) => void; point: (i: number) => void }) {
  const special = r.member === "*" || r.member === "agent:*";
  const label = useNodeName(special ? undefined : r, r.nick);
  return (
    <button
      type="button"
      role="option"
      aria-selected={active}
      ref={(el) => void (active && el?.scrollIntoView({ block: "nearest" }))}
      onPointerDown={(e) => e.preventDefault()}
      onPointerMove={() => active || point(i)}
      onClick={() => pick(r)}
      style={{ "--i": i } as CSSProperties}
      className={cn("flex h-8 w-full shrink-0 cursor-default items-center gap-2.5 rounded-md px-2.5 text-left text-base outline-none select-none pointer-coarse:h-9", active && "g-picked-in")}
    >
      {/* The names that call more than one: a mark of their own, no logo (the user, 2026-11-13). */}
      {r.member === "*" ? <Users size={14} className="shrink-0 text-ink-2" /> : r.member === "agent:*" ? <Bot size={14} className="shrink-0 text-ink-2" /> : localSession(r) === undefined ? <MemberPic member={r.member} name={r.nick} avatar={r.avatar} agent={r.agent || undefined} node={r.node} size={14} /> : <Face id={r.session} agent={r.agent} size={14} />}
      <span className="shrink-0">{label}</span>
      <span className="min-w-0 flex-1 truncate text-right text-xs text-ink-3">{r.name}</span>
      <Lamp status={r.status} />
    </button>
  );
}

export function NickList({ open, rows, at, pick, point }: { open: boolean; rows: AgentRow[]; at: number; pick: (r: AgentRow) => void; point: (i: number) => void }) {
  return (
    <OwnPopup open={open} role="listbox" aria-label={t("channel.members")} className="absolute bottom-full left-2 z-10 mb-2 max-h-[min(calc(360px*var(--s)),50dvh)] w-80 max-w-[calc(100%-16px)] no-bar overflow-y-auto overscroll-contain rounded-lg p-1.5 text-ink">
      <div className="g-stagger flex flex-col">
        {rows.map((r, i) => (
          <NickRow key={r.session || r.member} r={r} i={i} active={i === at} pick={pick} point={point} />
        ))}
      </div>
    </OwnPopup>
  );
}
