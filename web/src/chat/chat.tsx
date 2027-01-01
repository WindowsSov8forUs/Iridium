// The chat pane: a channel (0, 1, or several agents) is drawn by ChannelPage, backed by its log
// alone. A session is no chat: its address (a subagent's, one elsewhere, ?record=1, an old link)
// is its record, read-only (TranscriptView).
import { Menu } from "@base-ui/react/menu";
import { Popover } from "@base-ui/react/popover";
import { ArrowLeft, Ellipsis, History, Inbox, Monitor, VenetianMask } from "lucide-react";
import { memo, useLayoutEffect, useMemo, useRef, useState, type ComponentProps } from "react";
import { AppKey, AppLead, WinKeys } from "../appkey";
import { chatOf } from "../chats";
import type { Session, Status } from "../api/types.gen";
import { useCUAccess, useHostAccess } from "../data";
import { t, useLang } from "../i18n";
import { LinkDot, useLinkStatus } from "../link";
import { setCUScreenMode } from "./channel/custream";
import { back as goBack, openChat } from "../route";
import { SaveCards, prefetchSaveCards } from "./channel/savecards";
import { openRoles } from "../rolesopen";
import { rolesBoardAhead } from "../libraries";
import { allReadItem, MenuItems, Rename, sessionActions, SideKey, useInboxData } from "../sidebar";
import { badge } from "../unread";
import { sessionTags } from "../colors";
import { PhoneIrKey } from "../irkey";
import { useListed, useListRow, useSession } from "../store";
import { isFar } from "../node";
import { useNodeRow } from "../noderows";
import { jeb } from "../fun";
import { agentName, cn, LogoLamp, MenuPortal, PopSurface, Tip, titleOf, untitled } from "../ui";
import { VoiceDock } from "../voice/dock";
import { ChannelCard } from "./channel/channelcard";
import { profileQ } from "./channel/gate";
import { useAhead } from "../prefetch";
import { useQueryClient } from "@tanstack/react-query";
import { Face, FaceStack, type StackMember } from "./channel/face";
import { isMulti, useRowLamp } from "./channel/lib";
import { ChannelPage } from "./channel/page";
import { CARD_POP } from "./channel/profilecard";
import { LogPanel } from "./channel/chatlogpanel";
import { TopRight } from "./channel/top";
import { useTimelineCtl, useTimelineOpen } from "./channel/timeline-ctl";
import { RecordBody, useRecord } from "./record";
import { showRecord } from "./recordopen";
export { StageLayer } from "./channel/stage";
import { barLink, barTimeline } from "../topbar";
import { usePx } from "./size";

/** sheet: on a phone, the sidebar's sheet is out this tall (sheet.tsx): the bottom stack sinks out
 *  under it. record: true opens the read-only TranscriptView for this session (its address,
 *  ?record=1; its keys in the chat open the record's window, recordwindow.tsx). */
export function ChatPage({ id, record, sheet = 0, asked, kidsAt, onSheet, onSide, onInbox }: { id: string; record?: boolean; sheet?: number; asked: boolean; kidsAt: boolean; onSheet?: () => void; onSide?: () => void; onInbox?: () => void }) {
  const farRow = useNodeRow(id);
  const row = useListRow(id) ?? farRow;
  const real = useSession(id);
  // A channel's live row (needs, agents, title) comes from the list/node stream; session:<id> is only a snapshot.
  const s = row?.channel ? row : (real ?? row);
  // Only a channel is a chat (kumo, 2026-12-06): a session's address (one kept from before,
  // ir:session/<id>), a subagent's, one running elsewhere is its record, read-only.
  // Keep Bar mounted across chat-to-chat switches so its frosted glass layer and top-right controls
  // never tear down or flash while only the keyed conversation body swaps underneath.
  const recordOnly = !!(record || (s && !s.channel));
  return (
    <div className="relative h-full overflow-clip">
      {recordOnly ? (
        <TranscriptView key={`record:${id}`} id={id} sheet={sheet} />
      ) : (
        <ChannelPage key={`channel:${id}`} id={id} sheet={sheet} record={showRecord} />
      )}
      <Bar s={s} asked={asked} kidsAt={kidsAt} onSheet={onSheet} onSide={onSide} onBack={record ? goBack : undefined} recordOnly={recordOnly} onInbox={onInbox} />
    </div>
  );
}

/** Minimal read-only transcript viewer for subagents, external (elsewhere) sessions, and inspecting
 *  an agent's raw session record (?record=1). Never touches channelLog or merging. Its record as
 *  the record's window draws it (record.tsx). */
function TranscriptView({ id, sheet = 0 }: { id: string; sheet?: number }) {
  useLang();
  const [chat] = useState(() => chatOf(id));
  const r = useRecord(id, chat);
  const { s, row, list, lost } = r;

  if (!s) {
    const gone = lost && list !== undefined && !row;
    return (
      <div className="relative h-full">
        {gone && <p className="g-fade m-0 pt-24 text-center text-sm text-ink-3">{t("chat.gone")}</p>}
      </div>
    );
  }

  const elsewhere = s.status === "elsewhere";
  const hasFooter = s.subagent || elsewhere;
  const bottomH = hasFooter ? 72 : 24;

  return (
    <div className="relative h-full">
      <RecordBody id={id} r={{ ...r, s }} top={64} bottom={bottomH} onJump={openChat} />
      {hasFooter && (
        <div inert={sheet > 0} className="g-sink absolute inset-x-0 bottom-0 z-10 px-2.5 pb-[max(14px,calc(env(safe-area-inset-bottom)+6px))] sm:px-5">
          <div data-pick-host className="chat-scope relative mx-auto max-w-(--chat-w)">
            {s.subagent ? (
              <div className="glass float rest flex h-12 items-center justify-center gap-1 rounded-[calc(20px*var(--s))] text-sm text-ink-3">
                {t("chat.subagent")}
                {s.parent && (
                  <button type="button" className="cursor-pointer text-ink-2 underline-offset-2 hover:underline" onClick={() => openChat(s.parent!)}>
                    {t("chat.subagentParent")}
                  </button>
                )}
              </div>
            ) : (
              <div className="glass float rest flex h-12 items-center justify-center rounded-[calc(20px*var(--s))] text-sm text-ink-3">{t("chat.elsewhere")}</div>
            )}
            <div data-pick-slot />
          </div>
        </div>
      )}
    </div>
  );
}

/** The top bar: optional back button (TranscriptView), the channel/agent face, the name, members
 *  and more. */
export const Bar = memo(function Bar({ s, asked, kidsAt, onSheet, onSide, onBack, recordOnly, onInbox }: { s?: Session; asked: boolean; kidsAt: boolean; onSheet?: () => void; onSide?: () => void; onBack?: () => void; recordOnly?: boolean; onInbox?: () => void }) {
  const far = !!s && isFar(s.id);
  // A node's channel: its agents' faces come from its row (ChannelAgent.avatar), never local list IDs.
  const row = useListRow(far ? undefined : s?.id);
  const of = s && (s.channel && row ? row : s);
  const lamp = useRowLamp(of, { live: true, asked, kidsAt });
  const listed = useListed(useMemo(() => (far ? undefined : of?.agents?.map((a) => a.session)), [of?.agents, far]));
  const faceOf = (a: NonNullable<Session["agents"]>[number], i: number): StackMember & { nick?: string } => ({
    id: a.session,
    nick: a.nick,
    agent: listed?.[i]?.agent ?? a.agent ?? s!.agent,
    ...(far || a.avatar ? { src: a.avatar ?? "" } : {}),
  });
  const stack = s && of && isMulti(of) ? of.agents!.map(faceOf) : undefined;
  const one = s && of?.agents?.length === 1 ? faceOf(of.agents[0]!, 0) : undefined;
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const renaming = !!s && renamingId === s.id;
  // Fade in only on a cold load when the first session arrives after the bar mounted empty; never
  // fade when switching between sessions.
  const cold = useRef(!s);
  const firstId = useRef<string | undefined>(undefined);
  if (!firstId.current && s) firstId.current = s.id;
  const late = cold.current && s?.id === firstId.current ? "g-fade" : "";
  const more = useRef<HTMLButtonElement>(null);
  // A guest sees only the channels it is in, where it adds agents and renames as a member does
  // (docs/access.md "成员"); its row's menu is its own (sessionActions).
  const full = useHostAccess();
  const canCU = useCUAccess();
  // Desktop ⋯ holds only the session's own actions and colour tags; no 新建会话 here (kumo, 2026-12-05).
  // A phone's ⋯ puts 待办 first, its count a mark on ⋯ (kumo #223: "把右上角的收件箱改成那个三个点
  // ... 加个那个右上角的角标就行"), then 小电脑, 模板与外观 and 全部已读 above them.
  const { n: needN, doneN } = useInboxData();
  const linkStatus = useLinkStatus();
  // The phone's: its words out where the link is not well, or always by 外观 (topbar.ts).
  const linkLong = barLink.use();
  const timelineKey = barTimeline.use();
  const linkOut = !!onSheet && (linkLong || linkStatus.abnormal);
  const mark = onInbox ? needN || doneN : 0;
  const qc = useQueryClient();
  useAhead(full && s && !s.channel && !s.subagent ? () => prefetchSaveCards(qc, s.id) : undefined, [qc, full, s?.id, s?.channel, s?.subagent]);
  const acts = s ? [...sessionActions(s, () => setRenamingId(s.id), full)] : [];
  return (
    <header data-app-drag className="glass absolute inset-x-0 top-0 z-20 shadow-[0_0.5px_0_var(--edge)]">
      <div className={cn("flex items-center", onSheet ? "h-10.5 gap-0.5 px-1.5" : "h-12 gap-1 pr-2 pl-2 pointer-coarse:h-13")}>
        <div className={cn("flex min-w-0 flex-1 items-center", onSheet ? "gap-1" : "gap-2.5 pl-2")}>
          {/* At the window's left edge (a phone's, the sidebar shut): what of the window stands
              over it in the app (appkey.tsx AppLead). */}
          {(onSheet || onSide) && <AppLead />}
          {onBack && (
            <button type="button" aria-label={t("nav.back")} onClick={onBack} className={cn("g-press -ml-1 grid shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink", onSheet ? "h-9 w-8" : "size-8 pointer-coarse:size-10")}>
              <ArrowLeft size={17} />
            </button>
          )}
          {/* A phone's [Ir]: locked to the exact same 14px left inset as Home's [Ir] (px-1.5 + ml-0.5 + p-1.5)
              so switching between Home and any Chat keeps the Ir mark pixel-stationary. Healthy link
              status collapses into a 6px corner dot on [Ir] to save ~40px for the channel title. */}
          {onSheet && !onBack && (
            <PhoneIrKey home={false} className="relative ml-0.5 grid shrink-0 place-items-center p-1.5">
              {!linkOut && (
                <span
                  aria-label={linkStatus.label}
                  title={linkStatus.label}
                  className={cn("pointer-events-none absolute right-1 bottom-1 size-1.5 rounded-full transition-colors duration-(--dur-2)", linkStatus.tone)}
                  style={{ boxShadow: "0 0 0 1.5px var(--paper)" }}
                />
              )}
            </PhoneIrKey>
          )}
          {s && (
            <>
              {/* A computer's with the sidebar shut (kumo, 2026-11-26): [Ir] as on a phone, where the
                  sidebar's head has it (both 16px in, a 48px strip), so it stays put as it is pressed. */}
              {!onSheet && !onBack && onSide && <SideKey label={t("nav.unshut")} onClick={onSide} />}
              <Tip label={stack ? stack.map((a) => a.nick).join(" · ") : `${agentName(one?.agent ?? s.agent)} · ${lamp.told}`} side="bottom">
                <FaceKey s={of!} status={lamp.status} asked={asked} kidsAt={kidsAt} stack={stack} one={one} compact={!!onSheet} className={late} />
              </Tip>
              {renaming ? (
                <span className="min-w-0 flex-1">
                  <Rename s={s} done={() => setRenamingId(null)} className="h-7 font-semibold" />
                </span>
              ) : (
                <h1 className={cn("m-0 min-w-0 truncate text-base font-semibold", late, untitled(s) ? "text-ink-3" : jeb(titleOf(s)))} onDoubleClick={() => setRenamingId(s.id)}>
                  {titleOf(s)}
                </h1>
              )}
            </>
          )}
          {/* On a phone, healthy link status sits as a corner dot on [Ir]; expand the label when abnormal or asked to (topbar.ts). */}
          {linkOut && <LinkDot className="shrink-0" />}
          {onSide && (
            <span className="flex shrink-0">
              <LinkDot className="shrink-0" />
            </span>
          )}
        </div>
        {onSheet && <VoiceDock side="bottom" />}
        {s && !recordOnly && <TopRight id={s.id} />}
        {s && !recordOnly && (!onSheet || timelineKey) && <TimelineBarKey channel={s.id} late={late} phone={!!onSheet} />}
        {!s && !onSheet && <span aria-hidden className="size-8 shrink-0 pointer-coarse:size-10" />}
        {s && (!onSheet || onInbox) && (
          <span className="relative grid">
            <Menu.Root>
              <Tip label={t("top.more")} side="bottom">
                <Menu.Trigger
                  render={
                    <button ref={more} type="button" aria-label={mark ? `${t("top.more")}, ${t("nav.inbox")} ${badge(mark)}` : t("top.more")} className={cn("g-press relative grid place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked", onSheet ? "h-9 w-8" : "size-8 pointer-coarse:size-10", late)}>
                      <Ellipsis size={17} />
                      {mark > 0 && (
                        <span className={cn("g-pop absolute top-0 right-0 grid h-3.5 min-w-3.5 place-items-center rounded-full px-0.75 text-[length:calc(9px*var(--s))] leading-none font-semibold tabular-nums", needN ? "bg-need" : "bg-ink-2 text-on-ink")} style={{ color: needN ? "rgb(255 255 255 / 0.92)" : undefined, boxShadow: "0 0 0 1.5px var(--row-bg, var(--paper))" }}>
                          {badge(mark)}
                        </span>
                      )}
                    </button>
                  }
                />
              </Tip>
              <MenuPortal>
                <Menu.Positioner side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
                  <BarMoreItems
                    s={s}
                    recordOnly={recordOnly}
                    onSheet={onSheet}
                    onInbox={onInbox}
                    needN={needN}
                    canCU={canCU}
                    far={far}
                    full={full}
                    acts={acts}
                  />
                </Menu.Positioner>
              </MenuPortal>
            </Menu.Root>
          </span>
        )}
        {s && !recordOnly && <LogPanel channel={s.id} more={more} />}
        <AppKey />
        <WinKeys />
      </div>
    </header>
  );
});

const TimelineBarKey = memo(function TimelineBarKey({ channel, late, phone }: { channel: string; late: string; phone: boolean }) {
  useLang();
  const ctl = useTimelineCtl(channel);
  const open = useTimelineOpen(channel);
  if (!ctl) return null;
  return (
    <Tip label={t(open ? "timeline.close" : "timeline.open")} side="bottom">
      <button
        type="button"
        data-timeline-key=""
        aria-label={t(open ? "timeline.close" : "timeline.open")}
        aria-pressed={open}
        onPointerEnter={ctl.prefetch}
        onFocus={ctl.prefetch}
        onClick={ctl.toggle}
        className={cn(
          "g-press grid shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink",
          phone ? "h-9 w-8" : "size-8 pointer-coarse:size-10",
          open && "g-picked text-ink",
          late,
        )}
      >
        <History size={16} />
      </button>
    </Tip>
  );
});

function BarMoreItems({
  s,
  recordOnly,
  onSheet,
  onInbox,
  needN,
  canCU,
  far,
  full,
  acts,
}: {
  s: Session;
  recordOnly?: boolean;
  onSheet?: () => void;
  onInbox?: () => void;
  needN: number;
  canCU: boolean;
  far: boolean;
  full: boolean;
  acts: ReturnType<typeof sessionActions>;
}) {
  useLang();
  const channel = onSheet && !recordOnly ? s.id : undefined;
  const timelineCtl = useTimelineCtl(channel);
  const timelineOpen = useTimelineOpen(channel);
  const lead = [
    ...(onInbox ? [{ icon: <Inbox size={15} />, label: needN ? `${t("nav.inbox")} ${badge(needN)}` : t("nav.inbox"), run: onInbox }] : []),
    ...(onSheet
      ? [
          ...(timelineCtl ? [{ icon: <History size={15} />, label: t(timelineOpen ? "timeline.close" : "timeline.open"), ahead: timelineCtl.prefetch, run: timelineCtl.toggle }] : []),
          ...(canCU && !far ? [{ icon: <Monitor size={15} />, label: t("stage.cu"), run: () => setCUScreenMode(s.id, "open") }] : []),
          ...(full ? [{ icon: <VenetianMask size={15} />, label: t("settings.roles"), ahead: rolesBoardAhead, run: () => openRoles() }] : []),
          allReadItem(),
        ]
      : []),
  ];
  return (
    <MenuItems lead={lead} items={acts} tags={sessionTags(s, full)} className="min-w-56" paged>
      {full && !s.channel && !s.subagent && <SaveCards session={s.id} />}
    </MenuItems>
  );
}

/** The channel's face before the title, pressed: its card in a popover out of the face. Without
 *  a face of its own, its agents' (one's, or several stacked). */
export function FaceKey({ s, status, asked, kidsAt, stack, one, compact, className, ...rest }: { s: Session; status: Status; asked: boolean; kidsAt: boolean; stack?: StackMember[]; one?: StackMember; compact?: boolean } & ComponentProps<"button">) {
  const px = usePx("ui");
  const [openId, setOpenId] = useState<string | null>(null);
  const open = openId === s.id;
  const prevId = useRef(s.id);
  const switched = prevId.current !== s.id;
  useLayoutEffect(() => {
    prevId.current = s.id;
  }, [s.id]);
  // Its card's profile asked ahead (idle, pointed at, pressed): the card whole as it opens.
  const qc = useQueryClient();
  const get = () => void qc.prefetchQuery({ ...profileQ(s.id), staleTime: 5_000 });
  useAhead(get, [s.id]);
  const fallback = stack ? <FaceStack members={stack} size={px(18)} /> : one ? <Face id={one.id} agent={one.agent} src={one.src} size={px(18)} /> : undefined;
  const face = <LogoLamp agent={one?.agent ?? s.agent} status={status} size={px(18)} still={switched} mark={<Face key={s.id} id={s.id} agent={one?.agent ?? s.agent} size={px(18)} channel none={fallback} />} />;
  return (
    <Popover.Root open={open} onOpenChange={(o) => setOpenId(o ? s.id : null)}>
      <Popover.Trigger
        render={
          <button
            {...rest}
            onPointerEnter={(e) => (get(), rest.onPointerEnter?.(e))}
            onPointerDown={(e) => (get(), rest.onPointerDown?.(e))}
            onFocus={(e) => (get(), rest.onFocus?.(e))}
            type="button"
            aria-label={titleOf(s)}
            className={cn("face-c g-press grid shrink-0 place-items-center rounded-face hover:g-picked data-popup-open:g-picked", compact ? "-m-0.5 p-0.5" : "-m-1 p-1", className)}>
            {face}
          </button>
        }
      />
      <PopSurface className={CARD_POP}>
        <ChannelCard id={s.id} agent={one?.agent ?? s.agent} asked={asked} kidsAt={kidsAt} done={() => setOpenId(null)} />
      </PopSurface>
    </Popover.Root>
  );
}
