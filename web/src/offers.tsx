// What this Iridium offers another over a Link (docs/link.md): the kinds of agent it has, each
// a row checked as pressed (kumo, 2026-12-05: a check, not a switch), none at first. No role is
// offered (kumo, 2026-12-06: a role is a card to start sessions from, nobody). The same rows where a Link
// is made (manage.tsx NewLink) and where another Iridium's asking is allowed, which links back
// (manage.tsx PairDetail, confirms.tsx PairCard), and with them the folder groups shared (the
// guest's picker, none at first; docs/link.md "共享"). The other Iridium's name there too (useLinkName).
import { useState } from "react";
import type { Agent, LinkScope, ServerLinkOffer } from "./api/types.gen";
import { useAgents } from "./data";
import { t } from "./i18n";
import { Unfold } from "./rows";
import { badName } from "./toast";
import { Check } from "lucide-react";
import { agentName, cn, Logo } from "./ui";
import { GroupPicker } from "./guest";

/** What the other Iridium of a Link is called here, typed as the Link is made or another
 *  Iridium's asking is allowed (docs/link.md "名字"): none typed, hint (what it is called then).
 *  input, its box; said, why the gate refused it, under it (refused: e was that, said so). */
export function useLinkName(hint: string, box: string) {
  const [name, setName] = useState("");
  const [why, setWhy] = useState("");
  const [bad, setBad] = useState(false);
  const input = (
    <input
      value={name}
      maxLength={12}
      onChange={(e) => (setName(e.target.value), setBad(false))}
      placeholder={hint}
      aria-label={t("term.name")}
      aria-invalid={bad || undefined}
      autoCapitalize="none"
      autoCorrect="off"
      spellCheck={false}
      className={box}
    />
  );
  const said = (
    <Unfold open={bad}>
      <p role="alert" className="m-0 text-xs text-err">
        {why}
      </p>
    </Unfold>
  );
  const refused = (e: unknown) => {
    const w = badName(e);
    if (w) (setWhy(w), setBad(true));
    return !!w;
  };
  return { name: name.trim(), input, said, refused };
}

/** Shared vertical Agent rows used for both editable outgoing Link offers and read-only
 *  incoming Link offers so top and bottom blocks use the exact same visual component. */
export function AgentOfferRows({
  agents,
  selected,
  onToggle,
}: {
  agents: readonly Agent[];
  selected?: readonly Agent[];
  onToggle?: (a: Agent) => void;
}) {
  if (!agents.length) {
    return <div className="flex h-9 items-center text-sm text-ink-3">{t("manage.none")}</div>;
  }
  return (
    <div className="flex flex-col text-sm">
      {agents.map((a) => {
        const lit = onToggle ? !!selected?.includes(a) : true;
        const body = (
          <>
            <span className={cn("grid w-5 shrink-0 place-items-center transition-[opacity,filter] duration-(--dur-2)", !lit && "opacity-35 grayscale")}>
              <Logo agent={a} size={15} />
            </span>
            <span className={cn("min-w-0 flex-1 truncate transition-colors duration-(--dur-2)", lit ? "text-ink" : "text-ink-3")}>{agentName(a)}</span>
            {onToggle && <span className="grid size-4 shrink-0 place-items-center text-ink">{lit && <Check size={15} />}</span>}
          </>
        );
        return onToggle ? (
          <button key={a} type="button" role="checkbox" aria-checked={lit} onClick={() => onToggle(a)} className="no-ring flex h-9 items-center gap-2 rounded-md text-left pointer-coarse:h-11">
            {body}
          </button>
        ) : (
          <div key={a} className="flex h-9 items-center gap-2 rounded-md pointer-coarse:h-11">
            {body}
          </div>
        );
      })}
    </div>
  );
}

/** The kinds of agent here that may be offered, those chosen as a Link's offers, and their rows;
 *  the folder groups chosen to share, and their picker (a field's line of its own). */
export function useOffers(scope?: LinkScope, save?: (offers:ServerLinkOffer[])=>void) {
  const [groups, setGroups] = useState<number[]>(scope?.groups ?? []);
  const kinds = (useAgents().data ?? []).filter((x) => !x.missing).map((x) => x.agent);
  const [draft, setOn] = useState<Agent[]>(() => scope?.offered?.flatMap(o => o.agent ? [o.agent] : []) ?? []);
  const active=scope?.offered??[];
  const on=save?active.flatMap(o=>o.agent?[o.agent]:[]):draft;
  const flip=(a:Agent)=>{
   if(save) save(on.includes(a)?active.filter(o=>o.agent!==a):[...active,{login:a,agent:a}]);
   else setOn(v=>v.includes(a)?v.filter(x=>x!==a):[...v,a]);
  };
  const chosen: ServerLinkOffer[] = kinds.filter((k) => on.includes(k)).map((a) => ({ login: a, agent: a }));
  const rows = <AgentOfferRows agents={kinds} selected={on} onToggle={flip} />;
  const picker = <GroupPicker picked={groups} set={setGroups} />;
  return { chosen, groups, rows, picker };
}
