// Portrait step-card positioning (src/chat/work.tsx overRow, src/ui.tsx PopSurface) and unified
// single-layer .no-bar scrolling: opening a step card near the top bar must pick the side with more
// clear room without moving [role=log].scrollTop or breaking Stick tail-following.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, useRef, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { knowMe, queryClient } from "../src/api/client";
import { Stick } from "../src/chat/stick";
import { resetSpans } from "../src/chat/spans";
import { overRow, WorkLine } from "../src/chat/work";
import { PHONE } from "../src/ui";

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const roots: ReturnType<typeof createRoot>[] = [];
let origInnerHeight: number;
let origInnerWidth: number;
let origMatchMedia: typeof window.matchMedia;

function setPhoneViewport(phone: boolean, width = 390, height = 844) {
  Object.defineProperty(window, "innerWidth", { value: width, configurable: true });
  Object.defineProperty(window, "innerHeight", { value: height, configurable: true });
  window.matchMedia = ((q: string) =>
    ({
      matches: q === PHONE ? phone : false,
      media: q,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList) as typeof window.matchMedia;
}

function stubSteps(thinkingText: string) {
  vi.stubGlobal("fetch", async () => {
    const data = [
      { id: "10.0", content: `<iridium:thinking>${thinkingText}</iridium:thinking>` },
      { id: "12.0", content: `<iridium:tool name="Bash" id="t1"><iridium:input>{"command":"uptime"}</iridium:input><iridium:result at="13.0">ok</iridium:result></iridium:tool>` },
    ];
    return new Response(JSON.stringify({ data, _data: { start: 10, end: 20, more: false } }), { headers: { "content-type": "application/json" } });
  });
}

function draw(node: ReactNode): HTMLDivElement {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>));
  return host;
}

beforeEach(() => {
  origInnerWidth = window.innerWidth;
  origInnerHeight = window.innerHeight;
  origMatchMedia = window.matchMedia;
  queryClient.setQueryData(["me"], LOCAL_ME);
  knowMe({ id: "home/o1", app: "home", login: "o1" });
});

afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  Object.defineProperty(window, "innerWidth", { value: origInnerWidth, configurable: true });
  Object.defineProperty(window, "innerHeight", { value: origInnerHeight, configurable: true });
  window.matchMedia = origMatchMedia;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  queryClient.removeQueries({ queryKey: ["record-block"] });
  act(() => resetSpans());
  document.body.innerHTML = "";
});

test("390x844 portrait: opening a near-top step card causes 0px scrollTop shift, keeps tail-following, opens below with single .no-bar scroll", async () => {
  setPhoneViewport(true, 390, 844);
  stubSteps("Load average spike investigation");

  const follows: boolean[] = [];
  function Harness() {
    const scroller = useRef<HTMLDivElement>(null);
    return (
      <div className="relative h-[844px] w-[390px]">
        <Stick scroller={scroller} tail={1} older={async () => false} draw={() => {}} place={{ top: null }} onFollow={(atEnd) => follows.push(atEnd)} bottom={76} style={{ paddingTop: 52, paddingBottom: 96 }}>
          <WorkLine channel="c-phone" n={1} session="s-phone" work={{ steps: 2, running: false, from: 10, to: 20, ms: 400 }} may />
        </Stick>
      </div>
    );
  }

  const host = draw(<Harness />);
  const log = host.querySelector<HTMLElement>("[role=log]")!;
  Object.defineProperty(log, "clientHeight", { value: 844, configurable: true });
  Object.defineProperty(log, "scrollHeight", { value: 1484, configurable: true });
  log.scrollTop = 640;
  log.getBoundingClientRect = () => new DOMRect(0, 0, 390, 844);

  // Expand the work line to reveal the step rows.
  const toggle = host.querySelector("button")!;
  await act(async () => toggle.click());
  await act(async () => {});

  const stepBtn = host.querySelector<HTMLButtonElement>("[data-step-row]")!;
  // Near-top position matching #1532 (~255px from top bar, where old ROOM=280 forced moveDown).
  stepBtn.getBoundingClientRect = () => new DOMRect(16, 255, 358, 28);

  follows.length = 0;
  await act(async () => stepBtn.click());
  await act(async () => {});

  // 1. Conversation scrollTop must not move by even 1px, and tail-following must stay intact.
  expect(log.scrollTop).toBe(640);
  expect(follows.includes(false)).toBe(false);

  // 2. Step popover opens below (457px > 195px above) with single outer .no-bar scroller.
  const positioner = document.body.querySelector<HTMLElement>("[data-side]")!;
  expect(positioner.getAttribute("data-side")).toBe("bottom");

  const popup = positioner.querySelector<HTMLElement>("[role=dialog]")!;
  expect(popup.style.maxHeight).toBe("457px");
  expect(popup.style.overflowY).toBe("auto");
  expect(popup.className).toContain("no-bar");
  expect(popup.className).toContain("overscroll-contain");

  // 3. Inner StepCard must not create a second nested vertical scroller.
  const innerCard = popup.firstElementChild as HTMLElement;
  expect(innerCard.className).not.toContain("overflow-y-auto");
});

test("overRow picks the side with larger clearance between top bar and composer without shifting scrollTop", () => {
  setPhoneViewport(true, 390, 844);
  const log = document.createElement("div");
  log.setAttribute("role", "log");
  log.style.paddingTop = "52px";
  log.style.paddingBottom = "96px";
  log.scrollTop = 320;
  log.getBoundingClientRect = () => new DOMRect(0, 0, 390, 844);
  const row = document.createElement("button");
  log.append(row);
  document.body.append(log);

  // Near top: above=195, below=457 -> bottom, 457
  row.getBoundingClientRect = () => new DOMRect(16, 255, 358, 28);
  expect(overRow(row)).toMatchObject({ side: "bottom", room: 457 });
  expect(log.scrollTop).toBe(320);

  // Near bottom: above=560, below=92 -> top, 560
  row.getBoundingClientRect = () => new DOMRect(16, 620, 358, 28);
  expect(overRow(row)).toMatchObject({ side: "top", room: 560 });
  expect(log.scrollTop).toBe(320);

  // Center tie: above=326, below=326 -> top, 326
  row.getBoundingClientRect = () => new DOMRect(16, 386, 358, 28);
  expect(overRow(row)).toMatchObject({ side: "top", room: 326 });

  // Tall top bar + no composer: row midpoint (444) > viewport/2 (422), yet below (378) > above (262) -> bottom
  log.style.paddingTop = "160px";
  log.style.paddingBottom = "0px";
  row.getBoundingClientRect = () => new DOMRect(16, 430, 358, 28);
  expect(overRow(row)).toMatchObject({ side: "bottom", room: 378 });

  // Standalone without [role=log] uses viewport bottom
  const loose = document.createElement("button");
  document.body.append(loose);
  loose.getBoundingClientRect = () => new DOMRect(16, 120, 358, 28);
  expect(overRow(loose)).toMatchObject({ side: "bottom", room: 688 });

  // Desktop returns undefined
  setPhoneViewport(false, 1280, 800);
  expect(overRow(row)).toBeUndefined();
});

test("tall top bar on portrait: PopSurface honors overRow explicit bottom side even when row midpoint is past viewport half", async () => {
  setPhoneViewport(true, 390, 844);
  stubSteps("Tall header check");

  const host = draw(
    <div role="log" style={{ paddingTop: 160, paddingBottom: 0 }}>
      <WorkLine channel="c-tall" n={1} session="s-tall" work={{ steps: 2, running: false, from: 10, to: 20, ms: 200 }} may />
    </div>,
  );
  const log = host.querySelector<HTMLElement>("[role=log]")!;
  log.getBoundingClientRect = () => new DOMRect(0, 0, 390, 844);
  log.scrollTop = 100;

  await act(async () => host.querySelector("button")!.click());
  await act(async () => {});
  const stepBtn = host.querySelector<HTMLButtonElement>("[data-step-row]")!;
  // Midpoint 444 > 844/2 (422), yet above=262 < below=378 -> must open below (378px), not flip to top.
  stepBtn.getBoundingClientRect = () => new DOMRect(16, 430, 358, 28);

  await act(async () => stepBtn.click());
  await act(async () => {});

  expect(log.scrollTop).toBe(100);
  const positioner = document.body.querySelector<HTMLElement>("[data-side]")!;
  expect(positioner.getAttribute("data-side")).toBe("bottom");
  expect(positioner.querySelector<HTMLElement>("[role=dialog]")!.style.maxHeight).toBe("378px");
});
