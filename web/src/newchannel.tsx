// Picking a group to create a new channel directly (kumo, 2026-12-17, #172): the shared list to
// pick from (pickpop.tsx), out of the desktop sidebar's "+" and the mobile bottom dock's.
import { memo, useCallback, useMemo, type ComponentProps } from "react";
import type { App, Me, NodeRows } from "./api/types.gen";
import { useFolderColors } from "./colors";
import { createChannelInGroup } from "./create";
import { canUseAll, canUseHost, useApps, useMachines, useMe } from "./data";
import { hiddenKey, useHiddenGroups } from "./favorites";
import { jeb } from "./fun";
import { FolderMark } from "./groupcard";
import { t, useLang } from "./i18n";
import { isRootFolder, MachineFace, useAway, type Machine } from "./machines";
import { nodeIn } from "./node";
import { NodeChip, NodeGroupState } from "./nodebadge";
import { PickList, PickPop, PickRow } from "./pickpop";
import { placeFromKey } from "./places";
import { openChat } from "./route";
import { useCarried } from "./store";
import { folderSessions, machineOf, parentKey, type Tree, type WsNode } from "./tree";
import { cn, Tip } from "./ui";

export type PickableGroups = {
  top: WsNode[];
  subsOf: Map<string, WsNode[]>;
  /** Flat ordered list (top-level groups with any subgroups placed right after their parent). */
  all: WsNode[];
  count: number;
};

/** Groups in which the current user can create a new channel, preserving sidebar order while
 *  skipping 未归类, hidden groups, and unpaired machines. */
export function pickableGroups(
  tree: Tree | undefined,
  apps: readonly App[] | undefined,
  me: Me | undefined,
  hiddenKeys: readonly string[],
  machines: readonly Machine[],
): PickableGroups {
  if (!tree) return { top: [], subsOf: new Map(), all: [], count: 0 };
  const full = canUseHost(me);
  const makes = (w: WsNode) => {
    if (!w.node) return full || (w.id > 0 && !w.machine);
    if (w.id <= 0) return false;
    const grant = apps?.find((a) => a.id === w.node)?.linkGrant;
    if (grant === undefined) return full;
    return canUseAll(grant) || !!grant.guilds?.includes(w.id);
  };
  const gone = (path: string) => !!machineOf(path) && !machines.some((m) => m.id === machineOf(path));
  const isHidden = (w: WsNode) => w.id !== 0 && hiddenKeys.includes(hiddenKey(w.id, w.node));
  const eligible = tree.top.filter((w) => w.id !== 0 && !isHidden(w) && makes(w) && !gone(w.root));
  const keys = new Set(eligible.map((w) => w.key));
  const subsOf = new Map<string, WsNode[]>();
  const top: WsNode[] = [];
  for (const w of eligible) {
    const pk = parentKey(w);
    if (pk && keys.has(pk)) subsOf.set(pk, [...(subsOf.get(pk) ?? []), w]);
    else top.push(w);
  }
  const all = top.flatMap((w) => [w, ...(subsOf.get(w.key) ?? [])]);
  return { top, subsOf, all, count: eligible.length };
}

/** Reactive wrapper around pickableGroups for PlusKey and App. */
export function usePickableGroups(tree: Tree | undefined): PickableGroups {
  const apps = useApps().data?.apps;
  const me = useMe().data;
  const hiddenKeys = useHiddenGroups();
  const machines = useMachines();
  return useMemo(() => pickableGroups(tree, apps, me, hiddenKeys, machines), [tree, apps, me, hiddenKeys, machines]);
}

type RowProps = {
  w: WsNode;
  machine?: Machine;
  allMachines: Machine[];
  apps: readonly App[] | undefined;
  folderColor?: string;
  onPick: (w: WsNode) => void;
};

const GroupPickRow = memo(function GroupPickRow({ w, machine, allMachines, apps, folderColor, onPick }: RowProps) {
  const away = useAway(w.machine, !!w.offline && !w.node);
  const nodeRows = useCarried<NodeRows>("noderows");
  const known = w.node ? nodeIn(w.node, apps, nodeRows) : undefined;
  const node = known && w.offline ? { ...known, online: false } : known;
  const syncing = useMemo(() => {
    if (!known?.online) return false;
    if (w.offline) return true;
    return w.rows.some((r) => (r.kind === "session" ? !!r.s.offline : folderSessions(r.f).some((s) => !!s.offline)));
  }, [known?.online, w.offline, w.rows]);
  const off = (!!node && !node.online) || away;
  const folderGone = !!w.root && !!w.gone;
  const atRoot = useMemo(() => {
    if (w.node) return false;
    const { machine: placeMachine, path } = placeFromKey(w.root);
    return !!path && isRootFolder(path, allMachines.find((m) => m.id === (placeMachine ?? "")));
  }, [w.node, w.root, allMachines]);
  const disabled = off || folderGone || atRoot;
  const color = w.color || folderColor;

  return (
    <PickRow disabled={disabled} onPick={() => onPick(w)}>
      <span className="grid size-4.5 shrink-0 place-items-center">
        <FolderMark avatar={w.avatar} name={w.name} open={false} remote={!!w.machine} m={machine} color={color} off={away} className="text-ink-2" />
      </span>
      {/* Another Iridium's: its chip right after the name, as a member's (kumo, 2026-12-22), no
          badge on the mark. Not greyed of its own: the whole row is while it is away. */}
      <span className="flex min-w-0 flex-1 items-center gap-1.5">
        <span className={cn("min-w-0 truncate", jeb(w.name))}>{w.name}</span>
        <NodeChip node={known && { ...known, online: true }} compact />
      </span>
      <NodeGroupState node={known} off={away} syncing={syncing} />
      {folderGone && <span className="shrink-0 text-xs font-normal text-ink-4">{t("row.gone")}</span>}
      {machine && (
        <Tip label={machine.name} side="bottom">
          <span className="inline-flex shrink-0">
            <MachineFace m={machine} size={14} className={cn("transition-[opacity,filter] duration-(--dur-2)", away && "opacity-50 grayscale")} />
          </span>
        </Tip>
      )}
    </PickRow>
  );
});

type NewChannel = { groups: PickableGroups; done: () => void; opened?: (id: string) => void };

/** 新建频道's popover, out of anchor. */
export function NewChannelPop({ groups, done, opened, ...at }: NewChannel & Omit<ComponentProps<typeof PickPop>, "children">) {
  return (
    <PickPop {...at}>
      <NewChannelPick groups={groups} done={done} {...(opened ? { opened } : {})} />
    </PickPop>
  );
}

/** What it holds: the groups, one pressed making its channel. */
export function NewChannelPick({ groups, done, opened = (id) => openChat(id) }: NewChannel) {
  useLang();
  const apps = useApps().data?.apps;
  const machines = useMachines();
  const allMachines = useMachines(true);
  const folderColors = useFolderColors();
  const machineMap = useMemo(() => new Map(machines.map((m) => [m.id, m])), [machines]);
  const items = useMemo(() => groups.all.map((w) => ({ key: w.key, find: `${w.name}\0${w.node ? (nodeIn(w.node, apps)?.name ?? "") : ""}`, it: w })), [groups.all, apps]);
  const pick = useCallback(
    (w: WsNode) => {
      done();
      void createChannelInGroup({ id: w.id, path: w.root, node: w.node }, allMachines, opened);
    },
    [done, allMachines, opened],
  );
  return (
    <PickList title={t("channel.new")} label={t("channel.new")} search={t("group.search")} clearLabel={t("nav.close")} emptyLabel={t("managed.noMatch")} items={items}>
      {(w) => <GroupPickRow key={w.key} w={w} machine={w.machine ? machineMap.get(w.machine) : undefined} allMachines={allMachines} apps={apps} folderColor={w.root ? folderColors[w.root] : undefined} onPick={pick} />}
    </PickList>
  );
}
