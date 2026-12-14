package desktop

import (
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
)

// The app's own words (the rail, the tray, the menus) in the app's language: app.json lang, 设置 ›
// 语言; "": the system's (otae-c #462: they stayed Chinese in English). Written in Chinese, the key;
// English here. The app's pages have theirs (web/src/appwin/words.ts).
var enWords = map[string]string{
	"此电脑":        "This computer",
	"设置":         "Settings",
	"设置…":        "Settings…",
	"客户端设置":      "App Settings",
	"客户端设置…":     "App Settings…",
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
	"合回主窗口":      "Back to the main window",
	"在新窗口打开":     "Open in a new window",
	"授权操作":       "Authorized actions",
	"改名":         "Rename",
	"重新载入":       "Reload",
	"在左侧栏隐藏":     "Hide from the sidebar",
	"移除":         "Remove",
	"取消":         "Cancel",
	"移除 %s？":     "Remove %s?",
	"它从这里的列表中移除，这台电脑与它的连接断开。": "It leaves this list, and this computer's link to it ends.",
	"关闭":     "Close",
	"开发者工具":  "Developer tools",
	"放大":     "Zoom in",
	"缩小":     "Zoom out",
	"实际大小":   "Actual size",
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
		if ls := mygo.App.PreferredLanguages(); len(ls) > 0 {
			lang = ls[0]
		}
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
