// What a message's menu does to it besides 引用 and 复制 (docs/channels.md "表情" "撤回"): at
// its foot, one row of the emoji pressed lately ending in 更多 (its icon), the whole table in a
// menu of its own (kumo, 2026-11-25: three rows made one, at the foot); over that row, 撤回
// (pressed once it turns red, the second press takes the message back for everyone).
// Under the message, its reactions: each emoji with how many put it on, yours marked; the emoji
// pressed puts yours on or takes it off, the count (or a long press, a right click) shows who.
import { Menu } from "@base-ui/react/menu";
import { Popover } from "@base-ui/react/popover";
import { Bookmark, BookmarkMinus, SmilePlus, Undo2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { sat } from "../api/client";
import { useApps, useMe } from "../data";
import { t } from "../i18n";
import { rowIn, useList } from "../store";
import { errText, toast } from "../toast";
import { Avatar, cn, own, PopSurface, useLongPress, MenuPortal, MENU_ITEM, MENU_KEY, MENU_LABEL } from "../ui";
import { mark, useMarked } from "./channel/chatlog";
import { AgentPic, Face } from "./channel/face";
import { loginID, personPattern, who } from "../who";
import { BotMenuItem } from "../botwork";
import { acts } from "./copyable";
import { EMOJI, recentEmoji, ROW, usedEmoji } from "./emoji";
import { refOf, useBlockSeq, useReactions, type BlockOf, type ReactionSum, type Reactor } from "./reactions";

export { reactionLine, recalls } from "./reactions";

/** A message as what may be done to it: in channel, its number (seq) or, a block of the channel's
 *  own session's record, the block (key: its place, or a person's input); may: the one looking
 *  is one of the channel's people (it speaks there, so it reacts and takes back). side: under a
 *  bubble with a face beside it (left, right), its reactions under the bubble. */
export type Act = { botTask?: boolean; channel: string; seq?: number; key?: BlockOf; may: boolean; side?: "left" | "right" };

const ITEM = MENU_ITEM;
const POPUP = "g-unfold glass thick float rounded-lg text-ink outline-none";

/** act's number, as given or as its block is known; and what the server is to be told it is by. */
function useTarget(act: Act): { seq?: number; id: string } {
  const known = useBlockSeq(act.channel, act.seq ? undefined : act.key);
  const seq = act.seq ?? known;
  return { seq, id: seq ? String(seq) : act.key ? refOf(act.channel, act.key) : "" };
}

/** Whether user is the one looking: its login (this machine's page is the owner's). */
function useMine(): (u: Reactor) => boolean {
  const me = useMe().data;
  return (u) => !!me?.id && u.id === me.id;
}

/** Puts the one looking's emoji on message id of channel (its number, or what it is from: an
 *  input's id, "b:<session>:<at>"), or takes it off (on: it has it now): Satori's reactions. */
function toggle(act: Act, id: string, emoji: string, on: boolean) {
  usedEmoji(emoji);
  void sat(on ? "reaction.delete" : "reaction.create", { channel_id: act.channel, message_id: id, emoji_id: emoji }).catch(failed);
}
const failed = (e: unknown) => void toast(errText(e), { error: true });

/** The menu's foot: one row, the emoji pressed lately and 更多's icon at its end. */
export function ReactRows({ act }: { act: Act }) {
  const { seq, id } = useTarget(act);
  const list = useReactions(act.channel, seq);
  const mine = useMine();
  const [recent] = useState(recentEmoji);
  if (!act.may || !id) return null;
  const has = (e: string) => list.some((r) => r.emoji === e && r.users.some(mine));
  const key = (e: string) => (
    <Menu.Item key={e} onClick={() => toggle(act, id, e, has(e))} aria-label={e} aria-pressed={has(e)} className={cn(MENU_KEY, "text-md leading-none", has(e) && "g-picked-in")}>
      {e}
    </Menu.Item>
  );
  return (
    <>
      <div className="mx-1 my-1 border-t border-edge" />
      <div className="grid grid-cols-6 justify-items-center">
        {recent.slice(0, ROW - 1).map(key)}
        <Menu.SubmenuRoot>
          <Menu.SubmenuTrigger aria-label={t("top.more")} className={`${MENU_KEY} text-ink-2`}>
            <SmilePlus size={17} />
          </Menu.SubmenuTrigger>
          <MenuPortal>
            <Menu.Positioner className="z-50" sideOffset={4} collisionPadding={8}>
              <Menu.Popup className={cn(POPUP, "no-bar max-h-[min(calc(360px*var(--s)),var(--available-height))] w-[min(calc(300px*var(--s)),calc(100vw-16px))] overflow-y-auto p-1.5")}>
                {EMOJI.map((g, i) => (
                  <div key={g.key} className={cn("grid grid-cols-8 justify-items-center", i > 0 && "mt-1 border-t border-edge pt-1")}>
                    {g.list.map(key)}
                  </div>
                ))}
              </Menu.Popup>
            </Menu.Positioner>
          </MenuPortal>
        </Menu.SubmenuRoot>
      </div>
    </>
  );
}

/** The menu's 加书签 (chatlog.ts), one's own, and its 撤回: pressed once, red and 确认撤回, the menu staying open; again, the message is
 *  taken back for everyone (docs/前端设计规范.md "确认在原处"). */
export function RecallItem({ act }: { act: Act }) {
  const { id, seq } = useTarget(act);
  const [armed, setArmed] = useState(false);
  const marked = useMarked(act.channel, seq);
  const markItem = seq ? (
    <Menu.Item onClick={() => void mark(act.channel, seq, !marked).catch(failed)} className={ITEM}>
      <span className="text-ink-2">{marked ? <BookmarkMinus size={15} /> : <Bookmark size={15} />}</span>
      {t(marked ? "log.unmark" : "log.mark")}
    </Menu.Item>
  ) : null;
  if (!act.may || !id) return markItem;
  return (
    <>
    {markItem}
    {act.botTask && !!act.seq && <BotMenuItem seq={act.seq} />}
    <Menu.Item
      closeOnClick={armed}
      onClick={() => (armed ? void sat("message.delete", { channel_id: act.channel, message_id: id }).catch(failed) : setArmed(true))}
      className={cn(ITEM, armed && "text-err")}
    >
      <span className={armed ? "text-err" : "text-ink-2"}>
        <Undo2 size={15} />
      </span>
      {armed ? t("msg.recallSure") : t("msg.takeBack")}
    </Menu.Item>
    </>
  );
}

/** The reactions under a message: none, nothing (the place they take slides open as the first
 *  comes, shut as the last goes, docs/前端设计规范.md "出现、消失都要动画"). Under the words or the
 *  bubble, not riding its edge: a key has no ground of its own to ride it with. */
export function Reactions({ act }: { act: Act }) {
  const { seq, id } = useTarget(act);
  const list = useReactions(act.channel, seq);
  const mine = useMine();
  // What was there stays while it shuts; what came with the message is there at once, what
  // comes later slides open.
  const last = useRef<ReactionSum[]>(list);
  if (list.length) last.current = list;
  const shown = list.length ? list : last.current;
  const [open, setOpen] = useState(list.length > 0);
  useEffect(() => {
    if (!list.length) return setOpen(false);
    const f = requestAnimationFrame(() => setOpen(true));
    return () => cancelAnimationFrame(f);
  }, [list.length > 0]);
  if (!shown.length) return null;
  // Clip the extra shadow space to the shrinking row so no part of the last chip stays visible.
  const expanded = open && list.length > 0;
  return (
    <div className={cn("g-reveal relative", !expanded && "overflow-y-clip")} data-open={expanded ? "" : undefined} inert={!expanded || undefined} aria-hidden={!expanded || undefined}>
      {/* The clip the row slides open in reaches past the chips by their shadow (--picked-shadow:
          7px aside, 11px down), given back in margins so nothing moves; it takes no press itself
          (it lies over the next row's top). Cut at the chip's own edge before (kumo, 2026-12-04). */}
      <div className="pointer-events-none -mx-2 -mb-3 min-h-0 overflow-hidden px-2 pb-3">
        <div className={cn("flex flex-wrap gap-1 pt-1 *:pointer-events-auto", act.side === "left" && "pl-11.5", act.side === "right" && "justify-end pr-11.5")}>
          {shown.map((r) => (
            <Chip key={r.emoji} r={r} on={r.users.some(mine)} press={act.may && id ? () => toggle(act, id, r.emoji, r.users.some(mine)) : undefined} />
          ))}
        </div>
      </div>
    </div>
  );
}

/** One emoji under a message, a menu's item (MENU_ITEM) as the menu's own keys are, yours picked
 *  as there (kumo, 2026-12-01: the menu's row, the reactions and who put them on were three looks;
 *  no grey ground, docs/前端设计规范.md "不变灰"): pressed, yours on or off; its count (a long
 *  press, a right click on it) shows who put it on, a menu's label and rows. */
function Chip({ r, on, press }: { r: ReactionSum; on: boolean; press?: () => void }) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLSpanElement>(null);
  const lp = useLongPress(() => setOpen(true));
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <span
        ref={box}
        {...lp}
        // The message's own long press is not this one's.
        onPointerDown={(e) => (e.stopPropagation(), lp.onPointerDown(e))}
        onContextMenu={(e) => {
          e.stopPropagation();
          if (lp.onContextMenu(e) || !own(e)) return;
          e.preventDefault();
          setOpen(true);
        }}
        className={cn(MENU_ITEM, "g-fade w-fit [-webkit-touch-callout:none]", on ? "g-picked text-ink" : "text-ink-3 hover:g-picked")}
      >
        <button type="button" disabled={!press} onClick={press} aria-label={r.emoji} aria-pressed={on} className="g-press h-full leading-none">
          {r.emoji}
        </button>
        <button type="button" onClick={() => setOpen(true)} aria-label={`${r.emoji} ${r.count}`} className="h-full tabular-nums">
          {r.count}
        </button>
      </span>
      <PopSurface anchor={box.current} still align="start" className="no-bar max-h-[min(calc(360px*var(--s)),var(--available-height))] min-w-44 overflow-y-auto p-1">
        <div className={MENU_LABEL}>
          {r.emoji} {r.count}
        </div>
        {r.users.map((u) => (
          <div key={u.id} className={MENU_ITEM}>
            <ReactorFace u={u} />
            <span className="min-w-0 flex-1 truncate">{u.name || u.id}</span>
          </div>
        ))}
      </PopSurface>
    </Popover.Root>
  );
}

/** Who put an emoji on: an agent's own face, a login's avatar; Iridium's mark for the host. */
function ReactorFace({ u }: { u: Reactor }) {
  const list = useList();
  const d = useApps().data;
  const w = who(u);
  if (w.kind === "agent") {
    const s = w.node ? undefined : rowIn(list, w.session);
    return (
      <span className="grid size-5 shrink-0 place-items-center rounded-face g-disc">
        {w.node ? <AgentPic member={w.id} size={20} logo={13} /> : <Face id={w.session!} agent={s?.agent ?? "claude"} size={20} logo={13} />}
      </span>
    );
  }
  const login = d?.logins.find((l) => loginID(l) === u.id);
  return <Avatar src={login?.avatar} name={u.name || login?.name || u.id} size={20} pattern={personPattern(u.id)} />;
}

acts.Top = ReactRows;
acts.Foot = RecallItem;
acts.Under = Reactions;
