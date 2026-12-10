// Something with a menu of its own at a right click or a long press (a reply, a file): 引用 where
// it may be answered (a channel's message), 复制; 折叠 or 展开 on a message that folds
// (foldstate.ts FoldMenu). A right click on words chosen keeps the browser's menu (chosen before
// the press: WebKit chooses the word under the pointer as it goes down). A message of a
// channel (act) has more (react.tsx, which the chat loads and puts in acts; a public link's page
// has none of it): the emoji to react with at the top, 撤回 at the foot, its reactions under it.
// 选择文字 where a finger pressed last, or in the phone's layout, on a message with a speaker
// (who): its words picked in place (picktext.tsx). Where it may be answered (kumo, 2026-12-03,
// reply-lib.ts): a mouse's double click beside its words quotes it, as 引用 does (one on its words,
// in their blocks, moved, or choosing words, never: kumo, 2026-12-08); in the phone's layout, so
// does a swipe to the left, the message following the finger, 引用's mark at its right. Both off
// with 快捷引用 (quickquote.ts). Copied words are copytext.ts's.
import { Menu } from "@base-ui/react/menu";
import { Copy, FoldVertical, ListChecks, PencilLine, Reply, TextSelect, UnfoldVertical } from "lucide-react";
import { createContext, useContext, useRef, useState, type ComponentType, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { FoldMenu } from "./foldstate";
import { t } from "../i18n";
import { toast } from "../toast";
import { caretAt, cn, lastTouched, own, useEver, useLongPress, useMedia, usePointAnchor, MenuPortal, MENU_ITEM, PHONE } from "../ui";
import { PickText, pickingText } from "./picktext";
import { offerPickText } from "./picktext-lib";
import { doubleQuotes, FIRE, inWords, STILL, swipeFires, swipeShift, swipeWay } from "./reply-lib";
import { useQuickQuote } from "../quickquote";
import "./copytext"; // the conversation's copy (onCopy), registered here alone
import { onBlank, PICK_SEQ } from "./channel/pickblank";
import type { Act } from "./react";

/** What a channel's message has besides, once react.tsx is loaded. */
export const acts: { Top?: ComponentType<{ act: Act }>; Foot?: ComponentType<{ act: Act }>; Under?: ComponentType<{ act: Act }> } = {};

const ITEM =
  MENU_ITEM;

/** Messages picked to forward (kumo, 2026-12-01: 多选转发; chat/channel/page.tsx): on, a press on
 *  a channel's message picks it or puts it back, a plate under its run (pickplates.tsx), its own
 *  keys and menu not pressed; start, from a message's menu (多选), it the first picked. */
export type Pick = { on: boolean; has: (n: number) => boolean; toggle: (n: number) => void; start: (n: number) => void };
export const Picking = createContext<Pick | null>(null);


/** Whether a finger down at el is on something of the message (within) that scrolls across (a wide
 *  table, a long line of code): a swipe there is its scroll, not 引用's (kumo, 2026-12-05: both
 *  went at once, the message shaking under the table). */
function scrollsAcross(el: EventTarget, within: Element): boolean {
  for (let x = el instanceof Element ? el : null; x && x !== within; x = x.parentElement) {
    if (x.scrollWidth > x.clientWidth + 1 && /auto|scroll/.test(getComputedStyle(x).overflowX)) return true;
  }
  return false;
}

/** children with 复制 (copy) in a menu of their own, and 引用 (quote) first given quote; with
 *  nothing to copy, children alone. who: a message's speaker's name (data-said: its words may be
 *  picked, 选择文字, and copied under it with others'). */
export function Copyable({ copy, children, className, quote, edit, act, who }: { copy?: string; children: ReactNode; className?: string; quote?: () => void; edit?: () => void; act?: Act; who?: string }) {
  const [at, setAt] = useState<{ x: number; y: number } | null>(null);
  const down = useRef({ x: 0, y: 0 });
  // Words chosen before the right button went down: WebKit (Safari, the desktop app on a Mac)
  // chooses the word under it first, and that one is no choice of the user's.
  const chose = useRef(false);
  const pickOn = useRef(false);
  const self = useRef<HTMLDivElement>(null);
  // The place in the words the press was at, taken as it was held (the menu over it after).
  const caret = useRef<{ node: Node; offset: number } | null>(null);
  const [picks, setPicks] = useState<{ x: number; y: number } | null>(null);
  const lp = useLongPress(() => pickOn.current || ((caret.current = caretAt(down.current.x, down.current.y)), setAt(down.current)), { suppressTouchClick: true });
  const fold = useContext(FoldMenu);
  const pick = useContext(Picking);
  const ever = useEver(at !== null);
  // A finger's swipe to the left (reply-lib.ts): where it went down, which way it went, how far
  // across; 引用's mark at the message's right while it is swiped; a click that follows let go.
  const phone = useMedia(PHONE);
  const swipe = useRef<{ id: number; x: number; y: number; way: "swipe" | "other" | null; dx: number } | null>(null);
  const [mark, setMark] = useState<{ x: number; y: number } | null>(null);
  const markEl = useRef<HTMLSpanElement>(null);
  const swiped = useRef(0);
  const quick = useQuickQuote();
  // A double click: what pressed last (a mouse, a finger), where its first press was.
  const pointer = useRef("mouse");
  const first = useRef<{ x: number; y: number } | null>(null);
  if (copy === undefined) return <div className={className}>{children}</div>;
  const anchor = usePointAnchor(at);
  const seq = act?.seq;
  const picking = !!pick?.on && seq !== undefined;
  pickOn.current = picking;
  const swipes = phone && !!quote && !picking && quick;
  /** Whether a press is beside the words, at its target: blank (no key, no letter under it) and in
   *  none of the words' own blocks (reply-lib.ts inWords). */
  const beside = (e: React.MouseEvent) => {
    const el = e.target instanceof Element ? e.target : null;
    return !!el && !!quote && !picking && !pickingText() && onBlank(el, e.clientX, e.clientY) && !inWords(el, self.current);
  };
  const moved = (e: React.MouseEvent) => (first.current ? Math.hypot(e.clientX - first.current.x, e.clientY - first.current.y) : 0);
  const letGo = (e: React.PointerEvent, fire: boolean) => {
    const sw = swipe.current;
    if (sw?.id !== e.pointerId) return;
    swipe.current = null;
    if (sw.way !== "swipe") return;
    const el = self.current;
    if (el) (el.style.transition = "translate var(--dur-2) var(--ease-spring)"), (el.style.translate = "");
    if (markEl.current) (markEl.current.style.transition = "opacity var(--dur-1) var(--ease-out)"), (markEl.current.style.opacity = "0");
    setTimeout(() => setMark(null), 200);
    swiped.current = Date.now();
    // Quoted in the release itself: the composer's focus in it brings up the keyboard.
    if (fire && swipeFires(sw.dx)) quote?.();
  };
  return (
    <>
      <div
        ref={self}
        data-said={who}
        {...(pick && seq !== undefined ? { [PICK_SEQ]: seq } : {})}
        // Picked: on its plate (pickplates.tsx), its bubble white (styles.css).
        data-picked={(picking && pick.has(seq)) || undefined}
        // Picking: the whole message a key, its padding over its margin so nothing moves.
        className={cn(className, picking && "relative -m-1.5 cursor-pointer rounded-lg p-1.5 select-none", swipes && "touch-pan-y touch-pinch-zoom [html[data-picktext]_&]:touch-auto")}
        {...lp}
        onMouseDown={(e) => {
          if (e.detail <= 1) first.current = { x: e.clientX, y: e.clientY };
          // The second press of a double click that quotes chooses no word there.
          else if (quick && pointer.current === "mouse" && moved(e) <= STILL && beside(e)) e.preventDefault();
        }}
        onDoubleClick={(e) => {
          const chose = !!getSelection()?.toString().trim();
          if (doubleQuotes({ on: quick, mouse: pointer.current === "mouse", blank: beside(e), moved: moved(e), chose })) (e.preventDefault(), quote?.());
        }}
        onPointerMove={(e) => {
          lp.onPointerMove(e);
          const sw = swipe.current;
          if (sw?.id !== e.pointerId) return;
          const dx = e.clientX - sw.x;
          if (!sw.way) {
            sw.way = swipeWay(dx, e.clientY - sw.y);
            if (sw.way === "other") return void (swipe.current = null);
            if (!sw.way) return;
            e.currentTarget.setPointerCapture?.(e.pointerId);
            const r = e.currentTarget.getBoundingClientRect();
            setMark({ x: r.right - 24, y: r.top + Math.min(r.height / 2, 28) });
          }
          sw.dx = dx;
          const shift = swipeShift(dx);
          e.currentTarget.style.transition = "none";
          e.currentTarget.style.translate = `${shift}px 0`;
          const m = markEl.current;
          if (m) (m.style.transition = "scale var(--dur-1) var(--ease-out)"), (m.style.opacity = String(Math.min(1, -shift / FIRE))), (m.style.scale = String(-shift >= FIRE ? 1 : 0.7));
        }}
        onTouchEnd={lp.onTouchEnd}
        onPointerUp={(e) => (lp.onPointerUp(), letGo(e, true))}
        onPointerCancel={(e) => (lp.onPointerCancel(), letGo(e, false))}
        onClickCapture={(e) => {
          // A swipe let go is no press on what it was over.
          if (Date.now() - swiped.current < 400) return void (e.preventDefault(), e.stopPropagation());
          lp.onClickCapture(e);
          if (picking && !e.defaultPrevented) (e.preventDefault(), e.stopPropagation(), pick.toggle(seq));
        }}
        onPointerDown={(e) => {
          down.current = { x: e.clientX, y: e.clientY };
          pointer.current = e.pointerType || "mouse";
          if (e.button === 2 || e.ctrlKey) chose.current = !!getSelection()?.toString();
          // Words being picked: a long press is the system's (its own handles).
          if (!pickingText()) lp.onPointerDown(e);
          if (swipes && e.pointerType === "touch" && !pickingText() && !scrollsAcross(e.target, e.currentTarget)) swipe.current = { id: e.pointerId, x: e.clientX, y: e.clientY, way: null, dx: 0 };
        }}
        onContextMenu={(e) => {
          lp.onContextMenu(e);
          // Picking: no menu, a press is all it takes.
          if (picking) return void e.preventDefault();
          if (pickingText() || e.defaultPrevented || !own(e) || (chose.current && getSelection()?.toString())) return;
          e.preventDefault();
          caret.current = caretAt(e.clientX, e.clientY);
          if (!chose.current) getSelection()?.removeAllRanges();
          setAt({ x: e.clientX, y: e.clientY });
        }}
      >
        <FoldMenu.Provider value={null}>{children}</FoldMenu.Provider>
        {act && acts.Under && (
          <div data-nopick className="contents">
            <acts.Under act={act} />
          </div>
        )}
        {ever && <Menu.Root open={at !== null} onOpenChange={(o) => !o && setAt(null)}>
          <MenuPortal>
            <Menu.Positioner anchor={anchor} side="bottom" align="start" sideOffset={4} collisionPadding={8} className="z-50">
              <Menu.Popup finalFocus={false} className="g-unfold glass thick float min-w-48 rounded-lg p-1.5 text-ink outline-none">
                {quote && (
                  <Menu.Item onClick={quote} className={ITEM}>
                    <span className="text-ink-2">
                      <Reply size={15} />
                    </span>
                    {t("msg.quote")}
                  </Menu.Item>
                )}
                {/* One's own words, said: changed for everyone (kumo, 2026-12-01). */}
                {edit && (
                  <Menu.Item onClick={edit} className={ITEM}>
                    <span className="text-ink-2">
                      <PencilLine size={15} />
                    </span>
                    {t("msg.edit")}
                  </Menu.Item>
                )}
                {pick && seq !== undefined && !pick.on && (
                  <Menu.Item onClick={() => pick.start(seq)} className={ITEM}>
                    <span className="text-ink-2">
                      <ListChecks size={15} />
                    </span>
                    {t("msg.pick")}
                  </Menu.Item>
                )}
                <Menu.Item onClick={() => void navigator.clipboard.writeText(copy).then(() => toast(t("msg.copied")))} className={ITEM}>
                  <span className="text-ink-2">
                    <Copy size={15} />
                  </span>
                  {t("msg.copy")}
                </Menu.Item>
                {/* Part of it (kumo, 2026-12-03): a finger's long press copied all of it or nothing. */}
                {who !== undefined && !picking && offerPickText(lastTouched(), matchMedia(PHONE).matches) && (
                  <Menu.Item onClick={() => setPicks(at ?? down.current)} className={ITEM}>
                    <span className="text-ink-2">
                      <TextSelect size={15} />
                    </span>
                    {t("msg.pickText")}
                  </Menu.Item>
                )}
                {fold && (
                  <Menu.Item onClick={() => fold.set(!fold.folded)} className={ITEM}>
                    <span className="text-ink-2">{fold.folded ? <UnfoldVertical size={15} /> : <FoldVertical size={15} />}</span>
                    {t(fold.folded ? "menu.unfold" : "msg.fold")}
                  </Menu.Item>
                )}
                {act && acts.Foot && <acts.Foot act={act} />}
                {act && acts.Top && <acts.Top act={act} />}
              </Menu.Popup>
            </Menu.Positioner>
          </MenuPortal>
        </Menu.Root>}
      </div>
      {/* Apart from the box: what floats while picking (portals) is not pressed through it. */}
      {picks && self.current && <PickText msg={self.current} caret={caret.current} at={picks} done={() => setPicks(null)} />}
      {/* 引用's mark, uncovered at the right as the message is swiped left. */}
      {mark &&
        createPortal(
          <span ref={markEl} aria-hidden style={{ left: mark.x - 14, top: mark.y - 14, opacity: 0 }} className="pointer-events-none fixed z-30 grid size-7 place-items-center rounded-full g-disc text-ink-2">
            <Reply size={15} />
          </span>,
          document.body,
        )}
    </>
  );
}


