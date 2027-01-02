// What the lab reads in the page (lab.mjs, play.mjs), by itself: played where there is no more than Node.
/** In the page: what every frame shows. */
export function probe() {
  const w = window, ids = new WeakMap();
  let n = 0;
  const idOf = (e) => ids.get(e) ?? (ids.set(e, ++n), n);
  const r1 = (x) => Math.round(x * 10) / 10;
  const log = () => document.querySelector("main [role=log]");
  // px el is drawn off its place, on its way there (slide.ts): played by the browser, so it is no jump
  // however few frames the page's own thread got to look at. By the way's own clock where one plays: at
  // its end WebKit tells the page a transform from midway, till the page's thread has seen it end, while
  // what it draws is at its place (its layers looked at, a Mac, 2026-12-24). stale: how much of what a
  // rect says is that. A rect may be of another moment than the style: at its place, the style midway
  // still (107px told that nobody saw, 2027-01-02). So what it has is told by where el is laid out; and laid
  // out where it was, it is there still: read one after the other, the two are of two moments as well (2px).
  let ways = new Map();
  const places = new WeakMap();
  const laid = (el) => {
    let y = 0;
    for (let x = el; x instanceof HTMLElement; x = x.offsetParent) y += x.offsetTop + (x.offsetParent?.clientTop ?? 0);
    return y;
  };
  const wayOf = (a) => {
    const t = Math.max(0, a.currentTime ?? NaN), end = a.effect.getTiming().duration, px = (k) => +(k.transform?.match(/translateY\((-?[\d.e-]+)px\)/)?.[1] ?? 0);
    if (!(t < end)) return 0;
    const K = a.effect.getKeyframes(), i = Math.max(1, K.findIndex((k) => k.computedOffset > t / end)), p = K[i - 1], q = K[i];
    return px(p) + ((px(q) - px(p)) * (t / end - p.computedOffset)) / (q.computedOffset - p.computedOffset || 1);
  };
  const moves = (K) => K.length > 1 && K.every((k) => /^(none|translateY\([^)]*\))$/.test(k.transform ?? ""));
  const shift = (el, top, r) => {
    let y = 0, told = 0;
    for (let x = el; x && x !== top; x = x.parentElement) {
      const t = getComputedStyle(x).transform, m = t === "none" ? 0 : new DOMMatrixReadOnly(t).m42;
      y += ways.get(x) ?? m;
      told += m;
    }
    // Laid out to a whole px for each box it is in: 3 at the most.
    const col = top.firstElementChild, at = laid(el) - laid(col), has = r.top - col.getBoundingClientRect().top, was = places.get(el);
    const stale = (y || told) && was?.at === at ? has - was.y - y : ([told, y].find((px) => Math.abs(has - at - px) < 3) ?? has - at) - y;
    places.set(el, { at, y: has - stale - y });
    return [r1(y), Math.abs(stale) < 1 ? 0 : stale];
  };
  const P = (w.__lab = { on: false, F: [], marks: [] });
  const look = () => {
    const e = log();
    if (!P.on || !e) return;
    ways = new Map();
    for (const a of document.getAnimations()) if (typeof a.startTime === "number" && a.constructor === Animation && e.contains(a.effect?.target) && moves(a.effect.getKeyframes())) ways.set(a.effect.target, wayOf(a));
    const p = e.getBoundingClientRect(), stack = document.querySelector("[data-chat-composer-stack]")?.getBoundingClientRect();
    const f = { t: r1(document.timeline.currentTime ?? performance.now()), log: idOf(e), st: r1(e.scrollTop), sh: e.scrollHeight, ch: e.clientHeight, pb: parseFloat(e.style.paddingBottom) || 0, room: r1(e.querySelector("[data-room]").getBoundingClientRect().height), top: r1(p.top), foot: r1(stack ? stack.top : p.bottom), G: [], M: [] };
    for (const g of e.querySelectorAll("[data-group], [data-column] > [data-box]")) {
      const b = g.getBoundingClientRect();
      if (b.bottom < p.top - 400 || b.top > p.bottom + 400) continue;
      const inner = g.firstElementChild, ih = inner ? inner.getBoundingClientRect().height : -1;
      f.G.push([g.dataset.group ?? "row" + idOf(g), r1(b.top - shift(g, e, b)[1]), r1(b.height), r1(ih), g.className.includes("g-depart") ? 1 : 0]);
      if (!inner) continue;
      // Each thing with a place of its own: a message's words, what is over and under them, a head.
      // Down to where el is drawn, by its own clip and those of the boxes it is in (slide.ts masks), each of
      // them where it is now: beside a rect of another moment, a cut that was right was 4 to 28px off.
      const edgeOf = (el) => {
        let y = Infinity;
        for (let x = el; x && x !== e; x = x.parentElement) {
          const c = getComputedStyle(x).clipPath.match(/^inset\(\S+ \S+ (-?[\d.]+)px/);
          if (!c) continue;
          const b = x.getBoundingClientRect();
          y = Math.min(y, b.bottom - shift(x, e, b)[1] - c[1]);
        }
        return y;
      };
      const put = (k, el) => {
        const q = el.getBoundingClientRect();
        // A box of parts, or taller than two panes: it goes part by part (engine.ts look).
        if ((el.hasAttribute("data-parts") || q.height > p.height * 2) && el.firstElementChild) return void [...el.children].forEach((x, i) => put(i ? k + "." + i : k, x));
        if (!q.height || !q.width || q.bottom < p.top - 200 || q.top > p.bottom + 200 || getComputedStyle(el).position === "absolute") return;
        const [on, stale] = shift(el, e, q);
        f.M.push([k, r1(q.top - stale), r1(q.height), on, Math.max(0, r1(q.bottom - stale - edgeOf(el)))]);
      };
      for (const m of inner.querySelectorAll("[data-seq], [data-bubble-bg], .msg-head")) {
        if (m.matches(".msg-head")) put("h" + idOf(m), m);
        else if (!m.dataset.seq) m.closest("[data-seq]") || getComputedStyle(m).visibility === "hidden" || put("b" + idOf(m), m.parentElement);
        else if (m.matches(".group\\/line")) for (const c of m.children) put("#" + m.dataset.seq + (c.querySelector(":scope [data-said]") || c.matches("[data-said]") ? "" : ":" + idOf(c)), c);
        else for (const [i, c] of [...(m.querySelector(".msg-col")?.children ?? [m])].entries()) c.matches(".msg-head") || put("#" + m.dataset.seq + (i > 1 ? "." + i : ""), c);
      }
    }
    P.F.push(f);
  };
  // The last thing in the frame before it is painted: an observer made anew each frame is told after all
  // others there are, the page's own that put its places right too. A task after the frame may wait
  // behind others on a busy page, and saw what they had changed and never was painted.
  let last;
  (function tick() {
    last?.disconnect();
    if (P.on) (last = new ResizeObserver(look)).observe(document.documentElement);
    requestAnimationFrame(tick);
  })();
  w.__labStart = () => ((P.F = []), (P.marks = []), (P.m0 = (w.__moves ?? []).length), (P.on = true));
  w.__labMark = (x) => P.on && P.marks.push([r1(performance.now()), x]);
  w.__labStop = () => ((P.on = false), { F: P.F, marks: P.marks, moves: (w.__moves ?? []).slice(P.m0) });
}
