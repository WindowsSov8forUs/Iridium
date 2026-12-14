import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { App, Me, Session } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { HeadKeys, sidebarTermTarget } from "../src/sidebar";
import { setCarried } from "../src/store";
import * as ttyOpen from "../src/tty/open";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ME_SHELL: Me = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, admin: true, bash: true, public: false, shell: true, usedToday: 0 };
const HOST_APP: App = { id: "host", name: "host", host: true, online: true, usedToday: 0 };
const BOX_APP: App = { id: "box-1", name: "box", owner:{id:"o1",name:"kumo"}, online: true, usedToday: 0, computer: { os: "linux", home: "/home/u", sep: "/", agents: [], shell: true, seenAt: 1 } };
const WIN_APP: App = { id: "win-1", name: "win", online: true, usedToday: 0, computer: { os: "windows", home: "C:\\Users\\u", sep: "\\", agents: [], shell: true, seenAt: 1 } };

describe("sidebarTermTarget", () => {
  test("prefers active session computer when shell-enabled, falls back to host, or null", () => {
    expect(sidebarTermTarget([HOST_APP, BOX_APP, WIN_APP], "box-1", ME_SHELL)).toBe("box-1");
    expect(sidebarTermTarget([HOST_APP, BOX_APP, WIN_APP], "win-1", ME_SHELL)).toBe("");
    expect(sidebarTermTarget([HOST_APP, BOX_APP], undefined, ME_SHELL)).toBe("");
    expect(sidebarTermTarget([HOST_APP, WIN_APP], "win-1", { ...ME_SHELL, shell: false })).toBeNull();
  });
});

describe("HeadKeys + menu", () => {
  beforeEach(() => {
    localStorage.clear();
    setCarried("list", undefined);
    setCarried("side", undefined);
    queryClient.clear();
  });

  afterEach(() => vi.restoreAllMocks());

  test("consolidates Jump to, Files, and Terminal under + menu with permissions and actions", async () => {
    const sess = { id: "s1", title: "s1", cwd: "/w", updatedAt: 1, agent: "claude", status: "idle", hosted: false, live: false, computer: "box-1", channel: true } as Session;
    setCarried("list", [sess]);
    queryClient.setQueryData(["me"], ME_SHELL);
    queryClient.setQueryData(["apps"], { apps: [HOST_APP, BOX_APP], logins: [], invites: [] });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [HOST_APP, BOX_APP], logins: [], invites: [] });
    const termSpy = vi.spyOn(ttyOpen, "openTermAt").mockResolvedValue();
    const onSearch = vi.fn();
    const onFiles = vi.fn();
    const panelsCode = vi.fn();

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <HeadKeys
              files={{ machine: "box-1", path: "/w", open: onFiles }}
              searching={false}
              onSearch={onSearch}
              panelsCode={panelsCode}
              selected="s1"
              onSelect={() => {}}
              onConfirm={() => {}}
              chatCode={() => {}}
            />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );

    const trigger = host.querySelector<HTMLButtonElement>("[data-search-key]")!;
    expect(trigger).not.toBeNull();
    await act(async () => trigger.dispatchEvent(new PointerEvent("pointerover", { bubbles: true })));
    expect(panelsCode).toHaveBeenCalled();

    await act(async () => trigger.click());
    const items = [...document.querySelectorAll<HTMLButtonElement>("[role=menuitem]")];
    expect(items.map((el) => el.textContent?.replace("⌘K", "").trim())).toEqual([t("group.new"), t("nav.search"), t("browse.title"), t("tty.title")]);
    expect(items[1]!.hasAttribute("data-search-key")).toBe(true);
    expect(items[2]!.hasAttribute("data-search-key")).toBe(false);
    expect(items[3]!.hasAttribute("data-search-key")).toBe(false);
    const hint = items[1]!.querySelector("[aria-hidden=true]:last-child");
    expect(hint?.textContent).toBe("⌘K");

    await act(async () => items[1]!.click());
    expect(onSearch).toHaveBeenCalledTimes(1);

    await act(async () => trigger.click());
    await act(async () => document.querySelectorAll<HTMLButtonElement>("[role=menuitem]")[2]!.click());
    expect(onFiles).toHaveBeenCalledTimes(1);

    await act(async () => trigger.click());
    await act(async () => document.querySelectorAll<HTMLButtonElement>("[role=menuitem]")[3]!.click());
    expect(termSpy).toHaveBeenCalledWith("box-1");

    await act(async () => root.unmount());
    host.remove();
  });

  test("omits Files and Terminal when neither is allowed while keeping Search inside + menu", async () => {
    queryClient.setQueryData(["me"], { ...ME_SHELL, local: false, bash: false, shell: false });
    queryClient.setQueryData(["apps"], { apps: [HOST_APP], logins: [], invites: [] });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [HOST_APP], logins: [], invites: [] });
    const onSearch = vi.fn();
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <HeadKeys
              searching={false}
              onSearch={onSearch}
              panelsCode={() => {}}
              selected=""
              onSelect={() => {}}
              onConfirm={() => {}}
              chatCode={() => {}}
            />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );

    const trigger = host.querySelector<HTMLButtonElement>("[data-search-key]")!;
    expect(trigger).not.toBeNull();
    await act(async () => trigger.click());
    const items = [...document.querySelectorAll<HTMLButtonElement>("[role=menuitem]")];
    expect(items.map((el) => el.textContent?.replace("⌘K", "").trim())).toEqual([t("nav.search")]);
    await act(async () => items[0]!.click());
    expect(onSearch).toHaveBeenCalledTimes(1);

    await act(async () => root.unmount());
    host.remove();
  });
});
