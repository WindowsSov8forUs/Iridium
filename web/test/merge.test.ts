// Folding rules for channel messages (src/chat/channel/folds.ts).
import { describe, expect, test } from "vitest";
import type { ChannelMessage } from "../src/api/client";
import { msgOf, type Msg } from "../src/chat/channel/lib";
import { betweenAgents, named } from "../src/chat/channel/folds";

// This Iridium's node (Me.node): its agents "home/agent:<session>".

const said = (n: number, session: string, text = "hi", time = n * 10, data: ChannelMessage["_data"] = {}): Msg => msgOf({ id: String(n), content: text, user: { id: `home/agent:${session}`, name: session, _data: { runs: "Claude" } }, created_at: time, _data: { session, ...data } })!;

describe("words between agents fold, words to a person do not", () => {
  const nicks = new Set(["claude", "codex"]);
  test("naming only agents: folds; naming a person or all: never", () => {
    expect(betweenAgents(said(1, "codex", "@claude done, report:\n…"), [], nicks)).toBe(true);
    expect(named('<at id="home/agent:own"/> done', nicks)).toEqual({ agents: 1, people: 0 });
    expect(betweenAgents(said(1, "codex", "@claude @kumo done"), [], nicks)).toBe(false);
    expect(betweenAgents(said(1, "codex", "@全体成员 done"), [], nicks)).toBe(false);
    expect(named('<at type="all"/> done', nicks)).toEqual({ agents: 0, people: 1 });
  });
});
