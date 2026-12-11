// A member's menu as a list (docs/前端设计规范.md "一样东西一个实现"): the agent's face's menu
// and its row's submenu among the members are one implementation, the same items in the same
// order. Pure, for tests. And what a channel's page lends the menu wherever it is opened from:
// its composer's @, its way to a session's record.

export type MenuKey = "call" | "compact" | "model" | "mode" | "stop" | "recv" | "approve" | "edit" | "role" | "session" | "remove";

/** The items of an agent's menu, in order. may: the one looking is of the channel's people (else
 *  only what reads), a guest of it too; full: not a guest (an agent's card, 编辑资料, is not a
 *  guest's: docs/api.md "身份"); call: the page has a composer to put "@nick" in; models, modes: how many it may pick from (its
 *  effort is the model menu's track, as the composer's: kumo, 2026-11-16); busy: it is at work;
 *  session: its session may be opened from here. No 审批模式 and no 上下文 in it (kumo,
 *  2026-11-25: the mode is hardly ever changed; the session is its face's own press). No 清空 and
 *  no 注入记录 (kumo, 2026-11-26). keep: it may be kept as a role (存为角色, after 编辑资料; kumo,
 *  2026-12-08: in every agent's menu), an agent of this Iridium's or of a node's channel (the role
 *  kept here: docs/link.md "谁"), not a guest's. edit: its card may be edited (false: a node's agent's, not a guest's of its node there).
 *  approve: tool approval routing (Claude only, non-guest people only). */
export function memberMenu(x: { may: boolean; full?: boolean; call: boolean; models: number; modes: number; busy: boolean; session: boolean; keep?: boolean; edit?: boolean; approve?: boolean }): { key: MenuKey; disabled?: boolean }[] {
  const out: { key: MenuKey; disabled?: boolean }[] = [];
  const add = (on: boolean, key: MenuKey, disabled?: boolean) => void (on && out.push(disabled ? { key, disabled } : { key }));
  add(x.call, "call");
  add(x.may, "compact");
  add(x.may && x.models > 0, "model");
  add(x.may && x.busy, "stop");
  add(x.may, "recv");
  add(x.may && x.full !== false && !!x.approve, "approve");
  add(x.may && x.full !== false && x.edit !== false, "edit");
  add(x.may && x.full !== false && !!x.keep, "role");
  add(x.may, "remove");
  return out;
}

/** What the page of a channel lends: call, "@nick" into its composer; record, a session's record. */
export type ChannelActs = { call?: (nick: string) => void; record?: (session: string, name?: string) => void };
const acts = new Map<string, ChannelActs>();
/** The page of channel lends these while it is drawn; returns what takes them back. */
export function lendActs(channel: string, a: ChannelActs): () => void {
  acts.set(channel, a);
  return () => void (acts.get(channel) === a && acts.delete(channel));
}
export const actsOf = (channel: string): ChannelActs => acts.get(channel) ?? {};
