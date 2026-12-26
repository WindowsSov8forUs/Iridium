# Windows 安装、目录与卸载

Windows 优先用发布页的 `Iridium-Setup-<版本>-<架构>.exe`。安装器只负责放置程序、创建快捷方式和登记卸载；运行的程序仍是 `iridium.exe` 这一个 Go 二进制。

## 依赖

- 构建：Go 1.27.5、Node 24 / npm；Windows 安装器另需 Inno Setup 6.7+（`ISCC.exe`，只在构建时用）。Go 构建不需要 cgo。
- 运行：Windows 10 或更高版本；桌面窗口使用 WebView2 Runtime（Windows 11 自带，旧 Windows 10 若没有需安装 Evergreen Runtime）。
- Agent 是外部程序：Claude Code、Codex、pi、DeepSeek Harness、Antigravity、OpenCode 各自安装并登录。视频缩略图可用 `ffmpeg`；公网访问可用 `cloudflared`。它们不随安装器捆绑，也不由卸载器删除。

## 安装

- 安装范围的选择在“选择目标位置”页，和路径输入放在一起。默认“仅为我安装”：程序放到 `%LOCALAPPDATA%\Programs\Iridium`，不需要管理员权限，自更新有写权限。目录可在向导里改。
- 在目录页切到“为所有用户安装”时路径切到 `%ProgramFiles%\Iridium`；点“下一步”会请求 UAC，并在提权后的向导里保留已选目录继续。PATH 写系统环境变量；配置和数据库仍按用户分开。安装范围写入程序目录的 `.iridium-setup`，卸载和更新范围以它为准，不靠卸载器当前是否提权推断。
- 安装器支持 English、简体中文、繁體中文，启动时自动跟随 Windows 显示语言；安装向导和卸载提示都有三套文案。需要强制时仍可用 `/LANG=chinesesimplified` 等命令行参数。
- 开始菜单快捷方式默认勾选，建在 `Iridium` 文件夹里（`Iridium` 和 `卸载 Iridium`）；桌面图标默认勾选，可在任务页取消。卸载入口也在 Windows 设置 › 应用 › Iridium。
- 命令行安装：`Iridium-Setup-<版本>-amd64.exe /VERYSILENT /CURRENTUSER /MERGETASKS=startmenuicon,desktopicon`；ARM64 换对应文件；`/LANG=chinesesimplified` 可强制简体中文。
- `install.ps1` 也装到 `%LOCALAPPDATA%\Programs\Iridium`；发布包里的原始 exe 和 `install.sh` 不受影响。
- 双击较旧的下载 exe 且本机数据库已由更新版本升级时，不覆盖已安装程序、不改计划任务和注册表，直接拉起已安装程序并退出；若当前程序本身就是较旧版，则进入应用页面提示更新（不反复重启后台）。
- 程序内更新在“仅为我安装”时可原地替换二进制；所有用户安装在 `%ProgramFiles%` 下会弹 UAC，允许后由新版的提权助手自动覆盖原安装目录并继续重启。两种方式都保留正在跑的 holder。程序仍在后台运行时重跑安装器，安装器会先把原 `iridium.exe` 改名为 `iridium.exe.old.<数字>` 再写入新版，不会用 Restart Manager 结束后台服务或 holder。

## 退出与托盘

- Windows 上点窗口关闭键仍只收起窗口；托盘菜单的“退出”结束窗口进程，但 runtime、本机服务器和已有 Link 继续运行（`docs/app.md`）。正在跑的 Agent holder 也不受影响。
- 退出时删除托盘图标（`NIM_DELETE`）；同一用户的窗口进程由单实例锁保证只有一个，重复启动只唤起已有窗口。

## 文件在哪

| 内容 | 位置 |
|---|---|
| 程序、`ir.cmd`、卸载器 | 安装目录（默认 `%LOCALAPPDATA%\Programs\Iridium`） |
| 配置 `config.json`、desktop 的 `app.json`、设备钥匙 | `%APPDATA%\Iridium` |
| 数据库、holder、上传、密钥 | `%LOCALAPPDATA%\Iridium\state` |
| 接入别的 Iridium 的电脑身份 | `%LOCALAPPDATA%\Iridium\join` |
| Iridium 的缓存 | `%LOCALAPPDATA%\Iridium\cache`（`ir-shadow`、`computer-use`）；桌面 WebView2 数据在同一 Iridium 目录的 `WebView2` |
| 更新事务文件 | 程序旁边的 `iridium.exe.*`、`.iridium-update-*`；更新器清理，卸载时一并删 |

旧版的 `%LOCALAPPDATA%\ir-cu` 和 `%TEMP%\ir-shadow` 会在新程序启动时搬到 `%LOCALAPPDATA%\Iridium\cache`。旧版把程序放在 `%LOCALAPPDATA%\Iridium` 下的，安装器把旧程序改名为 `iridium.exe.old.<数字>`（不结束正在运行的 holder），保留数据；安装助手把已有登录任务改到新程序。

## 卸载

- 图形卸载会询问是否删除 Iridium 自己的设置、数据库、凭据和缓存：选“否”保留数据以便重装；选“是”删除。静默卸载只移除程序，保留数据。
- `iridium.exe uninstall --app [--quiet] [--purge]` 会启动安装器自带的卸载器（所有用户安装会请求 UAC）；`--purge` 明确删除 Iridium 自己的数据。`--from-setup` 是卸载器回调主程序的内部接口。`--all-users --purge` 会按本机登记的用户配置目录清理所有用户的 Iridium 数据。
- 删除的只是 Iridium 自有的配置、数据库、凭据、缓存、PATH 项、计划任务和快捷方式。各 Agent（如 Claude Code、Codex）自己的对话记录和配置不动。

## 构建安装器

```powershell
# 先在 web 里构建两个前端，再构建带版本的 iridium.exe
powershell -ExecutionPolicy Bypass -File scripts\windows-installer.ps1 -Exe dist\iridium-app-windows-amd64.exe -Version v0.3.1 -Arch amd64
```

发布工作流在主发布完成后，用同一个脚本在 Windows runner 上生成 amd64 和 arm64 安装包并补传到对应 Release（不阻塞主发布，也不计入 `SHA256SUMS`）。安装器图标由 `go run ./internal/desktop/sign ico` 生成。
