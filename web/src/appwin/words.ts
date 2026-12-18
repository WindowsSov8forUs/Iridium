// The app's own pages (ask, who, add, hub) in the app's language (app.json lang; "": system).
// Written in Chinese as key; English here. Kept decoupled from main-app i18n.
import { useSyncExternalStore } from "react";
import { onAnswer } from "./bridge";

const EN: Record<string, string> = {
  "{who} 请求": "{who} asks",
  命令行: "Command line",
  "以后都允许 {who}": "Always allow {who}",
  以后都允许: "Always allow",
  拒绝: "Deny",
  批准: "Approve",
  需要你: "Needs you",
  查看: "View",
  打开频道: "Open channel",
  "还有 {n} 项": "{n} more",
  操作失败: "Action failed",
  允许: "Allow",
  "重启以更新到 {v}": "Restart to update to {v}",
  "下载中 {n}%": "Downloading {n}%",
  更新失败: "Update failed",
  "更新中 {n}%": "Updating {n}%",
  更新中: "Updating",
  "在浏览器中核对代码 {code} 后允许": "Check code {code} in the browser, then allow",
  "在浏览器中选择 {n}": "Pick {n} in the browser",
  在浏览器中允许: "Allow in the browser",
  "无法连接应用": "Can't reach the app",
  添加服务器: "Add server",
  打开本机: "Open this computer",
  连接已有服务器: "Connect server",
  剪切: "Cut",
  复制: "Copy",
  已复制: "Copied",
  粘贴: "Paste",
  全选: "Select all",
  返回: "Back",
  未登录: "Not logged in",
  移除: "Remove",
  确认移除: "Confirm remove",
  服务器地址或邀请链接: "Server address or invite link",
  添加此电脑: "Add this computer",
  连接: "Connect",
  编辑名称: "Edit name",
  关闭: "Close",
  最小化: "Minimize",
  窗口置顶: "Keep on top",
  取消置顶: "Unpin window",
  上一页: "Previous page",
  下一页: "Next page",
  最大化: "Maximize",
  全屏: "Full screen",
  还原: "Restore",
  退出全屏: "Exit full screen",
  收件箱与收藏: "Inbox & Favorites",
  待办: "Inbox",
  收藏: "Favorites",
  全部: "All",
  等你: "Waiting on you",
  "{who} {text}": "{who} {text}",
  标为已完成: "Mark as done",
  完成: "Done",
  已完成: "Done",
  运行中: "Running",
  "{n} 条请求": "{n} requests",
  全部标为已读: "Mark all read",
  标为已读: "Mark as read",
  打开: "Open",
  取消收藏: "Remove from favorites",
  暂无待办: "Nothing needs you",
  暂无收藏: "No favorites yet",
  未命名: "Untitled",
  刚刚: "just now",
  "{n} 分钟前": "{n}m",
  "{n} 小时前": "{n}h",
  "{n} 天前": "{n}d",
  // A session's ask's card (askwords.ts), as the page has them (i18n en.ts).
  运行命令: "Run command",
  改文件: "Edit file",
  读文件: "Read file",
  访问网页: "Fetch from the web",
  用工具: "Use a tool",
  确认计划: "Confirm the plan",
  提问: "Question",
  本会话一直允许: "Always allow in this session",
  照此执行: "Go ahead",
  继续修改: "Keep planning",
  目录: "Folder",
  说明: "Why",
  参数: "Input",
  "理由（可不写）": "Reason (optional)",
  其他回答: "Other answer",
  可多选: "pick any",
  回答: "Answer",
  "{name} 已转交": "Escalated by {name}",
  "{name} 已转交：{reason}": "Escalated by {name}: {reason}",
};

type Lang = "zh" | "en";
const KEY = "ir-app-lang";
const system = (): Lang => (navigator.language.toLowerCase().startsWith("zh") ? "zh" : "en");
const of = (v: string | null): Lang => (v === "zh" || v === "en" ? v : system());

let chosen: string | null = (() => {
  try {
    return localStorage.getItem(KEY);
  } catch {
    return null;
  }
})();
let lang: Lang = of(chosen);
const subs = new Set<() => void>();

/** The app's language as the app says it (its state, a change elsewhere): "zh", "en", "" the system's. */
export function takeAppLang(v: unknown) {
  if (typeof v !== "string") return;
  chosen = v;
  try {
    localStorage.setItem(KEY, v);
  } catch {}
  const l = of(v);
  if (l === lang) return;
  lang = l;
  document.documentElement.lang = l === "zh" ? "zh-CN" : "en";
  subs.forEach((f) => f());
}
onAnswer((d) => "lang" in d && takeAppLang(d.lang));
if (typeof document !== "undefined") document.documentElement.lang = lang === "zh" ? "zh-CN" : "en";

/** The app's language now. */
export const appLang = (): Lang => lang;

/** zh in the app's language; {name}s filled from vars. A word not in the list stays as it is. */
export function w(zh: string, vars?: Record<string, string | number>): string {
  let s = lang === "en" ? (EN[zh] ?? zh) : zh;
  if (vars) for (const [k, v] of Object.entries(vars)) s = s.replaceAll(`{${k}}`, String(v));
  return s;
}

/** Drawn again as the language changes; the language now. */
export function useWords(): Lang {
  return useSyncExternalStore(
    (f) => (subs.add(f), () => void subs.delete(f)),
    () => lang,
  );
}
