// Faces walk the home page's line (kumo, 2026-12-07): slower uphill, quicker down; at a peak slower
// and a hop, then on or back; in a valley a little bounce; never a halt; now and then two keep together,
// one behind the other. 风味装饰 or not (kumo, 2026-12-08): the people online are the first of
// them, so they say who is online. A small toy (kumo, 2026-12-08): now and then one leaps at
// another's head, which may brace, step aside or hop up to meet it; a stomped one tumbles off, goes
// in a few sparks and drops back in elsewhere; a face pressed is lifted and follows the pointer,
// let go it is thrown, up into the sky above the line, and lands back on it, never under it.
//
// What each does, and when, is walk.ts (a state machine, one act at a time); this draws it: one
// rAF loop, styles written to the faces themselves, React only when who walks changes.
//
// Each face once at a time, never two the same (kumo, 2026-12-07), a walker keyed by its picture.
// The people online all walk (at most 8), never sent off; then faces of their own, then an agent's
// logo (the pool is in that order: walkersOf). Three at least, up to six with as many faces of
// their own, eight at most; steady: now and then one that is not a person walks off past the
// line's faded end and, a while later, another walks in from an edge. None appears or vanishes
// where it is, but a stomped one coming back. Walking, a face is never mirrored or turned.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Face } from "../chat/channel/face";
import { Avatar, Logo } from "../ui";
import { SIZE, drag, grab, look, makeWorld, nearFace, release, tick, type Look, type Scene, type Walker, type World } from "./walk";

export { hopAt, type Walker } from "./walk";

const SPARKS = 6;
const reduced = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;

/** Writes a walker's look to its element (and its body, its sparks), only what changed. */
function paint(el: HTMLElement, l: Look) {
  const r = (n: number) => Math.round(n * 100) / 100;
  const set = (e: HTMLElement, k: "transform" | "opacity" | "zIndex" | "pointerEvents" | "display", v: string) => void (e.style[k] !== v && (e.style[k] = v));
  set(el, "transform", `translate3d(${r(l.x - SIZE / 2)}px,${r(l.y - SIZE)}px,0)`);
  set(el, "opacity", String(r(l.op)));
  set(el, "zIndex", String(l.z));
  set(el, "pointerEvents", l.grab ? "auto" : "none");
  const body = el.firstElementChild as HTMLElement | null, sparks = el.lastElementChild as HTMLElement | null;
  if (body) set(body, "transform", `rotate(${r(l.rot)}deg) scale(${r(l.sx)},${r(l.sy)})`);
  if (!sparks || sparks === body) return;
  const on = l.spark >= 0 && l.spark < 1;
  set(sparks, "display", on ? "block" : "none");
  if (!on) return;
  // A few sparks out from where it was, fading as they go.
  const p = l.spark, e = 1 - (1 - p) ** 3;
  [...sparks.children].forEach((c, i) => {
    const a = ((i + 0.25) / SPARKS) * Math.PI * 2, d = 4 + 18 * e;
    set(c as HTMLElement, "transform", `translate(${r(Math.cos(a) * d)}px,${r(Math.sin(a) * d * 0.8 - 6 * e)}px) scale(${r(1 - 0.7 * p)})`);
    set(c as HTMLElement, "opacity", String(r(1 - p)));
  });
}

/** walkers on the line y(x), the box `width` wide, between from and to; peaks and valleys: the x
 *  of its turns. pool: who may walk, in the order they are preferred. */
/** point: the pointer in the box (or null), read each frame; onNear: told when it comes within a
 *  face's reach, or one is held or flying, and when no longer (the line's readout hides then). */
export function Climbers({ pool, y, width, from, to, peaks, valleys, point, onNear }: { pool: Walker[]; y: (x: number) => number; width: number; from: number; to: number; peaks: number[]; valleys: number[]; point?: React.RefObject<{ x: number; y: number } | null>; onNear?: (near: boolean) => void }) {
  const layer = useRef<HTMLDivElement>(null);
  // The highest a foot may go: the page's top above the line's box (measured), a face under it.
  const sky = useRef(-120);
  const scene = useRef<Scene>(null!);
  scene.current = { pool, g: y, a: from, b: to, w: width, sky: sky.current, peaks, valleys, calm: reduced() };
  const world = useRef<World>(null!);
  world.current ??= makeWorld();
  const els = useRef(new Map<string, HTMLElement>());
  const told = useRef(onNear);
  told.current = onNear;
  const [shown, setShown] = useState<Walker[]>([]);
  const measure = () => {
    const el = layer.current;
    if (!el) return;
    const top = (el.closest("[data-sky]") ?? document.body).getBoundingClientRect().top;
    sky.current = top - el.getBoundingClientRect().top + SIZE + 6;
  };
  useLayoutEffect(() => {
    measure();
    const el = layer.current, top = el?.closest("[data-sky]");
    const ro = new ResizeObserver(measure);
    if (el) ro.observe(el);
    if (top) ro.observe(top);
    return () => ro.disconnect();
  }, []);
  useEffect(() => {
    let raf = 0, last = performance.now(), keys = "", wasNear = false;
    let before: ((x: number) => number) | undefined;
    const frame = (now: number) => {
      const wd = world.current, sc = { ...scene.current, sky: sky.current, before };
      tick(wd, sc, (now - last) / 1000);
      last = now;
      before = sc.g;
      const k = wd.ws.map((s) => s.w.key).join("\n");
      if (k !== keys) ((keys = k), setShown(wd.ws.map((s) => s.w)));
      for (const s of wd.ws) {
        const el = els.current.get(s.w.key);
        if (el) paint(el, look(s, sc.w, wd.t));
      }
      const p = point?.current, isNear = nearFace(wd.ws, p?.x, p?.y);
      if (isNear !== wasNear) ((wasNear = isNear), told.current?.(isNear));
      raf = requestAnimationFrame(frame);
    };
    raf = requestAnimationFrame(frame);
    return () => cancelAnimationFrame(raf);
  }, []);
  // The pointer in the line's box.
  const at = (e: React.PointerEvent) => {
    const r = layer.current!.getBoundingClientRect();
    return [e.clientX - r.left, e.clientY - r.top] as const;
  };
  const sc = () => ({ ...scene.current, sky: sky.current });
  return (
    <div ref={layer} aria-hidden className="pointer-events-none absolute inset-0 isolate select-none [-webkit-touch-callout:none] [&_img]:[-webkit-user-drag:none]">
      {shown.map((w) => {
        const logo = !w.person && !w.session && !w.avatar && !!w.agent;
        // A glyph face (an emoji on a pale ground, its version "g…") drawn larger, so the emoji
        // fills the circle and no pale ground rims it (kumo, 2026-12-08: like a plate).
        const glyph = /^p:g/.test(w.pic);
        const face = w.person ? <Avatar src={w.avatar} name={w.name} pattern={w.pattern} size={SIZE} /> : w.session && w.agent ? <Face id={w.session} agent={w.agent} size={SIZE} /> : w.avatar ? <img src={w.avatar} alt="" draggable={false} className="block size-full object-cover" /> : null;
        const key = w.key;
        return (
          <span
            key={key}
            ref={(el) => {
              if (!el) return void els.current.delete(key);
              els.current.set(key, el);
              // Where it is from its first frame (no frame at the box's corner).
              const s = world.current.ws.find((o) => o.w.key === key);
              if (s) paint(el, look(s, scene.current.w, world.current.t));
            }}
            className="absolute top-0 left-0 block cursor-grab touch-none select-none will-change-transform active:cursor-grabbing"
            style={{ width: SIZE, height: SIZE, opacity: 0 }}
            onPointerDown={(e) => {
              if (e.pointerType === "mouse" && e.button !== 0) return;
              measure();
              const [px, py] = at(e);
              if (!grab(world.current, key, px, py, e.timeStamp, sc())) return;
              // No selection begun by it, none left from before.
              e.preventDefault();
              getSelection()?.removeAllRanges();
              e.currentTarget.setPointerCapture(e.pointerId);
            }}
            onMouseDown={(e) => e.preventDefault()}
            onDragStart={(e) => e.preventDefault()}
            onPointerMove={(e) => {
              if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
              const [px, py] = at(e);
              drag(world.current, key, px, py, e.timeStamp, sc());
            }}
            onPointerUp={(e) => release(world.current, key, e.timeStamp, sc())}
            onPointerCancel={(e) => release(world.current, key, e.timeStamp, sc())}
            onLostPointerCapture={(e) => release(world.current, key, e.timeStamp, sc())}
          >
            {/* Its body: turned and squashed from the foot. */}
            <span className="block size-full origin-bottom">
              {logo ? (
                // An agent's mark alone, no disc under it.
                <span className="block leading-none drop-shadow-[0_1px_1.5px_rgba(0,0,0,0.18)] [&>*]:block"><Logo agent={w.agent!} size={SIZE} /></span>
              ) : (
                // Its picture filling the circle; a hairline of paper and a small soft shadow.
                <span className="block size-full overflow-hidden rounded-full shadow-[0_0_0_1.5px_var(--paper),0_1px_3px_rgba(0,0,0,0.16)]">
                  <span className="block size-full [&>*]:block" style={glyph ? { transform: "scale(1.55)" } : undefined}>{face}</span>
                </span>
              )}
            </span>
            {/* Its sparks, when it goes. */}
            <span className="pointer-events-none absolute top-1/2 left-1/2 hidden">
              {Array.from({ length: SPARKS }, (_, i) => (
                <i key={i} className={i % 2 ? "absolute -m-[2px] block size-1 rounded-full bg-(--wave-deep)" : "absolute -m-[2.5px] block size-[5px] rounded-full bg-(--wave-a) shadow-[0_0_4px_var(--wave-b)]"} />
              ))}
            </span>
          </span>
        );
      })}
    </div>
  );
}
