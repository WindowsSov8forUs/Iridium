// Which page a press opens (seen on v0.2.119, 2026-12-08: every press showed the first Link): a
// Link's row opens that Link, not the first; a need pressed in the sidebar (another Iridium's new
// login, its pairing) opens 请求, where it waits, not the first Link's page.
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { App, ServerLink } from "../src/api/types.gen";
import { FileWindow } from "../src/file-window";
import { SettingsWindow } from "../src/manage";
import { PHONE } from "../src/ui";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const LOCAL_ME = { id: "home/o1", name: "otae", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };
const KUMO: ServerLink = { on: true, id: "lk1", name: "kumo", url: "https://ir.kumo.example", app: "ir_kumo", connected: true, offered: [], groups: [] };
const JEB: ServerLink = { on: true, id: "lk2", name: "jeb_", url: "https://jeb.example", app: "ir_jeb", connected: true, offered: [], groups: [] };
const APPS = [
  { id: "ir_kumo", name: "kumo", type: "iridium", online: true },
  { id: "ir_jeb", name: "jeb_", type: "iridium", online: true },
] as App[];

const roots: ReturnType<typeof createRoot>[] = [];
function draw(node: ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>));
}
const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));
const text = () => document.querySelector<HTMLElement>('[role="dialog"]')?.textContent ?? "";
const rowOf = (name: string) => document.querySelector<HTMLElement>(`section[aria-label="Link"] [aria-label="${name}"]`);

beforeEach(() => {
  queryClient.clear();
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["update"], {});
  queryClient.setQueryData(["public"], {});
  queryClient.setQueryData(["secrets"], { secrets: [] });
  queryClient.setQueryData(["quota"], []);
  queryClient.setQueryData(["joincode"], { code: "ABCD", expiresAt: Date.now() + 600_000 });
  queryClient.setQueryData(["workspaces"], []);
  queryClient.setQueryData(["apps"], { apps: APPS, logins: [], invites: [], links: [KUMO, JEB] });
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

for (const phone of [false, true])
  describe(phone ? "phone's layout" : "computer's layout", () => {
    beforeEach(() => vi.stubGlobal("matchMedia", (q: string) => ({ matches: phone && q === PHONE, media: q, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })));

    test("two Links: the second pressed opens the second, not the first", async () => {
      draw(
        <Dialog.Root open>
          <FileWindow>
            <SettingsWindow tab="links" theme="auto" setTheme={() => {}} />
          </FileWindow>
        </Dialog.Root>,
      );
      await flush();
      // The old route selects the first Link; the second is reachable in the sidebar (or bottom Sheet on phone).
      expect(text()).toContain(KUMO.url);
      expect(text()).not.toContain(JEB.url);
      if (phone) {
        const backBtn = document.querySelector<HTMLButtonElement>(".page-head button")!;
        await act(async () => backBtn.click());
        await flush();
      }
      await act(async () => rowOf("jeb_")!.click());
      await flush();
      expect(text()).toContain(JEB.url);
      expect(text()).not.toContain(KUMO.url);
    });
  });
