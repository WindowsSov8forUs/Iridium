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
  最大化: "Maximize",
  全屏: "Full screen",
  还原: "Restore",
  退出全屏: "Exit full screen",
  收件箱与收藏: "Inbox & Favorites",
  待办: "Inbox",
  收藏: "Favorites",
  全部: "All",
  需要你: "Needs you",
  需要他人: "Needs others",
  "需要 {who}：{text}": "Needs {who}: {text}",
  标为已完成: "Mark as done",
  已完成: "Done",
  运行中: "Running",
  "{n} 条请求": "{n} requests",
  全部标为已读: "Mark all read",
  标为已读: "Mark as read",
  打开: "Open",
  在新窗口打开: "Open in a new window",
  取消收藏: "Remove from favorites",
  暂无待办: "Nothing needs you",
  暂无收藏: "No favorites yet",
  未命名: "Untitled",
  刚刚: "just now",
  "{n} 分钟前": "{n}m",
  "{n} 小时前": "{n}h",
  "{n} 天前": "{n}d",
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
