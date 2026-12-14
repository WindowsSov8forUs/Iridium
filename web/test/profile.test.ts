// Cards (docs/next/group.md "资料卡", "改资料"): an agent's menu as a list, the line a changed card
// leaves in a channel.
import { describe, expect, test } from "vitest";
import { eventParts, type EventWords } from "../src/chat/channel/lib";
import { memberMenu } from "../src/chat/channel/menu";

describe("an agent's menu", () => {
  const all = { may: true, call: true, models: 3, modes: 2, busy: true, session: true };
  const keys = (x: Parameters<typeof memberMenu>[0]) => memberMenu(x).map((i) => i.key);
  test("one who only reads: nothing", () => {
    expect(keys({ ...all, may: false, call: false })).toEqual([]);
  });
  test("agent menu omits profile edit (editing happens inline on the card)", () => {
    expect(keys({ ...all, full: true })).not.toContain("edit");
    expect(keys({ ...all, full: false })).not.toContain("edit");
  });
  test("approval routing: non-guest Claude only", () => {
    expect(keys({ ...all, full: true, approve: true })).toContain("approve");
    expect(keys({ ...all, full: false, approve: true })).not.toContain("approve");
    expect(keys({ ...all, full: true, approve: false })).not.toContain("approve");
  });
});

describe("a changed card's line", () => {
  const w = {
    by: "（{by}）",
    profile: "{by} 更新了 {nick} 的资料：{what}",
    profileChannel: "{by} 更新了频道资料：{what}",
    profileNoBy: "{nick} 的资料已更新：{what}",
    profileChannelNoBy: "频道资料已更新：{what}",
    what: { name: "名称", persona: "设定", avatar: "头像" },
    whatSep: "、",
  } as unknown as EventWords;
  test("fields cards no longer have (an intro, a background): left out; none else, no line", () => {
    expect(eventParts({ type: "profile", what: ["avatar", "background"] }, w)).toEqual(["频道资料已更新：头像"]);
    expect(eventParts({ type: "profile", member: "home/agent:s", nick: "pi2", what: ["intro", "background"], by: "kumo" }, w)).toBeUndefined();
  });
});

describe("self join and leave lines (#919)", () => {
  const w = {
    join: "{nick} 已加入",
    joinBy: "{by} 邀请 {nick} 加入",
    leave: "{nick} 已移出",
    leaveSelf: "{nick} 已退出",
    by: "（{by}）",
  } as unknown as EventWords;
  test("agent joining or leaving itself uses self wording without inviter/remover", () => {
    expect(eventParts({ type: "join", member: "n1/agent:s1", nick: "奶猫" }, w, "奶猫", "n1/agent:s1")).toEqual([{ nick: "奶猫" }, " 已加入"]);
    // Also matches by member ID even if display name differs from nick.
    expect(eventParts({ type: "join", member: "n1/agent:s1", nick: "奶猫" }, w, "奶猫-097f", "n1/agent:s1")).toEqual([{ nick: "奶猫" }, " 已加入"]);
    expect(eventParts({ type: "join", member: "n1/agent:s1", nick: "奶猫" }, w, "kumo", "n1/k1")).toEqual([{ by: "kumo" }, " 邀请 ", { nick: "奶猫" }, " 加入"]);
    expect(eventParts({ type: "leave", member: "n1/agent:s1", nick: "奶猫" }, w, "奶猫", "n1/agent:s1")).toEqual([{ nick: "奶猫" }, " 已退出"]);
    expect(eventParts({ type: "leave", member: "n1/agent:s1", nick: "奶猫" }, w, "kumo", "n1/k1")).toEqual([{ nick: "奶猫" }, " 已移出（", { by: "kumo" }, "）"]);
  });
});
