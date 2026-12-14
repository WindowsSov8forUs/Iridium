import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import { t } from "../src/i18n";
import { Hand } from "../src/chat/channel/hand";
import { dropPicks, takePicks } from "../src/chat/channel/picks";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  queryClient.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

test("omits persona prompt text on cards, preserves Mac horizontal wheel, converts vertical wheel, and never resets scrollLeft on hover", async () => {
  const RO = globalThis.ResizeObserver;
  const width = 390;
  globalThis.ResizeObserver = class {
    cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) {
      this.cb = cb;
    }
    observe(el: Element) {
      Object.defineProperty(el, "clientWidth", { configurable: true, get: () => width });
      this.cb([], this as unknown as ResizeObserver);
    }
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;

  try {
    queryClient.setQueryData(["me"], { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, admin: true, bash: true, usedToday: 0 });
    queryClient.setQueryData(["apps"], { ownName: "Kumo-2", apps: [{ id: "h1", name: "Kumo-2", host: true, online: true, usedToday: 0 }], logins: [], invites: [] });
    queryClient.setQueryData(["agents"], [
      { agent: "claude", name: "Claude" },
      { agent: "codex", name: "Codex" },
      { agent: "pi", name: "Pi" },
    ]);
    queryClient.setQueryData(["roles", 0], [
      { id: "r1", name: "RoleA", agent: "claude", used: 30, persona: "你负责监督整个项目" },
      { id: "r2", name: "RoleB", agent: "codex", used: 20 },
      { id: "r3", name: "RoleC", agent: "pi", used: 10 },
    ]);
    setCarried("list", [{ id: "ch1", title: "", cwd: "/home/kumo/Iridium", updatedAt: 1, agent: "claude", status: "idle", hosted: false, live: false, channel: true } as never]);

    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <Hand channel="ch1" show />
        </QueryClientProvider>,
      );
    });

    // Persona prompt line must not appear on the card face.
    expect(host.textContent).not.toContain("你负责监督");

    const strip = host.querySelector<HTMLDivElement>(".overflow-x-auto")!;
    expect(strip).not.toBeNull();
    Object.defineProperty(strip, "scrollWidth", { configurable: true, value: 900 });
    Object.defineProperty(strip, "clientWidth", { configurable: true, value: 390 });

    const scrollSpy = vi.spyOn(strip, "scrollTo").mockImplementation((opts?: ScrollToOptions | number) => {
      if (typeof opts === "object" && opts && typeof opts.left === "number") strip.scrollLeft = opts.left;
    });

    // Mac trackpad horizontal swipe (deltaX present) is left to native scrolling (not prevented).
    const macHoriz = new WheelEvent("wheel", { deltaX: 24, deltaY: 6, cancelable: true });
    strip.dispatchEvent(macHoriz);
    expect(macHoriz.defaultPrevented).toBe(false);

    // Pure vertical mouse wheel is prevented and smoothly moves scrollLeft horizontally.
    const mouseVert = new WheelEvent("wheel", { deltaX: 0, deltaY: 120, cancelable: true });
    strip.dispatchEvent(mouseVert);
    expect(mouseVert.defaultPrevented).toBe(true);
    expect(strip.scrollLeft).toBe(120);

    // Simulate scrolling further and hovering cards with mouse: scrollLeft never resets.
    strip.scrollLeft = 220;
    act(() => strip.dispatchEvent(new Event("scroll")));
    scrollSpy.mockClear();

    const cards = host.querySelectorAll<HTMLButtonElement>("[data-card-pick]");
    expect(cards.length).toBeGreaterThanOrEqual(3);
    act(() => {
      cards[1]!.parentElement!.dispatchEvent(new PointerEvent("pointerenter", { bubbles: true, pointerType: "mouse" }));
    });
    act(() => {
      cards[2]!.parentElement!.dispatchEvent(new PointerEvent("pointerenter", { bubbles: true, pointerType: "mouse" }));
    });

    expect(scrollSpy).not.toHaveBeenCalled();
    expect(strip.scrollLeft).toBe(220);
  } finally {
    globalThis.ResizeObserver = RO;
  }
});

test("right-clicking a role card opens context menu with two-step Delete role", async () => {
  const RO = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class {
    cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) { this.cb = cb; }
    observe(el: Element) {
      Object.defineProperty(el, "clientWidth", { configurable: true, get: () => 900 });
      this.cb([], this as unknown as ResizeObserver);
    }
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;

  try {
    queryClient.setQueryData(["me"], { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, admin: true, bash: true, usedToday: 0 });
    queryClient.setQueryData(["apps"], { ownName: "Kumo-2", apps: [{ id: "h1", name: "Kumo-2", host: true, online: true, usedToday: 0 }], logins: [], invites: [] });
    queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude" }]);
    queryClient.setQueryData(["roles", 0], [{ id: "r1", name: "RoleA", agent: "claude", used: 30 }]);
    setCarried("list", [{ id: "ch1", title: "", cwd: "/home/kumo/Iridium", updatedAt: 1, agent: "claude", status: "idle", hosted: false, live: false, channel: true } as never]);
    const del = vi.spyOn(api, "deleteRole").mockResolvedValue({ ok: true });

    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <Hand channel="ch1" show />
        </QueryClientProvider>,
      );
    });

    const card = host.querySelector<HTMLButtonElement>('[data-card-pick][aria-label="RoleA"]')!;
    expect(card).not.toBeNull();
    act(() => {
      card.parentElement!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 120, clientY: 160 }));
    });

    const delItem = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes(t("role.delete")))!;
    expect(delItem).toBeDefined();
    // First click arms confirmation; second click deletes.
    act(() => delItem.click());
    expect(del).not.toHaveBeenCalled();
    const confirmItem = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes(t("role.deleteSure")))!;
    expect(confirmItem).toBeDefined();
    await act(async () => {
      confirmItem.click();
    });
    expect(del).toHaveBeenCalledWith("r1");
  } finally {
    globalThis.ResizeObserver = RO;
  }
});

test("bottom drill-down bar switches recommended -> server roles -> agent model cards while keeping picks across levels", async () => {
  const RO = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class {
    cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) { this.cb = cb; }
    observe(el: Element) {
      Object.defineProperty(el, "clientWidth", { configurable: true, get: () => 390 });
      this.cb([], this as unknown as ResizeObserver);
    }
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;

  try {
    dropPicks("ch-drill");
    queryClient.setQueryData(["me"], { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, admin: true, bash: true, usedToday: 0 });
    queryClient.setQueryData(["apps"], {
      ownName: "Kumo-2",
      apps: [
        { id: "h1", name: "Kumo-2", host: true, online: true, usedToday: 0 },
        { id: "n1", name: "starfx", type: "iridium", online: true, far: true, shares: ["agy"], usedToday: 0 },
      ],
      logins: [
        { app: "n1", id: "agy", name: "Antigravity", online: true, approvedAt: 1, usedToday: 0 },
      ],
      invites: [],
    });
    queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude" }]);
    queryClient.setQueryData(["roles", 0], [{ id: "r-local", name: "LocalRole", agent: "claude", used: 30 }]);
    queryClient.setQueryData(["roles", 0, "at", "n1"], [{ id: "r-far", name: "Naimao", agent: "agy", used: 40 }]);
    queryClient.setQueryData(["roles", 0, "used", "kinds"], {});
    queryClient.setQueryData(["agent-choices", "agy", "", "n1", "agy"], {
      efforts: ["low", "high"],
      models: [
        { value: "hydrogen", name: "Gemini 4 Hydrogen", default: true, efforts: ["low", "high"] },
        { value: "carbon", name: "Carbon", efforts: ["low", "high"] },
      ],
    });
    setCarried("list", [{ id: "ch-drill", title: "", cwd: "/home/kumo/Iridium", updatedAt: 1, agent: "claude", status: "idle", hosted: false, live: false, channel: true } as never]);

    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <Hand channel="ch-drill" show />
        </QueryClientProvider>,
      );
    });

    // Level 0: Recommended + server chips (Kumo-2, starfx)
    const nav = () => host.querySelector<HTMLElement>("[data-hand-drill]")!;
    expect(nav().getAttribute("data-hand-drill")).toBe("recommended");
    const starfxBtn = host.querySelector<HTMLButtonElement>('[data-drill-server="n1"]')!;
    expect(starfxBtn).not.toBeNull();
    expect(starfxBtn.textContent).toContain("starfx");

    // Level 1: Click starfx -> wheel shows starfx's role cards (Naimao), bottom shows starfx's agents (Antigravity)
    act(() => starfxBtn.click());
    expect(nav().getAttribute("data-hand-drill")).toBe("server");
    const cardLabels = () => [...host.querySelectorAll<HTMLButtonElement>("[data-card-pick]")].map((b) => b.getAttribute("aria-label"));
    expect(cardLabels()).toEqual(["Naimao"]);

    // Level 2: Click Antigravity -> wheel shows Antigravity's model cards (Gemini 4 Hydrogen, Carbon)
    const agyBtn = host.querySelector<HTMLButtonElement>('[data-drill-agent="agy"]')!;
    expect(agyBtn).not.toBeNull();
    act(() => agyBtn.click());
    expect(nav().getAttribute("data-hand-drill")).toBe("agent");
    expect(cardLabels()).toEqual(["Gemini 4 Hydrogen", "Carbon"]);

    // Pick Carbon, then navigate back to Recommended: Carbon stays picked!
    const carbonCard = host.querySelector<HTMLButtonElement>('[data-card-pick][aria-label="Carbon"]')!;
    act(() => carbonCard.click());
    act(() => host.querySelector<HTMLButtonElement>('[data-drill-back="recommended"]')!.click());
    expect(nav().getAttribute("data-hand-drill")).toBe("recommended");

    const picked = takePicks("ch-drill");
    expect(picked).toHaveLength(1);
    expect(picked[0]!.body).toMatchObject({ node: "n1", agent: "agy", model: "carbon" });
  } finally {
    dropPicks("ch-drill");
    globalThis.ResizeObserver = RO;
  }
});

test("Hand recommended wheel restores recent non-role model, effort and avatar", async () => {
  const RO = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  try {
    queryClient.setQueryData(["me"], { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, admin: true, bash: true, usedToday: 0 });
    queryClient.setQueryData(["apps"], {
      ownName: "Kumo-2",
      apps: [
        { id: "self", name: "Kumo-2", host: true, online: true },
        { id: "n1", name: "starfx", type: "iridium", online: true, far: true, shares: ["agy"], linkGrant: { bash: true } },
      ],
      logins: [
        { app: "n1", id: "agy", name: "Antigravity", online: true, approvedAt: 1, usedToday: 0 },
      ],
      invites: [],
    });
    queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude" }]);
    queryClient.setQueryData(["roles", 0], []);
    queryClient.setQueryData(["roles", 0, "at", "n1"], []);
    queryClient.setQueryData(["roles", 0, "used", "kinds"], {});
    queryClient.setQueryData(["roles", 0, "used", "kinds"], { "n1/agy": 5000 });
    queryClient.setQueryData(["roles", 0, "used", "recent"], [
      {
        node: "n1",
        agent: "agy",
        model: "carbon",
        effort: "high",
        avatar: "/v1/internal/agents/agy/avatar?model=carbon&node=n1&v=v1",
        used: 9000,
      },
    ]);
    queryClient.setQueryData(["agent-choices", "agy", "", "n1", "agy"], {
      efforts: ["low", "high"],
      models: [
        { value: "hydrogen", name: "Gemini 4 Hydrogen", default: true, efforts: ["low", "high"] },
        { value: "carbon", name: "Carbon", avatar: "/v1/internal/agents/agy/avatar?model=carbon&node=n1&v=v1", efforts: ["low", "high"] },
      ],
    });
    setCarried("list", [{ id: "ch-recent", title: "", cwd: "/home/kumo/Iridium", updatedAt: 1, agent: "claude", status: "idle", hosted: false, live: false, channel: true } as never]);

    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <Hand channel="ch-recent" show />
        </QueryClientProvider>,
      );
    });

    const cards = [...host.querySelectorAll<HTMLButtonElement>("[data-card-pick]")];
    expect(cards.length).toBeGreaterThan(0);
    // Restored Carbon card comes first ahead of bare default Antigravity.
    expect(cards[0]!.getAttribute("aria-label")).toBe("Carbon");
    const firstCard = cards[0]!.closest("div")!;
    expect(firstCard.textContent).toMatch(/High|高/);
    const img = firstCard.querySelector("img");
    expect(img?.getAttribute("src")).toBe("/v1/internal/agents/agy/avatar?model=carbon&node=n1&v=v1");

    act(() => cards[0]!.click());
    const picked = takePicks("ch-recent");
    expect(picked).toHaveLength(1);
    expect(picked[0]!.body).toMatchObject({ node: "n1", agent: "agy", model: "carbon", effort: "high" });
  } finally {
    dropPicks("ch-recent");
    globalThis.ResizeObserver = RO;
  }
});
