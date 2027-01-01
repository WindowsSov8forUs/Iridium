// Words between agents, long (kumo, 2026-11-15: 给人的话不折，agent 之间的话、子代理交回的结果
// 折起): their first lines, fading out at the foot, and a quiet line under them, 还有 N 行, as the
// sidebar's 还有 N 个; pressed, the rest opens in place, its height gliding, and 收起 folds it
// again. Only the words fold: the head over them stays. Any message folds the same way by hand
// (its menu's 折叠), and old ones read already of themselves (kumo, 2026-11-21: foldstate.ts).
import { Ellipsis } from "lucide-react";
import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { flushSync } from "react-dom";
import { t, useLang } from "../i18n";
import { reduced } from "../motion";
import { cn } from "../ui";
import { FOLD_AT, FOLD_SHOW } from "./channel/folds";
import { FoldMenu, useFold, type Fold } from "./foldstate";
import { chatBodyLine, useChatSizes } from "./size";
import { engineOf, type Words } from "./scroll/engine";

/** One of the words' lines: 15px type on 23px lines. */
const LINE = 23;

/** A fold set from elsewhere (its message's menu): how it was seen just before (none: nothing to
 *  glide), whether it was set by its own key (mine), its element. */
type Prev = { was?: Words; mine: boolean; el: HTMLElement | null };

/** fold: these are words that fold when long; lines: how many lines their text has, what they are
 *  taken as where nothing is laid out (tests, a hidden pane). ctl: the message's fold, set by hand
 *  or of itself (foldstate.ts), in place of fold: folded, its first lines (FOLD_SHOW of long words,
 *  else one), the rest a line saying how many. Long is by the lines drawn, not the text's: more
 *  than FOLD_AT of them (kumo, 2026-12-01: two sentences folded), measured as it first folds,
 *  before it is painted, and kept, so nothing folds under the eyes as a picture comes. onLong: told
 *  it. onOpen: as it is opened (the whole of words cut short asked for: one key for both, kumo,
 *  2026-11-21). prev: Foldable's. quiet: its key says 展开 alone, not how many lines (a step's
 *  record, kumo, 2026-11-24). */
export function LongWords({ fold, lines, children, ctl, onOpen, onLong, prev, quiet, lineHeight = LINE, layout }: { fold: boolean; lines: number; children: ReactNode; ctl?: Fold; onOpen?: () => void; onLong?: (long: boolean) => void; prev?: RefObject<Prev>; quiet?: boolean; lineHeight?: number; layout?: object }) {
  useLang();
  const [own, setOwn] = useState(false);
  // Opened by a press here: 收起 under it, to fold it again.
  const [pressed, setPressed] = useState(false);
  // How many lines it draws, and whether that is long: measured while it folds, long kept as first
  // measured (undefined till then: taken as long, so the first frame drawn is folded already).
  const [measurement, setMeasurement] = useState<{ layout?: object; lines: number; long: boolean }>();
  const drawn = measurement?.layout === layout ? measurement : undefined;
  const box = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const long = drawn?.long ?? true;
  const open = ctl ? !ctl.folded : own || !long;
  // Folded or opened from its menu: seen to, as by its key.
  useLayoutEffect(() => {
    const p = prev?.current;
    if (!p) return;
    p.el = box.current;
    const { was } = p;
    p.was = undefined;
    if (was && p.el && !reduced()) engineOf(p.el)?.foldWords(p.el, was);
  });
  // Its lines as drawn, read while it folds (its whole height under the cut), before the frame is
  // painted: what is short opens in the same frame.
  useLayoutEffect(() => {
    if (open || !inner.current) return;
    const h = inner.current.offsetHeight;
    const n = h > 0 ? Math.round(h / lineHeight) : lines;
    if (drawn?.lines === n) return;
    const was = drawn?.long;
    setMeasurement({ layout, lines: n, long: was ?? n > FOLD_AT });
    if (was === undefined) onLong?.(n > FOLD_AT);
  });
  if (!ctl && !fold) return <>{children}</>;
  const folds = !open || pressed;
  const show = long ? FOLD_SHOW : 1;
  const toggle = () => {
    const set = () => {
      setPressed(true);
      if (prev?.current) prev.current.mine = true;
      if (ctl) ctl.set(open);
      else setOwn(!open);
      if (!open) onOpen?.();
    };
    const el = box.current, engine = engineOf(el);
    if (!el || !engine || reduced()) return set();
    const was = engine.beforeFold(el)!;
    flushSync(set);
    engine.foldWords(el, was);
  };
  const more = (drawn?.lines ?? lines) - show;
  return (
    <div data-parts="" className="flex min-w-0 flex-col">
      {/* Its first lines, the last fading out: the last line and a half, never more (a step's
          record shows 28 lines and faded the 13 under them to nothing, kumo, 2026-11-24: 别虚化这么多). */}
      <div ref={box} className="min-w-0">
        {/* data-parts: many screens of them, and they go part by part (scroll/engine.ts look), this cutting none. */}
        <div
          data-parts=""
          className={cn("min-w-0", folds && "overflow-clip", !open && "[mask-image:linear-gradient(to_bottom,black_max(55%,calc(100%_-_35px)),transparent)]")}
          style={open ? undefined : { maxHeight: show * lineHeight }}
        >
          {/* As tall as is seen of them while they fold (scroll/slide.ts). */}
          <div className="min-w-0">
            <div ref={inner} className="min-w-0">
              {children}
            </div>
          </div>
        </div>
      </div>
      {folds && (
        <button type="button" onClick={toggle} aria-expanded={open} className="g-press mt-1 flex h-6 w-fit items-center gap-1.5 rounded-md text-xs text-ink-3 hover:text-ink-2 pointer-coarse:h-9">
          <Ellipsis size={13} />
          {open ? t("nav.less") : more > 0 && !quiet ? t("chat.moreLines", { n: more }) : t("menu.unfold")}
        </button>
      )}
    </div>
  );
}

/** A message that folds (foldstate.ts): 折叠 / 展开 in the menu of what copies it (FoldMenu), its
 *  words folded where they are drawn (wrap them: LongWords). auto: folded of itself till set by
 *  hand, when it draws long; lines: how many lines its text has. */
export function Foldable({ scope, id, auto, lines, children }: { scope: string; id: string; auto: boolean; lines: number; children: (wrap: (words: ReactNode) => ReactNode) => ReactNode }) {
  const layout = useChatSizes();
  // Measured short (LongWords): not folded of itself, its menu's 折叠 still folds it.
  const [shortAt, setShortAt] = useState<typeof layout>();
  const base = useFold(scope, id, auto && shortAt !== layout);
  const prev = useRef<Prev>({ mine: false, el: null });
  const ctl: Fold = {
    folded: base.folded,
    set: (f) => {
      const p = prev.current;
      if (!p.mine && p.el) p.was = engineOf(p.el)?.beforeFold(p.el);
      p.mine = false;
      base.set(f);
    },
  };
  return (
    <FoldMenu.Provider value={ctl}>
      {children((words) => (
        <LongWords fold lines={lines} ctl={ctl} prev={prev} lineHeight={chatBodyLine(layout)} layout={layout} onLong={(long) => setShortAt(long ? undefined : layout)}>
          {words}
        </LongWords>
      ))}
    </FoldMenu.Provider>
  );
}
