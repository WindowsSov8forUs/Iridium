// The phone's bottom panels, the sessions' sheet and a large window, sized by their heads: one height
// between them, kept on this device. They glide nowhere here (motion.ts reduced): each is at its end at once.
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

  /** A window 800 tall, the panels' boxes as tall as it; left as they are, 600 of each is seen. */
  const css = document.createElement("style");
  css.textContent = ".panel { padding-bottom: 200px; } .panel[data-maximized] { padding-bottom: 0px; }";
  const rect = HTMLElement.prototype.getBoundingClientRect;

  beforeEach(() => {
    origMatchMedia = window.matchMedia;
    setPhoneMatch(true);
    resetPhonePanelMaximized();
    document.head.append(css);
    document.documentElement.dataset.irSwitching = "";
    HTMLElement.prototype.getBoundingClientRect = function () {
      const top = this.closest("[data-maximized]") ? 0 : 200;
      return { top, bottom: top + 800, left: 0, right: 390, width: 390, height: 800, x: 0, y: top, toJSON() {} } as DOMRect;
    };
  });

  afterEach(() => {
    act(() => resetPhonePanelMaximized());
    window.matchMedia = origMatchMedia;
    css.remove();
    delete document.documentElement.dataset.irSwitching;
    HTMLElement.prototype.getBoundingClientRect = rect;
    localStorage.removeItem("sheetH.phone");
  });

  function draw(setOpen: (o: boolean, x?: number) => void = () => {}, onWinOpen: (o: boolean) => void = () => {}) {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    act(() => {
      root.render(
        <Tooltip.Provider>
          <Sheet open setOpen={setOpen} from={() => true} label="会话">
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
    const sheetEl = host.querySelector<HTMLElement>("[role=region]")!;
    const winEl = document.querySelector<HTMLElement>("[role=dialog]")!;
    const done = () => {
      act(() => root.unmount());
      host.remove();
    };
    return { sheetEl, winEl, done };
  }
  const grip = (panel: HTMLElement) => panel.querySelector<HTMLElement>("[data-phone-handle]")!;
  /** Tapped at t (ms), as the browser times it. */
  const tap = (panel: HTMLElement, t: number) =>
    act(() => {
      grip(panel).dispatchEvent(Object.defineProperty(new MouseEvent("click", { bubbles: true, detail: 1 }), "timeStamp", { value: t }));
    });

  test("the grip double-tapped makes every panel as tall as the window, stays there, and double-tapped again puts them back (kumo #280)", () => {
    const { sheetEl, winEl, done } = draw();
    // What each panel's grip says a press does.
    const says = () => [sheetEl, winEl].map((p) => grip(p).getAttribute("aria-label"));
    tap(sheetEl, 1000);
    expect(says()).toEqual([t("panel.expand"), t("panel.expand")]);
    tap(sheetEl, 1100);
    expect(says()).toEqual([t("panel.restore"), t("panel.restore")]);
    expect(localStorage.getItem("sheetMax.phone")).toBe("1");
    // The window's grip too.
    tap(winEl, 5000);
    tap(winEl, 5100);
    expect(says()).toEqual([t("panel.expand"), t("panel.expand")]);
    expect(localStorage.getItem("sheetMax.phone")).toBeNull();
    done();
  });

  const mouse = (type: string, target: EventTarget, y: number) =>
    act(() => {
      target.dispatchEvent(Object.assign(new Event(type, { bubbles: true, cancelable: true }), { pointerType: "mouse", button: 0, clientX: 180, clientY: y }));
    });
  const finger = (type: string, target: EventTarget, y: number) =>
    act(() => {
      const p = { clientX: 180, clientY: y } as Touch;
      target.dispatchEvent(new TouchEvent(type, { bubbles: true, cancelable: true, touches: type === "touchend" ? [] : [p], changedTouches: [p] }));
    });

  test("as tall as the window, its grip dragged down by a finger or a mouse sizes it and puts it back; let go near the top, it stays", () => {
    const onWinOpen = vi.fn();
    const { sheetEl, winEl, done } = draw(() => {}, onWinOpen);
    act(() => setPhonePanelMaximized(true));
    // A little way down and let go: still as tall as the window.
    mouse("pointerdown", grip(sheetEl), 10);
    mouse("pointermove", window, 20);
    mouse("pointerup", window, 20);
    expect(getPhonePanelMaximized()).toBe(true);
    // The sheet's grip dragged down by a mouse: back to a height of its own.
    mouse("pointerdown", grip(sheetEl), 10);
    mouse("pointermove", window, 210);
    mouse("pointerup", window, 210);
    expect(getPhonePanelMaximized()).toBe(false);
    expect(localStorage.getItem("sheetH.phone")).toBe("0.75");

    // The window's grip dragged down by a finger, the same.
    act(() => setPhonePanelMaximized(true));
    finger("touchstart", grip(winEl), 10);
    finger("touchmove", grip(winEl), 120);
    finger("touchmove", grip(winEl), 250);
    finger("touchend", grip(winEl), 250);
    expect(getPhonePanelMaximized()).toBe(false);
    expect(onWinOpen).not.toHaveBeenCalled();
    done();
  });

  test("dragged far down and let go: shut, its height kept for the next time", () => {
    localStorage.setItem("sheetH.phone", "0.75");
    const setOpen = vi.fn();
    const { sheetEl, done } = draw(setOpen);
    mouse("pointerdown", grip(sheetEl), 210);
    mouse("pointermove", window, 500);
    mouse("pointerup", window, 500);
    expect(setOpen).toHaveBeenCalledWith(false, 180);
    expect(localStorage.getItem("sheetH.phone")).toBe("0.75");
    done();
  });

  test("a window dragged far down and let go: shut, its height kept for the next time", async () => {
    localStorage.setItem("sheetH.phone", "0.75");
    const onWinOpen = vi.fn();
    const { winEl, done } = draw(() => {}, onWinOpen);
    mouse("pointerdown", grip(winEl), 210);
    mouse("pointermove", window, 500);
    expect(onWinOpen).not.toHaveBeenCalled();
    mouse("pointerup", window, 500);
    expect(onWinOpen).toHaveBeenCalledWith(false);
    expect(localStorage.getItem("sheetH.phone")).toBe("0.75");
    await vi.waitFor(() => expect(winEl.hidden).toBe(true), { timeout: 10_000 });
    done();
  });
});
