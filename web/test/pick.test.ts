// The invite menu's models at once (kumo, 2026-11-15): what was asked last kept in this browser,
// answered with before the server is; a fresh answer kept over it.
import { afterEach, describe, expect, test, vi } from "vitest";
import { api, ApiError, queryClient } from "../src/api/client";
import { QueryClient } from "@tanstack/react-query";
import type { AgentChoices } from "../src/api/types.gen";
import { bareModel, draftEffort, draftName, notePicked, notePickedModel, pickedEffort, rememberedModel } from "../src/chat/choices";
import { choicesQ, defaultFirst, draftDefault } from "../src/chat/channel/pick";

afterEach(() => (localStorage.clear(), vi.restoreAllMocks()));

describe("an agent kind's choices", () => {
  test("none kept: nothing at first; asked, kept for the next time", async () => {
    const q = choicesQ("claude", { channel: "c1" });
    expect(q.initialData()).toBeUndefined();
    const got = { models: [{ value: "haiku", name: "Haiku" }], efforts: ["low"] };
    vi.spyOn(api, "agentChoices").mockResolvedValue(got as never);
    expect(await q.queryFn({ client: queryClient })).toEqual(got);
    expect(choicesQ("claude", { channel: "c1" }).initialData()).toEqual(got);
    // Any channel here is the same: one catalogue.
    expect(choicesQ("claude", { channel: "c2" }).initialData()).toEqual(got);
    // Another place, another kind: their own.
    expect(choicesQ("claude", { channel: "n1/c2" }).initialData()).toBeUndefined();
    expect(choicesQ("pi", { channel: "c1" }).initialData()).toBeUndefined();
  });
  test("another Iridium's: asked of it by node, as the login it shares, kept apart", async () => {
    const got = { models: [{ value: "flash", name: "Flash" }], efforts: [] };
    const asked = vi.spyOn(api, "agentChoices").mockResolvedValue(got as never);
    const q = choicesQ("claude", { node: "ir1", login: "claude" });
    await q.queryFn({ client: queryClient });
    expect(asked).toHaveBeenCalledWith("claude", { channel: undefined, node: "ir1" }, false);
    expect(choicesQ("claude", {}).initialData()).toBeUndefined();
    expect(choicesQ("codex", { node: "ir1", login: "claude" }).initialData()).toEqual(got);
  });
  test("the places asked of latest are kept, those long ago let go (kumo, 2026-12-18: they had filled the browser's store)", async () => {
    const got = { models: [{ value: "haiku", name: "Haiku" }], efforts: [] };
    vi.spyOn(api, "agentChoices").mockResolvedValue(got as never);
    const ask = (at: string) => choicesQ("claude", { channel: `${at}/c` }).queryFn({ client: queryClient });
    const kept = (at: string) => choicesQ("claude", { channel: `${at}/c` }).initialData() !== undefined;
    await ask("often");
    // Many more than are kept, one of them asked again all along.
    for (let i = 0; i < 60; i++) await ask(`n${i}`).then(() => ask("often"));
    expect([kept("n0"), kept("n59"), kept("often")]).toEqual([false, true, true]);
    expect(localStorage.length).toBeLessThan(60);
  });
});

describe("a new agent's model", () => {
  const models = [
    { value: "a/x", name: "X", group: "A" },
    { value: "b/y", name: "Y", group: "B" },
    { value: "b/z", name: "Z", group: "B", default: true },
  ];
  test("the agent's own default: sent as shown; first in the menu, its group with it", () => {
    const d = draftDefault({ models, efforts: [] });
    expect([d.def?.name, d.send]).toEqual(["Z", "b/z"]);
    expect(defaultFirst(models, d.def).map((m) => m.value)).toEqual(["b/z", "b/y", "a/x"]);
  });
  test("no default named: the model its kind last ran, sent by its value; none known: nothing", () => {
    const plain = models.map(({ default: _, ...m }) => m);
    const d = draftDefault({ models: plain, efforts: [], ran: "b/y" });
    expect([d.def?.name, d.send]).toEqual(["Y", "b/y"]);
    expect(draftDefault({ models: plain, efforts: [] })).toEqual({ def: undefined, send: "" });
    expect(draftDefault(undefined)).toEqual({ def: undefined, send: "" });
    expect(defaultFirst(plain, undefined)).toBe(plain);
    // The kind's row: its name and that model; not known, the name alone.
    expect(draftName("pi", { models: plain, efforts: [], ran: "b/y" })).toBe("pi · Y");
    expect(draftName("pi", undefined)).toBe("pi");
  });
  test("a deliberately picked model overrides catalog default and stays scoped per agent/node", () => {
    const agy = {
      models: [
        { value: "gemini-4-neon", name: "Gemini 4 Neon" },
        { value: "gemini-4-hydrogen", name: "Gemini 4 Hydrogen", default: true },
      ],
      efforts: ["low", "medium", "high"],
    };
    expect(draftName("agy", agy)).toBe("Antigravity · Gemini 4 Hydrogen");
    notePickedModel("agy", {}, "gemini-4-neon", agy);
    expect(rememberedModel("agy")).toBe("gemini-4-neon");
    expect(draftDefault(agy, rememberedModel("agy"))).toEqual({ def: agy.models[0], send: "gemini-4-neon" });
    expect(draftName("agy", agy)).toBe("Antigravity · Gemini 4 Neon");
    // Remote node pick is kept apart from local.
    expect(rememberedModel("agy", { node: "ir1", login: "agy" })).toBe("");
    // Removed model falls back cleanly to catalog default.
    const trimmed = { models: [agy.models[1]!], efforts: ["low", "medium", "high"] };
    expect(draftName("agy", trimmed)).toBe("Antigravity · Gemini 4 Hydrogen");
    // Picking default again switches remembered choice back.
    notePickedModel("agy", {}, "gemini-4-hydrogen", agy);
    expect(draftName("agy", agy)).toBe("Antigravity · Gemini 4 Hydrogen");
  });
});

describe("remembered starting effort", () => {
  const asked = {
    models: [
      { value: "opus", name: "Opus", resolved: "claude-opus-5-5", default: true, efforts: ["low", "medium", "high", "xhigh", "max"] },
      { value: "sonnet", name: "Sonnet", efforts: ["low", "medium", "high", "max"] },
      { value: "haiku", name: "Haiku", noEffort: true },
    ],
    efforts: ["low", "medium", "high"],
  };
  test("each model its own: one picked for Fable leaves Opus's", () => {
    const fable = { ...asked, models: [...asked.models, { value: "fable", name: "Fable", resolved: "claude-fable-5", efforts: ["low", "medium", "high"] }] };
    expect(pickedEffort(fable, "")).toBe("");
    const qc = new QueryClient();
    const key = ["agent-choices", "claude", "c1"];
    qc.setQueryData<AgentChoices>(key, fable);
    notePicked(qc, "claude", "claude-fable-5", "medium");
    const got = qc.getQueryData<AgentChoices>(key);
    expect([pickedEffort(got, "fable"), pickedEffort(got, "opus"), pickedEffort(got, "")]).toEqual(["medium", "", ""]);
    // The default (none named) is the model it runs; by its value or the id it resolves to.
    notePicked(qc, "claude", "", "high");
    const now = qc.getQueryData<AgentChoices>(key);
    expect([pickedEffort(now, ""), pickedEffort(now, "claude-opus-5-5"), pickedEffort(now, "fable")]).toEqual(["high", "high", "medium"]);
    // Another kind's untouched; nothing picked, nothing noted.
    notePicked(qc, "codex", "", "low");
    notePicked(qc, "claude", "sonnet", "");
    expect(qc.getQueryData<AgentChoices>(key)?.picked).toEqual({ fable: "medium", opus: "high" });
  });
  test("one picked is every asker's: the choices are one computer's (kumo, 2026-12-04)", () => {
    const qc = new QueryClient();
    const any = ["agent-choices", "claude", ""];
    const ch = ["agent-choices", "claude", "c1"];
    const other = ["agent-choices", "codex", ""];
    for (const k of [any, ch, other]) qc.setQueryData<AgentChoices>(k, asked);
    notePicked(qc, "claude", "opus", "low");
    expect([pickedEffort(qc.getQueryData(any), "opus"), pickedEffort(qc.getQueryData(ch), "opus"), pickedEffort(qc.getQueryData(other), "opus")]).toEqual(["low", "low", ""]);
  });
  test("a page merely open asks again neither what was answered lately nor what was refused", async () => {
    const { lately } = await import("../src/prefetch");
    const qc = new QueryClient();
    expect(lately(qc, ["x"])).toBe(false);
    qc.setQueryData(["x"], 1);
    expect(lately(qc, ["x"])).toBe(true);
    for (const code of [422, 409]) await qc.prefetchQuery({ queryKey: [code], queryFn: () => Promise.reject(new ApiError(code, "")), retry: false });
    // Refused, it stays so; a computer away may be back.
    expect([lately(qc, [422]), lately(qc, [409])]).toEqual([true, false]);
    // Said to be stale (a login changed), or long ago: asked.
    await qc.invalidateQueries({ queryKey: ["x"] });
    qc.setQueryData(["old"], 1, { updatedAt: Date.now() - 11 * 60_000 });
    expect([lately(qc, ["x"]), lately(qc, ["old"])]).toEqual([false, false]);
  });
  test("a draft pick survives fresh catalogs, including a peer's different alias and default", () => {
    notePicked(new QueryClient(), "claude", "", "high", asked);
    const peer = { ...asked, models: [{ value: "alias", name: "Opus", resolved: "claude-opus-5-5" }, { value: "sonnet", name: "Sonnet", default: true }], picked: { alias: "low" } };
    expect(pickedEffort(peer, "alias")).toBe("high");
    expect(pickedEffort(peer, "")).toBe("");
    expect(pickedEffort({ ...peer, efforts: ["low", "medium"] }, "alias")).toBe("");
  });
  test("sent only when the target model takes that level", () => {
    expect(draftEffort(asked, "", "high")).toBe("high");
    expect(draftEffort(asked, "claude-opus-5-5", "xhigh")).toBe("xhigh");
    expect(draftEffort(asked, "sonnet", "xhigh")).toBe("");
    expect(draftEffort(asked, "haiku", "high")).toBe("");
    expect(draftEffort(undefined, "", "high")).toBe("high");
    expect(draftEffort(asked, "", "")).toBe("");
  });
});

// kumo, 2026-12-01: a probe starts an agent; only one about to be added asks for it, a page
// reading ahead never does.
describe("choices asked on intent", () => {
  test("a reading never probes; intent probes only what is not known", async () => {
    const { intendChoices, prefetchChoices } = await import("../src/chat/choices");
    const known = { models: [{ value: "haiku", name: "Haiku" }], efforts: [] };
    const asked = vi.spyOn(api, "agentChoices").mockImplementation(async (agent, _at, probe) => (agent === "claude" || probe ? known : { models: [], efforts: [] }) as never);
    const probed = () => asked.mock.calls.filter((c) => c[2]).map((c) => c[0]);
    const qc = new QueryClient();
    const read = (agent: string) => qc.getQueryData<AgentChoices>(["agent-choices", agent, ""])?.models.length;
    prefetchChoices(qc, ["claude", "codex"], {});
    await vi.waitFor(() => expect([read("claude"), read("codex")]).toEqual([1, 0]), { timeout: 10_000 });
    expect(probed()).toEqual([]);
    intendChoices(qc, ["claude", "codex"], {});
    await vi.waitFor(() => expect(read("codex")).toBe(1), { timeout: 10_000 });
    expect(probed()).toEqual(["codex"]);
  });

  test("an agent upgraded: its choices of before are forgotten and probed for anew, another's kept", async () => {
    const { autoIntendChoices, forgetAgentChoices } = await import("../src/chat/choices");
    const v1 = { models: [{ value: "old-model", name: "Old Model", default: true }], efforts: [] };
    const v2 = { models: [{ value: "gemini-4-hydrogen", name: "Gemini Hydrogen", default: true }], efforts: ["low", "high"] };
    const other = { models: [{ value: "haiku", name: "Haiku" }], efforts: [] };

    let upgraded = false;
    vi.spyOn(api, "agentChoices").mockImplementation(async (agent, _at, probe) => {
      if (agent === "claude") return other as never;
      if (!upgraded) return (probe ? v1 : { models: [], efforts: [] }) as never;
      return (probe ? v2 : { models: [], efforts: [] }) as never;
    });

    const qc = new QueryClient();
    await choicesQ("claude", {}).queryFn({ client: queryClient });
    autoIntendChoices(qc, "agy", {});
    const model = () => qc.getQueryData<AgentChoices>(["agent-choices", "agy", ""])?.models[0]?.value;
    await vi.waitFor(() => expect(model()).toBe("old-model"), { timeout: 10_000 });
    expect(choicesQ("agy", {}).initialData()?.models[0]?.value).toBe("old-model");

    upgraded = true;
    await forgetAgentChoices(qc, "agy");
    expect(choicesQ("agy", {}).initialData()).toBeUndefined();
    expect(choicesQ("claude", {}).initialData()?.models[0]?.value).toBe("haiku");

    autoIntendChoices(qc, "agy", {});
    await vi.waitFor(() => expect(model()).toBe("gemini-4-hydrogen"), { timeout: 10_000 });
  });
});

test("an agent's model alone: no harness, maker or effort", () => {
  for (const [runs, harness, effort, want] of [
    ["Opus 5.6 High", "Claude Code", "high", "Opus 5.6"],
    ["Gemini Helium Xhigh", "Antigravity", "xhigh", "Helium"],
    ["Codex GPT-6.3-Astra Low", "Codex", "", "6.3-Astra"],
    ["DeepSeek Flash", "DeepSeek Harness", "", "DeepSeek Flash"],
    ["Codex High", "Codex", "high", "Codex"],
    ["Claude", "Claude", "", "Claude"],
  ] as const) expect(bareModel(runs, harness, effort)).toBe(want);
});
