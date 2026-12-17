import { notifyManager, QueryClientProvider } from "@tanstack/react-query";
import { act, StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { AgentInfo, Apps, Me } from "../src/api/types.gen";
import { WelcomeMount } from "../src/welcomemount";
import { t } from "../src/i18n";
import { RELEASES_URL } from "../src/appdownload";
import { SettingsPanel } from "../src/settings";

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
let root: ReturnType<typeof createRoot> | undefined;
const empty: Apps = { apps: [], logins: [], invites: [] };

beforeEach(() => {
  notifyManager.setScheduler(queueMicrotask);
  vi.spyOn(api, "apps").mockResolvedValue(empty);
  vi.spyOn(api, "me").mockResolvedValue(ME);
  vi.spyOn(api, "finishWelcome").mockResolvedValue({ ok: true });
});

afterEach(() => {
  act(() => root?.unmount());
  root = undefined;
  Object.defineProperty(navigator, "userAgent", { value: origUA, configurable: true });
  delete (window as unknown as { _wails?: unknown })._wails;
  document.body.innerHTML = "";
  queryClient.clear();
  localStorage.clear();
  notifyManager.setScheduler((cb) => setTimeout(cb, 0));
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

async function draw() {
  const el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
  await act(async () => root!.render(
    <StrictMode>
      <QueryClientProvider client={queryClient}>
        <WelcomeMount />
      </QueryClientProvider>
    </StrictMode>,
  ));
  await act(async () => vi.dynamicImportSettled());
  return el;
}

test("a new login can skip passkey setup even on this machine's own page", async () => {
  vi.stubGlobal("PublicKeyCredential", class {});
  vi.mocked(api.me).mockResolvedValue({ ...ME, public: true, canBindPasskey: true });
  vi.spyOn(api, "agents").mockResolvedValue([{ agent: "pi" } as AgentInfo]);
  const el = await draw();
  expect(el.textContent).toContain(t("welcome.passkey"));
  const skip = [...el.querySelectorAll("button")].find((b) => b.textContent === t("welcome.skip"));
  await act(async () => skip!.click());
  expect(api.finishWelcome).toHaveBeenCalledTimes(1);
});

test("a cached login cannot dismiss onboarding before me resolves, then zero steps finish silently", async () => {
  localStorage.setItem("ir:me7", JSON.stringify({ ...ME, id: "home/old", login: "old", admin: false }));
  let reply!: (me: Me) => void;
  vi.mocked(api.me).mockReturnValue(new Promise((resolve) => { reply = resolve; }));
  const el = await draw();
  expect(api.finishWelcome).not.toHaveBeenCalled();
  expect(el.childElementCount).toBe(0);
  await act(async () => reply({ ...ME, admin: false }));
  expect(el.childElementCount).toBe(0);
  expect(api.finishWelcome).toHaveBeenCalledTimes(1);
});

test("agent setup is offered only without a local or approved shared agent", async () => {
  vi.spyOn(api, "agents").mockResolvedValue([{ agent: "pi", missing: true } as AgentInfo]);
  const peer = { id: "peer", name: "Peer", type: "iridium", online: true, usedToday: 0, far: true, shares: ["pi"] };
  const login = { app: "peer", id: "pi", name: "pi", online: true, usedToday: 0 };
  vi.mocked(api.apps).mockResolvedValue({ ...empty, apps: [peer], logins: [login] });
  const el = await draw();
  expect(el.textContent).toContain(t("welcome.harness"));
  expect(api.finishWelcome).not.toHaveBeenCalled();

  act(() => root!.unmount());
  queryClient.clear();
  vi.mocked(api.apps).mockResolvedValue({ ...empty, apps: [peer], logins: [{ ...login, approvedAt: 1 }] });
  const again = await draw();
  expect(again.childElementCount).toBe(0);
  expect(api.finishWelcome).toHaveBeenCalledTimes(1);
});

test("SettingsPanel shows GitHub and direct download links outside desktop app and hides them inside", async () => {
  Object.defineProperty(navigator, "userAgent", {
    value: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120.0.0.0",
    configurable: true,
  });
  queryClient.setQueryData(["me"], ME);
  const host = document.createElement("div");
  document.body.append(host);
  await act(async () =>
    createRoot(host).render(
      <QueryClientProvider client={queryClient}>
        <SettingsPanel theme="auto" setTheme={() => {}} done={() => {}} />
      </QueryClientProvider>,
    ),
  );
  const links = [...host.querySelectorAll("a")];
  expect(links.some((a) => a.getAttribute("href") === RELEASES_URL && a.getAttribute("target") === "_blank")).toBe(true);
  expect(links.some((a) => a.getAttribute("href")?.includes("iridium-app-darwin-arm64.zip"))).toBe(true);

  host.innerHTML = "";
  (window as unknown as { _wails?: { invoke: () => void } })._wails = { invoke: () => {} };
  await act(async () =>
    createRoot(host).render(
      <QueryClientProvider client={queryClient}>
        <SettingsPanel theme="auto" setTheme={() => {}} done={() => {}} />
      </QueryClientProvider>,
    ),
  );
  expect(host.querySelectorAll("a").length).toBe(0);
});
