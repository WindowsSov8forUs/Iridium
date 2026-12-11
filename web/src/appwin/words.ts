// The app's own pages in the app's language (app.json lang, 设置 › 语言; "": the system's), as
// every Iridium's page is (otae-c #462: 设置 stayed Chinese in English). Written in Chinese, the
// key; English here. Kept across the app's pages (the ask panel opens apart) in localStorage.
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
  "在浏览器中核对代码 {code} 后允许": "Check code {code} in the browser, then allow",
  "在浏览器中选择 {n}": "Pick {n} in the browser",
  在浏览器中允许: "Allow in the browser",
  无法连接应用: "Can't reach the app",
  添加服务器: "Add server",
  设置: "Settings",
  头像: "Avatar",
  名字: "Name",
  开始: "Start",
  未授权: "Not authorized",
  已被占用: "Name taken",
  不能用: "Name not allowed",
  名字已被占用: "Name taken",
  名字不能用: "Name not allowed",
  "已连接 {n} ms": "Connected {n} ms",
  已连接: "Connected",
  连接中: "Connecting",
  "断开 {n} 分钟": "Disconnected {n} min",
  "断开 {n} 小时": "Disconnected {n} h",
  返回: "Back",
  此电脑: "This computer",
  运行中: "Running",
  启动中: "Starting",
  已停止: "Stopped",
  未运行: "Not running",
  "本机 Iridium 未响应": "This computer's Iridium does not answer",
  公网访问: "Public access",
  停止: "Stop",
  确认停止: "Confirm stop",
  启动: "Start",
  在左侧栏显示此电脑: "Show this computer in the sidebar",
  未登录: "Not logged in",
  移除: "Remove",
  确认移除: "Confirm remove",
  服务器地址或邀请链接: "Server address or invite link",
  添加此电脑: "Add this computer",
  连接: "Connect",
  编辑名称: "Edit name",
  编辑名字: "Edit name",
  授权操作: "Authorized actions",
  外观: "Appearance",
  浅色: "Light",
  深色: "Dark",
  跟随系统: "System",
  风味装饰: "Fun touches",
  语言: "Language",
  本机服务: "Local server",
  服务器栏显示此电脑: "Show this computer in the server bar",
  复制地址: "Copy address",
  未开启: "Off",
  详情: "Details",
  缩放: "Zoom",
  缩小: "Zoom out",
  实际大小: "Actual size",
  放大: "Zoom in",
  更新: "Update",
  已是最新: "Up to date",
  检查更新: "Check for updates",
  "Beta 更新": "Beta updates",
  检查中: "Checking",
  更新中: "Updating",
  "更新中 {n}%": "Updating {n}%",
  登录身份: "Signed in as",
  允许在这台电脑上操作: "Allow actions on this computer",
  这台电脑在那边的名字: "This computer's name there",
  "执行命令、打开终端": "Run commands, open terminals",
  自动允许请求: "Auto-allow requests",
  不再逐个确认: "No confirmation each time",
  文件夹: "Folders",
  全部文件夹: "All folders",
  添加文件夹: "Add folder",
  移除服务器: "Remove server",
  关闭: "Close",
  最小化: "Minimize",
  最大化: "Maximize",
  全屏: "Full screen",
  还原: "Restore",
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
