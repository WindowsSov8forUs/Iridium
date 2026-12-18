// Inviting an agent edits a draft until the user confirms it.
import { t } from "../src/i18n";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { AgentChoices, Role } from "../src/api/types.gen";
import { Dialog } from "@base-ui/react/dialog";
import { Menu } from "@base-ui/react/menu";
import { FileBrowserHandle } from "../src/filebrowser-trigger";
import type { BrowseAt } from "../src/places";
import { clearInviteDirs } from "../src/chat/channel/adding";
import { genericHeld } from "../src/chat/channel/generics";
import { AgentLocationRow, Kind, RoleConfirm, useAdd } from "../src/chat/channel/invite";
import { DraftModels } from "../src/chat/channel/pick";
import { choicesQ, notePickedModel, rememberedModel } from "../src/chat/choices";
import { setCarried } from "../src/store";
import type { Machine } from "../src/machines";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const box = {
  id: "m1",
  name: "box",
  online: true,
  agents: [{ agent: "claude", version: "2" }],
  home: "/home/box",
  sep: "/",
} as unknown as Machine;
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
  async function renderKind() {
    const choices = { ...models, models: [...models.models, { value: "sonnet", name: "Sonnet", efforts: ["low", "high"] }] };
    queryClient.setQueryData(choicesQ("claude", { channel: "c1" }).queryKey, choices);
    vi.spyOn(api, "agentChoices").mockResolvedValue(choices);
    vi.spyOn(api, "members").mockResolvedValue({ channel: "c1", members: [] } as never);
    const sent = vi.spyOn(api, "addMember").mockResolvedValue({ channel: "c1", members: [] } as never);
    function Row() {
      const { add } = useAdd("c1");
      return <Kind id="c1" k="claude" i={0} off={false} busy={false} add={add} wake="self" setWake={() => {}} />;
    }
    await act(async () => root.render(
      <QueryClientProvider client={queryClient}>
        <Menu.Root open>
          <Menu.Portal>
            <Menu.Positioner>
              <Menu.Popup><Row /></Menu.Popup>
            </Menu.Positioner>
          </Menu.Portal>
        </Menu.Root>
      </QueryClientProvider>,
    ));
    const row = document.body.querySelector<HTMLElement>('[role="menuitem"]')!;
    await act(async () => row.click());
    return { sent, row };
  }

  test("opening the harness by name never invites the default model, even on a second click", async () => {
    const { sent, row } = await renderKind();
    expect(row.textContent).toBe("Claude");
    await act(async () => row.click());
    expect(document.body.querySelector('[role="menuitemradio"][aria-checked="true"]')?.textContent).toContain("Opus");
    expect(sent).not.toHaveBeenCalled();
  });

  test("selecting a model and effort only submits the final draft on Invite", async () => {
    const { sent } = await renderKind();
    const item = [...document.body.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find((el) => el.textContent?.includes("Sonnet"))!;
    await act(async () => item.click());
    const slider = document.body.querySelector<HTMLElement>('input[type=range]')!;
    await act(async () => { slider.dispatchEvent(new KeyboardEvent("keydown", { key: "End", bubbles: true })); });
    expect(sent).not.toHaveBeenCalled();
    const invite = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent === t("channel.invite"))!;
    await act(async () => invite.click());
    expect(sent).toHaveBeenCalledTimes(1);
    expect(sent).toHaveBeenCalledWith("c1", expect.objectContaining({ agent: "claude", model: "sonnet", effort: "high" }));
  });
});

// A channel whose folder is at another computer (a group there): one added from the + panel runs
// at Iridium's own computer, its scratch folder, the server's default for it. The body says
// nothing of where: the old "machine": "host" went with 0.3 (drop-old), and the server refuses a
// body with a field it does not know, so every agent added there failed (kumo, 2026-12-09).
describe("adding one to a channel at another computer", () => {
  test("its body only what the server knows: no machine", async () => {
    vi.spyOn(api, "members").mockResolvedValue({ channel: "c1", members: [] } as never);
    const sent = vi.spyOn(api, "addMember").mockResolvedValue({ channel: "c1", members: [] } as never);
    let add!: ReturnType<typeof useAdd>["add"];
    function Probe() {
      add = useAdd("c1", "all").add;
      return null;
    }
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Probe />
        </QueryClientProvider>,
      ),
    );
    await act(async () => void (await add("claude", "default", "high", "", undefined, box)));
    expect(sent).toHaveBeenCalledTimes(1);
    const [ch, body] = sent.mock.calls[0]!;
    expect(ch).toBe("c1");
    expect(body).not.toHaveProperty("machine");
    expect(body).toMatchObject({ agent: "claude", model: "default", effort: "high", greet: true });
  });
});

// A generic role card put on a kind's row (Kind's GenericRow): sent as its role, with the kind,
// model and effort, as the empty channel's hand sends it; at another Iridium the same.
describe("a generic card put on a kind", () => {
  test("its body: agent, model, effort and role", async () => {
    vi.spyOn(api, "members").mockResolvedValue({ channel: "c1", members: [] } as never);
    const sent = vi.spyOn(api, "addMember").mockResolvedValue({ channel: "c1", members: [] } as never);
    let adds!: ReturnType<typeof useAdd>;
    function Probe() {
      adds = useAdd("c1", "all");
      return null;
    }
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Probe />
        </QueryClientProvider>,
      ),
    );
    await act(async () => void (await adds.add("claude", "default", "high", "", undefined, undefined, "", "Writer", undefined, "g1")));
    expect(sent.mock.calls[0]![1]).toMatchObject({ agent: "claude", model: "default", effort: "high", role: "g1" });
    expect(sent.mock.calls[0]![1]).not.toHaveProperty("nick");
    await act(async () => void (await adds.addFar("a1", "claude", "Writer", "default", "high", "", "", undefined, undefined, "g2")));
    expect(sent.mock.calls[1]![1]).toMatchObject({ node: "a1", agent: "claude", model: "default", effort: "high", role: "g2" });
  });
});

describe("AgentLocationRow and cwd override", () => {
  test("displays host:path, opens FileBrowser in pick mode, and forwards cwd on add", async () => {
    clearInviteDirs();
    queryClient.setQueryData(["me"], { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, admin: true, bash: true, usedToday: 0 });
    queryClient.setQueryData(["apps"], { ownName: "Kumo-2", apps: [{ id: "h1", name: "Kumo-2", host: true, online: true, usedToday: 0 }], logins: [], invites: [] });
    setCarried("list", [{ id: "c1", title: "", cwd: "/home/iridium/kumo/Iridium", updatedAt: 1, agent: "claude", status: "idle", hosted: false, live: false, channel: true } as never]);
    vi.spyOn(api, "place").mockImplementation(async (_c, path) => `host@Kumo-2:${path}`);
    vi.spyOn(api, "members").mockResolvedValue({ channel: "c1", members: [] } as never);
    const sent = vi.spyOn(api, "addMember").mockResolvedValue({ channel: "c1", members: [] } as never);

    const handle = Dialog.createHandle<BrowseAt>();
    const opened: BrowseAt[] = [];
    vi.spyOn(handle, "openWithPayload").mockImplementation((payload) => {
      opened.push(payload);
    });

    let add!: ReturnType<typeof useAdd>["add"];
    function Harness() {
      add = useAdd("c1", "all").add;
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

    await act(async () => void (await add("claude", "default", "high", "", undefined, undefined, "", undefined, "host@Kumo-2:/srv/work")));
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
                  <DraftModels agent="agy" at={{}} model="" preferred={preferred} effort="" attach="" set={(d) => d.model !== undefined && picked.push(d.model)} />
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

describe("RoleConfirm model, effort and in-box card picker (#157, #170)", () => {
  test("lets existing roles override model & effort and pick a decor card via Recommended + Refresh + Folders", async () => {
    const claudeChoices: AgentChoices = {
      models: [
        { value: "opus", name: "Opus 5.5", default: true, efforts: ["low", "medium", "high"] },
        { value: "sonnet", name: "Sonnet 5", efforts: ["low", "medium", "high"] },
      ],
      efforts: ["low", "medium", "high"],
    };
    queryClient.setQueryData(choicesQ("claude", { channel: "c1" }).queryKey, claudeChoices);
    const role: Role = { id: "r1", name: "Supervisor", agent: "claude", model: "opus", effort: "high", persona: "Review carefully." };
    const decors: Role[] = [
      { id: "d1", kind: "decor", name: "", agent: "" as Role["agent"], agentName: "Haruka", color: "#e22b30", folder: "765PRO" },
      { id: "d2", kind: "decor", name: "", agent: "" as Role["agent"], agentName: "Chihaya", color: "#2743d2", folder: "765PRO" },
      { id: "d3", kind: "decor", name: "", agent: "" as Role["agent"], agentName: "Miki", color: "#b4e04b" },
    ];
    const added: { as: unknown; who?: string }[] = [];

    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Menu.Root open>
            <Menu.Portal>
              <Menu.Positioner>
                <Menu.Popup>
                  <RoleConfirm
                    role={role}
                    at={{ channel: "c1" }}
                    decors={decors}
                    held={(r) => r.id === "d1"}
                    off={false}
                    busy={false}
                    wake="at"
                    setWake={() => {}}
                    add={(as, who) => added.push({ as, who })}
                  />
                </Menu.Popup>
              </Menu.Positioner>
            </Menu.Portal>
          </Menu.Root>
        </QueryClientProvider>,
      ),
    );

    // 1. Model list is present and switching model updates draft without prematurely adding.
    const modelItems = [...document.body.querySelectorAll<HTMLElement>('[role="menuitemradio"]')];
    expect(modelItems.map((el) => el.textContent)).toEqual(expect.arrayContaining([expect.stringContaining("Opus 5.5"), expect.stringContaining("Sonnet 5")]));
    const sonnetItem = modelItems.find((el) => el.textContent?.includes("Sonnet 5"))!;
    await act(async () => sonnetItem.click());
    expect(added).toHaveLength(0);

    // 2. Top picker button has hover styling and opens in-box Recommended + Refresh + Folders view.
    const trigger = document.body.querySelector<HTMLButtonElement>("[data-card-pick-trigger]")!;
    expect(trigger).not.toBeNull();
    expect(trigger.className).toContain("hover:g-picked-in");
    await act(async () => trigger.click());
    expect(document.body.querySelector("[data-card-pick-recommended]")).not.toBeNull();
    expect(document.body.querySelector("[data-card-pick-refresh]")).not.toBeNull();
    expect(document.body.querySelector("[data-card-pick-folders]")).not.toBeNull();
    // Refresh shuffles without crashing; held card d1 is disabled.
    await act(async () => document.body.querySelector<HTMLButtonElement>("[data-card-pick-refresh]")!.click());
    const d1Btn = document.body.querySelector<HTMLButtonElement>('[data-card-pick-item="d1"]');
    if (d1Btn) expect(d1Btn.disabled).toBe(true);

    // Drill into folder 765PRO and pick d2 (Chihaya) -> returns to confirm view with Chihaya applied.
    await act(async () => document.body.querySelector<HTMLButtonElement>('[data-card-pick-folder="765PRO"]')!.click());
    const d2Btn = document.body.querySelector<HTMLButtonElement>('[data-card-pick-item="d2"]')!;
    expect(d2Btn).not.toBeNull();
    await act(async () => d2Btn.click());
    expect(document.body.querySelector("[data-card-pick-view]")).toBeNull();
    expect(document.body.querySelector("[data-card-pick-trigger]")!.textContent).toContain("Chihaya");

    // 3. Click Add -> submits role r1 with overridden model sonnet and decor d2.
    const addBtn = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].at(-1)!;
    await act(async () => addBtn.click());
    expect(added).toHaveLength(1);
    expect(added[0]!.as).toMatchObject({ role: "r1", model: "sonnet", decor: "d2" });
    expect(added[0]!.who).toBe("Chihaya");
  });

  test("genericHeld never blocks cosmetic decor cards even when their name is active (#191, #197)", () => {
    const pool = { entries: [{ name: "Miki", builtin: false, active: true }], total: 1, active: 1, free: 0 };
    const decor: Role = { id: "d1", kind: "decor", name: "", agent: "" as Role["agent"], agentName: "Miki" };
    const generic: Role = { id: "g1", name: "Writer", agent: "" as Role["agent"], agentName: "Miki" };
    expect(genericHeld(decor, pool, new Set(["miki"]))).toBe(false);
    expect(genericHeld(generic, pool)).toBe(true);
  });
});
