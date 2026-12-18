package desktop

import (
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	_ "github.com/egoist/mygo/locales/zh-Hant"
)

// The app's own words (the rail, the tray, the menus) in the app's language: app.json lang, 设置 ›
// 语言; "": the system's (otae-c #462: they stayed Chinese in English). Written in Chinese, the key;
// English here. The app's pages have theirs (web/src/appwin/words.ts).
var enWords = map[string]string{
	"辅助功能授权…": "Accessibility Access…",
	"辅助功能授权":  "Accessibility Access",
	"请将 Iridium 拖入真实的系统设置的“辅助功能”列表": "Drag Iridium to Accessibility in System Settings.",
	"拖入辅助功能":     "Drag to Accessibility",
	"未生效，请再拖入一次": "Not taken. Drag it in again.",
	"已获辅助功能授权":   "Accessibility Granted",
	"打开系统设置":     "Open Settings",
	"在访达中显示":     "Show in Finder",
	"完成":         "Done",
	"请前往「系统设置 → 隐私与安全性 → 辅助功能」。": "Go to System Settings → Privacy & Security → Accessibility.",
	"请从 Iridium.app 启动后再授权。":     "Launch Iridium.app to grant access.",

	"此电脑":        "This computer",
	"设置":         "Settings",
	"设置…":        "Settings…",
	"APP 设置":     "App Settings",
	"APP 设置…":    "App Settings…",
	"打开窗口":       "Open",
	"本机服务":       "Local server",
	"启动":         "Start",
	"停止":         "Stop",
	"重启更新":       "Restart",
	"复制公网地址":     "Copy public URL",
	"已复制":        "Copied",
	"已连接":        "Connected",
	"已断开":        "Disconnected",
	"打开 Iridium": "Open Iridium",
	"待办":         "Inbox",
	"收件箱与收藏":     "Inbox & Favorites",
	"收件箱与收藏…":    "Inbox & Favorites…",
	"添加服务器":      "Add server",
	"添加服务器…":     "Add server…",
	"退出":         "Quit",
	"连接中":        "Connecting",
	"重试":         "Retry",
	"已停止":        "Stopped",
	"启动中":        "Starting",
	"运行中":        "Running",
	"未运行":        "Not running",
	"未登录":        "Not logged in",
	"更新失败":       "Update failed",
	"重启以更新到 %s":  "Restart to update to %s",
	"下载中 %d%%":   "Downloading %d%%",
	"允许":         "Allow",
	"让这台电脑接入 %s": "Connect this computer to %s",
	"允许 %s 在这台电脑上执行命令":   "Allow %s to run commands on this computer",
	"允许 %s 访问这台电脑的全部文件夹": "Allow %s to access all folders on this computer",
	"以后自动允许 %s 的全部请求":    "Automatically approve all requests from %s",
	"允许 %s 访问的文件夹":       "Folders available to %s",
	"授权操作":               "Authorized actions",
	"改名":                 "Rename",
	"重新载入":               "Reload",
	"收起服务器栏":             "Hide the server rail",
	"展开服务器栏":             "Show the server rail",
	"显示服务器栏":             "Show server rail",
	"在左侧栏隐藏":             "Hide from the sidebar",
	"移除":                 "Remove",
	"取消":                 "Cancel",
	"移除 %s？":             "Remove %s?",
	"断开该服务器的接入，保留已有 Link。": "Disconnect this computer from the server. Existing Links stay active.",
	"关闭":      "Close",
	"开发者工具":   "Developer tools",
	"放大":      "Zoom in",
	"缩小":      "Zoom out",
	"实际大小":    "Actual size",
	"第 %d 台":  "Server %d",
	"服务器":     "Servers",
	"文件":      "File",
	"显示":      "View",
	"待审批":     "Approvals",
	"批准":      "Allow",
	"拒绝":      "Deny",
	"查看 ›":    "View ›",
	"去处理 ›":   "Open ›",
	"操作失败":    "Action failed",
	"需要确认":    "Confirmation needed",
	"还有 %d 项": "%d more",
	"还有 %d 条": "%d more",
	"登录请求":    "Login request",
	"断开此电脑":   "Disconnect this computer",
	"勿扰":      "DND",
	"勿扰模式":    "Do not disturb",
	"未命名":     "Untitled",
	"提及":      "Mention",
}

var appEnglish atomic.Bool

// takeLang sets the app's language from app.json's lang ("zh", "en"; "": the system's).
func takeLang(lang string) {
	if lang == "" {
		lang = mygo.App.Locale()
	}
	appEnglish.Store(lang != "" && !strings.HasPrefix(strings.ToLower(lang), "zh"))
}

// say is zh in the app's language: a word not in the list stays as it is.
func say(zh string) string {
	if appEnglish.Load() {
		if en, ok := enWords[zh]; ok {
			return en
		}
	}
	return zh
}
