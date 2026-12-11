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
import { msgOf } from "../src/chat/channel/lib";
import { stepPick } from "../src/chat/channel/pickrange";
import { splitForwards } from "../src/chat/forward";
import { ForwardCard } from "../src/chat/forwardcard";
import "../src/chat/forwardpage";
import { clipFrom, clipOf, fetchFwd, sendForm } from "../src/chat/fwdclip";
import { fwdLink, fwdRefs, hasFwd, } from "../src/chat/fwdlink";
import { t } from "../src/i18n";

// This Iridium's node (Me.node): its agents "home/agent:<session>".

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
  test("an end that would pass the other moves the other on, and says so", () => {
    const up = stepPick(order, new Set([6]), { start: 6, end: 6 }, "end", -1)!;
    expect(up.moved).toBe("start");
    expect(up.ends).toEqual({ start: 4, end: 6 });
    expect([...up.picked].sort()).toEqual([4, 6]);
    const down = stepPick(order, new Set([6]), { start: 6, end: 6 }, "start", 1)!;
    expect(down.moved).toBe("end");
    expect(down.ends).toEqual({ start: 6, end: 7 });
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
  test("anything else pasted is no forward", () => {
    expect(clipFrom({ html: "<p>hi</p>" })).toBeNull();
    expect(clipFrom({ custom: "{}", html: "" })).toBeNull();
    expect(clipFrom({ custom: JSON.stringify({ v: 1, channel: "c", seqs: [0] }) })).toBeNull();
    expect(clipFrom({ html: '<div data-iridium-forward="!!!"></div>' })).toBeNull();
  });
});

describe("pasted into a composer, then sent", () => {
  const cm = (n: number, user: ChannelMessage["user"], content: string): ChannelMessage => ({ id: String(n), content, user, created_at: n });
  const log = [cm(2, { id: "u1", name: "Ann" }, "before"), cm(3, { id: "u1", name: "Ann" }, "a &lt;b&gt;"), cm(4, { id: "home/agent:s1", name: "cc", is_bot: true, _data: { runs: "Claude" } }, "ok"), cm(5, { id: "iridium" }, "x"), cm(6, { id: "u2", name: "Bo" }, "last")];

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
    const fwd = '<message forward><message id="3"><author id="u1" name="Ann"/>a &lt;b&gt;</message><message id="4"><author id="home/agent:s1" name="cc"/>ok</message><message id="6"><author id="u2" name="Bo"/>last</message></message>';
    expect(sent.content).toBe(`look &lt;here&gt; ${fwd}`);
    expect(sent.text).toBe(`look <here> ${fwd}`);
    // As the channel keeps and draws it: the words, and a forward of three.
    const w = splitForwards(sent.text);
    expect(w.words).toBe("look <here>");
    expect(w.forwards[0]!.msgs.map((m) => [m.who, m.text])).toEqual([["Ann", "a <b>"], ["cc", "ok"], ["Bo", "last"]]);
    expect(msgOf(log[1]!)!.text).toBe("a <b>");
  });

});

describe("a forward, pressed", () => {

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
    // Its page is a lazy part: loaded here already, so the window is drawn once act settles.
    await act(async () => {
      await import("../src/chat/forwardpage");
    });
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
