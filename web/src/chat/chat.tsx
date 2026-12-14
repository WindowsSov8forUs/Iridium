// The chat pane: a channel (0, 1, or several agents) is drawn by ChannelPage, backed by its log
// alone. A session is no chat: its address (a subagent's, one elsewhere, ?record=1, an old link)
// is its record, read-only (TranscriptView).
import { Menu } from "@base-ui/react/menu";
import { Popover } from "@base-ui/react/popover";
import { ArrowLeft, BarChart3, Ellipsis, Gamepad2, House, IdCard, Settings } from "lucide-react";
import { memo, useLayoutEffect, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { AppKey, WinKeys } from "../appkey";
import { chatOf } from "../chats";
import type { Session } from "../api/types.gen";
import { useHostAccess } from "../data";
import { t, useLang } from "../i18n";
import { LinkDot } from "../link";
import { back as goBack, go, openChat, openUsage } from "../route";
import { openRoles } from "../rolesopen";
import { rolesBoardAhead } from "../roles";
import { agentsItem } from "../agentsopen";
import { allReadItem, MenuItems, Rename, sessionActions, SideKey } from "../sidebar";
import { sessionTags } from "../colors";
import { PhoneIrKey } from "../irkey";
import { useList, useSession } from "../store";
import { isFar } from "../node";
import { useNodeRow } from "../noderows";
import { jeb } from "../fun";
import { agentName, cn, lampOf, LogoLamp, MenuPortal, PopSurface, sessionStatusText, Tip, titleOf, untitled } from "../ui";
import { VoiceDock } from "../voice/dock";
import { openGame } from "../game/open";
import { ChannelCard } from "./channel/channelcard";
import { profileQ } from "./channel/gate";
import { useAhead } from "../prefetch";
import { useQueryClient } from "@tanstack/react-query";
import { Face, FaceStack, type StackMember } from "./channel/face";
import { isMulti } from "./channel/lib";
import { ChannelPage } from "./channel/page";
import { CARD_POP } from "./channel/profilecard";
import { TopRight } from "./channel/top";
import { RecordBody, useRecord } from "./record";
import { showRecord } from "./recordopen";
import { usePx } from "./size";

/** sheet: on a phone, the sidebar's sheet is out this tall (sheet.tsx): the bottom stack sinks out
 *  under it. record: true opens the read-only TranscriptView for this session (its address,
 *  ?record=1; its keys in the chat open the record's window, recordwindow.tsx). */
export function ChatPage({ id, record, sheet = 0, onSheet, onMe, onSide, inbox }: { id: string; record?: boolean; sheet?: number; onSheet?: () => void; onMe?: () => void; onSide?: () => void; inbox?: ReactNode }) {
  const list = useList();
  const farRow = useNodeRow(id);
  const row = list?.find((x) => x.id === id) ?? farRow;
  const real = useSession(id);
  const s = real ?? row;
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
      <Bar s={s} onSheet={onSheet} onMe={onMe} onSide={onSide} onBack={record ? goBack : undefined} recordOnly={recordOnly} inbox={inbox} />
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
export const Bar = memo(function Bar({ s, onSheet, onMe, onSide, onBack, recordOnly, inbox }: { s?: Session; onSheet?: () => void; onMe?: () => void; onSide?: () => void; onBack?: () => void; recordOnly?: boolean; inbox?: ReactNode }) {
  const list = useList();
  const far = !!s && isFar(s.id);
  // A node's channel: its agents' faces come from its row (ChannelAgent.avatar), never local list IDs.
  const of = s ? (far ? s : (list?.find((x) => x.id === s.id) ?? s)) : undefined;
  const faceOf = (a: NonNullable<Session["agents"]>[number]): StackMember & { nick?: string } => ({
    id: a.session,
    nick: a.nick,
    agent: (far ? undefined : list?.find((x) => x.id === a.session)?.agent) ?? a.agent ?? s!.agent,
    ...(far || a.avatar ? { src: a.avatar ?? "" } : {}),
  });
  const stack = s && of && isMulti(of) ? of.agents!.map(faceOf) : undefined;
  const one = s && of?.agents?.length === 1 ? faceOf(of.agents[0]!) : undefined;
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
  // (docs/api.md "身份"); its row's menu is its own (sessionActions).
  const full = useHostAccess();
  // 返回首页 first (kumo, 2026-12-08); no 新建会话 here (kumo, 2026-12-05).
  const lead = [
    { icon: <House size={15} />, label: t("nav.home"), run: () => go({ name: "home" }) },
    ...(onMe ? [{ icon: <Settings size={15} />, label: t("nav.me"), run: onMe }] : []),
    { icon: <BarChart3 size={15} />, label: t("usage.title"), run: () => openUsage() },
    agentsItem(),
    ...(full ? [{ icon: <IdCard size={15} />, label: t("role.title"), ahead: rolesBoardAhead, run: () => openRoles() }] : []),
    allReadItem(),
    { icon: <Gamepad2 size={15} />, label: t("game.open"), run: openGame },
  ];
  const acts = s ? [...sessionActions(s, () => setRenamingId(s.id), full)] : [];
  return (
    <header data-app-drag className="glass absolute inset-x-0 top-0 z-20 shadow-[0_0.5px_0_var(--edge)]">
      <div className={cn("flex h-12 items-center pointer-coarse:h-13", onSheet ? "gap-0.5 px-1.5" : "gap-1 pr-2 pl-2")}>
        <div className={cn("flex min-w-0 flex-1 items-center", onSheet ? "gap-1" : "gap-2.5 pl-2")}>
          {onBack && (
            <button type="button" aria-label={t("nav.back")} onClick={onBack} className="g-press -ml-1 grid size-8 shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink pointer-coarse:size-10">
              <ArrowLeft size={17} />
            </button>
          )}
          {/* A phone's [Ir]: locked to the exact same 14px left inset as Home's [Ir] (px-1.5 + ml-0.5 + p-1.5)
              so switching between Home and any Chat keeps the Ir mark pixel-stationary. */}
          {onSheet && !onBack && <PhoneIrKey home={false} className="ml-0.5 grid shrink-0 place-items-center p-1.5" />}
          {s && (
            <>
              {/* A computer's with the sidebar shut (kumo, 2026-11-26): [Ir] as on a phone, where the
                  sidebar's head has it (both 16px in, a 48px strip), so it stays put as it is pressed. */}
              {!onSheet && !onBack && onSide && <SideKey label={t("nav.unshut")} onClick={onSide} />}
              <Tip label={stack ? stack.map((a) => a.nick).join(" · ") : `${agentName(one?.agent ?? s.agent)} · ${sessionStatusText(s)}`} side="bottom">
                <FaceKey s={s} stack={stack} one={one} compact={!!onSheet} className={late} />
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
          {/* A phone's link, after the name (kumo, 2026-11-25): its round trip grows and shrinks
              out of the name's room, the keys at the right staying where they are. */}
          {onSheet && <LinkDot className="shrink-0" />}
          {onSide && (
            <span className="flex shrink-0">
              <LinkDot className="shrink-0" />
            </span>
          )}
        </div>
        {onSheet && <VoiceDock side="bottom" />}
        {s && !recordOnly && <TopRight id={s.id} />}
        {!s && !onSheet && <span aria-hidden className="size-8 shrink-0 pointer-coarse:size-10" />}
        {/* A phone's 待办 (otae-c, 2026-12-08): anchored at top-right now that ⋯ is gone on phone. */}
        {inbox && <span className={cn("grid shrink-0", late)}>{inbox}</span>}
        {s && !onSheet && (
          <span className="relative grid">
            <Menu.Root>
              <Tip label={t("top.more")} side="bottom">
                <Menu.Trigger
                  render={
                    <button ref={more} type="button" aria-label={t("top.more")} className={cn("g-press grid size-8 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink data-popup-open:g-picked pointer-coarse:size-10", late)}>
                      <Ellipsis size={17} />
                    </button>
                  }
                />
              </Tip>
              <MenuPortal>
                <Menu.Positioner side="bottom" align="end" sideOffset={6} collisionPadding={8} className="z-50">
                  <MenuItems lead={lead} items={acts} tags={sessionTags(s, full)} className="min-w-56" paged />
                </Menu.Positioner>
              </MenuPortal>
            </Menu.Root>
          </span>
        )}
        <AppKey />
        <WinKeys />
      </div>
    </header>
  );
});

/** The channel's face before the title, pressed: its card in a popover out of the face. Without
 *  a face of its own, its agents' (one's, or several stacked). */
export function FaceKey({ s, stack, one, compact, className, ...rest }: { s: Session; stack?: StackMember[]; one?: StackMember; compact?: boolean } & ComponentProps<"button">) {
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
  const face = <LogoLamp agent={one?.agent ?? s.agent} status={lampOf(s)} size={px(18)} still={switched} mark={<Face key={s.id} id={s.id} agent={one?.agent ?? s.agent} size={px(18)} channel none={fallback} />} />;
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
        <ChannelCard id={s.id} agent={one?.agent ?? s.agent} />
      </PopSurface>
    </Popover.Root>
  );
}
