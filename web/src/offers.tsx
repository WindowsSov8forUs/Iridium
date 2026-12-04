// What this Iridium offers another over a Link (docs/link.md): the kinds of agent it has, each
// with its switch. No role is offered (kumo, 2026-12-05: a role is no agent, and is not listed
// with them). The same rows where a Link is made (manage.tsx NewApp) and where another Iridium's
// asking is allowed, which links back (confirms.tsx PairCard).
import { useState } from "react";
import type { Agent, ServerLinkOffer } from "./api/types.gen";
import { useAgents } from "./data";
import { agentName, cn, Logo, Switch } from "./ui";

/** The kinds of agent here that may be offered, those chosen as a Link's offers, and the rows. */
export function useOffers() {
  const kinds = (useAgents().data ?? []).filter((x) => !x.missing).map((x) => x.agent);
  const [on, setOn] = useState<Agent[]>([]);
  const flip = (a: Agent) => setOn((v) => (v.includes(a) ? v.filter((x) => x !== a) : [...v, a]));
  const chosen: ServerLinkOffer[] = kinds.filter((a) => on.includes(a)).map((a) => ({ login: a, agent: a }));
  const rows = (
    <div className="flex flex-col text-sm">
      {kinds.map((a) => {
        const lit = on.includes(a);
        return (
          <span key={a} className="flex h-9 items-center gap-2 pointer-coarse:h-11">
            <span className={cn("grid w-5 shrink-0 place-items-center transition-[opacity,filter] duration-(--dur-2)", !lit && "opacity-35 grayscale")}>
              <Logo agent={a} size={15} />
            </span>
            <span className={cn("min-w-0 flex-1 truncate transition-colors duration-(--dur-2)", lit ? "text-ink" : "text-ink-3")}>{agentName(a)}</span>
            <Switch label={agentName(a)} on={lit} onChange={() => flip(a)} />
          </span>
        );
      })}
    </div>
  );
  return { chosen, rows };
}
