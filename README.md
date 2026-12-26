# Iridium

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/iridium)

![Iridium 桌面端与移动端](docs/hero.webp)

> [!WARNING]
> `v0.3.1` 已发布，项目仍处于内部测试与高速迭代阶段，跨节点 Link 与权限系统的稳定性仍在稳步推进中，请谨慎评估后使用，以免带来不必要的损失。

**Iridium（简称 Ir）** 是一款符合你心中 **AI 工作流大乱씨。！** 的软件。

支持 **多位用户 × 多个计算节点 × 多台跨平台电脑 × 多种 Harness 真实 Agent × 多个 Guild / Channel × 任意设备浏览器随时接入**——从本地终端到远端节点、从桌面端到手机浏览器，全维度协同收束进同一套 IM 界面。

项目采用纯 Go 原生编写，桌面端依托轻量级的 [**MyGo**](https://github.com/egoist/mygo) 依赖，与服务端、内嵌网页端一并打包为**单个三合一二进制**分发（体积见各版 Release 说明），同时提供多服务器原生侧栏、桌面窗口与系统通知能力。

默认建议为节点绑定域名以启用 **Passkey** 认证，并支持配合 **Cloudflare Tunnel（`ir public`）** 内网穿透，通过任意电脑、手机或平板浏览器随时安全接入。

## 核心理念

- **以 IM 思维构建协作模型**
  以 **Guild** 组织目录组，以 **Channel** 承载具体任务与会话。支持 `@` 点名交接（`→ to`）、引用回复、表情回应、快捷确认按钮、撤回、长消息折叠、频道脚本（`/命令`、关键词、`cron`）及文件夹组低延迟语音房间。
- **去中心化多节点互联（Satori + 扩展协议）**
  部署上，多个 Ir 计算节点之间基于 [**Satori**](https://satori.chat/) 协议及其 Ir 扩展协议互相连接鉴权，以 `Platform / User` 模型统一处理双方用户身份与跨节点账号绑定，部分引入去中心化设计——各节点独立管理本机密钥、机器与权限名单，无需中心服务中转即可跨节点共享目录组与调度 Agent。
- **真实 Harness 与跨机工具透传**
  直接托管 **Claude Code**、**Codex**、**pi**、**DeepSeek Harness (dsh)**、**Antigravity CLI (agy)** 与 **OpenCode** 的真实运行环境与完整内部工具。多台机器上的多位用户可在不同 Guild / Channel 之间，通过远端 Bash 透传（`ir sh`）与跨节点文件读写，跨节点、跨计算机协同处理任务。
  使用 OpenCode 时，运行端需能执行 `opencode acp`。若命令不在 PATH 中，可在 `config.json` 的 `programs.opencode` 中填写可执行文件的绝对路径。邀请和新建角色卡时可直接选择模型。通过 Link 使用时，两端都需支持 OpenCode，并在相应 Link 的成员行或默认配置中授予权限。
  使用 `opencode-go/` 模型时，运行端通过 `opencode auth export opencode-go` 读取当前 Go 凭据，向 [OpenCode Go 官方接口](https://opencode.ai/docs/console/go/#usage) 查询 5 小时、每周及每月已用百分比和重置时间。凭据不会传给其他节点。
  已手动选过 Agent 的旧配置保留原选择，升级后需在控制台的「Agent 驱动」里勾选 OpenCode。通过 Homebrew 安装请用 CLI 公式 `brew install opencode`。npm 包 `opencode-ai` 依赖安装脚本。
  支持恢复 Iridium 创建的 OpenCode 会话。恢复时 OpenCode 可能把修改后的角色指令作为补充消息，原系统指令仍在历史中。暂不导入外部 OpenCode 历史和子会话。
- **全端浏览器 + Passkey，桌面与移动同等适配**
  除桌面端外，针对手机竖屏做了完整的触控交互与空频道发牌手牌适配。结合 Passkey 认证，任意设备打开浏览器即可安全接管与调度。

## 特色与技术手段

- **纯 Go 零 cgo 单二进制**：基于 `modernc.org/sqlite`、`purego`、`yamux` 多路复用与 Brotli 预压缩前端资源，搭配 MyGo 原生桌面壳与系统通知，单个可执行文件即可覆盖服务端、网页端与客户端。
- **独立 `hold` 进程托管**：受管 Agent 运行于独立守护进程，Iridium 重启或升级不中断进行中的回合。
- **空频道发牌 & 角色卡**：新建频道直接展开扇形手牌一键拉起本机或远端节点 Agent，可按需调整模型与思考强度；支持将头像、人格与色标保存为可复用角色卡，并兼容导入 DSH Desktop / OMD 人格。
- **频道自动化 & 低延迟语音房间**：支持 `/命令`、关键词与 `cron` 定时触发频道脚本；每个文件夹组内置基于 WebSocket + Opus 与 RNNoise 降噪的低延迟语音房间。
- **零明文凭据注入 & 统一权限**：密钥加密存于本地凭据库，`ir run --secret` 按需注入子进程并在输出与消息记录中自动打码；本机、单向 Link、个人电脑与凭据共用统一名单与分项授权（管理成员、Harness、群组及电脑 `icu`）。
- **人机同源的 `ir` CLI**：终端用户、会话内 Agent 与外部 Bot 共用同一套 `ir api` / `ir sh` / `ir cp` / `ir run` 接口，支持 `ir api help` 逐级查阅参数与路由。

## 安装与启动

### 一键安装

**macOS / Linux**

```sh
curl -fsSL https://github.com/kumoSleeping/Iridium/releases/latest/download/install.sh | sh
```

**Windows**

推荐下载发布页的 `Iridium-Setup-<版本>-amd64.exe`（ARM64 用 `-arm64`）：安装向导支持 English、简体中文、繁體中文，可以改安装目录，创建桌面和开始菜单快捷方式，并在 Windows「设置 › 应用」里提供卸载入口。

也可以命令行安装：

```powershell
irm https://github.com/kumoSleeping/Iridium/releases/latest/download/install.ps1 | iex
```

**安卓**

下载发布页的 `iridium-app-android-arm64.apk`（Android 8 起，64 位），安装后填服务器地址登录。应用只连接服务器，不在手机上运行 agent。

也可直接从 [Releases](https://github.com/kumoSleeping/Iridium/releases/latest) 获取各平台安装包或归档。

目前我们还无法兼顾每一位用户在实际使用中遇到的问题，因此推荐有 AI 编程经验的用户[从源码构建并使用 Iridium](#从源码构建)~~(Self Evolution)~~。

#### 从源码构建

构建需要 **Go 1.27**（纯 Go，无 cgo）与 **Node 24**。

```sh
(cd web && npm ci && npm run build && npm run build:app)   # 构建网页端与客户端内嵌页面
go test ./... && go vet ./...                              # Go 单元测试与静态检查
(cd web && npm run check)                                  # 前端类型检查与 Vitest 测试
scripts/deploy.sh                                          # 构建并安装到本机用户服务
```

### 启动、公网与多端接入

```sh
ir start                                      # 注册常驻服务并打开桌面窗口（新配置从 127.0.0.1:7650 起选择首个可用端口）
ir start --headless                           # 仅运行后台服务（适用于无头服务器）
ir public                                     # 交互式开启公网访问与登录门（关闭：ir public off；开过直连再加 ir public listen local）
ir public cloudflare --host ir.example.com    # 绑定自定义域名并经 Cloudflare Tunnel 穿透
ir public url https://ir.example.com          # 使用自有反向代理 / Tailscale Funnel 地址
ir master <登录>                              # 指定本机机主（Master，仅宿主机终端可设）
ir login <地址>                               # 将当前终端登录到远端节点（终端聊天：ir cli）
ir status / ir stop                           # 查看服务状态 / 停止并移除常驻服务
```

- **桌面应用**　登录服务器后，在服务器栏右键点击该服务器，选择「授权操作」。先核对命令行权限和可访问的文件夹，再开启接入。
- **轻量 Bash 连接（Lite Bash）**　只需文件读写和命令行时，在「设置 › 轻量 Bash 连接」点「添加轻量 Bash 连接」，将对应系统的命令复制到目标机运行。屏幕控制需使用本机或 Link。
- **Linux 服务器**：建议执行 `sudo loginctl enable-linger <用户>`，避免 SSH 断开后后台服务与托管进程退出。
- **更新**：支持在「设置」内检查与一键更新（桌面应用默认后台预下载新版；服务端稳定版手动更新，开启 Beta 或同步更新后自动跟进）。

## `ir` 命令行

人在终端、Agent 在回合内与外部脚本均使用同一套 `ir` 命令；路由与参数可通过 `ir api help` 逐层查询。

```sh
# 会话与频道调度
ir api help                                                             # 查看接口分类与帮助
ir api channel.list                                                     # 列出目录组与频道
ir api channel.create _data.agent=claude _data.cwd=/@ir/host@<节点>/~/project _data.text="…"     # 新建频道并派活（--wait 等待完成）
ir api message.create channel_id=<id> content="…"                       # 向指定频道发送消息
ir api POST internal/channels/<频道 ID>/members agent=codex nick=codex  # 邀请多个 Agent 加入同一频道
ir api internal/recall q="关键词"                                        # 检索频道历史记录

# 跨节点 / 跨电脑透传
ir sh <电脑>@<节点> -- <命令>                                           # 远端 PTY 执行（Windows：ir cmd / ir ps）
ir cp /@ir/<源电脑>@<节点>/a /@ir/<目标电脑>@<节点>/b                    # 跨节点 / 跨电脑传输文件

# 凭据注入与 GitHub 身份
ir run --secret GITHUB_TOKEN -- gh release list                         # 注入凭据执行并在输出与记录中自动打码
ir github                                                               # 查看当前绑定的 GitHub 身份
```

## 文档

| 主题 | 文档 |
|---|---|
| **上手与运维** | [部署指南](docs/deploy.md) · [公网访问](docs/public.md) |
| **架构与协议** | [术语表](GLOSSARY.md) · [节点与身份](docs/node.md) · [多节点 Link](docs/link.md) · [路由设计](docs/route.md) · [应用接口 (Satori)](docs/satori.md) · [内部接口](docs/api.md) |
| **权限与安全** | [权限与单向 Link](docs/access.md) · [网页层与 Passkey](docs/web.md) · [TOKEN 门与权限](docs/gate.md) |
| **功能与客户端** | [客户端与桌面窗口](docs/app.md) · [频道与角色](docs/channels.md) · [接入别的电脑](docs/exec.md) · [终端与 PTY](docs/term.md) · [语音房间](docs/voice.md) |
| **Windows** | [依赖、安装目录与卸载清理](docs/windows.md) |
| **工程与规范** | [数据库结构与升级约定](docs/schema.md) · [前端设计规范](docs/前端设计规范.md) |

## 许可

[MIT](LICENSE)
