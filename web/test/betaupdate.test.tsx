// Beta 更新 (kumo, 2026-12-09): a switch in the server's settings, off at first; turned, the
// settings are saved with beta; always there while a beta runs, so it can be turned off.
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { Me, Settings } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { setCarried } from "../src/store";
import { updateNotes } from "../src/updateask";
import { BetaSwitch } from "../src/system";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const me: Me = { id: "home/o1", name: "otae", app: "home", node: "home", login: "o1", web: true, guest: false, public: true, usedToday: 0 };
let settings: Settings = { idleReap: "1h", quotaHidden: [], modes: {}, lang: "zh", beta: false };
const base = settings;
let puts: unknown[] = [];
const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { "content-type": "application/json" } });
beforeEach(() => {
  queryClient.clear();
  localStorage.clear();
  puts = [];
  settings = { ...base };
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    const u = String(url);
    if (u.endsWith("/v1/internal/me")) return json(me);
    if (u.endsWith("/v1/internal/settings")) {
      if (init?.method === "PUT") {
        const p = JSON.parse(String(init.body));
        puts.push(p);
        settings = { ...settings, ...p };
      }
      return json(settings);
    }
    return new Response("{}", { status: 404, headers: { "content-type": "application/json" } });
  });
});
afterEach(() => {
  vi.unstubAllGlobals();
  setCarried("update", undefined);
});

const settle = () => act(async () => void (await new Promise((r) => setTimeout(r, 20))));

test("Beta 更新: off at first, turned on saves beta", async () => {
  setCarried("update", { current: "v0.2.122", available: false, source: true, phase: "idle" });
  const host = document.createElement("div");
  const root = createRoot(host);
  await act(async () => root.render(<QueryClientProvider client={queryClient}><BetaSwitch /></QueryClientProvider>));
  await settle();
  const sw = host.querySelector<HTMLButtonElement>('[role="switch"]');
  expect(sw?.getAttribute("aria-label")).toBe(t("settings.beta"));
  expect(sw?.getAttribute("aria-checked")).toBe("false");
  await act(async () => sw?.click());
  await settle();
  expect(puts).toEqual([{ beta: true }]);
  expect(host.querySelector('[role="switch"]')?.getAttribute("aria-checked")).toBe("true");
  // No update source: no switch.
  await act(async () => setCarried("update", { current: "v0.2.122", available: false, source: false, phase: "idle" }));
  expect(host.querySelector('[role="switch"]')).toBeNull();
  act(() => root.unmount());
});

test("on a beta, no update source: the switch still there, and it turns off", async () => {
  settings = { ...settings, beta: true };
  setCarried("update", { current: "b.1a2b3c4", available: false, source: false, phase: "idle" });
  const host = document.createElement("div");
  const root = createRoot(host);
  await act(async () => root.render(<QueryClientProvider client={queryClient}><BetaSwitch /></QueryClientProvider>));
  await settle();
  const sw = host.querySelector<HTMLButtonElement>('[role="switch"]');
  expect(sw?.getAttribute("aria-checked")).toBe("true");
  await act(async () => sw?.click());
  await settle();
  expect(puts).toEqual([{ beta: false }]);
  expect(host.querySelector('[role="switch"]')?.getAttribute("aria-checked")).toBe("false");
  act(() => root.unmount());
});

test("update notes: each release in the page's language, the first without its heading (the title has it)", () => {
  const body = "# v2.1.0\n\n## zh\n\n- 新增 二\n\n## en\n\n- Added two\n\n# v2.0.0\n\n## zh\n\n- 新增 一\n\n## en\n\n- Added one";
  expect(updateNotes(body, "en")).toBe("- Added two\n\nv2.0.0\n\n- Added one");
  expect(updateNotes(body, "zh")).toBe("- 新增 二\n\nv2.0.0\n\n- 新增 一");
  expect(updateNotes("# b.123abcd\n\n- subject\n\n## zh\n\n仅列最近 10 个 Beta 版\n\n## en\n\nThe latest 10 betas only", "en")).toBe("- subject\n\nThe latest 10 betas only");
});
