// A computer's window in the portrait layout (kumo #149, #151): the sessions' sheet comes out by a
// mouse dragged up from the composer's stack (not its box, where a drag chooses words) and by a
// wheel or a touchpad's two fingers pushed up over the stack, as a finger's swipe up brings it.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, test, vi } from "vitest";
import { PULL, Sheet } from "../src/sheet";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function mount() {
  const box = document.createElement("div");
  document.body.append(box);
  const root = createRoot(box);
  const setOpen = vi.fn();
  act(() =>
    root.render(
      <>
        <div {...{ [PULL]: "" }}>
          <div className="rim">rim</div>
          <textarea className="words" defaultValue="hi" />
        </div>
        <div className="chat">chat</div>
        <Sheet open={false} setOpen={setOpen} from={() => true} label="s">
          <div />
        </Sheet>
      </>,
    ),
  );
  const done = () => {
    act(() => root.unmount());
    box.remove();
  };
  return { box, setOpen, done };
}

let clock = 1000;
const wheel = (el: Element, dy: number) =>
  act(() => {
    const e = new WheelEvent("wheel", { deltaY: dy, clientX: 300, clientY: 600, bubbles: true });
    Object.defineProperty(e, "timeStamp", { value: (clock += 16) });
    el.dispatchEvent(e);
  });

/** A drag let go: the sheet glides first, and the page is told once that frame is painted. */
const told = (f: () => void) => vi.waitFor(f, { timeout: 10_000 });

const drag = (el: Element) =>
  act(() => {
    const at = (type: string, y: number) => {
      const e = new MouseEvent(type, { clientX: 300, clientY: y, button: 0, bubbles: true, cancelable: true });
      Object.defineProperty(e, "pointerType", { value: "mouse" });
      Object.defineProperty(e, "timeStamp", { value: (clock += 16) });
      el.dispatchEvent(e);
    };
    at("pointerdown", 600);
    at("pointermove", 590);
    at("pointermove", 520);
    at("pointermove", 400);
    at("pointerup", 400);
  });

test("a wheel or two fingers pushed up over the composer's stack bring the sheet", () => {
  const { box, setOpen, done } = mount();
  wheel(box.querySelector(".chat")!, 200); // the conversation scrolls, nothing more
  expect(setOpen).not.toHaveBeenCalled();
  wheel(box.querySelector(".rim")!, 15);
  expect(setOpen).not.toHaveBeenCalled(); // a little: not yet
  wheel(box.querySelector(".rim")!, 15);
  wheel(box.querySelector(".rim")!, 15);
  expect(setOpen.mock.calls[0]?.[0]).toBe(true);
  setOpen.mockClear();
  wheel(box.querySelector(".rim")!, 200); // its own momentum, right after
  expect(setOpen).not.toHaveBeenCalled();
  done();
});

test("a push the other way (natural scrolling off) brings it too", () => {
  const { box, setOpen, done } = mount();
  clock += 2000;
  wheel(box.querySelector(".rim")!, -25);
  wheel(box.querySelector(".rim")!, -25);
  expect(setOpen.mock.calls[0]?.[0]).toBe(true);
  done();
});

test("a mouse dragged up from the stack brings it; from the box it chooses words", async () => {
  const { box, setOpen, done } = mount();
  drag(box.querySelector(".words")!);
  expect(setOpen).not.toHaveBeenCalled();
  drag(box.querySelector(".rim")!);
  await told(() => expect(setOpen).toHaveBeenCalledWith(true, 300));
  done();
});

test("from the box while it is empty, a mouse dragged up brings it: no words to choose there", async () => {
  const { box, setOpen, done } = mount();
  const words = box.querySelector<HTMLTextAreaElement>(".words")!;
  words.value = "";
  drag(words);
  await told(() => expect(setOpen).toHaveBeenCalledWith(true, 300));
  done();
});

// Out (kumo #277): two fingers pulled down over its grip and head put it away, as a finger's swipe
// down on the dock does; not the gesture that brought it out, still going by its momentum.
test("out, two fingers pulled down over its head put it away; pushed up, or over what it holds, nothing", () => {
  const box = document.createElement("div");
  document.body.append(box);
  const root = createRoot(box);
  const setOpen = vi.fn();
  // The gesture that brings it out begins before it is out (its clock: performance.now()).
  let t = 100_000;
  const now = vi.spyOn(performance, "now").mockReturnValue(t + 1060);
  const spin = (el: Element, dy: number, y: number, gap = 16) =>
    act(() => {
      const e = new WheelEvent("wheel", { deltaY: dy, bubbles: true });
      Object.defineProperties(e, { timeStamp: { value: (t += gap) }, clientX: { value: 200 }, clientY: { value: y } });
      el.dispatchEvent(e);
    });
  spin(document.body, 30, 600, 1000);
  act(() =>
    root.render(
      <Sheet open setOpen={setOpen} from={() => true} label="s">
        <div className="list">list</div>
      </Sheet>,
    ),
  );
  const panel = box.querySelector<HTMLElement>("[role=region]")!;
  const list = box.querySelector<HTMLElement>(".list")!;
  // Its momentum, then the same fingers turned back: the gesture that brought it out.
  for (let i = 0; i < 8; i++) spin(panel, -20, 10);
  expect(setOpen).not.toHaveBeenCalled();
  // A new gesture: pushed up over the head, nothing.
  spin(panel, 80, 10, 400);
  expect(setOpen).not.toHaveBeenCalled();
  // Pulled down over what it holds, below its head: the list's.
  spin(list, -80, 300, 400);
  expect(setOpen).not.toHaveBeenCalled();
  // Pulled down over its head: away.
  spin(panel, -20, 10, 400);
  spin(panel, -25, 10);
  expect(setOpen).toHaveBeenCalledWith(false, 200);
  now.mockRestore();
  act(() => root.unmount());
  box.remove();
});
