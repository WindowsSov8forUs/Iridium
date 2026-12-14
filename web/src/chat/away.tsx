// Where work was done when that is not the channel's folder (the user, 2026-11-18): said at the
// head of an agent's work line (work.tsx): a computer's face, its name and its link's lamp; a
// folder here its mark and its name.
import { Folder } from "lucide-react";
import { useApps, useMachines } from "../data";
import { t } from "../i18n";
import { LINK_COLOR, MachineFace, shownPath, useLink, type Machine } from "../machines";
import { nodeIn, type NodeInfo } from "../node";
import { useListRow } from "../store";
import { cn, PeerFace, tilde } from "../ui";
import { awayOf, folderName, type AwayPlace } from "./awayof";
import { usePx } from "./size";

/** Where session works when that is not channel's folder: both as the list has them. */
export function useAway(channel: string, session: string | null): AwayPlace | undefined {
  // Its two rows alone: a message's line is not drawn again as any other session changes. No
  // session (its record not here: work.tsx WorkLine): nowhere told.
  const own = !session || channel === session;
  const home = useListRow(own ? undefined : channel);
  const at = useListRow(own ? undefined : session);
  if (own) return undefined;
  // Known only while both rows are listed. As last known meanwhile (the list not come yet, a row
  // gone from it while its computer's link is down): what was in the box stays in it, not out of
  // it and in again each time the link comes and goes (kumo, 2026-11-19).
  const key = `${channel} ${session}`;
  if (home && at && ((home.cwd && at.cwd) || (home.node ?? "") !== (at.node ?? "") || (home.computer ?? "") !== (at.computer ?? ""))) {
    lastAway.set(key, awayOf(home, at));
  }
  return lastAway.get(key);
}
const lastAway = new Map<string, AwayPlace | undefined>();

/** The computers as last listed, by id: one not listed for a moment keeps its name and face. */
const lastMachine = new Map<string, Machine>();
/** Linked nodes as last listed, by app id: keeps face and name across brief reconnects. */
const lastNode = new Map<string, NodeInfo>();

/** A computer's link: its lamp, and 已断开 once it has stayed away. */
function Link({ m }: { m: Machine }) {
  const link = useLink(m);
  return (
    <>
      <span role="img" aria-label={link === "away" ? t("status.offline") : undefined} className="size-1.5 shrink-0 rounded-full" style={{ background: LINK_COLOR[link] }} />
      {link === "away" && <span className="shrink-0 whitespace-nowrap text-err">{t("status.offline")}</span>}
    </>
  );
}

/** The line that says where: the mark, the name (never wrapped: cut short), the path after it,
 *  a gap between them and no dot (docs/前端设计规范.md: 不用“·”分隔). short: the mark and the
 *  name alone (a prefix of a line that says more). */
export function Where({ place, short }: { place?: AwayPlace; short?: boolean }) {
  const px = usePx("chat");
  const ms = useMachines();
  const apps = useApps().data?.apps;
  if (!place) return null;
  if (place.node) {
    const listed = apps?.some((a) => a.id === place.node);
    const info = listed ? nodeIn(place.node, apps) : (lastNode.get(place.node) ?? nodeIn(place.node, apps));
    if (listed) lastNode.set(place.node, info);
    const label = place.machine ? `${info.name}/${place.machine}` : info.name;
    const title = place.path ? `${label}:${place.path}` : label;
    return (
      <span data-away-node={place.node} className={cn("mr-1 flex items-center gap-1.5", short ? "shrink-0" : "min-w-0 shrink")} title={title}>
        <span className={cn("inline-grid shrink-0", !info.online && "opacity-50 grayscale")}>
          <PeerFace src={info.face} size={px(16)} id={info.id} name={info.name} />
        </span>
        <span className={cn("shrink-0 truncate font-medium text-ink-2", short ? "max-w-40" : "max-w-[55%]")}>{label}</span>
        <span role="img" aria-label={!info.online ? t("status.offline") : undefined} className="size-1.5 shrink-0 rounded-full" style={{ background: info.online ? LINK_COLOR.on : LINK_COLOR.away }} />
        {!info.online && <span className="shrink-0 whitespace-nowrap text-err">{t("status.offline")}</span>}
        {!short && place.path && <span className="min-w-0 truncate">{tilde(place.path)}</span>}
      </span>
    );
  }
  for (const x of ms) lastMachine.set(x.id, x);
  const m = place.machine ? (ms.find((x) => x.id === place.machine) ?? lastMachine.get(place.machine)) : undefined;
  const path = m ? shownPath(`${m.id}:${place.path.replaceAll("\\", "/")}`, ms).label : tilde(place.path);
  const name = m?.name ?? place.machine ?? folderName(place.path);
  return (
    // Short (a work line's head): kept whole, its name capped; the step after it gives way, not
    // run over by it (StarFreedomX, 2026-11-27: the name under the step's icon).
    <span className={cn("mr-1 flex items-center gap-1.5", short ? "shrink-0" : "min-w-0 shrink")} title={`${place.machine ? `${name}:` : ""}${place.path}`}>
      {m ? <MachineFace m={m} size={px(16)} className={cn(!m.online && "opacity-50 grayscale")} /> : <Folder size={14} className="shrink-0" aria-hidden />}
      <span className={cn("shrink-0 truncate font-medium text-ink-2", short ? "max-w-40" : "max-w-[55%]")}>{name}</span>
      {m && <Link m={m} />}
      {!short && <span className="min-w-0 truncate">{m && place.machine && m.sep === "\\" ? path.replaceAll("/", "\\") : path}</span>}
    </span>
  );
}

// Two thirds of the column on a computer, and light (kumo, 2026-11-24: not the whole width, less grey).
