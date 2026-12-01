// The invite menu's models at once (kumo, 2026-11-15): what was asked last kept in this browser,
// answered with before the server is; a fresh answer kept over it.
import { afterEach, describe, expect, test, vi } from "vitest";
import { api } from "../src/api/client";
import { QueryClient } from "@tanstack/react-query";
import type { AgentChoices } from "../src/api/types.gen";
import { draftEffort, draftName, notePicked, pickedEffort } from "../src/chat/choices";
import { choicesQ, defaultFirst, draftDefault } from "../src/chat/channel/pick";

afterEach(() => (localStorage.clear(), vi.restoreAllMocks()));

describe("an agent kind's choices", () => {
  test("none kept: nothing at first; asked, kept for the next time", async () => {
    const q = choicesQ("claude", { channel: "c1" });
    expect(q.initialData()).toBeUndefined();
    const got = { models: [{ value: "haiku", name: "Haiku" }], efforts: ["low"] };
    vi.spyOn(api, "agentChoices").mockResolvedValue(got as never);
    expect(await q.queryFn()).toEqual(got);
    expect(choicesQ("claude", { channel: "c1" }).initialData()).toEqual(got);
    // Another place, another kind: their own.
    expect(choicesQ("claude", { channel: "c2" }).initialData()).toBeUndefined();
    expect(choicesQ("pi", { channel: "c1" }).initialData()).toBeUndefined();
  });
  test("an answer with no models is not kept over one that has them", async () => {
    const got = { models: [{ value: "haiku", name: "Haiku" }], efforts: [] };
    vi.spyOn(api, "agentChoices").mockResolvedValueOnce(got as never).mockResolvedValueOnce({ models: [], efforts: [] } as never);
    const q = choicesQ("claude", {});
    await q.queryFn();
    await q.queryFn();
    expect(q.initialData()).toEqual(got);
  });
});

describe("a new agent's model", () => {
  const models = [
    { value: "a/x", name: "X", group: "A" },
    { value: "b/y", name: "Y", group: "B" },
    { value: "b/z", name: "Z", group: "B", default: true },
  ];
  test("the agent's own default: named, sent as none; first in the menu, its group with it", () => {
    const d = draftDefault({ models, efforts: [] });
    expect([d.def?.name, d.send]).toEqual(["Z", ""]);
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
    const key = ["agent-choices", "claude", "c1", ""];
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
  test("each computer its own (#102): one picked at another computer leaves this one's", () => {
    const qc = new QueryClient();
    const here = ["agent-choices", "claude", "c1", ""];
    const box = ["agent-choices", "claude", "", "m1"];
    const boxCh = ["agent-choices", "claude", "c2", ""];
    for (const k of [here, box, boxCh]) qc.setQueryData<AgentChoices>(k, asked);
    notePicked(qc, "claude", "opus", "low", { machine: "m1" });
    expect([pickedEffort(qc.getQueryData(box), "opus"), pickedEffort(qc.getQueryData(here), "opus"), pickedEffort(qc.getQueryData(boxCh), "opus")]).toEqual(["low", "", ""]);
    // One added at a channel whose computer is m1: that computer's, and the channel's.
    notePicked(qc, "claude", "opus", "high", { channel: "c2", machine: "m1" });
    expect([pickedEffort(qc.getQueryData(box), "opus"), pickedEffort(qc.getQueryData(here), "opus"), pickedEffort(qc.getQueryData(boxCh), "opus")]).toEqual(["high", "", "high"]);
    // Here: this computer's places.
    notePicked(qc, "claude", "opus", "max", {});
    expect([pickedEffort(qc.getQueryData(box), "opus"), pickedEffort(qc.getQueryData(here), "opus")]).toEqual(["high", "max"]);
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

// kumo, 2026-12-01: a probe starts an agent on someone's computer; only one about to be added there
// asks for it, a page reading ahead never does.
describe("choices asked on intent", () => {
  test("a reading never probes; intent reads first, then probes only what is not known", async () => {
    const { intendChoices, prefetchChoices } = await import("../src/chat/choices");
    const known = { models: [{ value: "haiku", name: "Haiku" }], efforts: [] };
    const asked = vi.spyOn(api, "agentChoices").mockImplementation(async (agent, _at, probe) => (agent === "claude" || probe ? known : { models: [], efforts: [] }) as never);
    const qc = new QueryClient();
    prefetchChoices(qc, ["claude", "codex"], { machine: "m1" });
    await new Promise((r) => setTimeout(r, 0));
    expect(asked.mock.calls.every((c) => !c[2])).toBe(true);
    asked.mockClear();
    intendChoices(qc, ["claude", "codex"], { machine: "m1" });
    await new Promise((r) => setTimeout(r, 0));
    await new Promise((r) => setTimeout(r, 0));
    // Claude known (fresh): nothing asked; Codex read again (none known), then probed.
    expect(asked.mock.calls.map((c) => `${c[0]}:${!!c[2]}`)).toEqual(["codex:false", "codex:true"]);
    expect(qc.getQueryData<AgentChoices>(["agent-choices", "codex", "", "m1"])?.models.length).toBe(1);
  });
});
