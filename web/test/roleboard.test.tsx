// The settings board opens individual role templates and routes their edits to the owning node.
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, ApiError, queryClient } from "../src/api/client";
import type { AgentChoices, AgentInfo, Role } from "../src/api/types.gen";
import { keepQuery, setQueryShelf } from "../src/data";
import { setLang, t } from "../src/i18n";
import { SettingsWindow } from "../src/manage";
import { RoleBoard } from "../src/roleboard";
import { farKindsUsedQ, farRolesQ, picked } from "../src/roles";
import { openRoles, roleShown, showRole } from "../src/rolesopen";
import { go, openSettings, route } from "../src/route";
import { setCarried } from "../src/store";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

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

const roles: Role[] = [
  { id: "r1", name: "Tester", agent: "claude", persona: "# 测试员\n先跑一遍。" },
  { id: "r2", name: "Reviewer", agent: "claude" },
  { id: "r3", name: "Planner", agent: "codex" },
];
const agents = [
  { agent: "claude", name: "Claude" },
  { agent: "codex", name: "Codex" },
  { agent: "agy", name: "Antigravity", missing: true },
] as AgentInfo[];

beforeEach(() => {
  setLang("zh");
  queryClient.clear();
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["roles", 0], roles);
  queryClient.setQueryData(["agents"], agents);
  vi.spyOn(api, "agentChoices").mockResolvedValue({ models: [], efforts: [] });
  vi.spyOn(api, "personas").mockResolvedValue([]);
  queryClient.setQueryData(["secrets"], { secrets: [], uses: [] });
  vi.spyOn(api, "update").mockResolvedValue({ current: "dev", available: false, source: false, phase: "idle" });
  showRole("");
});
afterEach(() => {
  vi.restoreAllMocks();
  for (const r of roots.splice(0)) act(() => r.unmount());
  document.body.innerHTML = "";
  showRole("");
  go({ name: "home" }, true);
});

test("a start as a role: its own effort, unless another is picked or another model", () => {
  const r: Role = { id: "r", name: "Q", agent: "claude", model: "haiku", effort: "low" };
  expect(picked(r).effort).toBe("low");
  expect(picked(r, { effort: "high" }).effort).toBe("high");
  expect(picked(r, { model: "opus" }).effort).toBeUndefined();
});

// The start picker's parts (chat/channel/pick.tsx useDraft), each on the role's page: the model
// menu, the effort slider with the key it starts with at its right (UltraCode), dsh's modes; each
// only where the agent or its model has it.
const claudeChoices: AgentChoices = {
  models: [
    { value: "opus", name: "Opus", default: true, efforts: ["low", "medium", "high"] },
    { value: "haiku", name: "Haiku", noEffort: true },
  ],
  efforts: ["low", "medium", "high"],
  attached: [{ place: "effort", from: "ir", content: { "": '<button id="claude.ultracode" type="action">UltraCode</button>' } }],
};
const dshChoices: AgentChoices = {
  models: [{ value: "flash", name: "Flash", default: true }],
  efforts: [],
  presets: { presets: [{ id: "standard" }, { id: "ptc" }], default: "standard" },
};
function choices() {
  queryClient.setQueryData(["agent-choices", "claude", ""], claudeChoices);
  queryClient.setQueryData(["agent-choices", "dsh", ""], dshChoices);
  vi.spyOn(api, "agentChoices").mockImplementation(async (a) => (a === "dsh" ? dshChoices : claudeChoices) as never);
}
const press = (el: Element) => act(() => el.dispatchEvent(new MouseEvent("click", { bubbles: true })));
const shown = (el: Element | null) => !!el && !el.closest("[inert]");

test("a role's page: the start picker's parts, its key pressed saved as the role's", async () => {
  choices();
  const patched = vi.spyOn(api, "patchRole").mockImplementation(async (id, p) => ({ ...roles[0]!, ...p, id }) as Role);
  const host = draw(<RoleBoard />);
  act(() => showRole("r1"));
  expect(host.querySelector(`button[aria-label="${t("composer.model")}"]`)!.textContent).toContain("Opus");
  expect(shown(host.querySelector(`[aria-label="${t("composer.effort")}"]`))).toBe(true);
  const key = host.querySelector<HTMLButtonElement>('button[aria-label="UltraCode"]')!;
  expect(key.getAttribute("aria-pressed")).toBe("false");
  // No modes: not dsh.
  expect(host.textContent).not.toContain(t("composer.preset"));
  await act(async () => key.click());
  expect(patched).toHaveBeenCalledWith("r1", { attach: "claude.ultracode" });
});

test("editing a local avatar leaves recent launches and a linked node's role intact", async () => {
  choices();
  const used = farKindsUsedQ(0).queryKey;
  const linked = farRolesQ("other").queryKey;
  queryClient.setQueryData(used, { "other/claude": 123 });
  queryClient.setQueryData(linked, roles);
  queryClient.setQueryData(["roles", 0], [{ ...roles[0]!, avatar: "/old-face" }]);
  const saved = roles[0]!;
  vi.spyOn(api, "patchRole").mockResolvedValue(saved);
  const host = draw(<RoleBoard />);
  act(() => showRole("r1"));
  await act(async () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("profile.remove")}"]`)!.click());
  expect(queryClient.getQueryData<Role[]>(["roles", 0])?.[0]).toEqual(saved);
  expect(queryClient.getQueryData(linked)).toEqual(roles);
  expect(queryClient.getQueryData(used)).toEqual({ "other/claude": 123 });
});

test("a dsh role: its modes, the default saved as none; no slider, no key", async () => {
  choices();
  queryClient.setQueryData(["roles", 0], [{ id: "d1", name: "Fish", agent: "dsh", preset: "ptc" }]);
  queryClient.setQueryData(["agents"], [{ agent: "dsh", name: "DeepSeek" }]);
  const patched = vi.spyOn(api, "patchRole").mockImplementation(async (id, p) => ({ id, name: "Fish", agent: "dsh", ...p }) as Role);
  const host = draw(<RoleBoard />);
  act(() => showRole("d1"));
  expect(host.querySelector(`[aria-label="${t("composer.effort")}"]`)).toBeNull();
  expect(host.querySelector('button[aria-label="UltraCode"]')).toBeNull();
  const modes = [...host.querySelectorAll<HTMLButtonElement>("button[aria-pressed]")].filter((b) => /标准|PTC|standard|ptc/i.test(b.textContent ?? ""));
  expect(modes).toHaveLength(2);
  expect(modes[1]!.getAttribute("aria-pressed")).toBe("true");
  await act(async () => modes[0]!.click());
  expect(patched).toHaveBeenCalledWith("d1", { preset: "" });
});

test("a new role: what its parts pick is what it is made with", async () => {
  choices();
  const made = vi.spyOn(api, "newRole").mockImplementation(async (r) => ({ ...r, id: "n1" }) as Role);
  const host = draw(<RoleBoard />);
  act(() => showRole("new:claude"));
  press(host.querySelector('button[aria-label="UltraCode"]')!);
  const create = [...host.querySelectorAll("button")].find((b) => b.textContent === t("role.create"))!;
  await act(async () => create.click());
  expect(made).toHaveBeenCalledWith(expect.objectContaining({ agent: "claude", attach: "claude.ultracode" }));
});

test("a new OpenCode role saves the selected provider/model without an effort", async () => {
  const catalog: AgentChoices = {
    models: [
      { value: "opencode/big-pickle", name: "Big Pickle", default: true, noEffort: true },
      { value: "local/family/provider:high", name: "DeepSeek Flash", noEffort: true },
    ],
    efforts: [],
  };
  queryClient.setQueryData(["agents"], [...agents, { agent: "opencode", name: "OpenCode" }]);
  queryClient.setQueryData(["agent-choices", "opencode", ""], catalog);
  vi.mocked(api.agentChoices).mockResolvedValue(catalog);
  const made = vi.spyOn(api, "newRole").mockImplementation(async (r) => ({ ...r, id: "n1" }) as Role);
  const host = draw(<RoleBoard />);
  act(() => showRole("new:opencode"));
  await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="' + t("composer.model") + '"]')!.click());
  const item = [...document.body.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find((el) => el.textContent?.includes("DeepSeek Flash"))!;
  await act(async () => item.click());
  const create = [...host.querySelectorAll("button")].find((b) => b.textContent === t("role.create"))!;
  await act(async () => create.click());
  expect(made).toHaveBeenCalledWith(expect.objectContaining({ agent: "opencode", model: "local/family/provider:high" }));
  expect(made.mock.calls[0]?.[0]).not.toHaveProperty("effort");
});

test("all role jumps route to the unified Settings roles tab", () => {
  go({ name: "home" }, true);
  openSettings("roles");
  expect(route()).toEqual({ name: "settings", tab: "roles" });
  expect(roleShown()).toBe("");

  go({ name: "home" }, true);
  openRoles("r1");
  expect(route()).toEqual({ name: "settings", tab: "roles" });
  expect(roleShown()).toBe("r1");

  openRoles("new:claude");
  expect(route()).toEqual({ name: "settings", tab: "roles" });
  expect(roleShown()).toBe("new:claude");

  openRoles();
  expect(route()).toEqual({ name: "settings", tab: "roles" });
  expect(roleShown()).toBe("");
});

test("SettingsWindow opens Roles node overview in the roles tab, drills into RoleBoard, and responds to openRoles", () => {
  choices();
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [], links: [], computers: [] } as never);
  vi.spyOn(api, "settings").mockResolvedValue({} as never);
  vi.spyOn(api, "roles").mockResolvedValue(roles);
  vi.spyOn(api, "agents").mockResolvedValue(agents);
  const host = draw(
    <Dialog.Root open>
      <SettingsWindow fullPage tab="roles" theme="auto" setTheme={() => {}} onClose={() => {}} />
    </Dialog.Root>,
  );
  // Roles sidebar item shows default-collapsed node cards; clicking Local expands the full RoleBoard inline.
  press(host.querySelector('[data-flip="item:r:local"] > [role="button"]')!);
  expect(host.querySelector('button[aria-label="Claude · Tester"]')).not.toBeNull();
  expect(host.textContent).toContain(t("role.new"));

  // Clicking a card opens its editor in place.
  press(host.querySelector('button[aria-label="Claude · Tester"]')!);
  expect(roleShown()).toBe("r1");
  expect(host.querySelector(`button[aria-label="${t("composer.model")}"]`)).not.toBeNull();

  // Clicking the single-line Roles row in the Settings sidebar collapses cards and resets roleShown.
  press(host.querySelector('[data-flip="settings:roles"]')!);
  expect(roleShown()).toBe("");
  expect(host.querySelector('[data-flip="item:r:local"] > [role="button"]')?.getAttribute("aria-expanded")).toBe("false");

  // Switching away to Looks and calling openRoles(id) jumps straight back to Local RoleBoard at that role.
  press(host.querySelector('[data-flip="settings:looks"]')!);
  expect(host.textContent).toContain(t("settings.theme"));
  act(() => openRoles("r2"));
  expect(roleShown()).toBe("r2");
  expect(host.querySelector<HTMLInputElement>(`input[aria-label="${t("role.name")}"]`)?.value).toBe("Reviewer");

  // Leaving the Roles tab resets the selected role sub-view.
  press(host.querySelector('[data-flip="settings:looks"]')!);
  expect(roleShown()).toBe("");
});

test("generic cards: under 通用 alone, said 通用, made with no agent", async () => {
  choices();
  queryClient.setQueryData(["roles", 0], [...roles, { id: "g1", name: "Writer", agent: "" }]);
  const made = vi.spyOn(api, "newRole").mockImplementation(async (r) => ({ ...r, id: "g2" }) as Role);
  const host = draw(<RoleBoard />);
  const cards = () => [...host.querySelectorAll(".role-card > button")].map((b) => b.getAttribute("aria-label"));
  expect(cards()).toEqual(["Claude · Tester", "Claude · Reviewer", "Codex · Planner", `${t("role.generic")} · Writer`]);
  press([...host.querySelectorAll("button[aria-pressed]")].find((b) => b.textContent === t("role.generic"))!);
  expect(cards()).toEqual([`${t("role.generic")} · Writer`]);
  expect(host.querySelector(`button[aria-label="${t("role.generic")} · Writer"]`)!.parentElement!.textContent).toContain(t("role.generic"));
  // The + under 通用: a generic card, no model nor effort.
  press([...host.querySelectorAll("button")].find((b) => b.textContent === t("role.new"))!);
  expect(roleShown()).toBe("new:");
  expect(host.querySelector(`button[aria-label="${t("role.agent")}"]`)!.textContent).toContain(t("role.unbound"));
  expect(host.querySelector(`button[aria-label="${t("composer.model")}"]`)).toBeNull();
  // 职位 only once a persona is written: the two are the agent's <role>.
  const behaviour = host.querySelector("[data-role-behaviour]")!;
  const nameIn = () => host.querySelector<HTMLInputElement>(`input[aria-label="${t("role.name")}"]`);
  expect(nameIn()).toBeNull();
  const persona = behaviour.querySelector<HTMLTextAreaElement>(`textarea[aria-label="${t("profile.persona")}"]`)!;
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(persona, "Writes the drafts.");
    persona.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const name = nameIn()!;
  expect(behaviour.contains(name)).toBe(true);
  expect(name.value).toBe("");
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(name, "Poppin'Party");
    name.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(name.getAttribute("aria-invalid")).toBe("false");
  await act(async () => [...host.querySelectorAll("button")].find((b) => b.textContent === t("role.create"))!.click());
  expect(made).toHaveBeenCalledWith({ name: "Poppin'Party", agent: "", persona: "Writes the drafts." });
});

test("a reserved name another card has: said under its field, not a toast", async () => {
  choices();
  vi.spyOn(api, "newRole").mockRejectedValue(new ApiError(409, "agent name taken", { code: "agent_name_taken" }));
  const host = draw(<RoleBoard />);
  act(() => showRole("new:claude"));
  // Empty: a name drawn at each start.
  const hint = () => [...host.querySelectorAll("p")].find((p) => p.textContent === t("role.agentNameEmpty")) ?? null;
  expect(shown(hint())).toBe(true);
  const reserved = host.querySelector<HTMLInputElement>(`input[aria-label="${t("role.agentName")}"]`)!;
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(reserved, "Aki");
    reserved.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(shown(hint())).toBe(false);
  await act(async () => [...host.querySelectorAll("button")].find((b) => b.textContent === t("role.create"))!.click());
  expect(host.querySelector('[role="alert"]')?.textContent).toBe(t("role.agentNameTaken"));
});

test("a role card's effort: its own, not the level last picked for its model", () => {
  choices();
  localStorage.setItem("ir:effort:opus", "high");
  queryClient.setQueryData(["roles", 0], [{ id: "q", name: "Quick", agent: "claude", model: "opus", effort: "low" }]);
  try {
    const host = draw(<RoleBoard />);
    const card = host.querySelector('button[aria-label="Claude · Quick"]')!.parentElement!;
    expect(card.textContent).toContain(t("effort.low"));
    expect(card.textContent).not.toContain(t("effort.high"));
  } finally {
    localStorage.removeItem("ir:effort:opus");
  }
});

test("back from a card: the settings' page as it was scrolled", () => {
  choices();
  const apps = {
    apps: [{ id: "peer", name: "Peer", type: "iridium", online: true, far: true, shares: ["claude"], linkGrant: { admin: true }, usedToday: 0 }],
    logins: [],
    invites: [],
    links: [{ id: "lk1", name: "Peer", app: "peer", url: "https://peer.example", all: true }],
    computers: [],
  };
  queryClient.setQueryData(["apps"], apps);
  vi.spyOn(api, "apps").mockResolvedValue(apps as never);
  vi.spyOn(api, "settings").mockResolvedValue({} as never);
  const host = draw(
    <Dialog.Root open>
      <SettingsWindow fullPage tab="roles" theme="auto" setTheme={() => {}} onClose={() => {}} />
    </Dialog.Root>,
  );
  press(host.querySelector('[data-flip="item:r:local"] > [role="button"]')!);
  const page = host.querySelector(".role-grid")!.closest<HTMLElement>(".overflow-y-auto")!;
  page.scrollTop = 120;
  press(host.querySelector('button[aria-label="Claude · Tester"]')!);
  // A card's page, shorter than the cards: a browser brings it back to its top.
  page.scrollTop = 0;
  act(() => showRole(""));
  expect(page.scrollTop).toBe(120);
  // Opening another machine from a card's page must not restore the first machine's scroll.
  press(host.querySelector('button[aria-label="Claude · Tester"]')!);
  page.scrollTop = 40;
  press(host.querySelector('[data-flip="item:r:peer"] > [role="button"]')!);
  expect(page.scrollTop).toBe(40);
});

test("a card's face: its reserved name the title, its label under it; none reserved, its kind's name", () => {
  queryClient.setQueryData(["roles", 0], [
    { id: "b1", name: "Poppin'Party", agent: "", agentName: "Kasumi", persona: "Guitar, vocals." },
    { id: "b2", name: "Poppin'Party", agent: "", agentName: "Tae", persona: "Lead guitar." },
    { id: "c1", name: "Tester", agent: "claude", persona: "Runs it first." },
    { id: "c2", name: "", agent: "codex", agentName: "Ran" },
  ] as Role[]);
  const host = draw(<RoleBoard />);
  const face = (id: string) => {
    const card = host.querySelector(`[data-flip="${id}"]`)!;
    return {
      title: card.querySelector("[data-card-title]")!.textContent,
      label: card.querySelector("[data-card-label]")?.textContent ?? "",
      line: card.querySelector("[data-card-kind]")!.textContent,
      key: card.querySelector(".role-card > button")!.getAttribute("aria-label"),
    };
  };
  expect(face("b1")).toEqual({ title: "Kasumi", label: "Poppin'Party", line: `Poppin'Party${t("role.generic")}`, key: "Kasumi · Poppin'Party" });
  expect(face("b2")).toEqual({ title: "Tae", label: "Poppin'Party", line: `Poppin'Party${t("role.generic")}`, key: "Tae · Poppin'Party" });
  // None reserved: its kind's name the title, the label alone under it.
  expect(face("c1")).toEqual({ title: "Claude", label: "Tester", line: "Tester", key: "Claude · Tester" });
  // No label: its kind under the title.
  expect(face("c2")).toEqual({ title: "Ran", label: "", line: "Codex", key: "Ran" });
});

test("a card's 职位: free text, saved; shown with its persona, in the part of it", async () => {
  queryClient.setQueryData(["roles", 0], [{ id: "b1", name: "Afterglow", agent: "" as Role["agent"], agentName: "Ran", persona: "Vocals." }]);
  const patched = vi.spyOn(api, "patchRole").mockImplementation(async (id, p) => ({ id, name: "Afterglow", agent: "", agentName: "Ran", persona: "Vocals.", ...p }) as Role);
  const host = draw(<RoleBoard />);
  act(() => showRole("b1"));
  const name = host.querySelector<HTMLInputElement>(`input[aria-label="${t("role.name")}"]`)!;
  expect(host.querySelector("[data-role-behaviour]")!.contains(name)).toBe(true);
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(name, "Hello, Happy World!");
    name.dispatchEvent(new Event("input", { bubbles: true }));
  });
  expect(name.getAttribute("aria-invalid")).toBe("false");
  name.focus();
  await act(async () => name.blur());
  expect(patched).toHaveBeenCalledWith("b1", { name: "Hello, Happy World!" });
  // Emptied: saved so.
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(name, "");
    name.dispatchEvent(new Event("input", { bubbles: true }));
  });
  name.focus();
  await act(async () => name.blur());
  expect(patched).toHaveBeenLastCalledWith("b1", { name: "" });
});

test("folders: at the root the folders first, then the cards in none; a folder its subfolders then its cards; the path back; filters inside; a card made inside is in it", async () => {
  queryClient.setQueryData(["roles", 0], [
    { id: "r1", name: "Tester", agent: "claude" },
    { id: "b1", name: "Lead", agent: "claude", agentName: "Kasumi", folder: "BanG Dream/Poppin'Party" },
    { id: "b2", name: "Keys", agent: "codex", agentName: "Yukina", folder: "BanG Dream" },
    { id: "b3", name: "Guitar", agent: "claude", agentName: "Tae", folder: "BanG Dream/Poppin'Party" },
    { id: "o1", name: "Other", agent: "codex", folder: "Misc" },
  ] as Role[]);
  const host = draw(<RoleBoard />);
  const cells = () => [...host.querySelector<HTMLElement>(".role-grid")!.children].map((c) => (c as HTMLElement).dataset.flip);
  expect(cells()).toEqual(["f:BanG Dream", "f:Misc", "r1", "+"]);
  expect(host.querySelector('[data-folder-tile="BanG Dream"]')!.textContent).toContain("3");
  press(host.querySelector('[data-folder-tile="BanG Dream"]')!);
  expect(cells()).toEqual(["f:BanG Dream/Poppin'Party", "b2", "+"]);
  expect(host.querySelector("[data-folder-path]")!.textContent).toContain("BanG Dream");
  press(host.querySelector(`[data-folder-tile="BanG Dream/Poppin'Party"]`)!);
  expect(cells()).toEqual(["b1", "b3", "+"]);
  // A filter applies inside.
  press([...host.querySelectorAll("button")].find((b) => b.textContent === "Codex")!);
  expect(cells()).toEqual(["+"]);
  press([...host.querySelectorAll("button")].find((b) => b.textContent === t("role.filterAll"))!);
  // Up one, then to the root by the path.
  press(host.querySelector("[data-folder-up]")!);
  expect(cells()).toEqual(["f:BanG Dream/Poppin'Party", "b2", "+"]);
  press(host.querySelector(`[data-folder-tile="BanG Dream/Poppin'Party"]`)!);
  // A card made in here: in this folder.
  choices();
  const made = vi.spyOn(api, "newRole").mockImplementation(async (r) => ({ ...r, id: "n1" }) as Role);
  act(() => showRole("new:claude"));
  expect(host.querySelector<HTMLInputElement>("[data-role-folder]")!.value).toBe("BanG Dream/Poppin'Party");
  const create = [...host.querySelectorAll("button")].find((b) => b.textContent === t("role.create"))!;
  await act(async () => create.click());
  expect(made).toHaveBeenCalledWith(expect.objectContaining({ folder: "BanG Dream/Poppin'Party" }));
});

test("a folder's tile: its faces in one row, three at most and +N; of subfolders each one's first; its counts", async () => {
  const card = (id: string, folder: string): Role => ({ id, name: id, agent: "claude", folder }) as Role;
  queryClient.setQueryData(["roles", 0], [
    ...["a1", "a2", "a3", "a4", "a5"].map((id) => card(id, "Band")),
    card("s1", "Bang/One"),
    card("s1b", "Bang/One"),
    card("s2", "Bang/Two"),
    card("s3", "Bang/Three"),
    card("s4", "Bang/Four"),
    card("s5", "Bang/Five"),
    card("t1", "Two"),
    card("t2", "Two"),
  ]);
  const host = draw(<RoleBoard />);
  const faces = (path: string) => {
    const row = host.querySelector(`[data-folder-tile="${path}"] [data-folder-faces]`)!;
    return { faces: row.querySelectorAll(":scope > :not([data-folder-more])").length, more: row.querySelector("[data-folder-more]")?.textContent ?? "" };
  };
  const count = (path: string) => host.querySelector(`[data-folder-tile="${path}"] [data-folder-count]`)!.textContent;
  expect(faces("Band")).toEqual({ faces: 3, more: "+2" });
  expect(count("Band")).toBe(t("role.nCards", { n: 5 }));
  expect(faces("Two")).toEqual({ faces: 2, more: "" });
  // Subfolders: the first card of each, in the same row: three and +2 (five subfolders).
  expect(faces("Bang")).toEqual({ faces: 3, more: "+2" });
  expect(count("Bang")).toBe(`${t("role.nFolders", { n: 5 })} · ${t("role.nCards", { n: 6 })}`);
});

test("a card's folder: typed (two levels at most) or chosen, saved", async () => {
  queryClient.setQueryData(["roles", 0], [
    { id: "r1", name: "Tester", agent: "claude", persona: "Tests." },
    { id: "b1", name: "Lead", agent: "claude", folder: "BanG Dream/Poppin'Party" },
  ] as Role[]);
  choices();
  const patched = vi.spyOn(api, "patchRole").mockImplementation(async (id, p) => ({ id, name: "Tester", agent: "claude", ...p }) as Role);
  const host = draw(<RoleBoard />);
  act(() => showRole("r1"));
  const input = host.querySelector<HTMLInputElement>("[data-role-folder]")!;
  const type = (v: string) =>
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, v);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
  type("a/b/c");
  expect(input.getAttribute("aria-invalid")).toBe("true");
  await act(async () => input.blur());
  expect(patched).not.toHaveBeenCalled();
  input.focus();
  type(" Afterglow / Ran ");
  expect(input.getAttribute("aria-invalid")).toBe("false");
  await act(async () => input.blur());
  expect(patched).toHaveBeenCalledWith("r1", { folder: "Afterglow/Ran" });
});

test("decor cards stack directly below role cards on the same page (no tab toggle) and omit agent/model/behaviour", async () => {
  choices();
  queryClient.setQueryData(["roles", 0], [
    ...roles,
    { id: "d1", kind: "decor", name: "", agent: "", agentName: "Haruka", color: "#e22b30", folder: "765PRO" },
  ] as Role[]);
  const made = vi.spyOn(api, "newRole").mockImplementation(async (r) => ({ ...r, id: "d2" }) as Role);
  const host = draw(<RoleBoard />);
  const roleCards = () => [...host.querySelectorAll(".role-grid:not([data-decor-grid]) .role-card > button")].map((b) => b.getAttribute("aria-label"));
  const decorCards = () => [...host.querySelectorAll("[data-decor-grid] .role-card > button")].map((b) => b.getAttribute("aria-label"));
  // Top role section shows role cards only; bottom decor section shows decor folder simultaneously (no tab switching).
  expect(roleCards()).toEqual(["Claude · Tester", "Claude · Reviewer", "Codex · Planner"]);
  expect(host.querySelector('[data-decor-section] [data-folder-tile="765PRO"]')).not.toBeNull();
  // Enter decor folder directly on the same page without affecting role cards above.
  press(host.querySelector('[data-decor-section] [data-folder-tile="765PRO"]')!);
  expect(decorCards()).toEqual(["Haruka"]);
  expect(roleCards()).toEqual(["Claude · Tester", "Claude · Reviewer", "Codex · Planner"]);
  // Open editor for decor card: no agent picker, no behaviour section.
  press(host.querySelector('[data-decor-grid] .role-card > button[aria-label="Haruka"]')!);
  expect(host.querySelector(`button[aria-label="${t("role.agent")}"]`)).toBeNull();
  expect(host.querySelector("[data-role-behaviour]")).toBeNull();
  // Create a new decor card from the + button in the decor section.
  act(() => showRole(""));
  press([...host.querySelectorAll("[data-decor-section] button")].find((b) => b.textContent === t("role.decorNew"))!);
  expect(roleShown()).toBe("new:decor");
  expect(host.querySelector(`button[aria-label="${t("role.agent")}"]`)).toBeNull();
  expect(host.querySelector("[data-role-behaviour]")).toBeNull();
  const reserved = host.querySelector<HTMLInputElement>(`input[aria-label="${t("role.agentName")}"]`)!;
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(reserved, "Chihaya");
    reserved.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => [...host.querySelectorAll("button")].find((b) => b.textContent === t("role.create"))!.click());
  expect(made).toHaveBeenCalledWith(expect.objectContaining({ kind: "decor", agentName: "Chihaya", agent: "", name: "" }));
});

test("deleting a role never resurrects the stale persisted snapshot when the carried roles count advances", async () => {
  const emptyShelf = () => ({ all: async () => [], put: async () => {} });
  setQueryShelf(emptyShelf());
  try {
    keepQuery("roles", roles);
    setCarried("roles", 0);
    let resolveRefetch!: (v: Role[]) => void;
    vi.spyOn(api, "roles").mockImplementation(() => new Promise<Role[]>((r) => (resolveRefetch = r)));
    vi.spyOn(api, "deleteRole").mockResolvedValue({ ok: true });
    const host = draw(<RoleBoard />);
    const roleCards = () => [...host.querySelectorAll(".role-grid:not([data-decor-grid]) .role-card > button")].map((b) => b.getAttribute("aria-label"));
    expect(roleCards()).toEqual(["Claude · Tester", "Claude · Reviewer", "Codex · Planner"]);

    // Open Tester in the editor and confirm delete (two clicks).
    press(host.querySelector('.role-card > button[aria-label="Claude · Tester"]')!);
    const delBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === t("role.delete"))!;
    press(delBtn);
    await act(async () => delBtn.click());
    expect(roleShown()).toBe("");
    expect(roleCards()).toEqual(["Claude · Reviewer", "Codex · Planner"]);

    // Server broadcasts roles: 1 while GET /v1/internal/roles is still pending.
    // The deleted role must NOT flash back from the stale persisted snapshot.
    act(() => setCarried("roles", 1));
    expect(roleCards()).toEqual(["Claude · Reviewer", "Codex · Planner"]);

    await act(async () => resolveRefetch(roles.slice(1)));
    expect(roleCards()).toEqual(["Claude · Reviewer", "Codex · Planner"]);
  } finally {
    setCarried("roles", 0);
    setQueryShelf(emptyShelf());
  }
});

test("farRolesQ prefers the latest in-memory list over a stale persisted snapshot on version advance or reset", () => {
  const emptyShelf = () => ({ all: async () => [], put: async () => {} });
  setQueryShelf(emptyShelf());
  try {
    const stale = [
      { id: "r1", name: "Old", agent: "claude" },
      { id: "r2", name: "Keep", agent: "codex" },
    ] as Role[];
    keepQuery("roles:at:peer", stale);
    queryClient.setQueryData(["roles", 10, "at", "peer"], stale.slice(1));
    // Version advances 10 -> 11: keeps [r2] instead of reverting to [r1, r2].
    expect(farRolesQ("peer", undefined, 11).initialData()).toEqual(stale.slice(1));
    // Server restarts and version resets 10 -> 1: still prefers the newer in-memory entry.
    expect(farRolesQ("peer", undefined, 1).initialData()).toEqual(stale.slice(1));
  } finally {
    setQueryShelf(emptyShelf());
  }
});
