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
import { FileWindow } from "../src/file-window";
import { t } from "../src/i18n";
import { SettingsWindow } from "../src/manage";
import { secretNow, showSecret } from "../src/secrets";
import { PHONE } from "../src/ui";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, usedToday: 0 };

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

const popup = () => document.querySelector<HTMLElement>('[role="dialog"]');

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
  const open = async (el: HTMLElement | null) => {
    await act(async () => el!.click());
    await flush();
  };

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

});
