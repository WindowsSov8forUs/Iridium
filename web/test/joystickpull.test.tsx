// The joystick (chat/joystick.tsx) in the composer's place keeps a finger's moves (kumo,
// 2026-12-08: pushed up, it brought the sessions' sheet): a swipe up from the composer's stack
// brings the sheet (sheet.tsx PULL), one from the joystick or the bar it is in does not.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, test } from "vitest";
import { LAYER } from "../src/chat/joystick";
import { Panel } from "../src/panel";
import { PULL, Sheet } from "../src/sheet";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

test("a swipe up from the joystick is its own, not the sheet's", () => {
  const box = document.createElement("div");
  document.body.append(box);
  const root = createRoot(box);
  act(() =>
    root.render(
      <>
        {/* The home page takes a finger's moves on all of it: not its foot's (kumo, 2026-12-23). */}
        <div className="touch-none">
          <p className="page">home</p>
          <div {...{ [PULL]: "" }} className="foot" />
        </div>
        <div {...{ [PULL]: "" }}>
          <div className="composer">box</div>
          <div {...{ [LAYER]: "" }}>
            <button type="button" className="stick touch-none">stick</button>
            <button type="button" className="copy">copy</button>
          </div>
        </div>
        <Sheet open={false} setOpen={() => {}} from={() => true} label="s">
          <div />
        </Sheet>
      </>,
    ),
  );
  /** Whether a swipe up on it brings the sheet. */
  const brings = (sel: string) => {
    const el = box.querySelector(sel)!;
    act(() => {
      const touch = (type: string, y: number) => {
        const e = new Event(type, { bubbles: true, cancelable: true });
        Object.defineProperty(e, "touches", { value: type === "touchend" ? [] : [{ clientX: 300, clientY: y }] });
        el.dispatchEvent(e);
      };
      touch("touchstart", 600);
      touch("touchmove", 590);
      touch("touchmove", 520);
      touch("touchend", 520);
    });
    const { heads } = Panel.sheet!;
    act(() => Panel.sheet!.stand(false));
    return heads;
  };
  expect([".stick", ".copy", ".composer", ".page", ".foot"].filter(brings)).toEqual([".composer", ".foot"]);
  act(() => root.unmount());
  box.remove();
});
