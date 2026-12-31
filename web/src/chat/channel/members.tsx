// A channel's agents as faces (docs/channels.md): beside what each said, its harness's logo on a
// disc, its lamp on the corner. A press opens its card (as QQ's: call it here, see its record); the right button, or a finger held down, its menu: call, compact, clear, model (the
// composer's model menu, its effort track in it), approval mode, stop, 编辑资料, its own session, 注入记录 (what the
// channel gave it), out, its colour at the foot (a row's six dots, colors.tsx). The same menu is its row's among the members (top.tsx): one
// implementation (MemberItems; its list, menu.ts). Its compact quota row sits on the card and
// at the top of the menu, opening QuotaDetail (kumo, 2026-12-19); its context stays after its
// model's name and on its member row.
import { Menu } from "@base-ui/react/menu";
import { change } from "../../pending";
import { Popover } from "@base-ui/react/popover";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useQuery } from "../../api/query";
import { AtSign, Box, Check, ChevronRight, CircleStop, FoldVertical, Mail, ScrollText, ShieldCheck, UserCheck, UserMinus } from "lucide-react";
import { useEffect, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from "react";
import { api, farPeopleOf, setFarPeople } from "../../api/client";
import { stopTurn } from "../live";
import type { ChannelMembers, Color, Profile, ProfilePatch, SessionState as LiveSession, Session, Trigger } from "../../api/types.gen";
import { CardHead, MainKey, SecondKey } from "../../card";
import { WorkingDirectory } from "../../directory";
import { t, useLang } from "../../i18n";
import { ModeMark, modeName } from "../../modes";
import { getCarried, setCarried, rowIn, useCarried, useContextState, useList, useListRow, useSession, useRowField, useCarriedPick } from "../../store";
import { errText, toast } from "../../toast";
import { useHostAccess } from "../../data";
import { TagDots } from "../../colors";
import { nextMemberColor, useAgentColor } from "../../agentcolor";
import { Marked } from "../../marked";
import { SaveCards } from "./savecards";
import { agentName, cn, Lamp, lampOf, PopSurface, sessionStatusText, Switch, Tip, usePointAnchor, ROOM_SIDE, MenuPortal, MENU_ITEM, MENU_PICK_ROW } from "../../ui";
import { levelName } from "../effort";
import { EffortFoot, formatTokens, MODEL_POPUP, modelView, QuotaDetail, QuotaSummary, Ring, SessionModels, SessionQuotaRow, useModelMenu, useMode, useSessionQuota } from "../meters";
import { Frame } from "./edit";
import { isFar } from "../../node";
import { HERE, prefetchChoices, type At as ChoicesAt } from "../choices";
import { useNode } from "../../nodebadge";
import { AgentPic, Face } from "./face";
import { useFacePop } from "../facepop";
import { cardAhead, cardQ, patchChannelMember, prefetchEdit, profileQ, saveNickname, useMembers } from "./gate";
import { useAhead } from "../../prefetch";
import { recordAhead, showRecord } from "../recordopen";
import { callOf, validNick, type AgentRow } from "./lib";
import { agentOfRecord, canOf, isAgent, localSession, noteMounted, othersOf, recordOf, who, type Can } from "../../who";
import { nodeStateAhead, sessionQuotaQ } from "../../chats";
import { openUsage, type UsageAt } from "../../route";
import { memberMenu, type MenuKey } from "./menu";
import { recvWords, useRecvGroups, useRecvName } from "./recv";
import { WakeList } from "./wakelist";
import { broadWakeFor, fromOf, hasMore, onOf, recvLabel, togglePair, withFrom } from "./scripts";
import { AgentAvatarDialog } from "./agentavatar";
import { CARD_POP, InlineName, ProfileCard, type CardKey } from "./profilecard";
import { Deeper, Paged } from "./pages";

const ITEM = MENU_ITEM;
const POPUP = "g-unfold glass thick float rounded-lg text-ink outline-none";
const BUSY = new Set(["running", "compacting", "starting", "waiting"]);

/** A member's state before the stream brings it, from its row. */
const ghostOf = (row: Session): LiveSession => ({ ...row, asks: [], tasks: [], queue: [], end: 0, proc: -1 });

/** Updates a channel agent's wake triggers optimistically, then reconciles with the server
 *  (shared by AgentCard's self-wake switch and the member menu's WakePick). */
function setMemberOn(qc: QueryClient, channel: string, member: string, on: Trigger[]) {
  patchChannelMember(qc, channel, member, { on });
}

/** Something that floats at a member's face: the app's one popover (ui.tsx PopSurface) unfolding
 *  out of it, put away by a press elsewhere or Esc. */
function At({ anchor, open, onOpenChange, children, className }: { anchor: RefObject<HTMLElement | null>; open: boolean; onOpenChange: (o: boolean) => void; children: ReactNode; className?: string }) {
  return (
    <Popover.Root open={open} onOpenChange={onOpenChange}>
      <PopSurface anchor={anchor.current} still fit className={className}>
        {children}
      </PopSurface>
    </Popover.Root>
  );
}

/** An agent's picture: its session's face here; a node's agent's (who.ts), as its Iridium gave it,
 *  its kind's logo where none (face.tsx AgentPic): nothing asked here by its session there. */
function Pic({ a, size, logo }: { a: AgentRow; size: number; logo: number }) {
  const s = localSession(a);
  return s !== undefined ? <Face id={s} agent={a.agent} size={size} logo={logo} src={a.avatar} /> : <AgentPic member={a.member} avatar={a.avatar} agent={a.agent || undefined} size={size} logo={logo} />;
}

/** A node's agent (who.ts): its state as its node gave it (chats.ts nodeStateAhead), by
 *  "<node>/<session>" (recordOf); none for one of this Iridium's. */
const nodeRec = (a: AgentRow) => (isAgent(a.member) && !localSession(a) && (a.via || who(a.member).node) ? recordOf(a) : null);

/** A local member's lamp comes with its row. For another node's member
 *  the card waits for its state. The face can use the row meanwhile. */
function useStatus(a: AgentRow): AgentRow["status"] | undefined {
  const rec = nodeRec(a);
  const here = rec ? undefined : localSession(a);
  const id = rec ?? here;
  const live = useCarriedPick<LiveSession, AgentRow["status"] | undefined>(id ? "session:" + id : null, (st) => st && lampOf(st));
  const listed = useRowField(live ? null : here, (row) => row && lampOf(row));
  return live ?? listed ?? (rec ? undefined : a.status);
}

/** An agent's face beside what it said (the user, 2026-11-13): its harness's logo on a disc, its
 *  lamp on the corner. A press opens its card; the right button, or a finger held down, its menu.
 *  One of another Iridium's (who.ts; docs/link.md "谁") is drawn by the same face, can (what may be
 *  done with it here, CAN_NODE) as its node gives it: its own picture (its node, the
 *  NodeChip after its name), its lamp as its state there says, its card, its menu (what is done to it done there). Its state
 *  asked again as it is pointed at: its card and its menu whole as they open. */
export function AgentFace({ channel, a, can = canOf(a), call, record, may, size = 28, active = true }: { active?: boolean; channel: string; a: AgentRow; can?: Can; call?: (nick: string) => void; record?: (session: string, name?: string) => void; may: boolean; size?: number }) {
  const qc = useQueryClient();
  const full = useHostAccess();
  const [asked, setAsked] = useState<Ask | null>(null);
  const current = useStatus(a) ?? a.status;
  const status = active ? current : "idle";
  const rec = nodeRec(a);
  const seen = useAhead(
    () => {
      if (!isFar(channel) && localSession(a)) noteMounted([a]);
      cardAhead(qc, rec ? agentOfRecord(rec) : a.member, !!rec);
      if (may && channel) {
        void qc.prefetchQuery({ queryKey: ["members", channel], queryFn: () => api.members(channel), staleTime: 5_000 });
      }
      if (rec) void nodeStateAhead(rec);
      if (a.agent && can.model) {
        const at = rec ? (isFar(channel) ? { channel } : { node: who(a.member).node, login: a.agent }) : isFar(channel) ? { channel } : HERE;
        prefetchChoices(qc, [a.agent], at);
      }
      if (may && full && can.edit) prefetchEdit(qc, channel, rec ?? a.session, true);
      if (full && (rec ?? a.session)) {
        const sid = rec ?? a.session;
        const st = getCarried<LiveSession>(`session:${sid}`);
        void qc.prefetchQuery(sessionQuotaQ(sid, st?.model));
      }
    },
    [qc, a.member, a.session, a.agent, channel, rec, may, full, can.edit, can.model],
  );
  // Its card and its menu, one open at a time (facepop.ts).
  const pop = useFacePop({ ahead: seen });
  const label = [a.nick, a.name, status !== "idle" && sessionStatusText({ status })].filter(Boolean).join(" · ");
  return (
    <>
      <button
        type="button"
        aria-label={label}
        {...pop.keys}
        style={{ width: size, height: size }}
        className="g-press grid shrink-0 place-items-center rounded-face g-disc select-none hover:g-picked [-webkit-touch-callout:none]"
      >
        {/* The lamp on the round face's own lower right edge, whatever is drawn in it (a logo is
            smaller than the face); compacting, face and lamp dance together (g-wine). */}
        <span className={cn("relative grid size-full place-items-center", status === "compacting" && "g-wine")}>
          <Pic a={a} size={size} logo={Math.round(size * 0.57)} />
          {/* At work or waiting only: no red for a process that ended badly (its message says so,
              and the next one starts it again; kumo, 2026-12-03). */}
          {can.lamp && status !== "idle" && status !== "error" && (
            <span className="absolute right-0 bottom-0 grid rounded-full bg-paper p-px">
              <Lamp status={status} />
            </span>
          )}
        </span>
      </button>
      {pop.cardEver && (
        <At anchor={pop.face} open={pop.card !== null} onOpenChange={pop.cardChange} className={CARD_POP}>
          <AgentCard channel={channel} a={a} can={can} call={call} record={record} may={may} done={() => pop.setCard(null)} />
        </At>
      )}
      {/* A guest's menu of an agent not of this Iridium's is its 提及 alone (MemberItems): none without it. */}
      {pop.menuEver && (localSession(a) !== undefined || !!rec || call) && <MemberMenu channel={channel} a={a} may={may} at={pop.menuAt} close={pop.closeMenu} call={call} record={record} ask={(kind) => setAsked({ kind, a })} />}
      <MemberAsks channel={channel} anchor={pop.face} asked={asked} done={() => setAsked(null)} />
    </>
  );
}


/** Compact thinking-effort slider + attached Workflow/UltraCode key inside AgentCard, sharing
 *  useModelMenu and EffortFoot with the composer and member model menus (kumo, 2026-12-21). */
function AgentCardEffort({ s, at }: { s: LiveSession; at?: ChoicesAt }) {
  const m = useModelMenu(s, at);
  if (m.levels.length <= 1 && !m.feat) return null;
  return (
    <div data-card-effort="" className="mt-1 border-t border-(--edge) pt-1.5 pb-0.5">
      <EffortFoot levels={m.levels} level={m.level} setEffort={m.setEffort} featKey={m.featKey} featTag={m.featTag} name={m.name} compact />
    </div>
  );
}

/** An agent's card (the user, 2026-11-13, as QQ's; the one card, profilecard.tsx): its
 *  background, its face, nick, what it runs as, its state, its compact quota row (kumo, 2026-12-19),
 *  its compact thinking-effort slider / Workflow toggle (kumo, 2026-12-21), and its real context
 *  ring with used/max tokens on the bottom record key.
 *  Editable agents support inline avatar, name and working directory editing directly on
 *  the card (same pattern as GroupCard; no 编辑资料 button or menu item). Keys: 提及 and 上下文. */
export function AgentCard({ channel, a, can = canOf(a), call, record, may, done }: { channel: string; a: AgentRow; can?: Can; call?: (nick: string) => void; record?: (session: string, name?: string) => void; may: boolean; done: () => void }) {
  const qc = useQueryClient();
  const node = useNode(a);
  // A guest sees no agent's own session or record and cannot edit its profile (docs/access.md "成员"):
  // its card keeps 提及.
  const full = useHostAccess();
  const far = nodeRec(a);
  const rec = far ?? a.session;
  const cardSession = useSession(rec);
  const cardRow = useListRow(localSession(a));
  const cardLive = cardSession ?? (cardRow && ghostOf(cardRow));
  const cardAt: UsageAt = cardSession?.node || a.node ? { session: rec } : {};
  const cardUsing = cardSession ? [cardSession.model, cardSession.pick, modelView(cardSession).name] : [];
  const editable = may && full && can.edit && !!rec;
  const whoId = rec ? agentOfRecord(rec) : "";
  const pq = profileQ(channel, rec || undefined);
  const q = useQuery({
    ...pq,
    staleTime: 5_000,
    enabled: editable,
    initialData: whoId ? () => qc.getQueryData<Profile>(cardQ(whoId).queryKey) : undefined,
    initialDataUpdatedAt: whoId ? () => qc.getQueryState(cardQ(whoId).queryKey)?.dataUpdatedAt : undefined,
  });
  const profile = q.data;
  const cardsSeq = useCarried<number>("cards");
  const firstCards = useRef(true);
  useEffect(() => {
    if (firstCards.current) return void (firstCards.current = false);
    if (editable) void qc.invalidateQueries({ queryKey: profileQ(channel, rec || undefined).queryKey });
  }, [cardsSeq, channel, rec, editable, qc]);
  const [avatarOpen, setAvatarOpen] = useState(false);
  const [viewRole, setViewRole] = useState(false);
  const save = async (patch: ProfilePatch) => {
    const next = await api.patchMemberCard(whoId, patch, channel);
    qc.setQueryData(pq.queryKey, (was: Profile | undefined) => ({ ...was, ...next }));
    void qc.invalidateQueries({ queryKey: ["members", channel] });
    void qc.invalidateQueries({ queryKey: ["card"] });
  };
  const ctx = useContextState(rec) ?? cardSession?.context;
  const compacting = cardSession?.status === "compacting";
  const ctxTotal = ctx?.max ?? 0;
  const hasCtx = !!ctx && ctxTotal > 0;
  const ctxPct = hasCtx ? Math.min(100, Math.round((ctx.used / ctxTotal) * 100)) : 0;
  const ctxUsed = hasCtx ? formatTokens(ctx.used) : "";
  const ctxMax = hasCtx ? formatTokens(ctxTotal) : "";
  const mq = qc.getQueryCache().find({ queryKey: ["members", channel], exact: true });
  const hasMembers = !!mq && (mq.state.data !== undefined || mq.state.fetchStatus === "fetching");
  const members = useMembers(channel, "", may && hasMembers);
  const me = may ? members?.me : undefined;
  const liveRow = members?.members.find((x) => x.member === a.member);
  const ownName = liveRow?.agentName || a.agentName || profile?.agentName || "";
  const called = liveRow ? liveRow.nick || "" : a.call ? (isAgent(a.call) ? "" : a.call) : a.nick;
  const keys: CardKey[] = [];
  // No 发消息 (kumo, 2026-12-05: no private chat with an agent either).
  if (call && a.nick) keys.push({ icon: <AtSign size={14} />, label: t("channel.call"), solid: true, run: () => (done(), call(called || a.member)) });
  // Its record, what it was given and did, in a window over the page (recordopen.ts): every
  // agent's, a member's of a channel of several too (docs/route.md).
  // Uses the real context ring + used/max tokens (no extra "上下文" text once usage is known;
  // falls back to empty ring + 上下文 before the first turn; kumo, 2026-12-21).
  if (record && full && can.record) {
    keys.push({
      key: "record",
      icon: <Ring pct={ctxPct} size={15} compacting={compacting} />,
      label: t("channel.session"),
      ariaLabel: hasCtx ? `${t("channel.session")} · ${ctxUsed}/${ctxMax}` : t("channel.session"),
      content: hasCtx ? (
        <span data-card-ctx-usage="" className={cn("tabular-nums", ctxPct >= 90 && "text-need")}>
          {ctxUsed}
          <span className={ctxPct >= 90 ? "opacity-70" : "text-ink-3"}>/{ctxMax}</span>
        </span>
      ) : undefined,
      run: () => (done(), record(rec, name)),
      ahead: () => void recordAhead(rec),
    });
  }
  // Its kind's name; a node's agent's may not be said (none: its id).
  const kind = a.agent ? agentName(a.agent) : undefined;
  const here = localSession(a) !== undefined;
  // A node's agent's: as its state there says, once it came (asked with its channel, as its face
  // is pointed at); else not said.
  const status = useStatus(a);
  // A nickname takes the title. Show the fixed name beside the model only when different.
  const name = liveRow?.shown || called || ownName || (liveRow ? liveRow.name : a.nick) || (here ? agentName(a.agent) : a.name || kind || a.member);
  const modelSub = here ? a.name || kind : a.name && a.name !== name ? a.name : kind;
  const sub = ownName && ownName !== name ? [ownName, modelSub].filter(Boolean).join(" · ") : modelSub;
  const color = useAgentColor(a);
  const role = profile?.persona?.trim() && profile.role?.trim();
  // Self-wake switch (mirrors the empty composer's `→ [avatar] Name` hint): toggles whether this
  // agent automatically wakes when the current user speaks in this channel.
  const triggers = liveRow ? onOf(liveRow.on) : a.on;
  const from = fromOf(triggers);
  const others = me ? othersOf(me) : [];
  const broad = me ? broadWakeFor(from, me, others) : undefined;
  const broadLabel = broad ? (broad === "*" ? t("channel.recvEveryone") : members?.apps?.find((x) => x.member === broad && !x.web)?.name || t("channel.recvEveryone")) : undefined;
  const wakesMe = !!me && (from.includes(me) || others.some((o) => from.includes(o)) || !!broad);

  if (viewRole && role) {
    return (
      <Frame back={() => setViewRole(false)} title={role}>
        <div className="max-h-72 overflow-auto px-2 py-1 text-sm leading-6 whitespace-pre-wrap text-ink-2 [overflow-wrap:anywhere]">{profile?.persona}</div>
      </Frame>
    );
  }
  return (
    <>
      <AgentAvatarDialog
        open={avatarOpen}
        onOpenChange={setAvatarOpen}
        channel={channel}
        a={a}
        name={name}
        node={node}
        editable={editable}
        profile={profile}
        profileLoading={q.isLoading}
        profileQueryKey={pq.queryKey}
        save={save}
      />
      <ProfileCard
        who={a.member}
        face={
          <span className="g-disc grid size-14 place-items-center rounded-face">
            <Pic a={a} size={56} logo={30} />
          </span>
        }
        faceEdit={{
          label: editable ? t("profile.avatarChange") : t("profile.avatar"),
          onClick: () => setAvatarOpen(true),
          camera: editable,
        }}
        name={name}
        node={node}
        color={color}
        title={
          editable ? (
            <InlineName
              value={called}
              display={
                <Marked color={color} wrap>
                  {name}
                </Marked>
              }
              label={t("profile.nickname")}
              placeholder={ownName || profile?.name || a.name || agentName(a.agent)}
              max={32}
              allowEmpty
              validate={(v) => (v && !validNick(v) ? t("channel.nickBad") : "")}
              save={(next) => saveNickname(qc, channel, a.member, next)}
              explain={errText}
            />
          ) : (
            <Marked color={color} wrap>
              {name}
            </Marked>
          )
        }
        sub={sub}
        state={
          can.lamp && status ? (
            <>
              <Lamp status={status} />
              {sessionStatusText({ status })}
            </>
          ) : undefined
        }
        more={
          <>
            <div className="flex min-w-0 flex-col px-2">
              {editable && !isFar(channel) && <WorkingDirectory id={rec} agent />}
              {full && rec && (
                <SessionQuotaRow
                  agent={a.agent}
                  machine={cardSession?.computer ?? cardRow?.computer}
                  session={rec}
                  usageAt={cardAt}
                  live={cardSession?.live ?? cardRow?.live ?? false}
                  using={cardUsing}
                  usage={can.usage}
                  onUsage={done}
                />
              )}
              {may && full && can.model && cardLive && <AgentCardEffort s={cardLive} at={far && (isFar(channel) || !full) ? { channel } : undefined} />}
              {me && (
                <div data-card-wake="" className="flex min-h-8 items-center gap-2 py-1 text-xs">
                  <span className={cn("inline-flex min-w-0 flex-1 items-center gap-1 text-ink-2 transition-opacity duration-(--dur-1)", !wakesMe && "opacity-45")}>
                    <span aria-hidden className="shrink-0 text-ink-4">
                      →
                    </span>
                    <span className="inline-flex shrink-0 opacity-75">
                      <Pic a={a} size={16} logo={11} />
                    </span>
                    <span className="min-w-0 truncate">{name}</span>
                  </span>
                  <span className="ml-auto flex shrink-0 items-center gap-2">
                    {broadLabel && (
                      <span data-card-wake-broad="" className="max-w-24 truncate text-xs text-ink-3">
                        {broadLabel}
                      </span>
                    )}
                    <Tip label={t("channel.wakeSelf")}>
                      <span className="inline-flex">
                        <Switch
                          label={t("channel.wakeSelf")}
                          on={wakesMe}
                          disabled={!!broad}
                          onChange={() => setMemberOn(qc, channel, a.member, withFrom(triggers, togglePair(from, me, others)))}
                        />
                      </span>
                    </Tip>
                  </span>
                </div>
              )}
              {role && (
                <button type="button" onClick={() => setViewRole(true)} className="g-press mt-1 flex min-h-8 cursor-pointer items-center gap-2 rounded-md text-xs hover:g-picked">
                  {t("profile.role")}
                  <span className="ml-auto truncate text-ink-3">{role}</span>
                  <ChevronRight size={14} className="shrink-0 text-ink-3" />
                </button>
              )}
            </div>
          </>
        }
        keys={keys}
      />
    </>
  );
}


/** A submenu of a few to pick one of: its name, the one picked faint at the row's end. */
function Pick({ icon, label, now, value, options, set, i }: { icon: ReactNode; label: string; now?: string; value: string; options: { value: string; label: string; mark?: ReactNode; group?: string }[]; set: (v: string) => void; i: number }) {
  return (
    <Deeper
      row={
        <>
          <span className="text-ink-2">{icon}</span>
          <span className="flex-1">{label}</span>
          {now && <span className="max-w-36 truncate text-xs text-ink-3">{now}</span>}
        </>
      }
      title={label}
      i={i}
      popup={cn(POPUP, "no-bar max-h-[min(calc(480px*var(--s)),var(--available-height))] min-w-52 max-w-[calc(100vw-16px)] overflow-y-auto p-1.5")}
    >
      <Menu.RadioGroup value={value} onValueChange={(v) => set(v as string)} className="g-stagger flex flex-col">
        {options.map((o, j) => (
          <div key={o.value} className="contents">
            {o.group && o.group !== options[j - 1]?.group && <div className="truncate px-2.5 pt-2 pb-0.5 text-xs text-ink-3 select-none first:pt-1">{o.group}</div>}
            <Menu.RadioItem value={o.value} closeOnClick style={{ "--i": j } as CSSProperties} className={MENU_PICK_ROW}>
              {o.mark}
              <span className="min-w-0 flex-1 truncate py-1">{o.label}</span>
              <Menu.RadioItemIndicator className="text-ink">
                <Check size={14} />
              </Menu.RadioItemIndicator>
            </Menu.RadioItem>
          </div>
        ))}
      </Menu.RadioGroup>
    </Deeper>
  );
}

/** 唤醒 (docs/channels.md "唤醒"): whose words wake it, a list of rows (wakelist.tsx WakeList):
 *  the other agents, the people (the one looking first), each Bot and Link by its name. The rest
 *  of what wakes it is in 编辑资料 (onedit.tsx). */
function WakePick({ channel, a, set, i }: { channel: string; a: AgentRow; set: (on: Trigger[]) => void; i: number }) {
  const { main, apps } = useRecvGroups(channel, a.member, true);
  const name = useRecvName(channel);
  // As its channel's members have it now (a node's agent's row is drawn from its message).
  const m = useMembers(channel)?.members.find((x) => x.member === a.member);
  const on = m ? onOf(m.on) : a.on;
  const from = fromOf(on);
  const flip = (entry: string) => () => set(withFrom(on, togglePair(from, entry, othersOf(entry))));
  return (
    <Deeper
      row={
        <>
          <span className="text-ink-2">
            <Mail size={15} />
          </span>
          <span className="shrink-0">{t("channel.recv")}</span>
          {/* What it is set to fills what room the menu has and never widens it: a tick in its
              list changing this, the menu grew and the list beside it moved (kumo, 2026-12-08). */}
          <span data-wake-note className="w-0 min-w-0 flex-1 truncate text-right text-xs text-ink-3">{hasMore(on) ? t("on.more", { label: recvLabel(from, name, recvWords()) }) : recvLabel(from, name, recvWords())}</span>
        </>
      }
      title={t("channel.recv")}
      i={i}
      popup={cn(POPUP, "no-bar max-h-[min(calc(480px*var(--s)),var(--available-height))] min-w-52 max-w-[calc(100vw-16px)] overflow-x-hidden overflow-y-auto p-1.5")}
    >
      <WakeList main={main} apps={apps} from={from} flip={flip} />
    </Deeper>
  );
}

/** 审批 (docs/channels.md "审批转发"): who receives a Claude agent's permission asks, reusing
 *  WakeList (全体成员, channel logins, other agents, Links — never self, never Bots). Empty means
 *  default (turn origin / non-guest people). */
export const APPROVE_DEFAULT_ENTRY = "default";

export function ApprovePick({ channel, a, set, i }: { channel: string; a: AgentRow; set: (approvers: string[]) => void; i: number }) {
  const { main, apps } = useRecvGroups(channel, a.member);
  const name = useRecvName(channel);
  const m = useMembers(channel)?.members.find((x) => x.member === a.member);
  const approvers = m?.approvers ?? a.approvers ?? [];
  const links = apps.filter((x) => x.node);
  const flip = (entry: string) => () => set(togglePair(approvers, entry, othersOf(entry)));
  const isDefault = approvers.length === 0;
  const label = recvLabel(approvers, name, { ...recvWords(), at: t("channel.approveDefault") });
  return (
    <Deeper
      row={
        <>
          <span className="text-ink-2">
            <ShieldCheck size={15} />
          </span>
          <span className="shrink-0">{t("channel.approve")}</span>
          <span data-approve-note className="w-0 min-w-0 flex-1 truncate text-right text-xs text-ink-3">
            {label}
          </span>
        </>
      }
      title={t("channel.approve")}
      i={i}
      popup={cn(POPUP, "no-bar max-h-[min(calc(480px*var(--s)),var(--available-height))] min-w-52 max-w-[calc(100vw-16px)] overflow-x-hidden overflow-y-auto p-1.5")}
    >
      <WakeList
        main={main}
        apps={links}
        from={approvers}
        flip={flip}
        top={{
          entry: APPROVE_DEFAULT_ENTRY,
          label: t("channel.approveOrigin"),
          face: <UserCheck size={15} className="shrink-0 text-ink-2" />,
          on: isDefault,
          run: isDefault ? undefined : () => set([]),
        }}
      />
    </Deeper>
  );
}

/** What a member's menu asks with a card at its anchor: 移出 (asked first). */
export type AskKind = "remove";
export type Ask = { kind: AskKind; a: AgentRow };

/** The card a member's menu opens, at anchor (the face; the members' key for the list). */
export function MemberAsks({ channel, anchor, asked, done }: { channel: string; anchor: RefObject<HTMLElement | null>; asked: Ask | null; done: () => void }) {
  // The last one asked stays drawn while it folds away.
  const last = useRef(asked);
  if (asked) last.current = asked;
  const x = asked ?? last.current;
  if (!x) return null;
  const open = (kind: AskKind) => asked?.kind === kind;
  const set = (o: boolean) => !o && done();
  return <RemoveAsk channel={channel} a={x.a} anchor={anchor} open={open("remove")} onOpenChange={set} />;
}

/** A member's menu, at a point: its items (MemberItems) in a menu of their own. */
function MemberMenu({ at, close, ...items }: { at: { x: number; y: number } | null; close: () => void } & Omit<Parameters<typeof MemberItems>[0], "done">) {
  const anchor = usePointAnchor(at);
  return (
    <Menu.Root open={at !== null} onOpenChange={(o) => !o && close()}>
      <MenuPortal>
        {/* Below the point, above only when it does not fit there (ROOM_SIDE); fitting neither,
            it is lower, its items scrolled, inside the window. */}
        <Menu.Positioner anchor={anchor} {...ROOM_SIDE} align="start" collisionPadding={8} className="z-50">
          <Menu.Popup finalFocus={false} className={cn(POPUP, "no-bar max-h-(--available-height) min-w-52 overflow-x-hidden overflow-y-auto p-1.5")}>
            {/* In the phone's layout its next levels are its pages, no menu beside a row (kumo, 2026-11-25). */}
            <Paged>
              <div className="g-stagger flex flex-col">
                <MemberItems {...items} done={close} />
              </div>
            </Paged>
          </Menu.Popup>
        </Menu.Positioner>
      </MenuPortal>
    </Menu.Root>
  );
}

/** An agent's menu's items, inside a menu: the face's (MemberMenu) and its row's submenu among
 *  the members (top.tsx), the same in both (menu.ts memberMenu: which, in what order). Its
 *  model, effort and mode are its session's own, set as the one-agent chat's keys set them.
 *  may: the one looking is of the channel's people; else only what reads is offered. call:
 *  "@nick" into the composer; record: its session's record, where the page has its own way
 *  there; ask: 移出, 编辑资料, opened by the one who draws the menu (MemberAsks). */
export function MemberItems({ channel, a, may, call, record, ask, done }: { channel: string; a: AgentRow; may: boolean; call?: (nick: string) => void; record?: (session: string, name?: string) => void; ask: (kind: AskKind) => void; done?: () => void }) {
  // Its session's state: this Iridium's, or a node's agent's as its node gave it (nodeRec: asked
  // with its channel's first screen and as its face or row is pointed at, chats.ts nodeStateAhead),
  // its menu the same (docs/link.md "谁"; kumo, 2026-12-08: 远端和本地一样).
  const real = useSession(recordOf(a));
  const row = useListRow(localSession(a));
  const s = real ?? (row && ghostOf(row));
  // A guest of the channel: what its agents are set to as a member has it, from what it is shown
  // of each (docs/access.md "成员"); before that is there, 提及 alone.
  if (!s) {
    return call && a.nick ? (
      <Menu.Item onClick={() => requestAnimationFrame(() => call(callOf(a)))} style={{ "--i": 0 } as CSSProperties} className={ITEM}>
        <span className="text-ink-2">
          <AtSign size={15} />
        </span>
        <span className="flex-1">{t("channel.call")}</span>
      </Menu.Item>
    ) : null;
  }
  return <Items channel={channel} a={a} s={s} may={may} call={call} record={record} ask={ask} done={done} />;
}

/** Compact one-line quota row at the top of MemberItems; hovering/tapping opens QuotaDetail. */
function SessionQuotaMenu({ agent, machine, session, usageAt, live, using, usage, done, sep }: { agent: AgentRow["agent"]; machine?: string; session: string; usageAt: UsageAt; live: boolean; using: (string | undefined)[]; usage: boolean; done?: () => void; sep: boolean }) {
  const found = useSessionQuota(agent, machine, session, live, using);
  if (!found) return null;
  const { q, windows, balance, credits, stale, model, refresh } = found;
  const toUsage = usage
    ? () => {
        done?.();
        openUsage(usageAt);
      }
    : undefined;
  return (
    <>
      <Deeper
        bare
        rowClass="h-auto min-h-8 py-1.5"
        row={
          <span className="flex min-w-0 flex-1 items-center" onPointerEnter={refresh} onPointerDown={refresh} onFocus={refresh}>
            <QuotaSummary q={q} windows={windows} balance={balance} credits={credits} stale={stale} />
          </span>
        }
        title={windows.length ? t("quota.title") : credits && !balance.length ? t("quota.credits") : t("quota.balance")}
        i={0}
        popup={cn(POPUP, "w-[min(calc(300px*var(--s)),calc(100vw-16px))] p-3.5")}
      >
        <QuotaDetail q={q} windows={windows} live={live} session={session} model={model} toUsage={toUsage} />
      </Deeper>
      {sep && <div role="separator" className="mx-2.5 my-1 border-t border-(--edge)" />}
    </>
  );
}

function Items({ channel, a, s, may, call, record, ask, done }: Parameters<typeof MemberItems>[0] & { s: LiveSession }) {
  useLang();
  const qc = useQueryClient();
  // A guest: no 编辑资料 of an agent, no record (docs/access.md "成员"; menu.ts memberMenu).
  const full = useHostAccess();
  // A node's agent (who.ts): its session there by "<node>/<session>" (nodeRec), what is done to it
  // done there; what may be done, what its node gives (canOf, CAN_NODE).
  const far = nodeRec(a);
  const sid = recordOf(a);
  const can = canOf(a);
  // A node's agent's record (上下文), read through its node: whole as it opens.
  useAhead(() => far && full && void recordAhead(far), [far, full]);
  // Its approval mode: one another Iridium runs for this one set there, as one of this one's
  // (docs/link.md "会话接口"); a node's channel's agent's, not here.
  const mode = useMode(s);
  // A node's agent's models, where it has said none, as its node says (its channel's).
  const m = useModelMenu(s, far && (isFar(channel) || !full) ? { channel } : undefined);
  const setOn = (on: Trigger[]) => setMemberOn(qc, channel, a.member, on);
  const setApprovers = (approvers: string[]) => patchChannelMember(qc, channel, a.member, { approvers });
  const act = (f: () => Promise<unknown>, err: string) => () => void f().catch((e) => toast(err, { error: true, description: errText(e) }));
  // Each after a frame: the menu shuts first, and what opens is not shut with it.
  const later = (f: () => void) => () => requestAnimationFrame(f);
  // Its record: by the page's own way there; with none, its window all the same (recordopen.ts).
  const view = !full || !can.record ? undefined : () => (record ?? showRecord)(sid, a.nick);
  const item = (i: number, icon: ReactNode, label: string, run: () => void, o: { tone?: string; disabled?: boolean; note?: string; key?: string; keep?: boolean } = {}) => (
    <Menu.Item key={o.key ?? label} onClick={run} closeOnClick={!o.keep} disabled={o.disabled} style={{ "--i": i } as CSSProperties} className={cn(ITEM, o.tone, "data-disabled:text-ink-3")}>
      <span className={o.disabled ? "text-ink-4" : (o.tone ?? "text-ink-2")}>{icon}</span>
      <span className="flex-1">{label}</span>
      {o.note && <span className="pl-3 text-xs text-ink-3">{o.note}</span>}
    </Menu.Item>
  );
  const draw: Record<MenuKey, (i: number, disabled?: boolean) => ReactNode> = {
    call: (i) => item(i, <AtSign size={15} />, t("channel.call"), later(() => call?.(callOf(a)))),
    compact: (i) => item(i, <FoldVertical size={15} />, t("channel.compact"), act(() => api.command(channel, a.member, "/compact"), t("err.action"))),
    // The composer's model menu itself (kumo, 2026-11-16): its models, the effort track, UltraCode.
    model: (i) => (
      <Deeper
        key="model"
        bounded
        row={
          <>
            <span className="text-ink-2">
              <Box size={15} />
            </span>
            <span className="flex-1">{t("composer.model")}</span>
            {m.switching?.mark}
            <span className="max-w-40 truncate text-xs text-ink-3">{[m.label, m.level && m.levels.length > 0 ? levelName(m.level) : ""].filter(Boolean).join(" · ")}</span>
          </>
        }
        title={t("composer.model")}
        i={i}
        popup={MODEL_POPUP}
      >
        <SessionModels m={m} bounded />
      </Deeper>
    ),
    mode: (i) => (
      <Pick
        key="mode"
        icon={<ShieldCheck size={15} />}
        label={t("composer.mode")}
        now={modeName({ id: mode.now })}
        value={mode.now}
        options={mode.modes.map((m) => ({ value: m.id, label: modeName(m), mark: <ModeMark agent={mode.agent} id={m.id} size={16} className="shrink-0 text-ink-3" /> }))}
        set={(m) => void mode.set(m)}
        i={i}
      />
    ),
    stop: (i) => item(i, <CircleStop size={15} />, t("channel.stop"), () => void stopTurn(sid)),
    recv: (i) => <WakePick key="recv" channel={channel} a={a} set={setOn} i={i} />,
    approve: (i) => <ApprovePick key="approve" channel={channel} a={a} set={setApprovers} i={i} />,
    save: (i) => <SaveCards key="save" channel={channel} session={sid} i={i} />,
    session: (i) => item(i, <ScrollText size={15} />, t("channel.session"), later(() => view?.())),
    // The session the channel is stays in it: shown, not offered.
    remove: (i) => item(i, <UserMinus size={15} />, t("channel.remove"), later(() => ask("remove")), { tone: "text-err" }),
  };
  const list = memberMenu({ may, full, call: !!call && !!a.nick, models: can.model ? m.models.length : 0, modes: far ? 0 : mode.modes.length, busy: can.stop && (BUSY.has(s.status) || !!s.background), session: !!view, keep: !a.person, approve: (s.agent || a.agent) === "claude" });
  const quotaAt: UsageAt = s.node || a.node ? { session: sid } : {};
  return (
    <>
      {full && sid && (
        <SessionQuotaMenu
          agent={a.agent}
          machine={s.computer}
          session={sid}
          usageAt={quotaAt}
          live={s.live}
          using={[s.model, s.pick, modelView(s).name]}
          usage={can.usage}
          done={done}
          sep={list.length > 0}
        />
      )}
      {list.map((x, i) => draw[x.key](i, x.disabled))}
      {may && !a.person && <AgentTags channel={channel} a={a} s={s} i={list.length} />}
    </>
  );
}

function AgentTags({ channel, a, s, i }: { channel: string; a: AgentRow; s: LiveSession; i: number }) {
  const qc = useQueryClient();
  const sid = recordOf(a);
  const key = "session:" + sid;
  const members = useMembers(channel)?.members ?? [];
  const other = members.flatMap((m) => (m.member !== a.member && m.color ? [m.color] : []));
  const value = members.find((m) => m.member === a.member)?.color ?? s.color;
  const paint = (color?: Color) => {
    const row = getCarried<LiveSession>(key);
    if (row) setCarried(key, { ...row, color });
    qc.setQueryData<ChannelMembers>(["members", channel], (old) => {
      if (!old) return old;
      const next = { ...old, members: old.members.map((m) => (m.member === a.member ? { ...m, color } : m)) };
      const people = farPeopleOf(old);
      return people ? setFarPeople(next, people) : next;
    });
  };
  const set = async (color: Color) => {
    paint(color || undefined);
    try {
      await change(sid, { color }, () => api.patchMemberCard(agentOfRecord(sid), { color }, channel));
      if (isFar(sid)) void nodeStateAhead(sid, true);
    } catch (e) {
      paint(value);
      toast(errText(e), { error: true });
    }
  };
  const reroll = async () => {
    try {
      const next = await nextMemberColor(channel, a.node, value ? [...other, value] : other);
      if (next) await set(next);
    } catch (e) {
      toast(errText(e), { error: true });
    }
  };
  return <TagDots i={i} tags={{ value, used: other, set, reroll }} />;
}

/** The sessions archiving session id archives too: those it started that hang under it (its ir
 *  new, not taken out), and theirs (the server's cascade, SessionPatch.archived). */
const hungUnder = (id: string, list: Session[]): number => {
  const kids = list.filter((s) => s.launcher === id && !s.own && !s.archived);
  return kids.reduce((n, s) => n + 1 + hungUnder(s.id, list), 0);
};

/** 移出, from wherever it is asked (the face's menu, the members' list at the bar's right): the
 *  one card at anchor, the member out only once it is confirmed (docs/前端设计规范.md "一样东西
 *  一个实现"). A session started for this channel (spawned here) is archived with it, the main
 *  key, those it started too, how many said; 仅移出 keeps it (it shows in its folder then). One
 *  that was not (brought in by an ir) only leaves: its session stays (otae, 2026-11-23). */
export function RemoveAsk({ channel, a, anchor, open, onOpenChange }: { channel: string; a: AgentRow; anchor: RefObject<HTMLElement | null>; open: boolean; onOpenChange: (o: boolean) => void }) {
  const { member, nick } = a;
  const qc = useQueryClient();
  const list = useList();
  const [busy, setBusy] = useState<"" | "out" | "archive">("");
  const done = () => onOpenChange(false);
  const id = localSession(a) ?? "";
  const s = id ? rowIn(list, id) : undefined;
  // One another Iridium runs for this one: no row in the list, its state (the channel's agents',
  // carried) says where it was started.
  const st = useSession(id && !s ? id : null);
  const own = a.ownership;
  const spawned = s?.spawned ?? st?.spawned;
  const bare = (full?: string) => (!full ? "" : full.includes("/") ? full.slice(full.indexOf("/") + 1) : full);
  const otherVisible = own?.runsIn?.filter((r) => bare(r.channel) !== bare(channel)) ?? [];
  const otherHidden = own?.otherChannelsCount ?? 0;
  // Whether this agent also belongs to another unarchived channel (so plain 移出 keeps it alive there).
  const inOtherChannel = own
    ? otherVisible.some((r) => !r.archived) || otherHidden > 0
    : (() => {
        if (!id) return false;
        const channels = s?.in ?? st?.in ?? [];
        if (channels.some((c) => c !== channel && !(rowIn(list, c)?.archived))) return true;
        return !!list?.some((c) => c.channel && !c.archived && c.id !== channel && c.agents?.some((a) => a.session === id));
      })();
  const isHome = own ? !own.homeHidden && bare(own.home) === bare(channel) : !!spawned && spawned.channel === channel;
  const mustArchive = own ? own.forChannel && isHome && !inOtherChannel && otherVisible.length === 0 : !!spawned && !inOtherChannel && (!isFar(channel) || (st?.in?.length ?? 0) <= 1);
  const canArchive = own ? !!own.canArchive : isFar(channel) || mustArchive || (!!spawned && spawned.channel === channel);
  const hung = canArchive && list ? hungUnder(id, list) : 0;
  const summary = (() => {
    if (!canArchive) return t("channel.removeHint");
    const names = otherVisible.map((r) => r.name || bare(r.channel)).join("、");
    if (names && otherHidden > 0) return t("channel.removeArchiveOtherBoth", { names, n: otherHidden });
    if (names) return t("channel.removeArchiveOtherNames", { names });
    if (otherHidden > 0) return t("channel.removeArchiveOtherCount", { n: otherHidden });
    return hung ? t("channel.removeArchiveHintN", { n: hung }) : t("channel.removeArchiveHint");
  })();
  const out = async (archive: boolean) => {
    setBusy(archive ? "archive" : "out");
    try {
      // 移出并归档 in the one request (the server archives it first, then takes it out): the list
      // never has it out and not yet archived, shown in its folder a moment (kumo, 2026-11-26).
      const ms = archive && id ? await change(id, { archived: true }, () => api.removeMember(channel, member, true, own?.rev)) : await api.removeMember(channel, member, archive);
      // A node's channel's asked again (its rows are its node's: api.ts farMembers).
      if (isFar(channel)) void qc.invalidateQueries({ queryKey: ["members", channel] });
      else qc.setQueryData<ChannelMembers>(["members", channel], ms);
      done();
    } catch (e) {
      if ((e as { body?: { code?: string } })?.body?.code === "conflict") void qc.invalidateQueries({ queryKey: ["members", channel] });
      toast(t("err.action"), { error: true, description: errText(e) });
    } finally {
      setBusy("");
    }
  };
  const title = t("channel.removeTitle", { nick });
  return (
    <At anchor={anchor} open={open} onOpenChange={onOpenChange} className="@container w-[min(calc(340px*var(--s)),calc(100vw-16px))] p-2.5 pl-3">
      <div role="alertdialog" aria-label={title}>
        <CardHead
          icon={<UserMinus size={16} />}
          title={title}
          summary={summary}
          keys={
            canArchive ? (
              <>
                <SecondKey onClick={done}>{t("me.cancel")}</SecondKey>
                {!mustArchive && (
                  <SecondKey disabled={!!busy} onClick={() => void out(false)}>
                    {t("channel.removeOnly")}
                  </SecondKey>
                )}
                <MainKey busy={busy === "archive"} disabled={!!busy} onClick={() => void out(true)}>
                  {t("channel.removeArchive")}
                </MainKey>
              </>
            ) : (
              <>
                <SecondKey onClick={done}>{t("me.cancel")}</SecondKey>
                <MainKey busy={busy === "out"} onClick={() => void out(false)}>
                  {t("channel.remove")}
                </MainKey>
              </>
            )
          }
        />
      </div>
    </At>
  );
}
