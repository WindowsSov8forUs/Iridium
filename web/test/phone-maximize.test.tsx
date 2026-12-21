import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { FileWindow } from "../src/file-window";
import { t } from "../src/i18n";
import { getPhonePanelMaximized, resetPhonePanelMaximized, setPhonePanelMaximized, Sheet } from "../src/sheet";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function setPhoneMatch(on: boolean) {
  window.matchMedia = ((query: string) =>
    ({
      matches: on && query.includes("519px"),
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList) as typeof window.matchMedia;
}

describe("mobile bottom panel maximize and restore", () => {
  let origMatchMedia: typeof window.matchMedia;

  beforeEach(() => {
    origMatchMedia = window.matchMedia;
    setPhoneMatch(true);
    resetPhonePanelMaximized();
  });

  afterEach(() => {
    act(() => resetPhonePanelMaximized());
    window.matchMedia = origMatchMedia;
  });

  function draw(setOpen: (o: boolean, x?: number) => void = () => {}, onWinOpen: (o: boolean) => void = () => {}) {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    act(() => {
      root.render(
        <Tooltip.Provider>
          <Sheet open setOpen={setOpen} size="half" name="phone" from={() => true} label="会话" onHeight={() => {}}>
            <div>sessions</div>
          </Sheet>
          <Dialog.Root defaultOpen onOpenChange={(o) => onWinOpen(o)}>
            <FileWindow keepMounted>
              <div data-content="">settings</div>
            </FileWindow>
          </Dialog.Root>
        </Tooltip.Provider>,
      );
    });
    const sheetEl = host.querySelector<HTMLElement>(".phone-sheet")!;
    const winEl = document.querySelector<HTMLElement>(".win")!;
    const done = () => {
      act(() => root.unmount());
      host.remove();
    };
    return { sheetEl, winEl, done };
  }
  const tap = (handle: HTMLElement) =>
    act(() => {
      handle.dispatchEvent(new MouseEvent("click", { bubbles: true, detail: 1 }));
    });

  test("the grip double-tapped makes every panel as tall as the window, stays there, and double-tapped again puts them back (kumo #280)", () => {
    const { sheetEl, winEl, done } = draw();
    const handle = () => sheetEl.querySelector<HTMLElement>("[data-phone-handle]")!;
    tap(handle());
    expect(getPhonePanelMaximized()).toBe(false);
    tap(handle());
    expect(getPhonePanelMaximized()).toBe(true);
    expect(localStorage.getItem("sheetMax.phone")).toBe("1");
    for (const panel of [sheetEl, winEl]) {
      expect(panel.hasAttribute("data-maximized")).toBe(true);
      expect(panel.querySelector("[data-phone-handle]")).toBeTruthy();
    }
    expect(handle().getAttribute("aria-label")).toBe(t("panel.restore"));
    expect(winEl.querySelector("[data-window-close]")).toBeNull();
    // The window's grip too.
    const winHandle = winEl.querySelector<HTMLElement>("[data-phone-handle]")!;
    tap(winHandle);
    tap(winHandle);
    expect(getPhonePanelMaximized()).toBe(false);
    expect(localStorage.getItem("sheetMax.phone")).toBeNull();
    for (const panel of [sheetEl, winEl]) expect(panel.hasAttribute("data-maximized")).toBe(false);
    done();
  });

  test("as tall as the window, its grip dragged down by a finger or a mouse sizes it and puts it back; let go near the top, it stays", () => {
    const onWinOpen = vi.fn();
    const { sheetEl, winEl, done } = draw(() => {}, onWinOpen);
    act(() => setPhonePanelMaximized(true));
    Object.defineProperty(window, "innerHeight", { configurable: true, value: 800 });
    for (const el of [sheetEl, winEl]) {
      Object.defineProperty(el, "offsetHeight", { configurable: true, value: 800 });
      el.getBoundingClientRect = () => ({ top: 0, bottom: 800, left: 0, right: 390, width: 390, height: 800, x: 0, y: 0, toJSON() {} }) as DOMRect;
    }
    const mouse = (type: string, target: EventTarget, y: number) =>
      act(() => {
        target.dispatchEvent(Object.assign(new Event(type, { bubbles: true, cancelable: true }), { pointerType: "mouse", button: 0, clientX: 180, clientY: y }));
      });
    const finger = (type: string, target: EventTarget, y: number) =>
      act(() => {
        const p = { clientX: 180, clientY: y } as Touch;
        target.dispatchEvent(new TouchEvent(type, { bubbles: true, cancelable: true, touches: type === "touchend" ? [] : [p], changedTouches: [p] }));
      });
    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => (cb(16), 1));
    try {
      // A little way down and let go: still as tall as the window.
      const grip = sheetEl.querySelector<HTMLElement>("[data-phone-handle]")!;
      mouse("pointerdown", grip, 10);
      mouse("pointermove", window, 20);
      mouse("pointerup", window, 20);
      expect(getPhonePanelMaximized()).toBe(true);
      // The sheet's grip dragged down by a mouse: back to a height of its own.
      mouse("pointerdown", grip, 10);
      mouse("pointermove", window, 120);
      mouse("pointermove", window, 400);
      mouse("pointerup", window, 400);
      expect(getPhonePanelMaximized()).toBe(false);
      expect(Number(localStorage.getItem("sheetH.phone"))).toBeCloseTo(410 / 800, 2);

      // The window's grip dragged down by a finger, the same.
      act(() => setPhonePanelMaximized(true));
      const winGrip = winEl.querySelector<HTMLElement>("[data-phone-handle]")!;
      finger("touchstart", winGrip, 10);
      finger("touchmove", winGrip, 120);
      finger("touchmove", winGrip, 250);
      finger("touchend", winGrip, 250);
      expect(getPhonePanelMaximized()).toBe(false);
      expect(onWinOpen).not.toHaveBeenCalled();
    } finally {
      rafSpy.mockRestore();
      done();
    }
  });

  test("dragging a scrolled sheet handle keeps list scrollTop steady during resize and on release", () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    act(() => {
      root.render(
        <Tooltip.Provider>
          <Sheet open setOpen={() => {}} size="half" name="phone" from={() => true} label="会话" onHeight={() => {}}>
            <div data-testid="list" style={{ paddingBottom: "12px", overflowY: "auto" }}>
              sessions
            </div>
          </Sheet>
        </Tooltip.Provider>,
      );
    });
    const sheetEl = host.querySelector<HTMLElement>(".phone-sheet")!;
    const listEl = host.querySelector<HTMLElement>("[data-testid='list']")!;
    const grip = sheetEl.querySelector<HTMLElement>("[data-phone-handle]")!;
    Object.defineProperty(window, "innerHeight", { configurable: true, value: 800 });
    Object.defineProperty(sheetEl, "offsetHeight", { configurable: true, value: 520 });
    sheetEl.getBoundingClientRect = () => ({ top: 280, bottom: 800, left: 0, right: 390, width: 390, height: 520, x: 0, y: 280, toJSON() {} }) as DOMRect;
    listEl.scrollTop = 240;

    const mouse = (type: string, target: EventTarget, y: number) =>
      act(() => {
        target.dispatchEvent(Object.assign(new Event(type, { bubbles: true, cancelable: true }), { pointerType: "mouse", button: 0, clientX: 180, clientY: y }));
      });
    try {
      mouse("pointerdown", grip, 290);
      mouse("pointermove", window, 260);
      // Expanding to roof (800 - 520 = +280px) pads the scroller by the same slack so scrollTop stays intact.
      expect(sheetEl.hasAttribute("data-sizing")).toBe(true);
      expect(listEl.style.paddingBottom).toBe("292px");
      expect(listEl.scrollTop).toBe(240);
      // First drag move paints at the dragged height immediately without waiting for a second frame.
      expect(sheetEl.style.transform).toBe("translate3d(0, 250px, 0)");

      mouse("pointerup", window, 260);
      expect(sheetEl.hasAttribute("data-sizing")).toBe(false);
      expect(listEl.style.paddingBottom).toBe("12px");
      expect(listEl.scrollTop).toBe(240);
    } finally {
      localStorage.removeItem("sheetH.phone");
      document.documentElement.style.removeProperty("--phone-panel-h");
      act(() => root.unmount());
      host.remove();
    }
  });

  test("dragged 36px+ past its floor and let go: closes without overwriting the saved height", () => {
    localStorage.setItem("sheetH.phone", "0.75");
    const setOpen = vi.fn();
    const { sheetEl, done } = draw(setOpen);
    Object.defineProperty(window, "innerHeight", { configurable: true, value: 800 });
    Object.defineProperty(sheetEl, "offsetHeight", { configurable: true, value: 600 });
    sheetEl.getBoundingClientRect = () =>
      ({ top: 200, bottom: 800, left: 0, right: 390, width: 390, height: 600, x: 0, y: 200, toJSON() {} }) as DOMRect;
    const grip = sheetEl.querySelector<HTMLElement>("[data-phone-handle]")!;
    const mouse = (type: string, target: EventTarget, y: number) =>
      act(() => {
        target.dispatchEvent(
          Object.assign(new Event(type, { bubbles: true, cancelable: true }), {
            pointerType: "mouse",
            button: 0,
            clientX: 180,
            clientY: y,
          }),
        );
      });
    try {
      mouse("pointerdown", grip, 210);
      mouse("pointermove", window, 460);
      mouse("pointerup", window, 460);
      expect(setOpen).toHaveBeenCalledWith(false, 180);
      expect(localStorage.getItem("sheetH.phone")).toBe("0.75");
    } finally {
      localStorage.removeItem("sheetH.phone");
      document.documentElement.style.removeProperty("--phone-panel-h");
      done();
    }
  });

  test("phone window dragged 36px+ past its floor closes down without overwriting the saved height", async () => {
    localStorage.setItem("sheetH.phone", "0.75");
    const onWinOpen = vi.fn();
    const { winEl, done } = draw(() => {}, onWinOpen);
    Object.defineProperty(window, "innerHeight", { configurable: true, value: 800 });
    Object.defineProperty(winEl, "offsetHeight", { configurable: true, value: 600 });
    winEl.getBoundingClientRect = () =>
      ({ top: 200, bottom: 800, left: 0, right: 390, width: 390, height: 600, x: 0, y: 200, toJSON() {} }) as DOMRect;
    const grip = winEl.querySelector<HTMLElement>("[data-phone-handle]")!;
    const mouse = (type: string, target: EventTarget, y: number) =>
      act(() => {
        target.dispatchEvent(
          Object.assign(new Event(type, { bubbles: true, cancelable: true }), {
            pointerType: "mouse",
            button: 0,
            clientX: 180,
            clientY: y,
          }),
        );
      });
    try {
      mouse("pointerdown", grip, 210);
      mouse("pointermove", window, 460);
      expect(winEl.style.transform).toBe("translate3d(0, 450px, 0)");
      expect(onWinOpen).not.toHaveBeenCalled();

      mouse("pointerup", window, 460);
      expect(onWinOpen).toHaveBeenCalledWith(false);
      expect(localStorage.getItem("sheetH.phone")).toBe("0.75");
      expect(winEl.hasAttribute("data-closed")).toBe(true);
      expect(winEl.style.getPropertyValue("--unfold-from")).toBe("translateY(calc(100% + 20px))");
      expect(winEl.style.height).toBe("");
      expect(winEl.style.transform).toBe("");

      // Flush queueMicrotask and keepMounted exit to hidden, verifying MutationObserver clears --unfold-from.
      await act(async () => {});
      expect(winEl.hidden).toBe(true);
      expect(winEl.style.getPropertyValue("--unfold-from")).toBe("");
    } finally {
      localStorage.removeItem("sheetH.phone");
      document.documentElement.style.removeProperty("--phone-panel-h");
      done();
    }
  });
});
