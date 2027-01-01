// A finger brings the phone's sheet out (src/sheet.tsx): its end is heard though what it went down on
// is gone from the page, and the sheet stands where the page has it once the glide is over.
import { act, useState } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { Panel } from "../src/panel";
import { glideSheet, PULL, Sheet } from "../src/sheet";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let box: HTMLElement, root: ReturnType<typeof createRoot>;
let keep = true; // whether the page takes what it is told
function Page() {
  const [open, setOpen] = useState(false);
  return (
    <>
      <div {...{ [PULL]: "" }} />
      <Sheet open={open} setOpen={(o) => keep && setOpen(o)} from={() => true} label="s">
        <div />
      </Sheet>
    </>
  );
}
/** Whether it is out, or on its way there; whether the page has it so. */
const out = () => [Panel.sheet!.heads, !Panel.sheet!.box.hasAttribute("aria-hidden")];
const until = (so: () => void) => vi.waitFor(async () => (await act(async () => {}), so()), { timeout: 10_000 });
const touch = (el: Element, type: string, y?: number) =>
  act(() => {
    const e = new Event(type, { bubbles: true, cancelable: true });
    Object.defineProperty(e, "touches", { value: y === undefined ? [] : [{ clientX: 100, clientY: y }] });
    el.dispatchEvent(e);
  });

beforeEach(() => {
  keep = true;
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  act(() => root.render(<Page />));
});
afterEach(() => {
  act(() => root.unmount());
  box.remove();
});

test("what the finger went down on is taken away: its moves and its end are heard yet", async () => {
  const row = document.createElement("div");
  box.querySelector(`[${PULL}]`)!.append(row);
  touch(row, "touchstart", 700);
  touch(row, "touchmove", 680);
  touch(row, "touchmove", 600);
  row.remove();
  touch(row, "touchmove", 200);
  touch(row, "touchend");
  await until(() => expect(out()).toEqual([true, true]));
});

test("told, and the page keeps it shut: it goes back down", async () => {
  keep = false;
  act(() => glideSheet(true, () => {}));
  expect(out()).toEqual([true, false]);
  await until(() => expect(out()).toEqual([false, false]));
});
