// Messages picked by the joystick, a forward copied and pasted, answering without the menu (kumo,
// 2026-12-03): the range's ends stepped a message at a time (chat/channel/pickrange.ts); what 复制
// puts on the clipboard read back (chat/fwdclip.ts); pasted, one piece in the composer's words, a
// Backspace taking it whole, sent as the merged forward read from the server; a double click beside
// the words, not on them; a swipe's way and its threshold (chat/reply-lib.ts).
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, test, vi } from "vitest";
import type { ChannelMessage } from "../src/api/client";
import { boxed, edited, MARK } from "../src/chat/boxed";
import { msgOf, type Msg } from "../src/chat/channel/lib";
import { pickable, stepPick } from "../src/chat/channel/pickrange";
import { headAt, onBlank, PICK_SEQ, pressPick, seqAt } from "../src/chat/channel/pickblank";
import { Copyable } from "../src/chat/copyable";
import { splitForwards } from "../src/chat/forward";
import { ForwardCard } from "../src/chat/forwardcard";
import { clipFrom, clipOf, fetchFwd, sendForm } from "../src/chat/fwdclip";
import { fwdLink, fwdRefs, hasFwd, seqsOf, seqsText } from "../src/chat/fwdlink";
import { besideWords, FIRE, MAX, swipeFires, swipeShift, swipeWay } from "../src/chat/reply-lib";
import { Pending } from "../src/chat/said";
import { t } from "../src/i18n";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("the range picked, stepped a message at a time", () => {
  const order = [3, 4, 6, 7, 9];
  test("the end moved down picks the next; moved up puts its own back", () => {
    let r = stepPick(order, new Set([4]), { start: 4, end: 4 }, "end", 1)!;
    expect([...r.picked].sort()).toEqual([4, 6]);
    expect(r.ends).toEqual({ start: 4, end: 6 });
    expect(r.moved).toBe("end");
    r = stepPick(order, r.picked, r.ends, "end", 1)!;
    expect(r.ends).toEqual({ start: 4, end: 7 });
    r = stepPick(order, r.picked, r.ends, "end", -1)!;
    expect([...r.picked].sort()).toEqual([4, 6]);
    expect(r.ends).toEqual({ start: 4, end: 6 });
  });
  test("the start moved up picks the one before; down puts its own back", () => {
    let r = stepPick(order, new Set([6, 7]), { start: 6, end: 7 }, "start", -1)!;
    expect([...r.picked].sort()).toEqual([4, 6, 7]);
    expect(r.ends.start).toBe(4);
    r = stepPick(order, r.picked, r.ends, "start", 1)!;
    r = stepPick(order, r.picked, r.ends, "start", 1)!;
    expect([...r.picked]).toEqual([7]);
    expect(r.ends).toEqual({ start: 7, end: 7 });
  });
  test("an end that would pass the other moves the other on, and says so", () => {
    const up = stepPick(order, new Set([6]), { start: 6, end: 6 }, "end", -1)!;
    expect(up.moved).toBe("start");
    expect(up.ends).toEqual({ start: 4, end: 6 });
    expect([...up.picked].sort()).toEqual([4, 6]);
    const down = stepPick(order, new Set([6]), { start: 6, end: 6 }, "start", 1)!;
    expect(down.moved).toBe("end");
    expect(down.ends).toEqual({ start: 6, end: 7 });
  });
  test("at the first or last, or an end gone: nothing", () => {
    expect(stepPick(order, new Set([3]), { start: 3, end: 3 }, "start", -1)).toBeNull();
    expect(stepPick(order, new Set([9]), { start: 9, end: 9 }, "end", 1)).toBeNull();
    expect(stepPick(order, new Set([5]), { start: 5, end: 5 }, "end", 1)).toBeNull();
  });
  test("one pressed alone outside the range stays picked as the range moves", () => {
    const r = stepPick(order, new Set([3, 6]), { start: 6, end: 6 }, "end", 1)!;
    expect([...r.picked].sort()).toEqual([3, 6, 7]);
  });
  test("what may be picked: not Iridium's lines, errors or asks, nor an agent's with nothing said", () => {
    const m = (author: Msg["author"], text = "hi", kind?: string): Msg => ({ n: 1, text, files: [], author, ...(kind ? { kind } : {}) });
    expect(pickable(m({ kind: "person", id: "u", name: "Ann" }))).toBe(true);
    expect(pickable(m({ kind: "script", name: "echo" }))).toBe(true);
    expect(pickable(m({ kind: "agent", session: "s", nick: "cc", name: "Claude" }))).toBe(true);
    expect(pickable(m({ kind: "agent", session: "s", nick: "cc", name: "Claude" }, " "))).toBe(false);
    expect(pickable(m({ kind: "agent", session: "s", nick: "cc", name: "Claude" }, "x", "error"))).toBe(false);
    expect(pickable(m({ kind: "iridium" }))).toBe(false);
  });
});

describe("a forward on the clipboard", () => {
  const msgs = [
    { n: 3, who: "Ann", text: "hello\nthere <b>" },
    { n: 4, who: "cc", text: "中文的话".repeat(30) },
    { n: 7, who: "", text: "x" },
  ];
  test("read back from its own format and from the mark in its HTML alone, as it was", () => {
    const c = clipOf("ch-1", msgs);
    const want = { v: 1, channel: "ch-1", seqs: [3, 4, 7], preview: [{ who: "Ann", text: "hello there <b>" }, { who: "cc", text: `${"中文的话".repeat(10)}…` }, { who: "", text: "x" }] };
    expect(clipFrom({ custom: c.json })).toEqual(want);
    expect(clipFrom({ html: c.html })).toEqual(want);
    // As a browser hands it back: wrapped, its quotes kept.
    expect(clipFrom({ html: `<meta charset="utf-8">${c.html}` })).toEqual(want);
  });
  test("its lines for anywhere else: 聊天记录, then who and the first words of each", () => {
    const { plain, html } = clipOf("ch-1", msgs);
    expect(plain.split("\n")).toEqual(["[聊天记录]", "Ann: hello there <b>", `cc: ${"中文的话".repeat(20)}…`, "?: x"]);
    expect(html).toContain("&lt;b&gt;");
  });
  test("anything else pasted is no forward", () => {
    expect(clipFrom({ html: "<p>hi</p>" })).toBeNull();
    expect(clipFrom({ custom: "{}", html: "" })).toBeNull();
    expect(clipFrom({ custom: JSON.stringify({ v: 1, channel: "c", seqs: [0] }) })).toBeNull();
    expect(clipFrom({ html: '<div data-iridium-forward="!!!"></div>' })).toBeNull();
  });
  test("numbers as runs, and back", () => {
    expect(seqsText([9, 3, 4, 5, 7, 4])).toBe("3-5,7,9");
    expect(seqsOf("3-5,7,9")).toEqual([3, 4, 5, 7, 9]);
    expect(seqsOf("5-3")).toBeNull();
    expect(seqsOf("a")).toBeNull();
    expect(seqsOf("1-99999")).toBeNull();
  });
});

describe("pasted into a composer, then sent", () => {
  const cm = (n: number, user: ChannelMessage["user"], content: string): ChannelMessage => ({ id: String(n), content, user, created_at: n });
  const log = [cm(2, { id: "u1", name: "Ann" }, "before"), cm(3, { id: "u1", name: "Ann" }, "a &lt;b&gt;"), cm(4, { id: "agent:s1", name: "Claude", nick: "cc", is_bot: true }, "ok"), cm(5, { id: "iridium" }, "x"), cm(6, { id: "u2", name: "Bo" }, "last")];

  test("one piece in the box, 聊天记录 · N 条, a Backspace taking it whole", () => {
    const clip = clipFrom({ html: clipOf("ch 1", [{ n: 3, who: "Ann", text: "a" }, { n: 4, who: "cc", text: "ok" }]).html })!;
    const words = `see ${fwdLink(clip.channel, clip.seqs, t("channel.forward", { n: 2 }))} ok`;
    expect(fwdRefs(words)[1]).toMatchObject({ kind: "forward", channel: "ch 1", seqs: [3, 4] });
    const b = boxed(words);
    expect(b.value).toBe(`see ${MARK}${t("channel.forward", { n: 2 })} ok`);
    expect(b.refs).toHaveLength(1);
    // Backspace at the piece's end: all of it gone.
    const at = b.refs[0]!.to;
    const after = edited(words, b.value.slice(0, at - 1) + b.value.slice(at), at - 1);
    expect(after.words).toBe("see  ok");
    expect(hasFwd(after.words)).toBe(false);
  });

  test("sent: its messages read from the server by channel and number, as one merged forward among the words", async () => {
    const get = vi.fn(async (_id: string, q: { after?: number; limit?: number }) => ({ data: log.filter((m) => Number(m.id) > q.after!).slice(0, q.limit), start: 0, end: 6, more: false }));
    const words = `look <here> ${fwdLink("ch1", [3, 4, 6])}`;
    const sent = await sendForm(words, (c, seqs) => fetchFwd(c, seqs, get));
    expect(get).toHaveBeenCalledWith("ch1", { after: 2, limit: 4 });
    const fwd = '<message forward><message id="3"><author id="u1" name="Ann"/>a &lt;b&gt;</message><message id="4"><author id="agent:s1" name="cc"/>ok</message><message id="6"><author id="u2" name="Bo"/>last</message></message>';
    expect(sent.content).toBe(`look &lt;here&gt; ${fwd}`);
    expect(sent.text).toBe(`look <here> ${fwd}`);
    // As the channel keeps and draws it: the words, and a forward of three.
    const w = splitForwards(sent.text);
    expect(w.words).toBe("look <here>");
    expect(w.forwards[0]!.msgs.map((m) => [m.who, m.text])).toEqual([["Ann", "a <b>"], ["cc", "ok"], ["Bo", "last"]]);
    expect(msgOf(log[1]!)!.text).toBe("a <b>");
  });

  test("a forward none of whose messages is there any more is not sent", async () => {
    await expect(sendForm(fwdLink("ch1", [40]), async () => [])).rejects.toThrow("gone");
  });
});

describe("answering without the menu", () => {
  test("a double click beside the words answers, on them it does not, nor on a key", () => {
    const words = [{ left: 10, right: 100, top: 0, bottom: 20 }];
    expect(besideWords(false, words, 300, 10)).toBe(true);
    expect(besideWords(false, words, 50, 10)).toBe(false);
    expect(besideWords(false, words, 101, 10)).toBe(false);
    expect(besideWords(true, [], 300, 10)).toBe(false);
  });
  test("drawn: a double click on the message's empty place quotes it; on its key it does not", () => {
    const quote = vi.fn();
    const box = document.createElement("div");
    document.body.append(box);
    const root = createRoot(box);
    act(() =>
      root.render(
        <Copyable copy="hi" quote={quote} who="Ann">
          <p data-words>hi</p>
          <button type="button">key</button>
        </Copyable>,
      ),
    );
    const dbl = (el: Element) => act(() => void el.dispatchEvent(new MouseEvent("dblclick", { bubbles: true, clientX: 500, clientY: 5 })));
    dbl(box.querySelector("button")!);
    expect(quote).not.toHaveBeenCalled();
    dbl(box.querySelector("[data-said]")!);
    expect(quote).toHaveBeenCalledTimes(1);
    act(() => root.unmount());
    box.remove();
  });
  test("a swipe: decided after a few px, left and more across than down; up or down, or right, not one", () => {
    expect(swipeWay(-3, 1)).toBeNull();
    expect(swipeWay(-12, 3)).toBe("swipe");
    expect(swipeWay(-6, 12)).toBe("other");
    expect(swipeWay(12, 0)).toBe("other");
    expect(swipeWay(-10, -9)).toBe("other");
  });
  test("it follows the finger to the threshold, slower past it, never right nor past its most; past the threshold it quotes", () => {
    expect(swipeShift(20)).toBe(-0);
    expect(swipeShift(-30)).toBe(-30);
    expect(swipeShift(-FIRE)).toBe(-FIRE);
    expect(swipeShift(-FIRE - 50)).toBe(-FIRE - 20);
    expect(swipeShift(-1000)).toBe(-MAX);
    expect(swipeFires(-FIRE + 1)).toBe(false);
    expect(swipeFires(-FIRE)).toBe(true);
  });
});

describe("a forward, pressed", () => {
  test("a pending forward has the same right-aligned card as a sent one, without an empty text bubble", () => {
    const box = document.body.appendChild(document.createElement("div"));
    const root = createRoot(box);
    const who = { kind: "you" as const, name: "Ann", device: "none" as const };
    const text = '<message forward><message><author name="Bob"/>hello</message></message>';
    act(() => root.render(<Pending s={{ key: "one", from: 0, text, files: [] }} who={who} retry={async () => {}} drop={() => {}} />));
    const card = box.querySelector('button[aria-haspopup="dialog"]');
    expect(card?.classList.contains("self-end")).toBe(true);
    expect(card?.textContent).toContain("Bob");
    expect(box.querySelector("[data-bubble-bg]")).toBeNull();
    act(() => root.render(<Pending s={{ key: "two", from: 0, text: `caption ${text}`, files: [] }} who={who} retry={async () => {}} drop={() => {}} />));
    expect(box.querySelector("[data-bubble-bg]")?.parentElement?.textContent).toBe("caption");
    expect(box.querySelector('button[aria-haspopup="dialog"]')?.textContent).toContain("hello");
    act(() => root.unmount());
    box.remove();
  });

  test("opens in the usage's window, each drawn as a channel's; one inside it opens there in place; back, one level", async () => {
    const { forwards } = splitForwards(`<message forward><message><author name="Ann"/>hello</message><message><author name="Bob"/><message forward><message><author name="Cy"/>deep</message></message></message></message>`);
    const box = document.createElement("div");
    document.body.append(box);
    const root = createRoot(box);
    act(() =>
      root.render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { enabled: false } } })}>
          <ForwardCard f={forwards[0]!} />
        </QueryClientProvider>,
      ),
    );
    // Unopened, its first lines already.
    expect(box.textContent).toContain("hello");
    await act(async () => box.querySelector("button")!.click());
    const page = () => document.body.querySelector('[role="dialog"] .g-slide');
    for (let i = 0; i < 50 && !page(); i++) await act(() => new Promise((r) => setTimeout(r, 10)));
    expect(page()!.textContent).toContain("hello");
    // A person's words in its bubble, as in a channel.
    expect(page()!.querySelector("[data-bubble-bg]")).not.toBeNull();
    const inner = [...page()!.querySelectorAll("button")].find((b) => b.textContent?.includes(t("channel.forward", { n: 1 })))!;
    await act(async () => inner.click());
    expect(page()!.textContent).toContain("deep");
    expect(page()!.textContent).not.toContain("hello");
    const back = document.body.querySelector(`[role="dialog"] button[aria-label="${t("nav.back")}"]`) as HTMLButtonElement;
    await act(async () => back.click());
    expect(page()!.textContent).toContain("hello");
    act(() => root.unmount());
    box.remove();
  });
});

describe("blank in the conversation", () => {
  test("no letter under the press: blank; a link or a code block is not", () => {
    const p = document.createElement("p");
    p.innerHTML = "<a href='#'>x</a><pre>y</pre>";
    expect(onBlank(p, 1, 1)).toBe(true);
    expect(onBlank(p.querySelector("a")!, 1, 1)).toBe(false);
    expect(onBlank(p.querySelector("pre")!, 1, 1)).toBe(false);
  });
  test("the message at a height: the one it is in, else the nearest", () => {
    const ms = [{ seq: 2, top: 0, bottom: 40 }, { seq: 5, top: 60, bottom: 100 }];
    expect(seqAt(ms, 20)).toBe(2);
    expect(seqAt(ms, 52)).toBe(5);
    expect(seqAt(ms, 300)).toBe(5);
    expect(seqAt([], 3)).toBeUndefined();
  });
  test("drawn: a drag from blank picks nothing, picking or not; picking, a press on blank picks the one by it", () => {
    const scroller = document.createElement("div");
    const rows = [1, 2, 3].map((n) => {
      const el = document.createElement("div");
      el.setAttribute(PICK_SEQ, String(n));
      el.getBoundingClientRect = () => ({ top: n * 50, bottom: n * 50 + 40, left: 0, right: 400, width: 400, height: 40, x: 0, y: n * 50, toJSON: () => ({}) });
      scroller.append(el);
      return el;
    });
    Object.defineProperty(scroller, "clientWidth", { value: 400 });
    document.body.append(scroller);
    const ev = (type: string, y: number, target: EventTarget = window) => target.dispatchEvent(new PointerEvent(type, { bubbles: true, pointerId: 1, pointerType: "mouse", button: 0, clientX: 300, clientY: y }));
    // Not picking: neither a drag nor a press on blank picks (kumo, 2026-12-04: a drag fell into 多选).
    const toggle = vi.fn();
    let picked: Set<number> | null = null;
    const stop = pressPick(scroller, { may: () => true, order: () => [1, 2, 3], picked: () => picked, toggle });
    ev("pointerdown", 45, scroller);
    ev("pointermove", 160);
    ev("pointerup", 160);
    ev("pointerdown", 145, scroller);
    ev("pointerup", 145);
    expect(toggle).not.toHaveBeenCalled();
    // A click after a drag is the page's own: not eaten.
    const clicked = vi.fn();
    rows[1]!.addEventListener("click", clicked);
    rows[1]!.click();
    expect(clicked).toHaveBeenCalled();
    // Picking: a drag from blank still picks nothing.
    picked = new Set([1]);
    ev("pointerdown", 145, scroller);
    ev("pointermove", 60);
    ev("pointerup", 60);
    expect(toggle).not.toHaveBeenCalled();
    // A press in a message's own box is its own press (copyable.tsx): not toggled here too, which
    // put it back (kumo, 2026-12-03); on blank outside any, the one by it.
    ev("pointerdown", 110, rows[1]!);
    ev("pointerup", 110);
    expect(toggle).not.toHaveBeenCalled();
    ev("pointerdown", 145, scroller);
    ev("pointerup", 145);
    expect(toggle).toHaveBeenCalledWith(3);
    stop();
    scroller.remove();
  });
});

describe("a press on blank while picking", () => {
  const msgs = [
    { seq: 1, top: 100, bottom: 140 },
    { seq: 2, top: 200, bottom: 240 },
  ];
  test("by a message's head (just above its words) is that message's; else the nearest", () => {
    expect(headAt(msgs, 180)).toBe(2);
    expect(headAt(msgs, 120)).toBe(1);
    expect(headAt(msgs, 150)).toBe(1);
    expect(headAt(msgs, 300)).toBe(2);
  });
});

describe("the plates under what is picked", () => {
  test("a run of picked ones one plate, from the head of the first that opens its row; within a row, only the gap's air", async () => {
    const { plates, PLATE_TOP, PLATE_FOOT, PLATE_IN } = await import("../src/chat/channel/pickplates");
    // Row 1: messages 1 and 2 (its head at 0); row 2: message 3.
    const drawn = [
      { seq: 1, top: 20, bottom: 40, rowTop: 0 },
      { seq: 2, top: 46, bottom: 70, rowBottom: 70 },
      { seq: 3, top: 110, bottom: 140, rowTop: 90, rowBottom: 140 },
    ];
    expect(plates(drawn, (n) => n >= 2)).toEqual([{ top: 46 - PLATE_IN, bottom: 140 + PLATE_FOOT }]);
    expect(plates(drawn, (n) => n !== 2)).toEqual([
      { top: 0 - PLATE_TOP, bottom: 40 + PLATE_IN },
      { top: 90 - PLATE_TOP, bottom: 140 + PLATE_FOOT },
    ]);
  });
});
