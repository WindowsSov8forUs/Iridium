import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, test, vi } from "vitest";
import type { CUHostInfo, CUInput } from "../src/api/types.gen";
import { CUScreenKey, CUScreenOverlay, resetComputerVP8ForTest } from "../src/chat/channel/cuscreen";
import * as custream from "../src/chat/channel/custream";
import { paintCUPacket, openCUScreenAt, resetCUScreenMemoryForTest, setPhoneVideoFailed } from "../src/chat/channel/custream";
import { t } from "../src/i18n";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function makeClient() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  qc.setQueryData(["me"], { id: "node/kumo", admin: true, bash: true, shell: true });
  qc.setQueryData(["apps"], {
    apps: [
      { id: "otae", name: "otae", type: "iridium", online: true, avatar: "/v1/internal/apps/otae/avatar" },
      { id: "mac-1", name: "kumodeMac", type: "computer", online: true, os: "darwin", caps: ["cu"] },
    ],
    logins: [],
  });
  return qc;
}

describe("CUScreenOverlay", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    setCarried("cu:ch-1", null);
    setCarried("cu:ch-2", null);
    setCarried("cu:otae/ch-far", null);
    localStorage.removeItem("cu-screen-high-fps");
    resetCUScreenMemoryForTest();
    resetComputerVP8ForTest();
    setPhoneVideoFailed("host@otae", false);
  });

  test("a double click enlarges the picture; in control, copy and paste cross between the two clipboards", async () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const qc = makeClient();
    const hosts: CUHostInfo[] = [
      { host: "host@otae", name: "otae", os: "linux", supported: true },
      { host: "kumodeMac@Kumo-2", name: "kumodeMac", os: "darwin", supported: true },
    ];
    qc.setQueryData(["cuHosts"], hosts);

    const streamURLs: string[] = [];
    const inputs: CUInput[] = [];
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText, readText: vi.fn().mockResolvedValue("phone-paste-text") },
    });

    vi.stubGlobal("fetch", async (input: string | URL | Request, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/hosts")) return Response.json(hosts);
      if (url.includes("/v1/internal/cu/stream")) {
        streamURLs.push(url);
        return new Response(new ReadableStream({ start() {} }), { status: 200 });
      }
      if (url.includes("/v1/internal/cu/input")) {
        const body = JSON.parse(String(init?.body ?? "{}")) as CUInput;
        inputs.push(body);
        if (body.kind === "key" && body.key?.endsWith("+c")) {
          return Response.json({ ok: true, text: "remote-copied-via-key" });
        }
        return Response.json({ ok: true });
      }
      return Response.json({});
    });

    try {
      setCarried("cu:ch-1", { active: true, host: "host@otae", target: "Browser", liveCap: true, seq: 1 });
      await act(async () => {
        root.render(
          <QueryClientProvider client={qc}>
            <div className="relative h-[800px] w-[1000px]">
              <CUScreenKey id="ch-1" />
              <CUScreenOverlay id="ch-1" />
            </div>
          </QueryClientProvider>,
        );
      });

      const aside = host.querySelector("aside");
      expect(streamURLs.at(-1)).toContain("tier=mini");
      const stage = aside!.querySelector<HTMLDivElement>("[data-cu-stage]")!;
      await act(async () => {
        stage.dispatchEvent(new MouseEvent("dblclick", { bubbles: true }));
      });
      expect(streamURLs.at(-1)).toContain("tier=high");

      const ctrlBtn = [...aside!.querySelectorAll("button")].find((b) => b.textContent?.includes(t("cu.control")))!;
      await act(async () => ctrlBtn.click());
      expect(streamURLs.at(-1)).toContain("tier=high");

      // Ctrl+C writes the text the remote gives back to the local clipboard.
      await act(async () => {
        stage.dispatchEvent(new KeyboardEvent("keydown", { key: "c", ctrlKey: true, bubbles: true, cancelable: true }));
      });
      expect(inputs.some((x) => x.kind === "key" && x.key === "ctrl+c")).toBe(true);
      expect(writeText).toHaveBeenCalledWith("remote-copied-via-key");

      // A paste is sent as its text.
      await act(async () => {
        const pe = new Event("paste", { bubbles: true, cancelable: true });
        Object.defineProperty(pe, "clipboardData", { value: { getData: (fmt: string) => (fmt === "text" ? "hello-remote" : "") } });
        stage.dispatchEvent(pe);
      });
      expect(inputs.some((x) => x.kind === "paste" && x.text === "hello-remote")).toBe(true);
    } finally {
      await act(async () => root.unmount());
      host.remove();
    }
  });

  test("shows cross-Link channel key and overlay, preferring matching far node host", async () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const qc = makeClient();
    const hosts: CUHostInfo[] = [
      { host: "host@Kumo-2", name: "Kumo-2", os: "linux", supported: true, local: true },
      { host: "host@otae", name: "otae", os: "linux", supported: true },
    ];
    qc.setQueryData(["cuHosts"], hosts);

    const streamURLs: string[] = [];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/hosts")) return Response.json(hosts);
      if (url.includes("/v1/internal/cu/stream")) {
        streamURLs.push(url);
        return new Response(new ReadableStream({ start() {} }), { status: 200 });
      }
      return Response.json({});
    });

    try {
      await act(async () => {
        root.render(
          <QueryClientProvider client={qc}>
            <div className="relative h-[800px] w-[1000px]">
              <CUScreenKey id="otae/ch-far" />
              <CUScreenOverlay id="otae/ch-far" />
            </div>
          </QueryClientProvider>,
        );
      });

      const key = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("cu.screen")}"]`)!;
      await act(async () => key.click());
      expect(streamURLs.some((u) => u.includes("computer=host%40otae"))).toBe(true);
    } finally {
      await act(async () => root.unmount());
      host.remove();
    }
  });

  test("a phone in control: paste and copy, a finger moves the pointer and taps, two scroll, an input method types its words once", async () => {
    const prevMatchMedia = window.matchMedia;
    window.matchMedia = vi.fn().mockImplementation((q: string) => ({
      matches: q.includes("519px") || q.includes("767px"),
      media: q,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      onchange: null,
      dispatchEvent: () => false,
    }));

    const writeText = vi.fn().mockResolvedValue(undefined);
    const readText = vi.fn().mockResolvedValue("from-phone-clip");
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText, readText } });

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const qc = makeClient();
    const hosts: CUHostInfo[] = [{ host: "host@otae", name: "otae", os: "linux", supported: true }];
    qc.setQueryData(["cuHosts"], hosts);

    const inputs: CUInput[] = [];
    vi.stubGlobal("fetch", async (input: string | URL | Request, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/hosts")) return Response.json(hosts);
      if (url.includes("/v1/internal/cu/stream")) return new Response(new ReadableStream({ start() {} }), { status: 200 });
      if (url.includes("/v1/internal/cu/input")) {
        const body = JSON.parse(String(init?.body ?? "{}")) as CUInput;
        inputs.push(body);
        if (body.kind === "copy") return Response.json({ ok: true, text: "from-remote-clip" });
        return Response.json({ ok: true });
      }
      return Response.json({});
    });

    const firePtr = (el: Element, type: string, init: Record<string, unknown>) => {
      const Ev = typeof PointerEvent === "function" ? PointerEvent : MouseEvent;
      const ev = new Ev(type, { bubbles: true, cancelable: true, ...init });
      Object.defineProperty(ev, "pointerId", { value: init.pointerId ?? 1 });
      Object.defineProperty(ev, "pointerType", { value: init.pointerType ?? "touch" });
      el.dispatchEvent(ev);
    };

    try {
      setCarried("cu:ch-1", { active: true, host: "host@otae", liveCap: true, seq: 1 });
      await act(async () => {
        root.render(
          <QueryClientProvider client={qc}>
            <div className="relative h-[844px] w-[390px]">
              <CUScreenOverlay id="ch-1" />
            </div>
          </QueryClientProvider>,
        );
      });

      const aside = host.querySelector("aside")!;
      const ctrlBtn = aside.querySelector<HTMLButtonElement>(`button[aria-label="${t("cu.control")}"]`)!;
      await act(async () => ctrlBtn.click());

      const touchbar = aside.querySelector("[data-cu-touchbar]")!;
      const pasteBtn = [...touchbar.querySelectorAll("button")].find((b) => b.textContent === t("cu.sendPaste"))!;
      const copyBtn = [...touchbar.querySelectorAll("button")].find((b) => b.textContent === t("cu.copy"))!;
      await act(async () => pasteBtn.click());
      expect(inputs.some((x) => x.kind === "paste" && x.text === "from-phone-clip")).toBe(true);
      await act(async () => copyBtn.click());
      expect(inputs.some((x) => x.kind === "copy")).toBe(true);
      expect(writeText).toHaveBeenCalledWith("from-remote-clip");

      const stage = aside.querySelector<HTMLDivElement>("[data-cu-stage]")!;
      vi.spyOn(stage, "getBoundingClientRect").mockReturnValue({
        left: 0, top: 0, width: 300, height: 200, right: 300, bottom: 200, x: 0, y: 0, toJSON: () => ({}),
      });

      // A drag moves the pointer from the middle; a tap then clicks where it is.
      inputs.length = 0;
      await act(async () => {
        firePtr(stage, "pointerdown", { pointerId: 1, pointerType: "touch", clientX: 50, clientY: 50 });
        firePtr(stage, "pointermove", { pointerId: 1, pointerType: "touch", clientX: 110, clientY: 90 });
        firePtr(stage, "pointerup", { pointerId: 1, pointerType: "touch", clientX: 110, clientY: 90 });
      });
      await act(async () => {
        firePtr(stage, "pointerdown", { pointerId: 2, pointerType: "touch", clientX: 80, clientY: 80 });
        firePtr(stage, "pointerup", { pointerId: 2, pointerType: "touch", clientX: 80, clientY: 80 });
      });
      const tap = inputs.find((x) => x.kind === "click");
      expect(tap).toBeDefined();
      expect(tap!.x!).toBeGreaterThan(0.6);
      expect(tap!.y!).toBeGreaterThan(0.6);

      // Two-finger pan scrolls by midpoint delta (not doubled).
      inputs.length = 0;
      await act(async () => {
        firePtr(stage, "pointerdown", { pointerId: 3, pointerType: "touch", clientX: 50, clientY: 50 });
        firePtr(stage, "pointerdown", { pointerId: 4, pointerType: "touch", clientX: 150, clientY: 50 });
        firePtr(stage, "pointermove", { pointerId: 3, pointerType: "touch", clientX: 50, clientY: 90 });
        firePtr(stage, "pointermove", { pointerId: 4, pointerType: "touch", clientX: 150, clientY: 90 });
        firePtr(stage, "pointerup", { pointerId: 3, pointerType: "touch", clientX: 50, clientY: 90 });
        firePtr(stage, "pointerup", { pointerId: 4, pointerType: "touch", clientX: 150, clientY: 90 });
      });
      const totalDy = inputs.filter((x) => x.kind === "scroll").reduce((s, x) => s + (x.dy ?? 0), 0);
      expect(totalDy).toBe(2);

      // IME composition emits final text only on compositionend.
      inputs.length = 0;
      const kb = aside.querySelector<HTMLInputElement>(`input[aria-label="${t("cu.keyboard")}"]`)!;
      await act(async () => {
        kb.dispatchEvent(new CompositionEvent("compositionstart", { bubbles: true }));
        kb.value = "nihao";
        kb.dispatchEvent(new Event("input", { bubbles: true }));
      });
      expect(inputs.length).toBe(0);
      await act(async () => {
        kb.value = "你好";
        kb.dispatchEvent(new CompositionEvent("compositionend", { bubbles: true, data: "你好" }));
      });
      expect(inputs).toHaveLength(1);
      expect(inputs[0]!.kind).toBe("type");
      expect(inputs[0]!.text).toBe("你好");
    } finally {
      window.matchMedia = prevMatchMedia;
      await act(async () => root.unmount());
      host.remove();
    }
  });

  test("a picture whose stream was let go while it decoded is not drawn", async () => {
    const canvas = document.createElement("canvas");
    canvas.width = 480;
    canvas.height = 300;
    const drawImage = vi.fn();
    vi.spyOn(canvas, "getContext").mockReturnValue({ drawImage } as unknown as CanvasRenderingContext2D);
    let cancelled = false;
    vi.stubGlobal("createImageBitmap", async () => {
      cancelled = true;
      return { close: () => {} } as unknown as ImageBitmap;
    });
    const painted = await paintCUPacket(
      canvas,
      {
        header: { seq: 1, kind: "full", w: 1280, h: 800, patches: [{ x: 0, y: 0, w: 1280, h: 800, len: 3 }] },
        slices: [new Uint8Array([1, 2, 3])],
        wireBytes: 20,
      },
      () => cancelled,
    );
    expect(painted).toBe(false);
    expect([canvas.width, canvas.height]).toEqual([480, 300]);
    expect(drawImage).not.toHaveBeenCalled();
  });

  describe("the streams it holds", () => {
    /** A whole picture of host, as the server sends it. */
    function picture(): Uint8Array {
      const payload = new Uint8Array([0xff, 0xd8, 0xff, 0xd9]);
      const hdr = new TextEncoder().encode(JSON.stringify({ seq: 1, kind: "full", w: 1280, h: 800, patches: [{ x: 0, y: 0, w: 1280, h: 800, len: payload.byteLength }] }));
      const out = new Uint8Array(4 + hdr.byteLength + payload.byteLength);
      new DataView(out.buffer).setUint32(0, hdr.byteLength, false);
      out.set(hdr, 4);
      out.set(payload, 4 + hdr.byteLength);
      return out;
    }
    type Stream = { url: string; signal: AbortSignal; ctrl: ReadableStreamDefaultController<Uint8Array> };

    async function screen(run: (s: { streams: Stream[]; show: (id: string) => Promise<void>; send: (s: Stream) => Promise<void>; waiting: () => boolean }) => Promise<void>) {
      const hosts: CUHostInfo[] = [
        { host: "host@otae", name: "otae", os: "linux", supported: true },
        { host: "kumodeMac@Kumo-2", name: "kumodeMac", os: "darwin", supported: true },
      ];
      const qc = makeClient();
      qc.setQueryData(["cuHosts"], hosts);
      vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({ clearRect: () => {}, drawImage: () => {} } as unknown as CanvasRenderingContext2D);
      vi.stubGlobal("createImageBitmap", async () => ({ close: () => {} }) as unknown as ImageBitmap);
      const streams: Stream[] = [];
      vi.stubGlobal("fetch", async (input: string | URL | Request, init?: RequestInit) => {
        const url = input instanceof Request ? input.url : String(input);
        if (url.includes("/v1/internal/cu/hosts")) return Response.json(hosts);
        if (!url.includes("/v1/internal/cu/stream")) return Response.json({});
        return new Response(new ReadableStream<Uint8Array>({ start: (ctrl) => void streams.push({ url, signal: init!.signal!, ctrl }) }), { status: 200 });
      });
      const host = document.createElement("div");
      document.body.append(host);
      const root = createRoot(host);
      try {
        await run({
          streams,
          show: (id) => act(async () => root.render(<QueryClientProvider client={qc}><CUScreenOverlay id={id} /></QueryClientProvider>)),
          send: (s) =>
            act(async () => {
              s.ctrl.enqueue(picture());
              await Promise.resolve();
              await Promise.resolve();
            }),
          waiting: () => host.textContent!.includes(t("cu.connecting")),
        });
      } finally {
        await act(async () => root.unmount());
        host.remove();
      }
    }

    test("follow the window and display the agent is at, the picture kept; at another computer, its own is waited for", () =>
      screen(async ({ streams, show, send, waiting }) => {
        setCarried("cu:ch-1", { active: true, host: "host@otae", windowId: 100, displayId: 42, liveCap: true, seq: 1 });
        await show("ch-1");
        expect(streams.at(-1)!.url).toMatch(/window=100.*display=42/);
        expect(waiting()).toBe(true);
        await send(streams.at(-1)!);
        expect(waiting()).toBe(false);

        await act(async () => setCarried("cu:ch-1", { active: true, host: "host@otae", windowId: 0, displayId: 99, liveCap: true, seq: 2 }));
        expect(streams.at(-1)!.url).toContain("display=99");
        expect(streams.at(-1)!.url).not.toContain("window=");
        expect(waiting()).toBe(false);

        await act(async () => setCarried("cu:ch-1", { active: true, host: "kumodeMac@Kumo-2", windowId: 0, displayId: 0, liveCap: true, seq: 3 }));
        expect(waiting()).toBe(true);
      }));

    test("a channel come back to has its last picture at once; a stream no one looks at ends", async () => {
      vi.useFakeTimers();
      try {
        await screen(async ({ streams, show, send, waiting }) => {
          setCarried("cu:ch-1", { active: true, host: "host@otae", liveCap: true, seq: 1 });
          setCarried("cu:ch-2", { active: true, host: "kumodeMac@Kumo-2", liveCap: true, seq: 1 });
          await show("ch-1");
          const first = streams.at(-1)!;
          await send(first);
          await show("ch-2");
          expect(waiting()).toBe(true);
          await show("ch-1");
          expect(waiting()).toBe(false);
          expect(first.signal.aborted).toBe(false);

          await show("ch-2");
          await act(async () => void vi.runOnlyPendingTimers());
          expect(first.signal.aborted).toBe(true);
          await show("ch-1");
          expect(waiting()).toBe(false);
          expect(streams.at(-1)!.url).toContain("channel=ch-1");
          expect(streams.at(-1)!.signal.aborted).toBe(false);
        });
      } finally {
        vi.useRealTimers();
      }
    });

    test("a hidden tab lets its stream go", async () => {
      vi.useFakeTimers();
      const visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("visible");
      try {
        await screen(async ({ streams, show, send }) => {
          setCarried("cu:ch-1", { active: true, host: "host@otae", liveCap: true, seq: 1 });
          await show("ch-1");
          await send(streams.at(-1)!);
          visibility.mockReturnValue("hidden");
          await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
          await act(async () => void vi.runOnlyPendingTimers());
          expect(streams.at(-1)!.signal.aborted).toBe(true);
        });
      } finally {
        vi.useRealTimers();
      }
    });
  });

  test("member without host access uses phones stream for own phone, ignores unauthorized live host, and no-pc guest makes zero requests", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(new ReadableStream(), { status: 200 }));
    const gEl = document.createElement("div");
    const mEl = document.createElement("div");
    document.body.append(gEl, mEl);
    const gRoot = createRoot(gEl);
    const gqc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    gqc.setQueryData(["me"], { id: "node/guest", admin: false, bash: false });
    gqc.setQueryData(["apps"], { apps: [], logins: [] });
    await act(async () => { gRoot.render(<QueryClientProvider client={gqc}><CUScreenKey id="ch-1" /></QueryClientProvider>); });
    expect(gEl.querySelector("[data-cu-trigger]")).toBeNull();
    expect(fetchSpy).not.toHaveBeenCalled();
    act(() => gRoot.unmount());

    const mRoot = createRoot(mEl);
    const mqc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    mqc.setQueryData(["me"], { id: "node/member", admin: false, bash: false });
    mqc.setQueryData(["apps"], { ownName: "node", apps: [{ id: "pc-1", name: "PC", type: "computer", online: true, computer: { os: "linux", arch: "amd64", home: "/", sep: "/", agents: [], seenAt: 1 } }], logins: [] });
    mqc.setQueryData(["phones"], { phones: [{ id: "ph1", name: "A56", machine: "pc-1", machineName: "PC", serial: "S1", state: "ready", use: true }] });
    setCarried("cu:ch-1", { active: true, host: "host@otae", os: "linux", seq: 1, actions: [{ seq: 1, at: 1, agent: "AgentB", op: "click", summary: "other-host-action", ok: false, error: "other-host-err", host: "host@otae" }] });
    await act(async () => { mRoot.render(<QueryClientProvider client={mqc}><CUScreenKey id="ch-1" /><CUScreenOverlay id="ch-1" /></QueryClientProvider>); });
    expect(mEl.querySelector("[data-cu-trigger]")).not.toBeNull();
    expect(mEl.querySelector("[data-cu-trigger] .bg-run")).toBeNull();
    expect(mEl.querySelector("aside[aria-label]")).toBeNull();
    await act(async () => { (mEl.querySelector("[data-cu-trigger]") as HTMLElement).click(); });
    const urls = fetchSpy.mock.calls.map(([u]) => String(u));
    expect(urls.some((u) => u.includes("/v1/internal/phones/stream?phone=A56%40node"))).toBe(true);
    expect(urls.some((u) => u.includes("/v1/internal/cu/"))).toBe(false);
    await act(async () => { (mEl.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLElement).click(); });
    expect(mEl.querySelector(`button[aria-label="${t("cu.collapse")}"]`)).not.toBeNull();
    expect(mEl.textContent).not.toContain("other-host-action");
    expect(mEl.textContent).not.toContain("AgentB");
    expect(mEl.textContent).not.toContain("other-host-err");
    act(() => mRoot.unmount());
    gEl.remove();
    mEl.remove();
  });

  test("highFps defaults on for desktop, toggles width/tier, and persists across channel/collapse/phone-host", async () => {
    const streamURLs: string[] = [];
    const hosts: CUHostInfo[] = [
      { host: "host@otae", name: "otae", os: "linux", supported: true },
      { host: "A56@node", name: "A56", os: "android", kind: "phone", supported: true },
    ];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/hosts")) return Response.json(hosts);
      if (url.includes("/v1/internal/cu/stream")) {
        streamURLs.push(url);
        return new Response(new ReadableStream({ start() {} }), { status: 200 });
      }
      return Response.json({});
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], hosts);
    setCarried("cu:ch-1", { active: true, host: "host@otae", os: "linux", seq: 1, actions: [] });
    setCarried("cu:ch-2", { active: true, host: "host@otae", os: "linux", seq: 1, actions: [] });
    try {
      await act(async () => {
        root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>);
      });
      const expand = () => (el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement).click();
      const collapse = () => (el.querySelector(`button[aria-label="${t("cu.collapse")}"]`) as HTMLButtonElement).click();
      const highBtn = () => el.querySelector(`button[aria-label="${t("cu.highFps")}"]`) as HTMLButtonElement;

      await act(async () => expand());
      expect(highBtn().getAttribute("aria-pressed")).toBe("true");
      expect(streamURLs.at(-1)).toContain("tier=high");
      expect(el.querySelector("aside")!.className).toContain("max-w-7xl");

      // Toggle off: switches to tier=large and narrower max-w-5xl.
      await act(async () => highBtn().click());
      expect(highBtn().getAttribute("aria-pressed")).toBe("false");
      expect(streamURLs.at(-1)).toContain("tier=large");
      expect(el.querySelector("aside")!.className).toContain("max-w-5xl");

      // Persists across collapse/expand and channel switch.
      await act(async () => collapse());
      await act(async () => {
        root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-2" /></QueryClientProvider>);
      });
      await act(async () => expand());
      expect(highBtn().getAttribute("aria-pressed")).toBe("false");
      expect(streamURLs.at(-1)).toContain("tier=large");

      // Turn back on, view an Android phone host, then switch back: preference stays on.
      await act(async () => highBtn().click());
      expect(highBtn().getAttribute("aria-pressed")).toBe("true");
      act(() => openCUScreenAt("ch-1", "A56@node", "phone"));
      await act(async () => {
        root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>);
      });
      await act(async () => expand());
      expect(localStorage.getItem("cu-screen-high-fps")).toBe("1");
      await act(async () => {
        root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-2" /></QueryClientProvider>);
      });
      await act(async () => expand());
      expect(highBtn().getAttribute("aria-pressed")).toBe("true");
      expect(streamURLs.at(-1)).toContain("tier=high");
    } finally {
      await act(async () => root.unmount());
      el.remove();
    }
  });

  test("highFps on phone layout is icon-only, defaults off, and persists when toggled", async () => {
    const prevMatchMedia = window.matchMedia;
    window.matchMedia = vi.fn().mockImplementation((q: string) => ({
      matches: q.includes("519px") || q.includes("767px"),
      media: q,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      onchange: null,
      dispatchEvent: () => false,
    }));
    const streamURLs: string[] = [];
    const hosts: CUHostInfo[] = [{ host: "host@otae", name: "otae", os: "linux", supported: true }];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/hosts")) return Response.json(hosts);
      if (url.includes("/v1/internal/cu/stream")) {
        streamURLs.push(url);
        return new Response(new ReadableStream({ start() {} }), { status: 200 });
      }
      return Response.json({});
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], hosts);
    setCarried("cu:ch-1", { active: true, host: "host@otae", os: "linux", seq: 1, actions: [] });
    try {
      await act(async () => {
        root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>);
      });
      await act(async () => (el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement).click());
      const btn = el.querySelector(`button[aria-label="${t("cu.highFps")}"]`) as HTMLButtonElement;
      expect(btn).not.toBeNull();
      expect(btn.textContent).toBe("");
      expect(btn.getAttribute("aria-pressed")).toBe("false");
      expect(streamURLs.at(-1)).toContain("tier=large");
      await act(async () => btn.click());
      expect(btn.getAttribute("aria-pressed")).toBe("true");
      expect(streamURLs.at(-1)).toContain("tier=high");
      expect(localStorage.getItem("cu-screen-high-fps")).toBe("1");
    } finally {
      window.matchMedia = prevMatchMedia;
      await act(async () => root.unmount());
      el.remove();
    }
  });

  test("sends cumulative-byte stream acks with immediate 0 probe, trailing count, and stops on 404/403", async () => {
    vi.useFakeTimers();
    const makeKeepalive = () => {
      const hdr = new TextEncoder().encode(JSON.stringify({ kind: "keepalive" }));
      const out = new Uint8Array(4 + hdr.byteLength);
      new DataView(out.buffer).setUint32(0, hdr.byteLength, false);
      out.set(hdr, 4);
      return out;
    };
    const ka = makeKeepalive();
    for (const failStatus of [404, 403] as const) {
      const acks: Array<{ stream: string; bytes: number }> = [];
      let pushChunk!: (c: Uint8Array) => void;
      let failAck = false;
      const hosts: CUHostInfo[] = [{ host: "host@demo", name: "demo", os: "linux", supported: true }];
      vi.stubGlobal("fetch", async (input: string | URL | Request, init?: RequestInit) => {
        const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
        if (url.includes("/v1/internal/cu/hosts")) return Response.json(hosts);
        if (url.includes("/v1/internal/apps")) return Response.json({ apps: [], logins: [] });
        if (url.includes("/v1/internal/cu/stream/ack")) {
          acks.push(JSON.parse(String(init?.body ?? "{}")));
          return new Response(null, { status: failAck ? failStatus : 204 });
        }
        if (url.includes("/v1/internal/cu/stream")) {
          return new Response(new ReadableStream({ start(c) { pushChunk = (v) => c.enqueue(v); } }), {
            status: 200,
            headers: { "X-Iridium-Stream": "cus_0123456789abcdef0123456789abcdef" },
          });
        }
        return Response.json({});
      });
      const el = document.createElement("div");
      document.body.append(el);
      const root = createRoot(el);
      const qc = makeClient();
      qc.setQueryData(["cuHosts"], hosts);
      setCarried("cu:ch-1", { active: true, host: "host@demo", os: "linux", seq: 1, actions: [] });
      try {
        await act(async () => {
          root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" expanded /></QueryClientProvider>);
        });
        expect(acks[0]).toEqual({ stream: "cus_0123456789abcdef0123456789abcdef", bytes: 0 });
        await act(async () => { pushChunk(ka); pushChunk(ka); });
        await act(async () => { await vi.runOnlyPendingTimersAsync(); });
        expect(acks.at(-1)).toEqual({ stream: "cus_0123456789abcdef0123456789abcdef", bytes: ka.byteLength * 2 });
        failAck = true;
        await act(async () => { pushChunk(ka); });
        await act(async () => { await vi.runOnlyPendingTimersAsync(); });
        const countAfterFail = acks.length;
        await act(async () => { pushChunk(ka); });
        await act(async () => { await vi.runOnlyPendingTimersAsync(); });
        expect(acks.length).toBe(countAfterFail);
      } finally {
        await act(async () => root.unmount());
        el.remove();
        vi.unstubAllGlobals();
        resetCUScreenMemoryForTest();
      }
    }
    vi.useRealTimers();
  });

  test("sends zero stream acks when X-Iridium-Stream header is absent", async () => {
    const ackCalls: string[] = [];
    const hosts: CUHostInfo[] = [{ host: "host@demo", name: "demo", os: "linux", supported: true }];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/hosts")) return Response.json(hosts);
      if (url.includes("/v1/internal/apps")) return Response.json({ apps: [], logins: [] });
      if (url.includes("/v1/internal/cu/stream/ack")) {
        ackCalls.push(url);
        return new Response(null, { status: 204 });
      }
      if (url.includes("/v1/internal/cu/stream")) {
        return new Response(new ReadableStream({ start() {} }), { status: 200 });
      }
      return Response.json({});
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], hosts);
    setCarried("cu:ch-1", { active: true, host: "host@demo", os: "linux", seq: 1, actions: [] });
    try {
      await act(async () => {
        root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" expanded /></QueryClientProvider>);
      });
      await act(async () => {});
      expect(ackCalls).toEqual([]);
    } finally {
      await act(async () => root.unmount());
      el.remove();
    }
  });

  test("openCUScreenAt targets the phone before host list loads and switching channel clears it", async () => {
    const urls: string[] = [];
    let resolveHosts!: (r: Response) => void;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (u) => {
      const s = String(u);
      urls.push(s);
      if (s.includes("/cu/hosts")) return new Promise<Response>((r) => { resolveHosts = r; });
      return new Response(new ReadableStream(), { status: 200 });
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(["me"], { id: "node/m", admin: true, bash: true });
    setCarried("cu:ch-1", { active: true, host: "host@otae", os: "linux", seq: 1, actions: [] });
    act(() => openCUScreenAt("ch-1", "A56@node", "phone"));
    await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>); });
    expect(urls.some((u) => u.includes("/cu/stream") && u.includes("A56%40node"))).toBe(true);
    expect(urls.some((u) => u.includes("host%40otae"))).toBe(false);
    await act(async () => { resolveHosts(new Response(JSON.stringify([{ host: "A56@node", name: "A56", os: "android", kind: "phone", supported: true }, { host: "host@otae", name: "otae", os: "linux", supported: true }]), { status: 200, headers: { "Content-Type": "application/json" } })); });
    await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-2" /></QueryClientProvider>); });
    await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>); });
    expect(urls.filter((u) => u.includes("/cu/stream")).at(-1)).toContain("host%40otae");
    act(() => root.unmount());
    el.remove();
  });

  function encodeWirePacket(hdr: Record<string, unknown>, payload: Uint8Array): Uint8Array {
    const meta = new TextEncoder().encode(JSON.stringify(hdr));
    const buf = new Uint8Array(4 + meta.length + payload.length);
    new DataView(buf.buffer).setUint32(0, meta.length, false);
    buf.set(meta, 4);
    buf.set(payload, 4 + meta.length);
    return buf;
  }

  function installFakeVideoDecoder(opts: { supported: boolean; onDecode?: (chunk: { type: string; data: unknown }) => void }) {
    const instances: Array<{
      output: (frame: unknown) => void;
      error: (err?: unknown) => void;
      decode: ReturnType<typeof vi.fn>;
      configure: ReturnType<typeof vi.fn>;
      close: ReturnType<typeof vi.fn>;
      state: string;
    }> = [];
    class FakeEncodedVideoChunk {
      type: string;
      timestamp: number;
      data: unknown;
      constructor(init: { type: string; timestamp: number; data: unknown }) {
        this.type = init.type;
        this.timestamp = init.timestamp;
        this.data = init.data;
      }
    }
    class FakeVideoDecoder {
      static isConfigSupported = vi.fn(async (cfg: { codec: string }) => ({ supported: cfg.codec === "vp8" && opts.supported }));
      output: (frame: unknown) => void;
      error: (err?: unknown) => void;
      configure = vi.fn();
      state = "configured";
      close = vi.fn(() => { this.state = "closed"; });
      decode = vi.fn((chunk: { type: string; data: unknown }) => opts.onDecode?.(chunk));
      constructor(init: { output: (frame: unknown) => void; error: (err?: unknown) => void }) {
        this.output = init.output;
        this.error = init.error;
        instances.push(this);
      }
    }
    vi.stubGlobal("EncodedVideoChunk", FakeEncodedVideoChunk);
    vi.stubGlobal("VideoDecoder", FakeVideoDecoder);
    return { instances, FakeVideoDecoder };
  }

  test("requests video=vp8 only on high-tier computer streams when VP8 is supported", async () => {
    installFakeVideoDecoder({ supported: true });
    const urls: string[] = [];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/stream")) {
        urls.push(url);
        return new Response(new ReadableStream({ start() {} }), { status: 200 });
      }
      return Response.json({});
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], [{ host: "host@otae", name: "otae", os: "linux", supported: true }]);
    setCarried("cu:ch-1", { active: true, host: "host@otae", liveCap: true, seq: 1, actions: [] });
    try {
      await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>); });
      // Mini preview never requests video=vp8.
      expect(urls.some((u) => u.includes("tier=mini") && !u.includes("video="))).toBe(true);
      expect(urls.some((u) => u.includes("video=vp8"))).toBe(false);

      // Expand (highFps default on -> tier=high) -> upgrades to video=vp8 once probe resolves.
      await act(async () => (el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement).click());
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      expect(urls.some((u) => u.includes("tier=high") && u.includes("video=vp8"))).toBe(true);

      // Turn highFps off (tier=large) -> omits video param.
      const beforeLarge = urls.length;
      await act(async () => (el.querySelector(`button[aria-label="${t("cu.highFps")}"]`) as HTMLButtonElement).click());
      expect(urls.slice(beforeLarge).some((u) => u.includes("tier=large") && !u.includes("video="))).toBe(true);
    } finally {
      await act(async () => root.unmount());
      el.remove();
    }
  });

  test("stays in image mode when VideoDecoder is missing or unsupported", async () => {
    installFakeVideoDecoder({ supported: false });
    const urls: string[] = [];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/stream")) {
        urls.push(url);
        return new Response(new ReadableStream({ start() {} }), { status: 200 });
      }
      return Response.json({});
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], [{ host: "host@otae", name: "otae", os: "linux", supported: true }]);
    setCarried("cu:ch-1", { active: true, host: "host@otae", liveCap: true, seq: 1, actions: [] });
    try {
      await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>); });
      await act(async () => (el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement).click());
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      expect(urls.some((u) => u.includes("video="))).toBe(false);
    } finally {
      await act(async () => root.unmount());
      el.remove();
    }
  });

  test("visible VP8 decode error falls back to images without touching phoneVideoFailed", async () => {
    const { instances } = installFakeVideoDecoder({ supported: true });
    const urls: string[] = [];
    const controllers: ReadableStreamDefaultController<Uint8Array>[] = [];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/stream")) {
        urls.push(url);
        return new Response(new ReadableStream({ start(c) { controllers.push(c); } }), { status: 200 });
      }
      return Response.json({});
    });
    const phoneFailSpy = vi.spyOn(custream, "setPhoneVideoFailed");
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], [{ host: "host@otae", name: "otae", os: "linux", supported: true }]);
    setCarried("cu:ch-1", { active: true, host: "host@otae", liveCap: true, seq: 1, actions: [] });
    try {
      await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>); });
      await act(async () => (el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement).click());
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      const vp8Idx = urls.findIndex((u) => u.includes("video=vp8"));
      expect(vp8Idx).toBeGreaterThanOrEqual(0);
      const pkt = encodeWirePacket({ seq: 1, kind: "video", mime: "vp8", key: true, w: 640, h: 400, host: "host@otae", bytes: 4, patches: [{ x: 0, y: 0, w: 640, h: 400, len: 4 }] }, new Uint8Array([1, 2, 3, 4]));
      await act(async () => { controllers[vp8Idx]!.enqueue(pkt); for (let i = 0; i < 12; i++) await Promise.resolve(); });
      expect(instances.length).toBeGreaterThan(0);

      // Visible decode error -> strips video=vp8 and leaves phoneVideoFailed false.
      await act(async () => { instances[0]!.error(new Error("boom")); await Promise.resolve(); });
      expect(urls.at(-1)).not.toContain("video=");
      expect(phoneFailSpy).not.toHaveBeenCalledWith("host@otae", true);
    } finally {
      await act(async () => root.unmount());
      el.remove();
    }
  });

  test("background tab decoder reclamation recovers via video=vp8 keyframe instead of image fallback", async () => {
    const { instances } = installFakeVideoDecoder({ supported: true });
    const urls: string[] = [];
    const controllers: ReadableStreamDefaultController<Uint8Array>[] = [];
    let visState: DocumentVisibilityState = "visible";
    Object.defineProperty(document, "visibilityState", { configurable: true, get: () => visState });
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/stream")) {
        urls.push(url);
        return new Response(new ReadableStream({ start(c) { controllers.push(c); } }), { status: 200 });
      }
      return Response.json({});
    });
    const phoneFailSpy = vi.spyOn(custream, "setPhoneVideoFailed");
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], [{ host: "host@otae", name: "otae", os: "linux", supported: true }]);
    setCarried("cu:ch-1", { active: true, host: "host@otae", liveCap: true, seq: 1, actions: [] });
    try {
      await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>); });
      await act(async () => (el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement).click());
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      const vp8Idx = urls.findIndex((u) => u.includes("video=vp8"));
      expect(vp8Idx).toBeGreaterThanOrEqual(0);
      const pkt1 = encodeWirePacket({ seq: 1, kind: "video", mime: "vp8", key: true, w: 640, h: 400, host: "host@otae", bytes: 4, patches: [{ x: 0, y: 0, w: 640, h: 400, len: 4 }] }, new Uint8Array([1, 2, 3, 4]));
      await act(async () => { controllers[vp8Idx]!.enqueue(pkt1); for (let i = 0; i < 12; i++) await Promise.resolve(); });
      expect(instances.length).toBe(1);

      // Tab goes hidden and browser reclaims decoder -> must NOT downgrade to images.
      await act(async () => {
        visState = "hidden";
        document.dispatchEvent(new Event("visibilitychange"));
        instances[0]!.error(new Error("reclaimed"));
        await Promise.resolve();
      });
      // Return to visible -> reconnects keeping video=vp8.
      await act(async () => {
        visState = "visible";
        document.dispatchEvent(new Event("visibilitychange"));
        await Promise.resolve();
        await Promise.resolve();
      });
      expect(urls.at(-1)).toContain("video=vp8");
      expect(phoneFailSpy).not.toHaveBeenCalledWith("host@otae", true);
    } finally {
      visState = "visible";
      await act(async () => root.unmount());
      el.remove();
    }
  });

  test("paints JPEG full packet cleanly on a video=vp8 URL (old node/relay/executor)", async () => {
    installFakeVideoDecoder({ supported: true });
    const urls: string[] = [];
    const controllers: ReadableStreamDefaultController<Uint8Array>[] = [];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/stream")) {
        urls.push(url);
        return new Response(new ReadableStream({ start(c) { controllers.push(c); } }), { status: 200 });
      }
      return Response.json({});
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], [{ host: "host@otae", name: "otae", os: "linux", supported: true }]);
    setCarried("cu:ch-1", { active: true, host: "host@otae", liveCap: true, seq: 1, actions: [] });
    const phoneFailSpy = vi.spyOn(custream, "setPhoneVideoFailed");
    const paintSpy = vi.spyOn(custream, "paintCUPacket").mockResolvedValue(true);
    try {
      await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-1" /></QueryClientProvider>); });
      await act(async () => (el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement).click());
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      const vp8Idx = urls.findIndex((u) => u.includes("video=vp8"));
      expect(vp8Idx).toBeGreaterThanOrEqual(0);
      const pkt = encodeWirePacket({ seq: 1, kind: "full", w: 640, h: 400, host: "host@otae", bytes: 4, patches: [{ x: 0, y: 0, w: 640, h: 400, len: 4 }] }, new Uint8Array([0xff, 0xd8, 0xff, 0xd9]));
      await act(async () => { controllers[vp8Idx]!.enqueue(pkt); for (let i = 0; i < 12; i++) await Promise.resolve(); });
      expect(paintSpy).toHaveBeenCalled();
      expect(phoneFailSpy).not.toHaveBeenCalledWith("host@otae", true);
    } finally {
      paintSpy.mockRestore();
      await act(async () => root.unmount());
      el.remove();
    }
  });

  test("recreates browser-closed decoder on next keyframe and matches local failure keys", async () => {
    const { instances } = installFakeVideoDecoder({ supported: true });
    const urls: string[] = [];
    const controllers: ReadableStreamDefaultController<Uint8Array>[] = [];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/stream")) {
        urls.push(url);
        return new Response(new ReadableStream({ start(c) { controllers.push(c); } }), { status: 200 });
      }
      return Response.json({});
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], [{ host: "host@local", name: "local", os: "linux", supported: true, local: true }]);
    setCarried("cu:ch-local", { active: true, liveCap: true, seq: 1, actions: [] });
    try {
      await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-local" /></QueryClientProvider>); });
      await act(async () => (el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement).click());
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      const idx = urls.findIndex((u) => u.includes("video=vp8"));
      expect(idx).toBeGreaterThanOrEqual(0);
      const kf1 = encodeWirePacket({ seq: 1, kind: "video", mime: "vp8", key: true, w: 640, h: 400, bytes: 4, patches: [{ x: 0, y: 0, w: 640, h: 400, len: 4 }] }, new Uint8Array([1, 2, 3, 4]));
      await act(async () => { controllers[idx]!.enqueue(kf1); for (let i = 0; i < 12; i++) await Promise.resolve(); });
      expect(instances.length).toBe(1);

      // Browser closes decoder externally without firing error -> next keyframe recreates cleanly (stays on video=vp8).
      instances[0]!.state = "closed";
      const kf2 = encodeWirePacket({ seq: 2, kind: "video", mime: "vp8", key: true, w: 640, h: 400, bytes: 4, patches: [{ x: 0, y: 0, w: 640, h: 400, len: 4 }] }, new Uint8Array([5, 6, 7, 8]));
      await act(async () => { controllers[idx]!.enqueue(kf2); for (let i = 0; i < 12; i++) await Promise.resolve(); });
      expect(instances.length).toBe(2);
      expect(urls.at(-1)).toContain("video=vp8");

      // Visible decode error on local stream (no computer param) persists "__local__" failure key across re-renders.
      await act(async () => {
        instances[1]!.error(new Error("corrupt"));
        for (let i = 0; i < 12; i++) await Promise.resolve();
      });
      expect(urls.at(-1)).not.toContain("video=vp8");
      await act(async () => root.unmount());
      const root2 = createRoot(el);
      try {
        await act(async () => { root2.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-local" /></QueryClientProvider>); });
        await act(async () => (el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement).click());
        await act(async () => { await Promise.resolve(); await Promise.resolve(); });
        expect(urls.at(-1)).not.toContain("video=vp8");
      } finally {
        await act(async () => root2.unmount());
      }
    } finally {
      try { await act(async () => root.unmount()); } catch {}
      el.remove();
    }
  });

  test("cu_stopped exits control mode, stays paused across window/channel switches, and reconnects only on explicit resume", async () => {
    const urls: string[] = [];
    const inputs: string[] = [];
    const controllers: ReadableStreamDefaultController<Uint8Array>[] = [];
    vi.stubGlobal("fetch", async (input: string | URL | Request) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.includes("/v1/internal/cu/stream")) {
        urls.push(url);
        return new Response(new ReadableStream({ start(c) { controllers.push(c); } }), { status: 200 });
      }
      if (url.includes("/v1/internal/cu/input")) {
        inputs.push(url);
        return Response.json({ ok: true });
      }
      return Response.json({});
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = makeClient();
    qc.setQueryData(["cuHosts"], [{ host: "host@kumodeMac", name: "kumodeMac", os: "darwin", supported: true }]);
    setCarried("cu:ch-stop-a", { active: true, liveCap: true, host: "host@kumodeMac", seq: 1, actions: [] });
    setCarried("cu:ch-stop-b", { active: false, liveCap: false, seq: 0, actions: [] });
    try {
      await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-stop-a" /></QueryClientProvider>); });
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      // Enter expanded control mode before cu_stopped arrives.
      const expandBtn = el.querySelector(`button[aria-label="${t("cu.expand")}"]`) as HTMLButtonElement;
      await act(async () => { expandBtn.click(); });
      const ctrlBtn = Array.from(el.querySelectorAll("button")).find((b) => b.textContent?.includes(t("cu.control"))) as HTMLButtonElement;
      await act(async () => { ctrlBtn.click(); });
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      const beforeStopCount = urls.length;
      expect(beforeStopCount).toBeGreaterThanOrEqual(1);

      // Host sends terminal cu_stopped packet and closes the active stream.
      const stopPkt = encodeWirePacket({ seq: 0, kind: "error", host: "host@kumodeMac", os: "darwin", errorCode: "cu_stopped", error: "screen capture stopped on that computer" }, new Uint8Array(0));
      await act(async () => {
        controllers.at(-1)!.enqueue(stopPkt);
        controllers.at(-1)!.close();
        for (let i = 0; i < 8; i++) await Promise.resolve();
      });
      // Keyboard input and pointerdown on the overlay must NOT be forwarded to the stopped computer.
      const stage = el.querySelector("[tabindex]") as HTMLElement | null;
      await act(async () => {
        stage?.dispatchEvent(new KeyboardEvent("keydown", { key: "a", bubbles: true }));
      });
      expect(inputs.length).toBe(0);
      expect(el.textContent).toContain(t("cu.stoppedOn", { host: "kumodeMac" }));
      expect(urls.length).toBe(beforeStopCount);

      // Agent switching to a different window on the same computer must NOT auto-reconnect.
      setCarried("cu:ch-stop-a", { active: true, liveCap: true, host: "host@kumodeMac", windowId: 202, seq: 2, actions: [] });
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      expect(urls.length).toBe(beforeStopCount);

      // Switching to another channel watching the SAME computer must NOT auto-reconnect either.
      setCarried("cu:ch-stop-c", { active: true, liveCap: true, host: "host@kumodeMac", windowId: 303, seq: 1, actions: [] });
      await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-stop-c" /></QueryClientProvider>); });
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      expect(urls.length).toBe(beforeStopCount);
      expect(el.textContent).toContain(t("cu.stoppedOn", { host: "kumodeMac" }));

      // Returning to the original channel still stays paused.
      await act(async () => { root.render(<QueryClientProvider client={qc}><CUScreenOverlay id="ch-stop-a" /></QueryClientProvider>); });
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      expect(urls.length).toBe(beforeStopCount);
      expect(el.textContent).toContain(t("cu.stoppedOn", { host: "kumodeMac" }));

      // Clicking Resume explicitly reconnects.
      const resumeBtn = Array.from(el.querySelectorAll("button")).find((b) => b.textContent === t("cu.resume")) as HTMLButtonElement;
      expect(resumeBtn).toBeTruthy();
      await act(async () => {
        resumeBtn.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, button: 0 }));
        resumeBtn.click();
      });
      await act(async () => { await Promise.resolve(); await Promise.resolve(); });
      expect(inputs.length).toBe(0);
      expect(urls.length).toBe(beforeStopCount + 1);
    } finally {
      try { await act(async () => root.unmount()); } catch {}
      el.remove();
    }
  });
});
