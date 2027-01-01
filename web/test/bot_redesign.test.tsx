import { Menu } from "@base-ui/react/menu";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, describe, expect, test } from "vitest";
import { knowMe } from "../src/api/client";
import type { App, ChannelMembers, Login } from "../src/api/types.gen";
import { isLinkPerson } from "../src/chat/channel/setup";
import { BotList } from "../src/chat/channel/top";
import { t } from "../src/i18n";
import { isBotID, personPattern, who } from "../src/who";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };
knowMe(ME);

const roots: Root[] = [];
afterEach(async () => {
  for (const r of roots.splice(0)) await act(async () => r.unmount());
  document.body.innerHTML = "";
});

describe("Bot identity", () => {
  test("a Bot of this Iridium or another by the same form, never among a Link's people", () => {
    expect(isLinkPerson("bot:b1")).toBe(false);
    expect(isLinkPerson("alice")).toBe(true);
    expect(isBotID("peer/bot:b1")).toBe(true);
    expect(isBotID("home/bot:b1")).toBe(true);
    expect(isBotID("home/*")).toBe(false);
    expect(isBotID("peer/alice")).toBe(false);
    expect(who("peer/bot:b1")).toMatchObject({ kind: "bot", login: "bot:b1", node: "peer" });
    expect(personPattern("peer/bot:b1")).toBeUndefined();
  });
});

describe("BotList capping, ordering, and ownerless handling", () => {
  async function renderBots(apps: App[], logins: Login[]) {
    const qc = new QueryClient({ defaultOptions: { queries: { enabled: false, retry: false } } });
    qc.setQueryData(["me"], ME);
    qc.setQueryData(["apps"], { apps: [{ id: "home", name: "ir_web", web: true, online: true, usedToday: 0 }, ...apps], logins, invites: [] });
    qc.setQueryData<ChannelMembers>(["members", "c1"], { channel: "c1", joined: true, me: "home/o1", members: [{ member: "*" }], apps: [], logins: [], bots: [] });
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    roots.push(root);
    await act(async () =>
      root.render(
        <QueryClientProvider client={qc}>
          <Tooltip.Provider>
            <Menu.Root open>
              <Menu.Portal>
                <Menu.Positioner>
                  <Menu.Popup>
                    <BotList id="c1" />
                  </Menu.Popup>
                </Menu.Positioner>
              </Menu.Portal>
            </Menu.Root>
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    return qc;
  }

  test("starts collapsed by default, remembers expanded/collapsed state, omits subpage entry when <= 5 Bots exist, sorts newest first, disables ownerless", async () => {
    localStorage.clear();
    const apps = [1, 2, 3, 4, 5].map((n) => ({
      id: `bot:b${n}`,
      type: "bot",
      name: `Bot${n}`,
      online: n % 2 === 0,
      createdAt: n * 100,
      owner: n === 1 ? undefined : { id: "o1", name: "kumo" },
      usedToday: 0,
    })) as App[];
    const logins = apps.map((a) => ({ app: a.id, id: a.id, name: a.name, approvedAt: 1, online: a.online })) as Login[];
    const qc = await renderBots(apps, logins);
    const toggle = document.body.querySelector<HTMLButtonElement>("[data-bot-toggle]")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(document.body.querySelectorAll('[role="menuitem"]').length).toBe(0);

    await act(async () => toggle.click());
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    const items = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    expect(items.length).toBe(5);
    expect(items[0]!.textContent).toContain("Bot5");
    expect(items[4]!.textContent).toContain("Bot1");
    expect(items[4]!.textContent).toContain(t("bot.noOwner"));
    expect(items[4]!.getAttribute("aria-disabled")).toBe("true");
    expect(document.body.textContent).not.toContain(t("bot.all"));
    qc.clear();
  });

  test("caps at 5 inline and shows All Bots entry when >= 6 Bots exist, remembering expanded state", async () => {
    const apps = [1, 2, 3, 4, 5, 6].map((n) => ({
      id: `bot:b${n}`,
      type: "bot",
      name: `Bot${n}`,
      online: true,
      createdAt: n * 100,
      owner: { id: "o1", name: "kumo" },
      usedToday: 0,
    })) as App[];
    const logins = apps.map((a) => ({ app: a.id, id: a.id, name: a.name, approvedAt: 1, online: true })) as Login[];
    // Still expanded from previous test's persisted state.
    const qc = await renderBots(apps, logins);
    expect(document.body.querySelector<HTMLButtonElement>("[data-bot-toggle]")?.getAttribute("aria-expanded")).toBe("true");
    expect(document.body.textContent).toContain("Bot6");
    expect(document.body.textContent).toContain("Bot2");
    expect(document.body.textContent).not.toContain("Bot1");
    expect(document.body.textContent).toContain(t("bot.all"));
    await act(async () => document.body.querySelector<HTMLButtonElement>("[data-bot-toggle]")!.click());
    expect(document.body.querySelector<HTMLButtonElement>("[data-bot-toggle]")?.getAttribute("aria-expanded")).toBe("false");
    qc.clear();
  });
});
