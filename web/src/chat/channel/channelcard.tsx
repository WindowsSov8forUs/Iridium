// Unified channel profile card (docs/前端设计规范.md "点头像弹卡，不换页", "一样东西一个实现"):
// shared by both the chat header FaceKey and sidebar ChannelFaceKey. Combines inline editing
// (avatar, name, local working directory), live channel status, agents, and the channel's group
// status (clicking the group slides in-place to GroupCard with a back key).
import { useQueryClient } from "@tanstack/react-query";
import { ChevronRight, Moon } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "../../api/client";
import { useQuery } from "../../api/query";
import type { Agent, Color, Profile, ProfilePatch, Session } from "../../api/types.gen";
import { BUSY } from "../../agentslist";
import { Marked, useFolderColors } from "../../colors";
import { canUseAll, canUseHost, manages, ownsComputer, useApps, useMachines, useMe } from "../../data";
import { WorkingDirectory } from "../../directory";
import { asDataURL } from "../../facepick";
import { jeb } from "../../fun";
import { FolderMark, GroupCardView, type CardGroup } from "../../groupcard";
import { useGuilds } from "../../guilds";
import { t, useLang } from "../../i18n";
import { LINK_COLOR, MachineFace, shownPath, useAway } from "../../machines";
import { farNode, isFar, nodeIn } from "../../node";
import { NodeGroupMark, NodeGroupState } from "../../nodebadge";
import { useNodeRow, useNodeRows } from "../../noderows";
import { Crop } from "../../profile";
import { rowIn, useList } from "../../store";
import { errText, toast } from "../../toast";
import { folderSessions, machineOf, type WsNode } from "../../tree";
import { agentName, ago, Avatar, cn, Lamp, lampOf, tilde, titleOf, untitled, useMinute } from "../../ui";
import { badge, useAt, useQuiet, useUnread } from "../../unread";
import { isAgent, who } from "../../who";
import { Face, FaceStack, type StackMember } from "./face";
import { agentOfRecord } from "../../who";
import { mayAct, profileQ, useMembers } from "./gate";
import { channelLamp, memberLamps, useRowLamp } from "./lib";
import { InlineName, ProfileCard, type CardKey } from "./profilecard";

type ResolvedGroup = {
  id: number;
  name: string;
  root: string;
  avatar?: string;
  color?: Color;
  machine?: string;
  node?: string;
  offline?: boolean;
  gone?: boolean;
  scratch?: boolean;
  sessions: Session[];
};

/** Resolve the channel's group either from a sidebar WsNode or from carried guilds + session lists
 *  so the chat header and sidebar render the exact same group status with zero extra queries. */
function useChannelGroup(row: Session | undefined, group?: WsNode): ResolvedGroup | undefined {
  const guilds = useGuilds()?.guilds;
  const far = useNodeRows();
  const list = useList();
  return useMemo(() => {
    if (group) {
      return {
        id: group.id,
        name: group.name,
        root: group.root,
        avatar: group.avatar,
        color: group.color,
        machine: group.machine,
        node: group.node,
        offline: group.offline,
        gone: group.gone,
        scratch: group.scratch,
        sessions: group.rows.flatMap((r) => (r.kind === "session" ? [r.s] : folderSessions(r.f))),
      };
    }
    if (!row) return undefined;
    const wid = row.workspace ?? 0;
    if (wid === 0) return undefined;
    if (row.node) {
      const g = far.guilds.find((x) => x.node === row.node && x.id === wid);
      if (!g) return undefined;
      return {
        id: g.id,
        name: g.name,
        root: "",
        avatar: g.avatar,
        color: g.color,
        node: row.node,
        offline: g.offline,
        sessions: far.channels.filter((s) => s.node === row.node && s.workspace === g.id),
      };
    }
    const g = guilds?.find((x) => x.id === wid);
    if (!g) return undefined;
    const root = g.path ?? "";
    const machine = machineOf(root) || undefined;
    return {
      id: g.id,
      name: g.name,
      root,
      avatar: g.avatar,
      color: g.color,
      machine,
      offline: g.offline,
      gone: g.gone,
      scratch: g.scratch,
      sessions: (list ?? []).filter((s) => !s.archived && !s.node && s.workspace === g.id),
    };
  }, [group, row, guilds, far.guilds, far.channels, list]);
}

/** The unified card of channel id, inside the popover at its face (chat header or sidebar). */
export function ChannelCard({
  id,
  agent,
  session,
  groupOf,
  asked,
  kidsAt,
  selected = true,
  onOpen,
  done,
}: {
  id: string;
  agent: Agent;
  /** Sidebar row fallback so first-frame draw has the session immediately even when archived. */
  session?: Session;
  /** Its group as the sidebar has it now; otherwise resolved from carried guilds/lists. */
  groupOf?: (s: Session) => WsNode | undefined;
  asked: boolean;
  kidsAt: boolean;
  selected?: boolean;
  onOpen?: () => void;
  done?: () => void;
}) {
  useLang();
  const farRow = useNodeRow(id);
  const row = rowIn(useList(), id) ?? farRow ?? session;
  const isChannel = row ? !!row.channel : true;
  const members = useMembers(id, "", isChannel);
  // Inline edits (name, face, local cwd): one of its people's, a guest of it too (docs/access.md "成员").
  // A node's channel: its row as the node shares it; its card and edits asked of the node,
  // done there (docs/link.md "对方 agent 的操作").
  const may = isChannel && mayAct(members);
  const pq = profileQ(id);
  const q = useQuery({ ...pq, staleTime: 5_000, enabled: isChannel });
  const qc = useQueryClient();
  const p = q.data;
  const now = useMinute();
  const apps = useApps().data?.apps;
  const nodeRows = useNodeRows();
  const me = useMe().data;
  const machines = useMachines();
  const allMachines = useMachines(true);
  const folderColors = useFolderColors();
  const unread = useUnread(id);
  const quiet = useQuiet(id);
  const at = useAt(id);
  const resolvedGroup = useChannelGroup(row, row && groupOf?.(row));

  const [picture, setPicture] = useState<string>();
  const [savingAvatar, setSavingAvatar] = useState(false);
  const [viewGroup, setViewGroup] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  useEffect(
    () => () => {
      if (picture) URL.revokeObjectURL(picture);
    },
    [picture],
  );
  const save = async (patch: ProfilePatch) => {
    const next = await api.patchChannel(id, patch);
    qc.setQueryData(pq.queryKey, (was: Profile | undefined) => ({ ...was, ...next }));
    void qc.invalidateQueries({ queryKey: ["members", id] });
    void qc.invalidateQueries({ queryKey: ["card"] });
  };
  const saveAvatar = async (v: string) => {
    if (savingAvatar) return;
    setSavingAvatar(true);
    try {
      await save({ avatar: v });
      setPicture(undefined);
    } catch (e) {
      toast(t("me.avatar"), { error: true, description: errText(e) });
    } finally {
      setSavingAvatar(false);
    }
  };

  // With no face of its own: its agents' (several stacked; one, its face). On a far channel,
  // members have no local session and carry remote avatar URLs (falling back to row.agents on first draw).
  const far = isFar(id);
  const fromMembers: StackMember[] = (members?.members ?? [])
    .filter((m) => (m.session || isAgent(m.member)) && m.agent)
    .map((m) => ({ id: m.session || who(m.member).session || m.member, agent: m.agent!, ...(far || m.avatar ? { src: m.avatar ?? "" } : {}) }));
  const faceGroup: StackMember[] = fromMembers.length
    ? fromMembers
    : (row?.agents ?? []).filter((a) => a.agent).map((a) => ({ id: a.session, agent: a.agent!, ...(far || a.avatar ? { src: a.avatar ?? "" } : {}) }));
  const several = faceGroup.length > 1;
  const sole = isChannel && faceGroup.length === 1 ? faceGroup[0] : undefined;
  const displayName = p?.name || (row ? titleOf(row) : "");
  const hasAvatar = Boolean(p?.avatar);

  // Live channel status (same calculation as sidebar SessionRow and chat top bar).
  const { status, told } = useRowLamp(row, { live: true, asked, kidsAt });
  const channelAway = useAway(row ? machineOf(row.cwd) || undefined : undefined, !!row?.offline && !row?.node);
  const channelNodeId = far ? (row?.node ?? farNode(id)) : undefined;
  const channelUpdating = !!(channelNodeId && nodeIn(channelNodeId, apps, nodeRows).updating);
  const statusLabel = row ? (channelUpdating ? t("top.updating") : channelAway ? t("status.offline") : told) : "";
  const whenAt = row ? (row.updatedAt ?? row.createdAt ?? 0) : 0;

  // Group status and CardGroup target for in-place g-slide to GroupCard.
  const groupMachine = resolvedGroup?.machine ? machines.find((m) => m.id === resolvedGroup.machine) : undefined;
  const hostMachine = allMachines.find((m) => m.id === "");
  const groupAway = useAway(resolvedGroup?.machine, !!resolvedGroup?.offline && !resolvedGroup?.node);
  const knownNode = resolvedGroup?.node ? nodeIn(resolvedGroup.node, apps, nodeRows) : undefined;
  const groupNode = knownNode && resolvedGroup?.offline ? { ...knownNode, online: false } : knownNode;
  const groupWorking = resolvedGroup
    ? resolvedGroup.sessions.filter((x) => BUSY.has(channelLamp(lampOf(x), memberLamps(x.id, x.agents ?? [])))).length
    : 0;
  const groupSyncing = !!knownNode?.online && (!!resolvedGroup?.offline || !!resolvedGroup?.sessions.some((x) => !!x.offline));
  const groupOff = (!!groupNode && !groupNode.online) || groupAway;
  const groupGone = !!resolvedGroup?.root && !!resolvedGroup?.gone;
  const groupColor = resolvedGroup?.color || (resolvedGroup?.root ? folderColors[resolvedGroup.root] : undefined);

  const full = canUseHost(me);
  const cardGroup: CardGroup | undefined = useMemo(() => {
    if (!resolvedGroup || resolvedGroup.id <= 0) return undefined;
    const makes = (() => {
      if (!resolvedGroup.node) return full || (resolvedGroup.id > 0 && !resolvedGroup.machine);
      const grant = apps?.find((a) => a.id === resolvedGroup.node)?.linkGrant;
      if (grant === undefined) return full;
      return canUseAll(grant) || !!grant.guilds?.includes(resolvedGroup.id);
    })();
    return {
      id: resolvedGroup.id,
      name: resolvedGroup.name,
      root: resolvedGroup.root,
      avatar: resolvedGroup.avatar,
      editable: (manages(me) || ownsComputer(me, groupMachine)) && !resolvedGroup.node && !resolvedGroup.scratch,
      m: groupMachine,
      host: hostMachine,
      node: groupNode,
      sessions: resolvedGroup.sessions,
      gone: groupGone,
      color: groupColor,
      makes,
      browses: full,
    };
  }, [resolvedGroup, full, me, apps, groupMachine, hostMachine, groupNode, groupGone, groupColor]);

  if (viewGroup && cardGroup) {
    return <GroupCardView g={cardGroup} done={() => done?.()} back={() => setViewGroup(false)} />;
  }

  if (may && picture) {
    return (
      <div className="g-slide face-c p-3.5">
        <Crop
          src={picture}
          onCancel={() => setPicture(undefined)}
          onDone={(blob) => void asDataURL(blob).then(saveAvatar, (e) => toast(t("me.avatar"), { error: true, description: errText(e) }))}
        />
      </div>
    );
  }

  const placeText = row?.cwd ? (row.computer ? shownPath(`${row.computer}:${row.cwd}`, machines).label : tilde(row.cwd)) : "";
  const nodeName = far && groupNode?.name ? groupNode.name : undefined;
  const agentList = row?.agents ?? [];

  const keys: CardKey[] =
    onOpen && !selected
      ? [{ key: "open", icon: <ChevronRight size={15} />, label: t("menu.openHere"), solid: true, run: () => (done?.(), onOpen()) }]
      : [];

  const nameDisplay = (
    <Marked color={row?.color} className="mx-0">
      {row && untitled(row) ? <span className="text-ink-3">{displayName}</span> : <span className={jeb(displayName)}>{displayName}</span>}
    </Marked>
  );

  const groupMark = resolvedGroup ? (
    <FolderMark
      server={!!resolvedGroup.node}
      avatar={resolvedGroup.node ? undefined : resolvedGroup.avatar}
      name={resolvedGroup.name}
      open={false}
      remote={!!resolvedGroup.machine}
      m={groupMachine}
      color={groupColor}
      off={groupAway}
      className="text-ink-2"
    />
  ) : null;
  const groupAvatar =
    resolvedGroup?.node && resolvedGroup.avatar ? (
      <Avatar src={resolvedGroup.avatar} name={resolvedGroup.name} size={18} className="face-c" />
    ) : undefined;

  return (
    <>
      {may && (
        <input
          hidden
          ref={file}
          type="file"
          accept="image/png,image/jpeg,image/webp"
          onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (f) setPicture(URL.createObjectURL(f));
          }}
        />
      )}
      <ProfileCard
        who={isChannel ? undefined : agentOfRecord(id)}
        channel
        color={row?.color}
        face={
          <span className={cn("grid size-14 place-items-center rounded-face", !several && "g-disc")}>
            <Face
              id={id}
              agent={sole?.agent ?? agent}
              size={56}
              logo={30}
              channel={isChannel}
              none={
                several ? (
                  <FaceStack members={faceGroup} size={56} />
                ) : sole ? (
                  <Face id={sole.id} agent={sole.agent} src={sole.src} size={56} logo={30} />
                ) : undefined
              }
            />
          </span>
        }
        faceEdit={
          may
            ? {
                label: t("profile.avatarChange"),
                onClick: () => file.current?.click(),
                extra: hasAvatar ? (
                  <button
                    type="button"
                    disabled={savingAvatar}
                    onClick={() => void saveAvatar("")}
                    className="g-press mb-0.5 cursor-pointer rounded-md px-1.5 py-0.5 text-xs text-ink-3 hover:g-picked hover:text-ink disabled:opacity-50"
                  >
                    {t("group.removeFace")}
                  </button>
                ) : undefined,
              }
            : undefined
        }
        name={displayName}
        title={
          may ? (
            <InlineName
              value={displayName}
              display={nameDisplay}
              label={t("profile.name")}
              max={80}
              save={(next) => save({ name: next })}
              explain={errText}
            />
          ) : (
            nameDisplay
          )
        }
        sub={nodeName}
        state={
          row ? (
            <>
              <span className="inline-flex items-center gap-1.5 text-ink-2">
                {channelUpdating ? (
                  <span className="size-1.5 rounded-full" style={{ background: LINK_COLOR.updating }} aria-hidden />
                ) : channelAway ? (
                  <span className="row-lamp" data-s="offline" aria-hidden />
                ) : status !== "idle" ? (
                  <Lamp status={status} />
                ) : (
                  <span className="size-1.5 rounded-full bg-ink-4" aria-hidden />
                )}
                <span>{statusLabel}</span>
              </span>
              {whenAt > 0 && !row.archived && <span className="tabular-nums">{ago(whenAt, now, true)}</span>}
              {unread > 0 && (
                <span className={cn("font-medium", quiet && !at ? "text-ink-3" : "text-err")}>
                  {t("status.unreadCount", { n: badge(unread) })}
                </span>
              )}
              {quiet && (
                <span className="inline-flex items-center gap-0.5 text-ink-3">
                  <Moon size={11} aria-hidden />
                  <span>{t("menu.quiet")}</span>
                </span>
              )}
            </>
          ) : undefined
        }
        more={
          <div className="flex flex-col gap-2 px-2 pt-2">
            {agentList.length > 0 && (
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-2">
                {agentList.slice(0, 6).map((a) => (
                  <span key={a.session} className="inline-flex min-w-0 items-center gap-1">
                    <Face id={a.session} agent={a.agent ?? agent} src={far || a.avatar ? (a.avatar ?? "") : undefined} size={16} logo={12} low />
                    <Marked color={a.color} inline className="max-w-28 truncate">
                      {a.nick || agentName(a.agent ?? agent)}
                    </Marked>
                  </span>
                ))}
              </div>
            )}
            {may && !far ? (
              <WorkingDirectory id={id} />
            ) : (
              placeText && (
                <p className="m-0 font-mono text-xs leading-5 text-ink-2 select-text break-all">
                  {placeText}
                  {row?.gone && (
                    <>
                      {" "}
                      <span className="inline-block font-sans whitespace-nowrap text-ink-4">{t("row.gone")}</span>
                    </>
                  )}
                </p>
              )
            )}
            {resolvedGroup && cardGroup ? (
              <button
                type="button"
                data-card-group=""
                onClick={() => setViewGroup(true)}
                className={cn(
                  "g-press -mx-1.5 flex w-[calc(100%+12px)] cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-left text-xs outline-none hover:g-picked focus-visible:g-picked",
                  groupOff && "opacity-65",
                )}
              >
                <span className="grid w-[18px] shrink-0 place-items-center">
                  <NodeGroupMark node={groupNode} after={groupAvatar}>
                    {groupMark}
                  </NodeGroupMark>
                </span>
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="flex min-w-0 items-center">
                    {resolvedGroup.avatar && !groupNode && groupColor ? (
                      <Marked color={groupColor} className="mx-0 font-medium text-ink">
                        <span className={jeb(resolvedGroup.name)}>{resolvedGroup.name}</span>
                      </Marked>
                    ) : (
                      <span className={cn("truncate font-medium text-ink", jeb(resolvedGroup.name))}>{resolvedGroup.name}</span>
                    )}
                    <NodeGroupState node={knownNode} off={groupAway} syncing={groupSyncing} />
                    {groupGone && <span className="ml-1.5 shrink-0 text-ink-4">{t("row.gone")}</span>}
                    {groupMachine && (
                      <span className="ml-1.5 inline-flex shrink-0 items-center gap-1 text-ink-3">
                        <MachineFace m={groupMachine} size={14} className={cn(groupAway && "opacity-50 grayscale")} />
                        <span className="truncate">{groupMachine.name}</span>
                      </span>
                    )}
                    {!groupNode && !groupMachine && <span className="ml-1.5 shrink-0 text-ink-3">{t("group.here")}</span>}
                  </span>
                  <span className="flex flex-wrap items-center gap-x-2.5 text-ink-3">
                    <span>{t("group.channels", { n: resolvedGroup.sessions.length })}</span>
                    {groupWorking > 0 && <span className="text-ink-2">{t("group.working", { n: groupWorking })}</span>}
                  </span>
                </span>
                <ChevronRight size={14} aria-hidden className="shrink-0 text-ink-4" />
              </button>
            ) : (
              row && (
                <div data-card-group="" className="text-xs text-ink-3">
                  <span className="truncate">{t("nav.unsorted")}</span>
                </div>
              )
            )}
          </div>
        }
        keys={keys}
      />
    </>
  );
}
