// Cards (docs/channels.md "资料"): an agent's menu as a list, the line a changed card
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

describe("events about an agent", () => {
  const w = {
    join: "{nick} 已加入",
    joinBy: "{by} 邀请 {nick} 加入",
    leave: "{nick} 已移出",
    leaveSelf: "{nick} 已退出",
    wake: "{nick} 的唤醒：{on}",
    by: "（{by}）",
  } as unknown as EventWords;
  test("the same nick on another node is a different actor", () => {
    const wake = { type: "wake", member: "n1/agent:s1", nick: "Mio" };
    expect(eventParts(wake, w, "Mio", wake.member)).toEqual([{ nick: "Mio" }, " 的唤醒：", { on: [] }]);
    expect(eventParts(wake, w, "Mio", "n2/agent:s1")).toContainEqual({ by: "Mio" });
  });
  test("agent joining or leaving itself uses self wording without inviter/remover", () => {
    expect(eventParts({ type: "join", member: "n1/agent:s1", nick: "奶猫" }, w, "奶猫", "n1/agent:s1")).toEqual([{ nick: "奶猫" }, " 已加入"]);
    // Also matches by member ID even if display name differs from nick.
    expect(eventParts({ type: "join", member: "n1/agent:s1", nick: "奶猫" }, w, "奶猫-097f", "n1/agent:s1")).toEqual([{ nick: "奶猫" }, " 已加入"]);
    expect(eventParts({ type: "join", member: "n1/agent:s1", nick: "奶猫" }, w, "kumo", "n1/k1")).toEqual([{ by: "kumo" }, " 邀请 ", { nick: "奶猫" }, " 加入"]);
    expect(eventParts({ type: "leave", member: "n1/agent:s1", nick: "奶猫" }, w, "奶猫", "n1/agent:s1")).toEqual([{ nick: "奶猫" }, " 已退出"]);
    expect(eventParts({ type: "leave", member: "n1/agent:s1", nick: "奶猫" }, w, "kumo", "n1/k1")).toEqual([{ nick: "奶猫" }, " 已移出（", { by: "kumo" }, "）"]);
  });
});

describe("quota and silent events", () => {
  const zh = {
    silent: "#{seq} {nick} 无回复",
    silentWhy: "#{seq} {nick} 出错：{reason}",
    silentStopped: "#{seq} {nick} 已被 {by} 停止",
    silentQuota: "#{seq} {nick} 额度用完",
    silentQuotaAt: "#{seq} {nick} 额度用完，{time} 恢复",
    reasons: { 请求太频繁: "请求太频繁" },
    resetTime: (ms: number) => {
      const d = new Date(ms);
      const hh = String(d.getUTCHours()).padStart(2, "0");
      const mm = String(d.getUTCMinutes()).padStart(2, "0");
      return d.getUTCDate() === 25 ? `${hh}:${mm}` : `${d.getUTCMonth() + 1}月${d.getUTCDate()}日 ${hh}:${mm}`;
    },
  } as unknown as EventWords;

  const en = {
    silent: "#{seq}: {nick} no reply",
    silentWhy: "#{seq}: {nick} failed: {reason}",
    silentStopped: "#{seq}: {nick} stopped by {by}",
    silentQuota: "#{seq}: {nick} out of quota",
    silentQuotaAt: "#{seq}: {nick} out of quota, resets {time}",
    reasons: { 请求太频繁: "too many requests" },
    resetTime: (ms: number) => {
      const d = new Date(ms);
      const hh = String(d.getUTCHours()).padStart(2, "0");
      const mm = String(d.getUTCMinutes()).padStart(2, "0");
      return d.getUTCDate() === 25 ? `${hh}:${mm}` : `Dec ${d.getUTCDate()} ${hh}:${mm}`;
    },
  } as unknown as EventWords;

  test("same day, cross day, and missing resets in zh/en without auto-resume wording", () => {
    const sameDay = Date.UTC(2026, 11, 25, 10, 20);
    const nextDay = Date.UTC(2026, 11, 26, 10, 20);
    expect(eventParts({ type: "silent", nick: "Helper", seq: 12, reason: "额度用完", resets: sameDay }, zh)).toEqual([
      "#12 ", { nick: "Helper" }, " 额度用完，10:20 恢复",
    ]);
    expect(eventParts({ type: "silent", nick: "Helper", seq: 12, reason: "额度用完", resets: nextDay }, zh)).toEqual([
      "#12 ", { nick: "Helper" }, " 额度用完，12月26日 10:20 恢复",
    ]);
    expect(eventParts({ type: "silent", nick: "Helper", seq: 12, reason: "额度用完" }, zh)).toEqual([
      "#12 ", { nick: "Helper" }, " 额度用完",
    ]);
    expect(eventParts({ type: "silent", nick: "Helper", seq: 12, reason: "额度用完", resets: sameDay }, en)).toEqual([
      "#12: ", { nick: "Helper" }, " out of quota, resets 10:20",
    ]);
    expect(eventParts({ type: "silent", nick: "Helper", seq: 12, reason: "额度用完", resets: nextDay }, en)).toEqual([
      "#12: ", { nick: "Helper" }, " out of quota, resets Dec 26 10:20",
    ]);
    expect(eventParts({ type: "silent", nick: "Helper", seq: 12, reason: "额度用完" }, en)).toEqual([
      "#12: ", { nick: "Helper" }, " out of quota",
    ]);
    const rendered = JSON.stringify(eventParts({ type: "silent", nick: "Helper", seq: 12, reason: "额度用完", resets: sameDay }, zh));
    expect(rendered).not.toContain("继续");
  });
});
