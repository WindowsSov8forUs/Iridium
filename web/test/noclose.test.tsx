// No close key (×) in any window or viewer (kumo, 2026-12-06; docs/前端设计规范.md "不放 ×"): the
// windows over the page (file-window.tsx: the usage, the settings, a file's preview, a forward, a
// record, a terminal) shut by a press beside them, on a computer and in the phone's layout alike; a
// press in them, or one begun in them and let go beside, does not. In the phone's layout the blank
// over the window is the way back: the settings' detail to its list, then shut. A picture: its
// download only.
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import { Zoom } from "../src/chat/files";
import { Gallery } from "../src/chat/gallery";
import { FileWindow } from "../src/file-window";
import { t } from "../src/i18n";
import { SettingsWindow } from "../src/manage";
import { secretNow, showSecret } from "../src/secrets";
import { PHONE } from "../src/ui";
import { UsagePage } from "../src/usage";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "o1", name: "kumo", app: "ir_web", login: "o1", local: true, public: false, usedToday: 0 };

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const roots: ReturnType<typeof createRoot>[] = [];
function draw(node: ReactNode): HTMLDivElement {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>));
  return host;
}
const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

/** The layout: the phone's (PHONE matches) or a computer's. */
function layout(phone: boolean) {
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: phone && q === PHONE, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false }));
}

/** A press of a mouse or a finger from one element to another, as a browser sends it: a click
 *  only where both are the same element. */
async function press(from: Element, to: Element = from) {
  const at = { bubbles: true, cancelable: true, composed: true, button: 0, pointerType: "mouse", isPrimary: true };
  await act(async () => {
    from.dispatchEvent(new PointerEvent("pointerdown", at));
    from.dispatchEvent(new MouseEvent("mousedown", at));
    to.dispatchEvent(new PointerEvent("pointerup", at));
    to.dispatchEvent(new MouseEvent("mouseup", at));
    if (from === to) to.dispatchEvent(new MouseEvent("click", at));
  });
  await flush();
}

const popup = () => document.querySelector<HTMLElement>('[role="dialog"]');
/** The shade over the page, beside the window. */
const backdrop = () => document.querySelector<HTMLElement>("[data-window-shade]")!;
const band = () => document.querySelector<HTMLButtonElement>("[data-window-top]");
/** Any × drawn (lucide's X), or a key named as a close key other than the band. */
const anyClose = () => !!document.querySelector("svg.lucide-x") || [...document.querySelectorAll(`[aria-label="${t("nav.close")}"]`)].some((k) => !k.hasAttribute("data-window-top"));

/** A window as the app opens one: its open state its own, shut as Base UI says. */
function Window({ children, shut }: { children: ReactNode; shut: () => void }) {
  return (
    <Dialog.Root open onOpenChange={(o) => !o && shut()}>
      <FileWindow>{children}</FileWindow>
    </Dialog.Root>
  );
}

beforeEach(() => {
  queryClient.clear();
  queryClient.setQueryData(["me"], LOCAL_ME);
  // The quota the usage's 额度 draws, asked for ahead as the page does (usage.tsx usageAhead).
  queryClient.setQueryData(["quota"], { agents: [] });
  // Nothing served: the usage says so in its window; 管理 draws what the page had before it opened.
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

for (const phone of [false, true])
  describe(phone ? "phone's layout" : "computer's layout", () => {
    beforeEach(() => layout(phone));

    test("a window has no ×; a press beside it shuts it, one in it or begun in it does not", async () => {
      const shut = vi.fn();
      draw(
        <Window shut={shut}>
          <p data-in="">words</p>
        </Window>,
      );
      await flush();
      expect(popup()).not.toBeNull();
      expect(anyClose()).toBe(false);
      // The band over the window: the phone's alone.
      expect(!!band()).toBe(phone);
      const inside = document.querySelector("[data-in]")!;
      await press(inside);
      expect(shut).not.toHaveBeenCalled();
      // A scroll or a drag begun in the window, let go beside it.
      await press(inside, backdrop());
      expect(shut).not.toHaveBeenCalled();
      await press(backdrop());
      expect(shut).toHaveBeenCalledTimes(1);
    });

    test("the usage: no ×, a press beside it shuts it", async () => {
      const shut = vi.fn();
      draw(
        <Window shut={shut}>
          <UsagePage />
        </Window>,
      );
      await flush();
      expect(anyClose()).toBe(false);
      // The range's keys right at the window's top: no line over them for a close key.
      expect(popup()!.querySelector("header")).toBeNull();
      await press(phone ? band()! : backdrop());
      expect(shut).toHaveBeenCalledTimes(1);
    });

    test("a picture: its download, no close key; a press beside it shuts it", async () => {
      const el = draw(
        <Gallery shots={() => []}>
          <Zoom full="/p.png" name="p.png">
            <button type="button" data-pic="" />
          </Zoom>
        </Gallery>,
      );
      await act(async () => (el.querySelector("[data-pic]") as HTMLElement).click());
      await flush();
      expect(document.querySelector('a[download="p.png"]')?.getAttribute("aria-label")).toBe(t("msg.download"));
      expect(document.querySelector("svg.lucide-x")).toBeNull();
      expect(document.querySelectorAll('[role="dialog"] a, [role="dialog"] button')).toHaveLength(1);
    });
  });

/** What the settings draw, there before they open (the app's idle fetch ahead does it). */
function had() {
  for (const [k, v] of HAD) queryClient.setQueryData(k, v);
}
const HAD: [unknown[], unknown][] = [
  [["update"], {}],
  [["public"], {}],
  [["secrets"], { secrets: [] }],
  [["quota"], []],
  [["joincode"], { code: "ABCD", expiresAt: Date.now() + 600_000 }],
];

describe("设置 in the phone's layout (kumo, 2026-12-08: a rail beside the page, each key an icon over its name)", () => {
  beforeEach(() => (layout(true), had()));

  /** A key of the rail, by its name. */
  const rail = (name: string) => document.querySelector<HTMLElement>(`button[aria-label="${name}"]`);
  const key = () => document.querySelector<HTMLElement>(`[aria-label="${t("nav.back")}"]:not([data-window-top])`);
  const open = async (el: HTMLElement | null) => {
    await act(async () => el!.click());
    await flush();
  };

  test("oneself's page beside the rail at first; a rail key shows its page, no back key; what a page lists is a page with one; the blank goes back, then shuts", async () => {
    const shut = vi.fn();
    draw(
      <Window shut={shut}>
        <SettingsWindow theme="auto" setTheme={() => {}} />
      </Window>,
    );
    await flush();
    expect(anyClose()).toBe(false);
    expect(key()).toBeNull();
    expect(band()?.getAttribute("aria-label")).toBe(t("nav.close"));
    // The rail: each key its icon over its name, no count written.
    expect(rail(t("manage.computers"))?.textContent).toBe(t("manage.computers"));
    expect(popup()!.textContent ?? "").toContain(t("me.logout"));
    await open(rail(t("manage.computers")));
    expect(popup()!.textContent ?? "").toContain(t("manage.addComputer"));
    expect(rail(t("manage.computers"))?.getAttribute("aria-current")).toBe("true");
    expect(key()).toBeNull();
    // 添加电脑: a page under 电脑's, its back key and the blank its way back.
    await open([...document.querySelectorAll<HTMLElement>('[role="treeitem"]')].find((r) => r.textContent?.includes(t("manage.addComputer"))) ?? null);
    expect(key()).not.toBeNull();
    expect(band()?.getAttribute("aria-label")).toBe(t("nav.back"));
    await press(key()!);
    expect(key()).toBeNull();
    await open([...document.querySelectorAll<HTMLElement>('[role="treeitem"]')].find((r) => r.textContent?.includes(t("manage.addComputer"))) ?? null);
    await press(band()!);
    expect(shut).not.toHaveBeenCalled();
    expect(band()?.getAttribute("aria-label")).toBe(t("nav.close"));
    await press(band()!);
    expect(shut).toHaveBeenCalledTimes(1);
  });

  test("外观's page: its keys; Iridium's: 公网访问 read only", async () => {
    draw(
      <Window shut={() => {}}>
        <SettingsWindow theme="auto" setTheme={() => {}} />
      </Window>,
    );
    await flush();
    await open(rail(t("settings.looks")));
    expect(popup()!.textContent ?? "").toContain(t("settings.theme"));
    expect(popup()!.querySelector(`[aria-label="${t("me.sizeUp")} · ${t("me.sizeStandard")}"]`)).not.toBeNull();
    expect(popup()!.querySelector(`[role="switch"][aria-label="${t("me.fun")}"]`)).not.toBeNull();
    await open(rail("Iridium"));
    expect(popup()!.textContent ?? "").toContain(t("public.title"));
  });

  test("the last request answered with an invite's link: 请求 stays, the link shown, till its page is left", async () => {
    draw(
      <Window shut={() => {}}>
        <SettingsWindow tab="requests" theme="auto" setTheme={() => {}} />
      </Window>,
    );
    await flush();
    // Nothing waits now; the request answered here gave a link.
    await act(async () => showSecret({ invite: { id: "inv1", url: "https://ir.example/_ir/join/abc", expiresAt: Date.now() + 600_000 }, at: "settings:requests" }));
    await flush();
    expect(rail(t("manage.requests"))).not.toBeNull();
    expect(popup()!.textContent ?? "").toContain("https://ir.example/_ir/join/abc");
    expect(popup()!.querySelector(`[aria-label="${t("msg.copy")}"]`)).not.toBeNull();
    await open(rail(t("settings.looks")));
    expect(secretNow()).toBeNull();
    expect(rail(t("manage.requests"))).toBeNull();
  });

  test("asked for by its address: that page shown, its rail key lit", async () => {
    draw(
      <Window shut={() => {}}>
        <SettingsWindow tab="members" theme="auto" setTheme={() => {}} />
      </Window>,
    );
    await flush();
    expect(rail(t("manage.members"))?.getAttribute("aria-current")).toBe("true");
    expect(key()).toBeNull();
  });
});

describe("设置 on a computer", () => {
  beforeEach(() => (layout(false), had()));

  test("no × (kumo, 2026-12-06: none after all); a press beside it shuts it", async () => {
    const shut = vi.fn();
    draw(
      <Window shut={shut}>
        <SettingsWindow theme="auto" setTheme={() => {}} />
      </Window>,
    );
    await flush();
    expect(anyClose()).toBe(false);
    expect(band()).toBeNull();
    await press(backdrop());
    expect(shut).toHaveBeenCalledTimes(1);
  });
});
