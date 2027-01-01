// Inviting an agent edits a draft until the user confirms it.
import { t } from "../src/i18n";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { AgentChoices } from "../src/api/types.gen";
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { appsAt, useGuestFollow } from "../src/data";
import { Menu } from "@base-ui/react/menu";
import { FileBrowserHandle } from "../src/filebrowser-trigger";
import type { BrowseAt } from "../src/places";
import { clearInviteDirs, HISTORY_TAB } from "../src/chat/channel/adding";
import { AddAgents, AgentLocationRow, Kind, KindConfirm, useAdd, type InviteSubpage } from "../src/chat/channel/invite";
import { HistoryRows } from "../src/chat/channel/invitehistory";
import { modelRecentUse } from "../src/chat/channel/hand";
import { SingleCardChoice } from "../src/chat/channel/cardchoices";
import { TopRight } from "../src/chat/channel/top";
import { DraftModels } from "../src/chat/channel/pick";
import { choicesQ, notePickedModel, rememberedModel } from "../src/chat/choices";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

/** Waits for what f says, the page's own timers and promises let through meanwhile. */
const until = (f: () => void) =>
  vi.waitFor(async () => {
    await act(async () => new Promise((r) => setTimeout(r)));
    f();
  }, 10_000);

const models: AgentChoices = {
  models: [
    {
      value: "default",
      name: "Opus 5.5",
      resolved: "claude-opus-5-5",
      default: true,
      efforts: ["low", "high"],
    },
  ],
  efforts: ["low", "high"],
};

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  localStorage.clear();
  queryClient.clear();
  queryClient.setQueryData(["me"], { admin: true, bash: true, local: true });
  queryClient.setQueryData(["templates", 0, "", ""], [{ id: "review", name: "Review", persona: "test", avatar: "/tpl.png" }]);
  queryClient.setQueryData(["appearances", 0, "", ""], [{ id: "face", name: "Cake", avatar: "/face.png" }]);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("a kind's row", () => {
  async function renderKind(
    agent: "claude" | "opencode" = "claude",
    choices: AgentChoices = { ...models, models: [...models.models, { value: "sonnet", name: "Sonnet", efforts: ["low", "high"] }] },
    channel = "c1",
  ) {
    queryClient.setQueryData(choicesQ(agent, { channel }).queryKey, choices);
    vi.spyOn(api, "agentChoices").mockResolvedValue(choices);
    vi.spyOn(api, "members").mockResolvedValue({ channel, members: [] } as never);
    const sent = vi.spyOn(api, "addMember").mockResolvedValue({ channel, members: [] } as never);
    function Row() {
      const { put } = useAdd(channel);
      return <Kind id={channel} k={agent} i={0} off={false} busy={false} put={put} wake="self" setWake={() => {}} />;
    }
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Menu.Root open>
              <Menu.Portal>
                <Menu.Positioner>
                  <Menu.Popup>
                    <Row />
                  </Menu.Popup>
                </Menu.Positioner>
              </Menu.Portal>
            </Menu.Root>
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    const row = document.body.querySelector<HTMLElement>('[role="menuitem"]')!;
    await act(async () => row.click());
    return { sent, row };
  }

  test("a shared channel can combine a local template with a picture reached through its host", async () => {
    const channel = "remote/c1";
    queryClient.setQueryData(["me"], { node: "home", guilds: [1], bash: false });
    queryClient.setQueryData(["apps"], { ownName: "Home", apps: [{ id: "remote", name: "Room", type: "iridium", online: true }], logins: [] });
    queryClient.setQueryData(appsAt(channel).queryKey, { apps: [{ id: "peer", name: "Library", online: true, type: "iridium", far: true }], logins: [] });
    queryClient.setQueryData(["templates", 0, "", channel], [{ id: "review", name: "Remote review", persona: "Remote" }]);
    queryClient.setQueryData(["appearances", 0, "", channel], []);
    queryClient.setQueryData(["templates", 0, "peer", channel], []);
    queryClient.setQueryData(["appearances", 0, "peer", channel], [{ id: "face", name: "Remote cake" }]);
    const { sent } = await renderKind("claude", models, channel);
    const press = (label: string) =>
      act(async () => [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((x) => x.textContent === label)!.click());
    const openSubpage = (kind: "template" | "appearance") =>
      act(async () => document.querySelector<HTMLButtonElement>(`[data-invite-card="${kind}"]`)!.click());
    const pick = (id: string, node: string) =>
      act(async () => document.querySelector<HTMLButtonElement>(`[data-card-option="${id}"][data-source="${node}"]`)!.click());
    await openSubpage("template");
    await pick("review", "remote");
    expect(document.querySelector('[data-invite-card="template"]')?.textContent).toContain("Remote review");
    await openSubpage("template");
    await pick("review", "");
    await openSubpage("appearance");
    await pick("face", "remote/peer");
    expect(document.querySelector('[data-invite-card="appearance"]')?.textContent).toContain("Remote cake");
    await press(t("channel.invite"));
    expect(sent).toHaveBeenCalledWith(channel, expect.objectContaining({ template: "review", appearance: "face", appearanceNode: "remote/peer" }));
    expect(sent.mock.calls[0]![1].templateNode).toBeUndefined();
  });

  test("opening the harness by name never invites the default model, even on a second click", async () => {
    const { sent, row } = await renderKind();
    expect(row.textContent).toBe("Claude");
    await act(async () => row.click());
    expect(document.body.querySelector('[role="menuitemradio"][aria-checked="true"]')?.textContent).toContain("Opus");
    expect(sent).not.toHaveBeenCalled();
  });

  test("inviting OpenCode keeps the provider prefix of the chosen model", async () => {
    const { sent, row } = await renderKind("opencode", {
      models: [
        { value: "opencode/big-pickle", name: "Big Pickle", default: true, noEffort: true },
        { value: "local/family/provider:high", name: "DeepSeek Flash", noEffort: true },
      ],
      efforts: [],
    });
    expect(row.textContent).toBe("OpenCode");
    const item = [...document.body.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find((el) => el.textContent?.includes("DeepSeek Flash"))!;
    await act(async () => item.click());
    expect(sent).not.toHaveBeenCalled();
    const invite = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent === t("channel.invite"))!;
    await act(async () => invite.click());
    expect(sent).toHaveBeenCalledWith("c1", expect.objectContaining({ agent: "opencode", model: "local/family/provider:high" }));
    expect(sent.mock.calls[0]?.[1]).not.toHaveProperty("nick");
    expect(sent.mock.calls[0]?.[1]).not.toHaveProperty("template");
    expect(sent.mock.calls[0]?.[1]).not.toHaveProperty("appearance");
  });

  test("selecting a model and effort only submits the final draft on Invite", async () => {
    const { sent } = await renderKind();
    const item = [...document.body.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find((el) => el.textContent?.includes("Sonnet"))!;
    await act(async () => item.click());
    const slider = document.body.querySelector<HTMLElement>("input[type=range]")!;
    await act(async () => {
      slider.dispatchEvent(new KeyboardEvent("keydown", { key: "End", bubbles: true }));
    });
    expect(sent).not.toHaveBeenCalled();
    await act(async () => document.querySelector<HTMLButtonElement>('[data-invite-card="template"]')!.click());
    await until(() => expect(document.querySelector('[data-card-option="review"]')).not.toBeNull());
    await act(async () => document.querySelector<HTMLButtonElement>('[data-card-option="review"]')!.click());
    expect(document.querySelector<HTMLImageElement>('[data-invite-card="template"] img')?.getAttribute("src")).toBe("/tpl.png");
    await act(async () => document.querySelector<HTMLButtonElement>('[data-invite-card="appearance"]')!.click());
    await until(() => expect(document.querySelector('[data-card-option="face"]')).not.toBeNull());
    await act(async () => document.querySelector<HTMLButtonElement>('[data-card-option="face"]')!.click());
    expect(document.querySelector<HTMLImageElement>('[data-invite-card="appearance"] img')?.getAttribute("src")).toBe("/face.png");
    const invite = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent === t("channel.invite"))!;
    await act(async () => invite.click());
    expect(sent).toHaveBeenCalledTimes(1);
    expect(sent).toHaveBeenCalledWith(
      "c1",
      expect.objectContaining({ agent: "claude", model: "sonnet", effort: "high", template: "review", appearance: "face" }),
    );
  });
});

describe("AgentLocationRow and cwd override", () => {
  test("displays host:path, opens FileBrowser in pick mode, and forwards cwd on add", async () => {
    clearInviteDirs();
    queryClient.setQueryData(["me"], {
      id: "home/o1",
      name: "kumo",
      app: "home",
      node: "home",
      login: "o1",
      local: true,
      admin: true,
      bash: true,
      usedToday: 0,
    });
    queryClient.setQueryData(["apps"], {
      ownName: "Kumo-2",
      apps: [{ id: "h1", name: "Kumo-2", host: true, online: true, usedToday: 0 }],
      logins: [],
      invites: [],
    });
    setCarried("list", [
      {
        id: "c1",
        title: "",
        cwd: "/home/iridium/kumo/Iridium",
        updatedAt: 1,
        agent: "claude",
        status: "idle",
        hosted: false,
        live: false,
        channel: true,
      } as never,
    ]);
    vi.spyOn(api, "place").mockImplementation(async (_c, path) => `host@Kumo-2:${path}`);
    vi.spyOn(api, "members").mockResolvedValue({ channel: "c1", members: [] } as never);
    const sent = vi.spyOn(api, "addMember").mockResolvedValue({ channel: "c1", members: [] } as never);

    const handle = Dialog.createHandle<BrowseAt>();
    const opened: BrowseAt[] = [];
    vi.spyOn(handle, "openWithPayload").mockImplementation((payload) => {
      opened.push(payload);
    });

    let add!: ReturnType<typeof useAdd>["put"];
    function Harness() {
      add = useAdd("c1", "all").put;
      return (
        <FileBrowserHandle.Provider value={handle}>
          <AgentLocationRow channel="c1" />
        </FileBrowserHandle.Provider>
      );
    }
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Harness />
        </QueryClientProvider>,
      ),
    );
    const btn = host.querySelector<HTMLButtonElement>("[data-invite-dir]")!;
    expect(btn).not.toBeNull();
    expect(btn.textContent).toContain("Kumo-2:~/kumo/Iridium");

    act(() => btn.click());
    expect(opened).toHaveLength(1);
    expect(opened[0]!.machine).toBe("");
    expect(opened[0]!.path).toBe("/home/iridium/kumo/Iridium");
    expect(opened[0]!.pick?.lockMachine).toBe(true);

    await act(async () => {
      await opened[0]!.pick!.onPick({ machine: "", path: "/srv/work" });
    });
    expect(host.querySelector("[data-invite-dir]")!.textContent).toContain("Kumo-2:/srv/work");

    await act(async () => void (await add("Claude", "claude", { agent: "claude", effort: "high", cwd: "host@Kumo-2:/srv/work" })));
    expect(sent).toHaveBeenCalledTimes(1);
    expect(sent.mock.calls[0]![1]).toMatchObject({ agent: "claude", cwd: "host@Kumo-2:/srv/work" });
    clearInviteDirs();
  });
});

describe("DraftModels preferred remembered model", () => {
  test("places remembered model first and ticks it over catalog default", async () => {
    const agy: AgentChoices = {
      models: [
        { value: "gemini-4-neon", name: "Gemini 4 Neon", efforts: ["low", "medium", "high"] },
        { value: "gemini-4-hydrogen", name: "Gemini 4 Hydrogen", default: true, efforts: ["low", "medium", "high"] },
      ],
      efforts: ["low", "medium", "high"],
    };
    queryClient.setQueryData(["agent-choices", "agy", ""], agy);
    notePickedModel("agy", {}, "gemini-4-neon", agy);
    const preferred = rememberedModel("agy", {});
    const picked: string[] = [];
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Menu.Root open>
            <Menu.Portal>
              <Menu.Positioner>
                <Menu.Popup>
                  <DraftModels
                    agent="agy"
                    at={{}}
                    model=""
                    preferred={preferred}
                    effort=""
                    attach=""
                    set={(d) => d.model !== undefined && picked.push(d.model)}
                  />
                </Menu.Popup>
              </Menu.Positioner>
            </Menu.Portal>
          </Menu.Root>
        </QueryClientProvider>,
      ),
    );
    const items = [...document.body.querySelectorAll<HTMLElement>('[role="menuitemradio"]')];
    expect(items[0]?.textContent).toContain("Gemini 4 Neon");
    expect(items[0]?.getAttribute("aria-checked")).toBe("true");
    expect(items[1]?.textContent).toContain("Gemini 4 Hydrogen");
    expect(items[1]?.getAttribute("aria-checked")).toBe("false");
    await act(async () => items[1]!.click());
    expect(picked).toEqual(["gemini-4-hydrogen"]);
  });
});

describe("invitation permissions", () => {
  test("AddAgents hides denied local harnesses and opens directly on a usable linked node tab", async () => {
    const peerIntend = vi.fn();
    queryClient.setQueryData(
      ["agents"],
      [
        { agent: "claude", name: "Claude", denied: true },
        { agent: "agy", name: "Antigravity", denied: true },
      ],
    );
    queryClient.setQueryData(["apps"], { apps: [{ id: "", name: "Kumo-2", host: true, online: true, usedToday: 0 }], logins: [], invites: [] });
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Menu.Root open>
            <Menu.Portal>
              <Menu.Positioner>
                <Menu.Popup>
                  <AddAgents
                    id="c-guest"
                    wake="self"
                    setWake={() => {}}
                    tabs={[{ id: "starfx", face: <span>*</span>, name: "starfx", intend: peerIntend, body: <div data-peer-body="">StarFX Agents</div> }]}
                  />
                </Menu.Popup>
              </Menu.Positioner>
            </Menu.Portal>
          </Menu.Root>
        </QueryClientProvider>,
      ),
    );
    const chips = [...document.body.querySelectorAll<HTMLElement>('button[aria-pressed]')].map((b) => b.textContent);
    expect(chips).toEqual(["*starfx"]);
    expect(document.body.querySelector("[data-peer-body]")?.textContent).toBe("StarFX Agents");
    expect(peerIntend).toHaveBeenCalled();
  });

  test("TopRight hides + only after apps load when no agents are usable while keeping existing agent menus, and useGuestFollow refreshes agents on Harness change", async () => {
    vi.spyOn(api, "scripts").mockResolvedValue([]);
    vi.spyOn(api, "cuHosts").mockResolvedValue([]);
    queryClient.setQueryData(["webpages", "c-no-add"], []);
    queryClient.setQueryData(["me"], { id: "n1/u1", login: "u1", name: "Guest", app: "n1", node: "n1", public: true, usedToday: 0, admin: false, bash: false, guilds: [1], harness: [] });
    queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude", denied: true, modes: ["manual", "auto"], defaultMode: "manual", modeSwitch: "now", contextBreakdown: false, quota: false, ultracode: false }]);
    queryClient.setQueryData(["members", "c-no-add"], {
      channel: "c-no-add",
      me: "n1/u1",
      joined: true,
      members: [{ member: "n1/agent:s1", session: "s1", agent: "claude", nick: "Helper", shown: "Helper", status: "idle" }],
      archived: [{ member: "n1/agent:s2", session: "s2", agent: "claude", nick: "OldHelper", status: "idle" }],
    });

    function Mount() {
      useGuestFollow();
      return <TopRight id="c-no-add" />;
    }

    // 1. Before apps finishes loading (apps === undefined), + is not hidden prematurely.
    vi.spyOn(api, "apps").mockImplementation(() => new Promise(() => {}));
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Mount />
        </QueryClientProvider>,
      ),
    );
    expect(document.body.querySelector(`button[aria-label="${t("channel.invite")}"]`)).not.toBeNull();

    // 2. Once apps resolves with no shared peers, + disappears, while MemberList still keeps existing agent submenu and archive restore.
    await queryClient.cancelQueries({ queryKey: ["apps"] });
    await act(async () => {
      queryClient.setQueryData(["apps"], { apps: [{ id: "", name: "Kumo-2", host: true, online: true, usedToday: 0 }], logins: [], invites: [] });
    });
    await until(() => expect(document.body.querySelector(`button[aria-label="${t("channel.invite")}"]`)).toBeNull());
    const membersBtn = document.body.querySelector<HTMLButtonElement>(`button[aria-label="${t("channel.ready")}"]`)!;
    await act(async () => membersBtn.click());
    await until(() => expect(document.body.textContent).toContain("Helper"));
    expect(document.body.textContent).toContain(t("channel.archived"));
    const helperItem = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes("Helper"));
    expect(helperItem?.getAttribute("aria-haspopup")).toBe("menu");

    // 3. Widening me.harness alone (["claude"] -> ["claude", "agy"], bash unchanged) invalidates ["agents"].
    const agentsSpy = vi.spyOn(api, "agents").mockResolvedValue([
      { agent: "claude", name: "Claude", denied: false, modes: ["auto"], defaultMode: "auto", modeSwitch: "now", contextBreakdown: false, quota: false, ultracode: false },
      { agent: "agy", name: "Antigravity", denied: false, modes: ["auto"], defaultMode: "auto", modeSwitch: "now", contextBreakdown: false, quota: false, ultracode: false },
    ]);
    await act(async () => {
      queryClient.setQueryData(["me"], { id: "n1/u1", login: "u1", name: "Guest", app: "n1", node: "n1", public: true, usedToday: 0, admin: false, bash: true, guilds: [1], harness: ["claude"] });
    });
    await until(() => expect(agentsSpy).toHaveBeenCalledTimes(1));
    agentsSpy.mockClear();
    await act(async () => {
      queryClient.setQueryData(["me"], { id: "n1/u1", login: "u1", name: "Guest", app: "n1", node: "n1", public: true, usedToday: 0, admin: false, bash: true, guilds: [1], harness: ["claude", "agy"] });
    });
    await until(() => expect(agentsSpy).toHaveBeenCalledTimes(1));

    // 4. Changing a linked peer's linkGrant.harness in ["apps"] also invalidates ["agents"].
    agentsSpy.mockClear();
    await act(async () => {
      queryClient.setQueryData(["apps"], {
        apps: [
          { id: "", name: "Kumo-2", host: true, online: true, usedToday: 0 },
          { id: "n2", name: "starfx", type: "iridium", far: true, online: true, usedToday: 0, linkGrant: { bash: false, harness: ["codex"] } },
        ],
        logins: [],
        invites: [],
      });
    });
    await until(() => expect(agentsSpy).toHaveBeenCalledTimes(1));
  });
});

describe("invite history tab, tab memory, and card sorting", () => {
  test("SingleCardChoice toggles between default and recent order and persists selection", async () => {
    const items = [
      { id: "a", name: "First Default", persona: "p1", used: 100, origin: { source: "", name: "Local" } },
      { id: "b", name: "Recently Used", persona: "p2", used: 500, origin: { source: "", name: "Local" } },
      { id: "c", name: "Never Used", persona: "p3", used: 0, origin: { source: "", name: "Local" } },
    ];
    await act(async () =>
      root.render(
        <SingleCardChoice kind="template" items={items} onBack={() => {}} pick={() => {}} />,
      ),
    );
    const ids = () => [...host.querySelectorAll<HTMLElement>("[data-card-option]")].map((el) => el.dataset.cardOption);
    expect(ids()).toEqual(["", "a", "b", "c"]);

    const sortBtn = host.querySelector<HTMLButtonElement>("[data-card-sort]")!;
    expect(sortBtn.dataset.cardSort).toBe("default");
    await act(async () => sortBtn.click());
    expect(sortBtn.dataset.cardSort).toBe("recent");
    expect(ids()).toEqual(["", "b", "a", "c"]);

    // Persists across remount.
    await act(async () => root.render(<div />));
    await act(async () =>
      root.render(
        <SingleCardChoice kind="template" items={items} onBack={() => {}} pick={() => {}} />,
      ),
    );
    expect(host.querySelector<HTMLButtonElement>("[data-card-sort]")?.dataset.cardSort).toBe("recent");
    expect(ids()).toEqual(["", "b", "a", "c"]);
  });

  test("History tab invites directly, remembers active tab, falls back when peer is offline, and supports scope switch & remove", async () => {
    const channel = "c-hist";
    queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude", denied: false }]);
    queryClient.setQueryData(["apps"], {
      ownName: "Kumo-2",
      apps: [
        { id: "", name: "Kumo-2", host: true, online: true, usedToday: 0, computer: { home: "/home/kumo", os: "linux" } },
        { id: "otae", name: "otae", type: "iridium", far: true, online: true, usedToday: 0 },
      ],
      logins: [],
      invites: [],
    });
    queryClient.setQueryData(["templates", 0, "", ""], [{ id: "tpl-1", name: "Supervisor", persona: "watch" }]);
    queryClient.setQueryData(["appearances", 0, "", ""], []);
    queryClient.setQueryData(["modeluses", 0, ""], [
      { agent: "claude", model: "opus", effort: "high", template: "tpl-1", used: 2000 },
    ]);
    queryClient.setQueryData(["modeluses", 0, "", "all"], [
      { agent: "claude", model: "sonnet", effort: "medium", by: "Alice", used: 3000 },
      { agent: "claude", model: "opus", effort: "high", template: "tpl-1", used: 2000 },
    ]);
    vi.spyOn(api, "recentKindsUsed").mockImplementation(async (_ch, scope) =>
      scope === "all"
        ? [
            { agent: "claude", model: "sonnet", effort: "medium", by: "Alice", used: 3000 },
            { agent: "claude", model: "opus", effort: "high", template: "tpl-1", used: 2000 },
          ]
        : [{ agent: "claude", model: "opus", effort: "high", template: "tpl-1", used: 2000 }],
    );
    const delSpy = vi.spyOn(api, "deleteKindUse").mockResolvedValue({ ok: true });
    const addSpy = vi.spyOn(api, "addMember").mockResolvedValue({ channel, members: [] } as never);
    vi.spyOn(api, "members").mockResolvedValue({ channel, members: [] } as never);

    const mountPanel = async (withPeer = true) => {
      const historyTab = {
        id: HISTORY_TAB,
        face: <span />,
        name: t("invite.history"),
        body: (
          <HistoryRows
            id={channel}
            kinds={["claude"]}
            peers={[]}
            logins={[]}
            apps={{ ownName: "Kumo-2", apps: [{ id: "", name: "Kumo-2", host: true, online: true, usedToday: 0 }], logins: [], invites: [] }}
            wake="self"
            setWake={() => {}}
          />
        ),
      };
      await act(async () =>
        root.render(
          <QueryClientProvider client={queryClient}>
            <Tooltip.Provider>
              <Menu.Root open>
                <Menu.Portal>
                  <Menu.Positioner>
                    <Menu.Popup>
                      <AddAgents
                        id={channel}
                        wake="self"
                        setWake={() => {}}
                        history={historyTab}
                        tabs={withPeer ? [{ id: "otae", face: <span />, name: "otae", body: <div data-peer-otae="">otae</div> }] : []}
                      />
                    </Menu.Popup>
                  </Menu.Positioner>
                </Menu.Portal>
              </Menu.Root>
            </Tooltip.Provider>
          </QueryClientProvider>,
        ),
      );
    };

    // First open defaults to local, with History tab leftmost.
    await mountPanel(true);
    const tabBtns = [...document.body.querySelectorAll<HTMLButtonElement>("[data-invite-tab]")];
    expect(tabBtns.map((b) => b.dataset.inviteTab)).toEqual(["history", "local", "otae"]);
    expect(tabBtns[1]!.getAttribute("aria-pressed")).toBe("true");

    // Switching to History tab remembers it immediately even before inviting.
    await act(async () => tabBtns[0]!.click());
    await act(async () => root.render(<div />));
    await mountPanel(true);
    expect(document.body.querySelector<HTMLButtonElement>('[data-invite-tab="history"]')?.getAttribute("aria-pressed")).toBe("true");

    // Opening a history row opens the pre-filled model/template submenu without inviting prematurely;
    // clicking Invite submits the saved configuration in one click.
    const trigger = document.body.querySelector<HTMLElement>("[data-history-trigger]")!;
    expect(trigger.textContent).toContain("Supervisor");
    await act(async () => trigger.click());
    expect(addSpy).not.toHaveBeenCalled();
    expect(document.body.querySelector('[data-invite-card="template"]')?.textContent).toContain("Supervisor");
    const confirmInvite = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent === t("channel.invite"))!;
    await act(async () => confirmInvite.click());
    expect(addSpy).toHaveBeenCalledWith(channel, expect.objectContaining({ agent: "claude", model: "opus", effort: "high", template: "tpl-1" }));

    // Switch to Global scope via Pills -> shows Alice's entry.
    const globalRadio = document.body.querySelector<HTMLButtonElement>(`button[role="radio"][aria-label="${t("invite.scopeAll")}"]`)!;
    await act(async () => globalRadio.click());
    await until(() => expect(document.body.textContent).toContain("Alice"));

    // Remove templated history entry deletes in a single click and passes template to deleteKindUse.
    const removeBtns = [...document.body.querySelectorAll<HTMLButtonElement>(`button[aria-label="${t("invite.removeHistory")}"]`)];
    await act(async () => removeBtns[1]!.click());
    expect(delSpy).toHaveBeenCalledWith(expect.objectContaining({ agent: "claude", model: "opus", template: "tpl-1" }));

    // Guest sees neither the Personal/All scope switch nor the delete button.
    queryClient.setQueryData(["me"], { id: "n1/g1", login: "g1", name: "Guest", admin: false, bash: false, guilds: [1] });
    await act(async () => root.render(<div />));
    await mountPanel(true);
    expect(document.body.querySelector(`button[role="radio"][aria-label="${t("invite.scopeAll")}"]`)).toBeNull();
    expect(document.body.querySelector(`button[aria-label="${t("invite.removeHistory")}"]`)).toBeNull();
    queryClient.setQueryData(["me"], { admin: true, bash: true, local: true });

    // Switching to a peer tab remembers it on reopen, and falls back to local when that peer is offline.
    await act(async () => document.body.querySelector<HTMLButtonElement>('[data-invite-tab="otae"]')!.click());
    await act(async () => root.render(<div />));
    await mountPanel(true);
    expect(document.body.querySelector<HTMLButtonElement>('[data-invite-tab="otae"]')?.getAttribute("aria-pressed")).toBe("true");

    await act(async () => root.render(<div />));
    await mountPanel(false);
    expect(document.body.querySelector<HTMLButtonElement>('[data-invite-tab="local"]')?.getAttribute("aria-pressed")).toBe("true");
  });

  test("modelRecentUse aggregates bare and templated launches and scopes bare hide to earlier uses", () => {
    const model = { value: "opus" };
    // Templated launch counts as the latest use and preserves effort.
    expect(
      modelRecentUse(
        [
          { agent: "claude", model: "opus", effort: "low", used: 1000 },
          { agent: "claude", model: "opus", effort: "max", template: "tpl-1", used: 2000 },
        ],
        model,
      ),
    ).toEqual({
      use: expect.objectContaining({ effort: "max", template: "tpl-1", used: 2000 }),
      hidden: false,
    });
    // Bare hide at t=3000 suppresses both earlier bare (1000) and templated (2000) launches.
    expect(
      modelRecentUse(
        [
          { agent: "claude", model: "opus", effort: "low", used: 1000 },
          { agent: "claude", model: "opus", effort: "max", template: "tpl-1", used: 2000 },
          { agent: "claude", model: "opus", hidden: true, used: 3000 },
        ],
        model,
      ),
    ).toEqual({ use: undefined, hidden: true });
    // A newer templated launch at t=4000 after the hide restores the model.
    expect(
      modelRecentUse(
        [
          { agent: "claude", model: "opus", hidden: true, used: 3000 },
          { agent: "claude", model: "opus", effort: "high", template: "tpl-2", used: 4000 },
        ],
        model,
      ),
    ).toEqual({
      use: expect.objectContaining({ effort: "high", template: "tpl-2", used: 4000 }),
      hidden: false,
    });
  });

  test("KindConfirm allows inviting directly from template and appearance subpages", async () => {
    const channel = "c-subpage-add";
    const choices: AgentChoices = {
      models: [{ value: "sonnet-5-6", name: "Sonnet 5.6", default: true, efforts: ["low", "medium", "high", "max"] }],
      efforts: ["low", "medium", "high", "max"],
    };
    queryClient.setQueryData(choicesQ("claude", { channel }).queryKey, choices);
    queryClient.setQueryData(["templates", 0, "", ""], [{ id: "tpl-1", name: "Supervisor", persona: "watch" }]);
    queryClient.setQueryData(["appearances", 0, "", ""], [{ id: "app-1", name: "Fable" }]);

    const add = vi.fn();
    function Harness() {
      const [subpage, setSubpage] = useState<InviteSubpage>("");
      return (
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Menu.Root open>
              <Menu.Portal>
                <Menu.Positioner>
                  <Menu.Popup>
                    <KindConfirm
                      subpage={subpage}
                      setSubpage={setSubpage}
                      k="claude"
                      at={{ channel }}
                      channel={channel}
                      asked={choices}
                      remember={false}
                      initialDraft={{ model: "sonnet-5-6", effort: "max" }}
                      initialCards={{ template: "tpl-1" }}
                      add={add}
                      off={false}
                      wake="self"
                      setWake={() => {}}
                    />
                  </Menu.Popup>
                </Menu.Positioner>
              </Menu.Portal>
            </Menu.Root>
          </Tooltip.Provider>
        </QueryClientProvider>
      );
    }

    await act(async () => root.render(<Harness />));
    for (const kind of ["appearance", "template"] as const) {
      await act(async () => document.body.querySelector<HTMLButtonElement>(`[data-invite-card="${kind}"]`)!.click());
      const inviteBtn = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent === t("channel.invite"))!;
      await act(async () => inviteBtn.click());
      await act(async () => document.body.querySelector<HTMLButtonElement>(`button[aria-label="${t("row.back")}"]`)!.click());
    }
    expect(add).toHaveBeenCalledTimes(2);
    expect(add).toHaveBeenNthCalledWith(1, { model: "sonnet-5-6", effort: "max" }, { template: "tpl-1" });
    expect(add).toHaveBeenNthCalledWith(2, { model: "sonnet-5-6", effort: "max" }, { template: "tpl-1" });
  });
});
