import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Me } from "../src/api/types.gen";
import { t } from "../src/i18n";
import Welcome from "../src/welcome";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ME: Me = {
  id: "home/u1",
  name: "kumo",
  app: "home",
  node: "home",
  login: "u1",
  local: true,
  public: false,
  canBindPasskey: false,
  welcome: true,
  admin: true,
  bash: true,
  usedToday: 0,
};

const origUA = navigator.userAgent;

afterEach(() => {
  document.body.innerHTML = "";
  queryClient.clear();
  Object.defineProperty(navigator, "userAgent", { value: origUA, configurable: true });
  delete (window as unknown as { _wails?: unknown })._wails;
  vi.restoreAllMocks();
});

async function draw(gone = vi.fn()): Promise<{ el: HTMLDivElement; gone: ReturnType<typeof vi.fn> }> {
  const host = document.createElement("div");
  document.body.append(host);
  await act(async () =>
    createRoot(host).render(
      <QueryClientProvider client={queryClient}>
        <Welcome gone={gone} />
      </QueryClientProvider>,
    ),
  );
  return { el: host, gone };
}

test("final onboarding page shows Start using Iridium with package size on browser and completes via server API", async () => {
  Object.defineProperty(navigator, "userAgent", {
    value: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120.0.0.0",
    configurable: true,
  });
  queryClient.setQueryData(["me"], ME);
  queryClient.setQueryData(["github"], { bindings: [{ member: ME.id, user: "kumo" }] });
  queryClient.setQueryData(["update"], {
    current: "v0.3.0",
    available: false,
    source: true,
    phase: "idle",
    appSizes: { "iridium-app-darwin-arm64.zip": 25 * 1024 * 1024 },
  });
  const finish = vi.spyOn(api, "finishWelcome").mockResolvedValue({ ok: true });
  const { el } = await draw();
  expect(el.textContent).toContain(t("welcome.app"));
  const dl = el.querySelector("a");
  expect(dl?.textContent).toBe(t("welcome.appKey", { size: "25 MB" }));
  expect(dl?.getAttribute("href")).toContain("iridium-app-darwin-arm64.zip");
  const start = [...el.querySelectorAll("button")].find((b) => b.textContent === t("welcome.start"));
  expect(start).toBeTruthy();
  await act(async () => start!.click());
  expect(finish).toHaveBeenCalledTimes(1);
});

test("final onboarding page omits download button inside desktop app", async () => {
  Object.defineProperty(navigator, "userAgent", {
    value: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120.0.0.0",
    configurable: true,
  });
  (window as unknown as { _wails?: { invoke: () => void } })._wails = { invoke: () => {} };
  queryClient.setQueryData(["me"], ME);
  queryClient.setQueryData(["github"], { bindings: [{ member: ME.id, user: "kumo" }] });
  const { el } = await draw();
  expect(el.querySelector("a")).toBeNull();
  expect(el.textContent).toContain(t("welcome.start"));
});
