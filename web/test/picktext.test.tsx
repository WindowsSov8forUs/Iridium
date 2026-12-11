// 选择文字 (chat/picktext.tsx, chat/joystick.tsx; kumo, 2026-12-03): lines made of a text's measured
// pieces, the joystick's speed and steps, a held key's steps, the keys, what is copied across
// messages, and the menu item only where a finger pressed.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, test, vi } from "vitest";
import { copyText, PickText, pickingText } from "../src/chat/picktext";
import { mergeLines } from "../src/chat/picktext-lib";
import * as ui from "../src/ui";
import { t } from "../src/i18n";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const piece = (top: number, left: number, right: number, at: string, h = 20) => ({ top, bottom: top + h, left, right, at });

describe("lines", () => {
  test("pieces side by side are one line, its first and last the first and last pieces", () => {
    const lines = mergeLines([piece(0, 0, 100, "a"), piece(2, 100, 140, "b", 16), piece(20, 0, 80, "c"), piece(40, 0, 0, "empty"), piece(40, 0, 50, "d")]);
    expect(lines.map((l) => [l.first, l.last])).toEqual([["a", "b"], ["c", "c"], ["d", "d"]]);
    expect(lines[0]).toMatchObject({ top: 0, bottom: 20, left: 0, right: 140 });
  });
});

describe("what is copied", () => {
  test("a range across messages in a conversation, each message's part", () => {
    const log = document.createElement("div");
    log.setAttribute("role", "log");
    log.innerHTML = `<div data-said="Ann"><span data-nopick>Ann</span><p>hello there</p></div><div data-said="Bob"><p>good morning</p></div><div data-said="Cy"><p>never</p></div>`;
    document.body.append(log);
    const [a, b] = [...log.querySelectorAll("p")].map((p) => p.firstChild as Text);
    const r = document.createRange();
    r.setStart(a!, 6);
    r.setEnd(b!, 4);
    expect(copyText(r, log, (part) => part.toString())).toBe(`${t("pick.by", { who: "Ann" })}there\n\n${t("pick.by", { who: "Bob" })}good`);
    // Within one: its words, no name.
    r.setStart(b!, 5);
    r.setEnd(b!, 12);
    expect(copyText(r, log, (part) => part.toString())).toBe("morning");
    log.remove();
  });
});

test("dragging either handle across the other keeps the opposite caret fixed until release", () => {
  const host = document.createElement("div");
  host.innerHTML = '<div role="log"><p data-said="Ann">one two three<button data-nopick>menu</button></p><p data-said="Bob">next</p></div><div data-pick-slot></div><div class="mount"></div>';
  document.body.append(host);
  const log = host.firstElementChild!;
  const msg = log.firstElementChild as HTMLElement;
  const words = msg.firstChild!;
  const next = log.lastElementChild!.firstChild!;
  const root = createRoot(host.lastElementChild!);
  const done = vi.fn();
  const rect = (x: number, y: number, w: number, h: number) => new DOMRect(x, y, w, h);
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    return this === log ? rect(0, 0, 390, 400) : rect(0, 400, 390, 40);
  });
  vi.spyOn(Range.prototype, "getClientRects").mockImplementation(function (this: Range) {
    return [rect(20 + 8 * this.startOffset, 50, 8 * (this.endOffset - this.startOffset), 16)] as unknown as DOMRectList;
  });
  let hit = { node: words, offset: 1 };
  const caret = vi.spyOn(ui, "caretAt").mockImplementation(() => hit);
  vi.useFakeTimers({ toFake: ["requestAnimationFrame", "cancelAnimationFrame"] });
  const paint = () => act(() => vi.advanceTimersToNextFrame());
  const handle = (end: string) => document.querySelector<HTMLElement>(`[data-pick-handle="${end}"]`)!;
  const point = (el: Element, type: string) => act(() => {
    el.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, pointerId: 1, clientX: 50, clientY: 75 }));
  });
  try {
    act(() => root.render(<PickText msg={msg} caret={{ node: words, offset: 5 }} at={{ x: 60, y: 60 }} done={done} />));
    paint();
    expect(getSelection()?.toString()).toBe("two");
    expect(handle("start")).toBeTruthy();
    expect(handle("end")).toBeTruthy();
    const layer = handle("start").parentElement!;
    expect(handle("start").dispatchEvent(new Event("touchstart", { bubbles: true, cancelable: true }))).toBe(false);
    handle("start").click();
    expect(done).not.toHaveBeenCalled();

    point(handle("start"), "pointerdown");
    point(layer, "pointermove");
    expect(caret).toHaveBeenCalledWith(52, 58); // the letter above the grab, not the fingertip
    expect(getSelection()?.toString()).toBe("ne two");
    hit = { node: msg.querySelector("button")!.firstChild!, offset: 1 };
    point(layer, "pointermove");
    expect(getSelection()?.toString()).toBe("ne two");
    hit = { node: words, offset: 10 };
    point(layer, "pointermove");
    expect(getSelection()?.toString()).toBe(" th");
    point(layer, "pointerup");
    paint();

    point(handle("end"), "pointerdown");
    hit = { node: next, offset: 2 };
    point(layer, "pointermove");
    expect(getSelection()?.getRangeAt(0).endContainer).toBe(next);
    hit = { node: words, offset: 4 };
    point(layer, "pointermove");
    expect(getSelection()?.toString()).toBe("two");
    point(layer, "pointercancel");
    hit = { node: words, offset: 0 };
    point(layer, "pointermove");
    expect(getSelection()?.toString()).toBe("two");

    log.dispatchEvent(new MouseEvent("click", { bubbles: true, clientX: 1, clientY: 2 }));
    expect(done).toHaveBeenCalledTimes(1);
  } finally {
    act(() => root.unmount());
    host.remove();
    vi.useRealTimers();
    vi.restoreAllMocks();
  }
  expect(handle("start")).toBeNull();
  expect(pickingText()).toBe(false);
  expect(getSelection()?.rangeCount).toBe(0);
});
