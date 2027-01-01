import { QueryClientProvider } from "@tanstack/react-query";
import { Tooltip } from "@base-ui/react/tooltip";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, test, vi, onTestFinished } from "vitest";
import { api, queryClient as qc } from "../src/api/client";
import { t } from "../src/i18n";
import { choicesQ } from "../src/chat/choices";
import { Hand, inviteOnly, membersOf, stageOf, wheelArc, type Card } from "../src/chat/channel/hand";
import { dropPicks, takePicks, undeal } from "../src/chat/channel/picks";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

async function mountHand(fetchPreview: (url: URL, signal?: AbortSignal | null) => Promise<Response>) {
  qc.clear();
  localStorage.clear();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const requests = vi.spyOn(globalThis, "fetch").mockImplementation((url, init) => fetchPreview(new URL(String(url), "http://test"), init?.signal));
  const choices = { models: [{ value: "opus", name: "Opus", default: true, efforts: ["low", "high"] }], efforts: ["low", "high"] };
  qc.setQueryData(["me"], { id: "home/o1", node: "home", admin: true, bash: true, all: true });
  qc.setQueryData(["apps"], {
    apps: [
      { id: "prompt", name: "Writing", far: true, shares: ["claude"], type: "iridium", online: true, linkGrant: { guilds: [1] } },
      { id: "looks", name: "Art", type: "iridium", online: true, linkGrant: { all: true } },
    ],
    logins: [{ app: "prompt", id: "claude", name: "Claude", approvedAt: 1 }],
  });
  qc.setQueryData(["agents"], [{ agent: "claude", name: "Claude" }]);
  qc.setQueryData(choicesQ("claude", { channel: "c1" }).queryKey, choices);
  qc.setQueryData(choicesQ("claude", { node: "prompt", login: "claude" }).queryKey, choices);
  qc.setQueryData(["members", "c1"], { channel: "c1", me: "home/o1", members: [] });
  qc.setQueryData(["templates", 0, "", ""], [{ id: "t", name: "Review", persona: "Check" }]);
  qc.setQueryData(["appearances", 0, "", ""], [{ id: "a", name: "Cake" }]);
  // The same IDs can exist in several libraries, even across different types.
  qc.setQueryData(["templates", 0, "prompt", ""], [{ id: "t", name: "Remote review", persona: "Check the work" }]);
  qc.setQueryData(["appearances", 0, "prompt", ""], []);
  qc.setQueryData(["templates", 0, "looks", ""], []);
  qc.setQueryData(["appearances", 0, "looks", ""], [{ id: "a", name: "Remote cake", avatar: "/remote.png" }]);
  qc.setQueryData(["modeluses", 0, ""], []);
  vi.spyOn(api, "agentChoices").mockResolvedValue(choices);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const el = (selector: string, index = 0) => host.querySelectorAll<HTMLElement>(selector)[index]!;
  const slide = (selector: string, key: string) =>
    act(() => {
      el(selector + ' [role="slider"]').dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true }));
    });
  const swipe = (target: HTMLElement, x: number, y: number) =>
    act(() => {
      for (const type of ["pointerdown", "pointermove", "pointerup"]) {
        const start = type === "pointerdown";
        target.dispatchEvent(new MouseEvent(type, { bubbles: true, button: 0, clientX: start ? 0 : x, clientY: start ? 0 : y }));
      }
    });
  onTestFinished(async () => {
    await act(async () => root.unmount());
    dropPicks("c1");
    undeal("c1");
    host.remove();
    qc.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });
  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <Tooltip.Provider>
          <Hand channel="c1" show />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  const rename = (index: number, nick: string) => {
    act(() => el(`[data-placed-card] button[title="${t("hand.rename")}"]`, index).click());
    const name = el("[data-placed-card] input") as HTMLInputElement;
    act(() => {
      name.value = nick;
      name.blur();
    });
  };
  const send = () => {
    let cards: Card[] = [];
    act(() => {
      cards = takePicks("c1");
    });
    return membersOf("c1", cards);
  };
  return { el, slide, swipe, rename, send, requests };
}

test("copies of a model keep independent edits when the peer has no preview endpoints", async () => {
  const { el, slide, swipe, rename, send, requests } = await mountHand(async () => new Response("{}", { status: 404 }));
  slide("[data-model-source]", "End");
  await act(async () => el("[data-card-pick]").click());
  slide("[data-placed-card]", "Home");
  rename(0, "Mina");
  act(() => el("[data-agent-pick]").click());
  act(() => el('[data-card-option="t"][data-source="prompt"]').click());
  act(() => el('[data-craft-tab="appearance"]').click());
  swipe(el('[data-card-option="a"][data-source="looks"]'), 0, -80);
  expect(el("[data-placed-card]").textContent).toContain("Remote review");
  expect(el("[data-placed-card] img").getAttribute("src")).toBe("/remote.png");
  expect(el('[data-card-option="a"][data-source=""]').getAttribute("aria-pressed")).toBe("false");
  act(() => el("[data-craft-back]").click());
  swipe(el("[data-card-pick]"), 0, -80);
  swipe(el("[data-agent-pick]"), 200, 0);
  act(() => el("[data-card-pick]").click());
  swipe(el("[data-agent-pick]", 2), 0, 80);
  await act(async () => {});
  const [first, second, ...rest] = send();
  for (const body of [first, second]) {
    expect(body).not.toHaveProperty("previewNick");
    expect(body).not.toHaveProperty("previewColor");
  }
  expect(rest).toEqual([]);
  expect(first).toMatchObject({ model: "opus", effort: "high", on: [{ message: { from: ["home/o1"] } }] });
  expect(first?.template).toBeUndefined();
  expect(first?.appearance).toBeUndefined();
  expect(second).toMatchObject({ model: "opus", effort: "low", template: "t", templateNode: "prompt", appearance: "a", appearanceNode: "looks", on: [] });
  expect(first?.nick).toBeUndefined();
  expect(second?.nick).toBe("Mina");
  expect(requests.mock.calls.some(([url]) => String(url).includes("/internal/utils/names"))).toBe(false);
});

test("a timed-out peer releases both previews for the next card", async () => {
  const slow = new AbortController();
  const { el, send } = await mountHand(async (url, signal) => {
    if (url.searchParams.get("node") === "prompt" && !url.searchParams.has("channel")) {
      return new Promise((_, reject) => signal?.addEventListener("abort", () => reject(signal.reason)));
    }
    return Response.json(url.pathname.endsWith("name-preview") ? { name: "Sakura" } : { color: "#dd8267" });
  });
  const deadline = vi.spyOn(AbortSignal, "timeout").mockReturnValue(slow.signal);
  await act(async () => {
    el('[data-card-pick][aria-label*="Writing"]').click();
    el("[data-card-pick]").click();
  });
  deadline.mockRestore();
  await act(async () => slow.abort(new DOMException("", "TimeoutError")));
  expect(el("[data-placed-card]", 1).textContent).toContain("Sakura");
  const [first, second] = send();
  expect(first).toMatchObject({ node: "prompt" });
  expect(first).not.toHaveProperty("previewNick");
  expect(first).not.toHaveProperty("previewColor");
  expect(second).toMatchObject({ previewNick: "Sakura", previewColor: "#dd8267" });
});

test.each(["visible", "pending", "immediate send"])("a typed name takes priority over a preview (%s)", async (state) => {
  let release!: () => void;
  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });
  const { el, slide, rename, send } = await mountHand(async (url) => {
    if (url.pathname.endsWith("color-preview")) return Response.json({ color: url.searchParams.has("used") ? "#dd8267" : "#449c89" });
    const excluded = url.searchParams.get("exclude")?.toLowerCase().split(",") ?? [];
    if (state === "pending" && !excluded.length) await pending;
    return Response.json({ name: ["Haruka", "Mio", "Hina"].find((n) => !excluded.includes(n.toLowerCase())) });
  });
  await act(async () => {
    el("[data-card-pick]").click();
    el("[data-card-pick]").click();
  });
  if (state !== "pending") expect(el("[data-placed-card]").textContent).toContain("Haruka");
  slide("[data-placed-card]", "End");
  rename(1, "HARUKA");
  expect(el("[data-placed-card]").textContent).not.toContain("Haruka");
  if (state !== "immediate send") await act(async () => release());
  const [first, second] = send();
  expect(first).toMatchObject({ effort: "high", previewColor: "#449c89" });
  if (state === "immediate send") expect(first).not.toHaveProperty("previewNick");
  else expect(["Mio", "Hina"]).toContain(first?.previewNick);
  expect(second).toMatchObject({ nick: "HARUKA", previewColor: "#dd8267" });
  expect(second).not.toHaveProperty("previewNick");
});

test("rerolls keep the other choice, a manual tag replaces its preview and blocks near colours on the next card", async () => {
  const { el, send, rename } = await mountHand(async (url) => {
    if (url.pathname.endsWith("/name-preview")) {
      const held = url.searchParams.get("exclude")?.split(",") ?? [];
      return Response.json({ name: ["Hina", "Mio", "Aoi"].find((n) => !held.includes(n)) });
    }
    const used = url.searchParams.get("used")?.split(",") ?? [];
    return Response.json({ color: ["#336699", "#ee403d", "#12aa44"].find((c) => !used.includes(c)) });
  });
  const click = async (el: HTMLElement) => act(async () => el.click());
  const dot = (i: number) => el(`[data-placed-card] [aria-label="${t("color.tags")}"]`, i);
  const pick = (label: string) => document.querySelector<HTMLButtonElement>(`[role="group"] [aria-label="${label}"]`)!;
  await click(el("[data-card-pick]"));
  rename(0, "Rin");
  await click(el(`[aria-label="${t("hand.reroll")}"]`));
  expect(el("[data-placed-card]").textContent).toContain("Mio");
  await click(dot(0));
  await click(pick(t("color.random")));
  await click(el("[data-card-pick]"));
  await click(dot(1));
  expect(pick(t("color.tagged", { color: t("color.red") })).disabled).toBe(true);
  await click(pick(t("color.tagged", { color: t("color.blue") })));
  const [a, b] = send();
  expect(a).toMatchObject({ previewNick: "Mio", previewColor: "#ee403d" });
  expect(a?.nick).toBeUndefined();
  expect(b?.color).toBe("blue");
  expect(b).not.toHaveProperty("previewColor");
});

test("the first successful invitation wakes on the creator's words after a refusal", async () => {
  const ch = "first-join";
  const empty = { channel: ch, me: "home/o1", joined: true, members: [], apps: [], logins: [] };
  qc.setQueryData(["members", ch], empty);
  const cards: Card[] = ["A", "B", "C"].map((nick) => ({ key: nick, name: "Opus", agent: "claude", levels: [], body: { agent: "claude", nick } }));
  const invite = vi
    .spyOn(api, "addMember")
    .mockRejectedValueOnce(new Error("A refused"))
    .mockResolvedValue({ ...empty, members: [{ member: "home/agent:b", session: "b" }] });
  try {
    await inviteOnly(ch, cards);
    expect(invite.mock.calls.map(([, m]) => [m.nick, m.on])).toEqual([
      ["A", [{ message: { from: ["home/o1"] } }]],
      ["B", [{ message: { from: ["home/o1"] } }]],
      ["C", []],
    ]);
  } finally {
    invite.mockRestore();
    qc.clear();
  }
});

test("stageOf keeps left and right cards on one unbroken rainbow arc with an arc-aligned divider", () => {
  const area = 960;
  const cw = 164;
  const single = stageOf(0, 6, area, cw, false);
  const split = stageOf(1, 6, area, cw, false, 240);

  // Curvature stays identical before and after splitting.
  expect(split.radius).toBe(single.radius);
  expect(split.maxDeg).toBe(single.maxDeg);
  expect(split.arcCenter).toBe(area / 2);

  // Left card hugs the divider by divGap and right card starts divGap past the divider.
  const leftEdge = split.leftSlot(0, 0).x + cw;
  const rightEdge = split.leftW + split.rightSlot(0, 0).x;
  expect(split.leftW - leftEdge).toBe(split.divGap);
  expect(rightEdge - split.leftW).toBe(split.divGap);

  // Divider tilt matches the exact rainbow arc angle at leftW.
  expect(split.dividerRot).toBeCloseTo(wheelArc(split.leftW, split.arcCenter, split.radius, split.maxDeg).r, 4);
});

test("joint Harness filter and machine chips filter recent cards and reset mixed on host switch", async () => {
  qc.clear();
  localStorage.clear();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const claudeChoices = { models: [{ value: "sonnet", name: "Sonnet", default: true, efforts: ["high"] }], efforts: ["high"] };
  const agyChoices = { models: [{ value: "neon", name: "Gemini Neon", default: true, efforts: ["high"] }], efforts: ["high"] };
  const piChoices = { models: [{ value: "ds", name: "DeepSeek", default: true }], efforts: [] };
  qc.setQueryData(["me"], { id: "home/o1", node: "home", admin: true, bash: true, all: true });
  qc.setQueryData(["apps"], {
    ownName: "Kumo-2",
    apps: [
      { id: "home", name: "Kumo-2", host: true },
      { id: "starfx", name: "starfx", far: true, shares: ["agy"], type: "iridium", online: true, linkGrant: { all: true } },
    ],
    logins: [{ app: "starfx", id: "agy", name: "Antigravity", approvedAt: 1 }],
  });
  qc.setQueryData(["agents"], [
    { agent: "claude", name: "Claude" },
    { agent: "pi", name: "pi" },
  ]);
  qc.setQueryData(choicesQ("claude", { channel: "c2" }).queryKey, claudeChoices);
  qc.setQueryData(choicesQ("pi", { channel: "c2" }).queryKey, piChoices);
  qc.setQueryData(choicesQ("agy", { node: "starfx", login: "agy" }).queryKey, agyChoices);
  qc.setQueryData(["members", "c2"], { channel: "c2", me: "home/o1", members: [] });
  qc.setQueryData(["templates", 0, "", ""], []);
  qc.setQueryData(["appearances", 0, "", ""], []);
  qc.setQueryData(["modeluses", 0, ""], [
    { node: "starfx", agent: "agy", model: "neon", used: 300 },
    { agent: "claude", model: "sonnet", used: 200 },
    { agent: "pi", model: "ds", used: 100 },
  ]);
  vi.spyOn(api, "agentChoices").mockResolvedValue(claudeChoices);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  onTestFinished(async () => {
    await act(async () => root.unmount());
    dropPicks("c2");
    undeal("c2");
    host.remove();
    qc.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <Tooltip.Provider>
          <Hand channel="c2" show />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );

  const cardNames = () => Array.from(host.querySelectorAll<HTMLElement>("[data-card-pick]")).map((n) => n.getAttribute("aria-label") ?? "");
  // Default: all hosts & all Harnesses mixed by recency; Roles button visible on desktop.
  expect(cardNames()).toEqual(["Gemini Neon · starfx", "Sonnet · Kumo-2", "DeepSeek · Kumo-2"]);
  expect(host.querySelector(`[aria-label="${t("settings.roles")}"]`)).not.toBeNull();
  expect(host.querySelector("[data-harness-filter]")).not.toBeNull();

  // Click Claude icon to toggle Claude off -> Gemini Neon & DeepSeek remain.
  await act(async () => host.querySelector<HTMLButtonElement>('[data-harness-key="claude"]')!.click());
  expect(cardNames()).toEqual(["Gemini Neon · starfx", "DeepSeek · Kumo-2"]);

  // Right-click Claude icon to isolate only Claude.
  await act(async () => {
    host.querySelector<HTMLButtonElement>('[data-harness-key="claude"]')!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true }));
  });
  expect(cardNames()).toEqual(["Sonnet · Kumo-2"]);

  // Selecting Kumo-2 machine chip shows Kumo-2 recent with all of Kumo-2's Harnesses mixed again.
  await act(async () => host.querySelector<HTMLButtonElement>('[data-host-chip="local"]')!.click());
  expect(cardNames()).toEqual(["Sonnet · Kumo-2", "DeepSeek · Kumo-2"]);
  expect(host.querySelector<HTMLButtonElement>('[data-harness-key="agy"]')!.disabled).toBe(true);

  // Clicking Kumo-2 again returns to all-hosts recent.
  await act(async () => host.querySelector<HTMLButtonElement>('[data-host-chip="local"]')!.click());
  expect(cardNames()).toEqual(["Gemini Neon · starfx", "Sonnet · Kumo-2", "DeepSeek · Kumo-2"]);

  // Picking a card opens the divider and leaves the source card on the right with a ×1 badge.
  expect(host.querySelector("[data-stage-divider]")).toBeNull();
  await act(async () => host.querySelector<HTMLElement>("[data-card-pick]")!.click());
  expect(host.querySelector("[data-stage-divider]")).not.toBeNull();
  expect(host.querySelectorAll("[data-placed-card]").length).toBe(1);
  expect(host.querySelector("[data-model-source]")!.textContent).toContain("×1");
});

test("phone width hides the bottom Roles button while keeping the far-left Harness filter", async () => {
  qc.clear();
  localStorage.clear();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const choices = { models: [{ value: "sonnet", name: "Sonnet", default: true }], efforts: [] };
  qc.setQueryData(["me"], { id: "home/o1", node: "home", admin: true, bash: true, all: true });
  qc.setQueryData(["apps"], { ownName: "Kumo-2", apps: [{ id: "home", name: "Kumo-2", host: true }], logins: [] });
  qc.setQueryData(["agents"], [
    { agent: "claude", name: "Claude" },
    { agent: "pi", name: "pi" },
  ]);
  qc.setQueryData(choicesQ("claude", { channel: "c3" }).queryKey, choices);
  qc.setQueryData(choicesQ("pi", { channel: "c3" }).queryKey, choices);
  qc.setQueryData(["members", "c3"], { channel: "c3", me: "home/o1", members: [] });
  qc.setQueryData(["templates", 0, "", ""], []);
  qc.setQueryData(["appearances", 0, "", ""], []);
  qc.setQueryData(["modeluses", 0, ""], []);
  vi.spyOn(api, "agentChoices").mockResolvedValue(choices);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      cb: ResizeObserverCallback;
      constructor(cb: ResizeObserverCallback) {
        this.cb = cb;
      }
      observe(target: Element) {
        Object.defineProperty(target, "clientWidth", { value: 390, configurable: true });
        Object.defineProperty(target, "clientHeight", { value: 720, configurable: true });
        this.cb([], this as unknown as ResizeObserver);
      }
      disconnect() {}
    },
  );
  onTestFinished(async () => {
    await act(async () => root.unmount());
    dropPicks("c3");
    undeal("c3");
    host.remove();
    qc.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <Tooltip.Provider>
          <Hand channel="c3" show />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );

  expect(host.querySelector("[data-harness-filter]")).not.toBeNull();
  expect(host.querySelector(`nav [aria-label="${t("settings.roles")}"]`)).toBeNull();
});


test("excluding a Harness only narrows recent cards, host selection stays recent and excludes hidden models, right-click opens hide menu, and Android hold + contextmenu does not bounce back", async () => {
  qc.clear();
  localStorage.clear();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const claudeChoices = {
    models: [
      { value: "opus", name: "Opus", default: true, efforts: ["high"] },
      { value: "sonnet", name: "Sonnet", efforts: ["high"] },
      { value: "haiku", name: "Haiku", efforts: [] },
    ],
    efforts: ["high"],
  };
  const piChoices = { models: [{ value: "ds", name: "DeepSeek", default: true }], efforts: [] };
  const agyChoices = { models: [{ value: "neon", name: "Gemini Neon", default: true }], efforts: [] };
  qc.setQueryData(["me"], { id: "home/o1", node: "home", admin: true, bash: true, all: true });
  qc.setQueryData(["apps"], {
    ownName: "Kumo-2",
    apps: [
      { id: "home", name: "Kumo-2", host: true },
      { id: "starfx", name: "starfx", far: true, shares: ["agy"], type: "iridium", online: true, linkGrant: { all: true } },
    ],
    logins: [{ app: "starfx", id: "agy", name: "Antigravity", approvedAt: 1 }],
  });
  qc.setQueryData(["agents"], [
    { agent: "claude", name: "Claude" },
    { agent: "pi", name: "pi" },
  ]);
  qc.setQueryData(choicesQ("claude", { channel: "c4" }).queryKey, claudeChoices);
  qc.setQueryData(choicesQ("pi", { channel: "c4" }).queryKey, piChoices);
  qc.setQueryData(choicesQ("agy", { node: "starfx", login: "agy" }).queryKey, agyChoices);
  qc.setQueryData(["members", "c4"], { channel: "c4", me: "home/o1", members: [] });
  qc.setQueryData(["templates", 0, "", ""], []);
  qc.setQueryData(["appearances", 0, "", ""], []);
  qc.setQueryData(["modeluses", 0, ""], [
    { agent: "claude", model: "opus", used: 300 },
    { agent: "claude", model: "haiku", used: 200, hidden: true },
    { node: "starfx", agent: "agy", model: "neon", used: 250 },
  ]);
  vi.spyOn(api, "agentChoices").mockResolvedValue(claudeChoices);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      cb: ResizeObserverCallback;
      constructor(cb: ResizeObserverCallback) {
        this.cb = cb;
      }
      observe(target: Element) {
        Object.defineProperty(target, "clientWidth", { value: 1200, configurable: true });
        Object.defineProperty(target, "clientHeight", { value: 400, configurable: true });
        this.cb([], this as unknown as ResizeObserver);
      }
      disconnect() {}
    },
  );
  onTestFinished(async () => {
    await act(async () => root.unmount());
    dropPicks("c4");
    undeal("c4");
    host.remove();
    qc.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <Tooltip.Provider>
          <Hand channel="c4" show />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );

  // 1200x520 short desktop window still keeps the Roles button (only phone hides it).
  expect(host.querySelector(`nav [aria-label="${t("settings.roles")}"]`)).not.toBeNull();

  const cardNames = () => Array.from(host.querySelectorAll<HTMLElement>("[data-card-pick]")).map((n) => n.getAttribute("aria-label"));
  expect(cardNames()).toEqual(["Opus · Kumo-2", "Gemini Neon · starfx", "DeepSeek · Kumo-2"]);

  // Turning off Antigravity only removes Antigravity and never expands unused Claude models.
  await act(async () => host.querySelector<HTMLButtonElement>('[data-harness-key="agy"]')!.click());
  expect(cardNames()).toEqual(["Opus · Kumo-2", "DeepSeek · Kumo-2"]);

  // Selecting Kumo-2 stays on Kumo-2 recent and still excludes hidden Haiku and unused Sonnet.
  await act(async () => host.querySelector<HTMLButtonElement>('[data-host-chip="local"]')!.click());
  expect(cardNames()).toEqual(["Opus · Kumo-2", "DeepSeek · Kumo-2"]);

  // Android touch hold followed by browser contextmenu stays isolated instead of bouncing back to all.
  const claudeKey = host.querySelector<HTMLButtonElement>('[data-harness-key="claude"]')!;
  vi.useFakeTimers();
  try {
    const piKey = host.querySelector<HTMLButtonElement>('[data-harness-key="pi"]')!;
    await act(async () => {
      piKey.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, button: 0, clientX: 10, clientY: 10 }));
      vi.advanceTimersByTime(500);
      piKey.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true }));
      piKey.dispatchEvent(new MouseEvent("pointerup", { bubbles: true }));
    });
    expect(piKey.getAttribute("aria-pressed")).toBe("true");
    expect(claudeKey.getAttribute("aria-pressed")).toBe("false");
  } finally {
    vi.useRealTimers();
  }

  // Right-click on a source card opens the hide-from-recommendations menu.
  await act(async () => {
    host.querySelector<HTMLElement>("[data-model-source]")!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 100, clientY: 100 }));
  });
  expect(document.querySelector('[role="menu"]')?.textContent).toContain(t("cards.hide"));
});
test("clicking the leftmost card keeps it visible past the divider instead of scrolling it behind the divider", async () => {
  qc.clear();
  localStorage.clear();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const choices = {
    models: [
      { value: "m1", name: "Model 1", default: true },
      { value: "m2", name: "Model 2" },
      { value: "m3", name: "Model 3" },
    ],
    efforts: [],
  };
  qc.setQueryData(["me"], { id: "home/o1", node: "home", admin: true, bash: true, all: true });
  qc.setQueryData(["apps"], { ownName: "Kumo-2", apps: [{ id: "home", name: "Kumo-2", host: true }], logins: [] });
  qc.setQueryData(["agents"], [{ agent: "claude", name: "Claude" }]);
  qc.setQueryData(choicesQ("claude", { channel: "c5" }).queryKey, choices);
  qc.setQueryData(["members", "c5"], { channel: "c5", me: "home/o1", members: [] });
  qc.setQueryData(["templates", 0, "", ""], []);
  qc.setQueryData(["appearances", 0, "", ""], []);
  qc.setQueryData(["modeluses", 0, ""], []);
  vi.spyOn(api, "agentChoices").mockResolvedValue(choices);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      cb: ResizeObserverCallback;
      constructor(cb: ResizeObserverCallback) {
        this.cb = cb;
      }
      observe(target: Element) {
        Object.defineProperty(target, "clientWidth", { value: 390, configurable: true });
        Object.defineProperty(target, "clientHeight", { value: 720, configurable: true });
        this.cb([], this as unknown as ResizeObserver);
      }
      disconnect() {}
    },
  );
  onTestFinished(async () => {
    await act(async () => root.unmount());
    dropPicks("c5");
    undeal("c5");
    host.remove();
    qc.clear();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <Tooltip.Provider>
          <Hand channel="c5" show />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );

  await act(async () => host.querySelectorAll<HTMLElement>("[data-card-pick]")[0]!.click());
  const rightPane = host.querySelector<HTMLElement>("[data-model-strip]")!;
  // For index 0, maxScrollVisible is 0 so card 0 sits cleanly at divGap right of the divider (never negative!).
  expect(rightPane.scrollLeft).toBe(0);
});

test("stageOf balances combined fan and keeps 3 picked cards unclipped on desktop", () => {
  const s3 = stageOf(3, 5, 1080, 164, false);
  expect(s3.leftOverflow).toBe(false);
  expect(s3.leftStart + s3.leftSpan + s3.divGap).toBeLessThanOrEqual(s3.leftW);

  // When both sides fit comfortably, combined fan is centered symmetrically.
  const s1 = stageOf(1, 3, 1200, 164, false);
  const fanLeft = s1.leftStart;
  const fanRight = s1.leftW + s1.rightBaseX + s1.rightSpan;
  expect(Math.abs(fanLeft - (1200 - fanRight))).toBeLessThanOrEqual(2);
});

test("axis-locked wheel accumulates past 1px start-of-gesture jitter for both horizontal and vertical swipes", async () => {
  qc.clear();
  qc.setQueryData(["me"], { id: "u1", name: "u", role: "member", admin: true });
  qc.setQueryData(["agents"], ["claude", "pi", "dsh", "antigravity"].map((agent) => ({ agent, name: agent })));
  qc.setQueryData(["apps"], { ownName: "Host", apps: [{ id: "", name: "Host", host: true, kinds: ["claude", "pi", "dsh", "antigravity"] }] });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  onTestFinished(async () => {
    await act(async () => root.unmount());
    dropPicks("ch-trackpad");
    undeal("ch-trackpad");
    host.remove();
    qc.clear();
    vi.restoreAllMocks();
  });

  await act(async () =>
    root.render(
      <QueryClientProvider client={qc}>
        <Tooltip.Provider>
          <Hand channel="ch-trackpad" show />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );

  const strip = host.querySelector<HTMLElement>("[data-model-strip]")!;
  Object.defineProperty(strip, "scrollWidth", { value: 1200, configurable: true });
  Object.defineProperty(strip, "clientWidth", { value: 600, configurable: true });
  strip.scrollLeft = 100;

  let now = 1000;
  vi.spyOn(performance, "now").mockImplementation(() => now);

  // 1. Asuka repro: horizontal swipe starts with 1px vertical jitter, then sends 180px horizontal (+12px vertical drift).
  strip.dispatchEvent(new WheelEvent("wheel", { deltaX: 0, deltaY: 1, cancelable: true, bubbles: true }));
  expect(strip.scrollLeft).toBe(100);
  for (let i = 0; i < 18; i++) {
    now += 16;
    strip.dispatchEvent(new WheelEvent("wheel", { deltaX: 10, deltaY: i % 2 === 0 ? 1 : 0, cancelable: true, bubbles: true }));
  }
  expect(strip.scrollLeft).toBe(280);

  // 2. Asuka repro: vertical swipe after >140ms pause starts with 1px horizontal jitter, then sends 180px vertical (+6px horizontal drift).
  now += 200;
  strip.dispatchEvent(new WheelEvent("wheel", { deltaX: 1, deltaY: 0, cancelable: true, bubbles: true }));
  expect(strip.scrollLeft).toBe(280);
  for (let i = 0; i < 18; i++) {
    now += 16;
    strip.dispatchEvent(new WheelEvent("wheel", { deltaX: i % 3 === 0 ? 1 : 0, deltaY: -10, cancelable: true, bubbles: true }));
  }
  expect(strip.scrollLeft).toBe(100);

  // 3. Mouse wheel (dx=0, dy=60) locks immediately on frame 1.
  now += 200;
  const m = new WheelEvent("wheel", { deltaX: 0, deltaY: 60, cancelable: true, bubbles: true });
  strip.dispatchEvent(m);
  expect(m.defaultPrevented).toBe(true);
  expect(strip.scrollLeft).toBe(160);
});
