// The top bar's keys one may have or not, kept on this device (settings → 外观). All off is the bar
// as it was. 聊天记录 in every layout (kumo, 2027-01-02); the others in the phone's alone, where there
// is little room (kumo, 2027-01-02: "电脑端位置足够我有什么理由配置"), the channel's name giving way.
import { deviceSetting } from "./devicesetting";

const onOff = (key: string) => {
  const s = deviceSetting<"0" | "1">(key, (v) => (v === "1" ? "1" : "0"), "0");
  return { use: () => s.use() === "1", set: (on: boolean) => s.set(on ? "1" : "0") };
};

/** 聊天记录's key. */
export const barLog = onOff("ir.bar.log");
/** 终端's key (default off in every layout; kumo #266). */
export const barTerm = onOff("ir.bar.term");
/** The link's delay written out, not a dot on [Ir]. */
export const barLink = onOff("ir.bar.link");
/** 小电脑's key there while nothing of it goes on too. */
export const barCU = onOff("ir.bar.cu");
/** Who works and the members, a key each. */
export const barSplitFaces = onOff("ir.bar.splitFaces");
/** 时间线's key (a computer's bar has it always; the phone's ⋯ too). */
export const barTimeline = onOff("ir.bar.timeline");
/** + of its own (the members' list keeps its own). */
export const barInvite = onOff("ir.bar.invite");

/** The phone's bar: what of it is shown. */
export const usePortraitBar = () => ({ link: barLink.use(), cu: barCU.use(), splitFaces: barSplitFaces.use(), invite: barInvite.use() });
