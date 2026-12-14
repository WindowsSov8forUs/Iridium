// Desktop App Settings migration: appwin no longer renders settings pages; instead the desktop
// entry points pop up the unified Web Settings window and inject the Desktop App exclusive page.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Me } from "../src/api/types.gen";
import { Login } from "../src/appwin/login";
import { setLang, t } from "../src/i18n";
import { SettingsWindow } from "../src/manage";
import { go, route } from "../src/route";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const origMatchMedia = window.matchMedia;
const LOCAL_ME: Me = {
  id: "home/o1",
  name: "kumo",
  app: "home",
  node: "home",
  login: "o1",
  local: true,
  public: false,
  admin: true,
  bash: true,
  usedToday: 0,
};

function installMatchMedia(wide = true) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes("max-width") ? !wide : wide,
    media: q,
    addEventListener: () => {},
    removeEventListener: () => {},
  })) as unknown as typeof window.matchMedia;
}

const tell = (detail: unknown) => window.dispatchEvent(new CustomEvent("ir-app", { detail }));

beforeEach(() => {
  setLang("zh");
  installMatchMedia(true);
  queryClient.clear();
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["apps"], { apps: [], logins: [], invites: [], links: [] });
  queryClient.setQueryData(["agents"], []);
  queryClient.setQueryData(["settings"], {});
  queryClient.setQueryData(["update"], { available: false });
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [], links: [] });
  vi.spyOn(api, "agents").mockResolvedValue([]);
  vi.spyOn(api, "settings").mockResolvedValue({} as never);
  vi.spyOn(api, "update").mockResolvedValue({ available: false } as never);
  vi.spyOn(api, "roles").mockResolvedValue([]);
  go({ name: "home" }, true);
});

afterEach(() => {
  window.matchMedia = origMatchMedia;
  delete (window as unknown as { _wails?: unknown })._wails;
  window.location.hash = "";
  document.body.innerHTML = "";
  vi.restoreAllMocks();
});

describe("appwin settings removal & web Settings App page injection", () => {
  test("appwin Login no longer renders settings view even with #local hash", async () => {
    const calls: string[] = [];
    (window as unknown as { _wails: { invoke: (m: string) => void } })._wails = {
      invoke: (m) => calls.push(m),
    };
    window.location.hash = "#local";

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => root.render(<Login />));
    await act(async () => {
      tell({
        lang: "zh",
        theme: "light",
        servers: [{ url: "https://beta.example", host: "beta.example", title: "Beta", loggedIn: true }],
      });
    });

    const header = host.querySelector("header")!;
    expect(header.textContent).toContain("添加服务器");
    expect(header.textContent).not.toContain("客户端设置");
    expect(host.textContent).not.toContain("勿扰模式");
    expect(host.textContent).not.toContain("快捷键");

    await act(async () => root.unmount());
  });

  test("SettingsWindow injects App Settings row inside desktop app, opens via openSettings event, and drills into server detail", async () => {
    const calls: string[] = [];
    (window as unknown as { _wails: { invoke: (m: string) => void } })._wails = {
      invoke: (m) => calls.push(m),
    };

    // Push enriched desktop app state over the unified ir-app bridge.
    await act(async () => {
      tell({
        app: "ir-app",
        version: "0.3.0",
        name: "workstation",
        hostName: "workstation",
        os: "darwin",
        rail: true,
        hasLocal: true,
        server: true,
        hideLocal: false,
        hideDock: false,
        dnd: false,
        zoom: 1,
        update: "",
        shortcuts: { previous: "Ctrl+Shift+Tab", next: "Ctrl+Tab", digits: "primary" },
        servers: [
          { url: "http://127.0.0.1:7810", host: "127.0.0.1:7810", current: true, local: true, loggedIn: true, joined: false, status: "运行中", shell: false, roots: [] },
          {
            url: "https://beta.example",
            host: "beta.example",
            title: "Beta",
            current: false,
            loggedIn: true,
            name: "kumo",
            joined: true,
            status: "已连接",
            shell: true,
            alwaysAllow: false,
            roots: ["/data/repo"],
            approvalReminder: "popup",
            mentionReminder: "notification",
            link: { up: true, rtt: 42, since: new Date().toISOString() },
          },
        ],
      });
    });

    // Simulate desktop rail button clicking App Settings.
    await act(async () => {
      tell({ openSettings: { tab: "app" } });
    });
    expect(route()).toEqual({ name: "settings", tab: "app" });

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <SettingsWindow fullPage tab="app" theme="light" setTheme={() => {}} onClose={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );

    // Sidebar has injected Desktop App row and renders App Settings content.
    expect(host.querySelector('[data-flip="settings:app"]')).not.toBeNull();
    expect(host.textContent).toContain(t("app.settings"));
    expect(host.textContent).toContain("workstation");
    expect(host.textContent).toContain("100%");
    expect(host.textContent).toContain(t("app.hideDock"));
    expect(host.textContent).toContain("Beta");

    // Toggle zoom in and DND -> invokes unified ir:* bridge messages.
    const zoomIn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("app.zoomIn")}"]`)!;
    await act(async () => zoomIn.click());
    expect(calls).toContain("ir:zoom:in");

    const dndSwitch = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("app.dnd")}"]`)!;
    await act(async () => dndSwitch.click());
    expect(calls).toContain("ir:dnd:on");

    // Simulate desktop rail server menu "授权操作" -> drills straight into Beta detail page.
    await act(async () => {
      tell({ openSettings: { tab: "app", server: "https://beta.example" } });
    });
    expect(host.textContent).toContain("beta.example");
    expect(host.textContent).toContain("/data/repo");
    expect(host.textContent).toContain(t("app.reminders"));

    const addFolder = Array.from(host.querySelectorAll("button")).find((b) =>
      b.textContent?.includes(t("app.addFolder")),
    )!;
    await act(async () => addFolder.click());
    expect(calls).toContain("ir:pickroot:https://beta.example");

    await act(async () => root.unmount());
  });
});
