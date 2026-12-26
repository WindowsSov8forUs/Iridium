# Iridium 历史常见问题（仅 `help` 无法解决时查阅）

> **使用规则**：本文件是 `ir` 的兜底排查索引，**仅在 `ir --help`、`ir <cmd> --help`、`ir api help <route|topic|guide>` 与报错正文都无法定位或解决时才查阅**。日常调用不要预读。
>
> **状态标签**：
> - `现行`：当前设计边界或常见误解，照做即可
> - `已修`：历史故障，若仍出现多为节点/客户端版本过旧
> - `待修`：截至 `origin/main`（`e724681a`）仍存在的问题与临时绕行
>
> **来源**：`origin/main`（`e724681a`）的 `changelog/0.2.120–0.3.1.md`、`docs/`、`internal/fault/kinds.go`、提交记录，以及频道内 kumo 反馈记录。

---

## 1. 启动、服务、升级与系统差异

### Q1.1 Linux 退出登录后服务、托管 Agent、隧道全部停止
- **标签**：`现行`
- **原因**：用户未开启 systemd linger。
- **解法**：`loginctl show-user <用户> -p Linger` 检查；非 `yes` 时执行一次 `sudo loginctl enable-linger <用户>`。

### Q1.2 Windows 桌面端打开后，后台服务仍是旧版本或行为异常
- **标签**：`已修`（`#498`、`docs/app.md`）
- **原因**：早期经任务计划程序执行 `ir start` 只重启了运行时，残留了旧服务器进程。
- **解法**：升级到新版桌面端，应用会自动同步二进制并经 `run/server.next` 接管服务器；若仍异常，重跑 `Iridium-Setup-<版本>-<架构>.exe`（不会杀运行中的 holder）。

### Q1.3 Windows 找不到 `iridium.exe` 或更新位置
- **标签**：`现行`（`docs/windows.md`、`6a5e744f`）
- **解法**：
  - `v0.3.1` 及之前是双份 EXE（下载目录的窗口程序 + `%LOCALAPPDATA%\Iridium\iridium.exe` 后台服务），原地替换、`*.prev` / `*.old.<数字>` 留档。
  - 新版安装器统一装到 `%LOCALAPPDATA%\Programs\Iridium`（“为所有用户安装”在 `%ProgramFiles%\Iridium`，以目录内 `.iridium-setup` 为准）；配置在 `%APPDATA%\Iridium`，状态在 `%LOCALAPPDATA%\Iridium\state`，缓存在 `%LOCALAPPDATA%\Iridium\cache` / `WebView2`。
  - 卸载默认保留数据；加 `--purge` 才清除 Iridium 自有数据（不动 Agent 对话记录）。

### Q1.4 macOS 更新覆盖 `Iridium.app` 后，后台反复弹窗“未打开 Iridium.app”
- **标签**：`已修`（`docs/app.md`）
- **原因**：新下载的 `.app` 带系统隔离标记，未经用户打开过一次就被 launchd 拉起。
- **解法**：新版运行时会跳过带隔离标记的程序；手动双击打开一次新版 `Iridium.app` 后再由运行时切换。

### Q1.5 macOS 图标在 Dock 偏大 / 跳动 / 弹 `iridium.prev` 录屏授权 / 服务丢失
- **标签**：`已修`（`dc97b5a3`、`docs/app.md`、`b24cc22f`）
- **原因与现状**：
  - 图标偏大已按 macOS 网格留边重做（1024→824）。
  - ICU 引发后台服务进 Dock 跳动、`iridium.prev` 录屏弹窗、更新时旧服务未退干净导致后台服务丢失，均已在 `dc97b5a3` 修复。
  - 若升级中断导致系统后台服务丢失（崩了不拉起），须人在终端执行 `ir start`（`ir start` 会改开机自启，Agent 不能代跑）。
  - 录屏权限检测与截图现走子进程免重启；若仍缺权限，去应用设置 › 系统授权按授权条完成。

### Q1.6 更新重启时手机端看到 Cloudflare 错误页（502）
- **标签**：`已修`（`docs/public.md`）
- **解法**：新版已在更新重启时交接监听端口与 unix socket（Linux/Mac 原地 exec，Windows `server.next`），两边升到新版即可。

### Q1.7 新装实例监听在哪个端口 / 切监听后冲突
- **标签**：`现行`（`docs/public.md`、`bce8d19d`）
- **解法**：新配置从 `7650` 起取第一个空闲端口；`ir status` 查看实际监听地址；切监听现会等待子进程释放端口，不重启进程。

### Q1.8 Linux 机器内存吃满导致整机卡死十余分钟
- **标签**：`现行`（`30368189`、`7e1a0abf`、`bd20a6d2`）
- **解法**：在 `设置 › Iridium › 为系统预留` 限制 Agent 与托管服务总内存；主机层面若遇内存抖动拖死，可启用内核 Multi-Gen LRU 防卡死开关（`/sys/kernel/mm/lru_gen/min_ttl_ms=1000`，持久化写入 `/etc/tmpfiles.d/lru-min-ttl.conf`）。

---

## 2. 登录、公网访问与 Passkey

### Q2.1 首次登录页按提示跑 `$ ir invite`，进去后没有任何权限且 `setup-token` 消失
- **标签**：`待修`（`origin/main` `82ac3928`）
- **原因**：`gate.html` 默认展示 `ir invite`（无 `--admin`），服务端 `inviteGrant` 默认建 0 权限账号；任意邀请一进入即删除 `setup-token` 且不授 Master。若先用桌面端建过 1 个本机账号再开公网，仍会触发首次登录页但 `ir invite` 会建第二个 0 权限账号。
- **解法**：
  - 尚无账号：改跑 `ir invite --admin`，或直接打开状态目录的 `setup-token`（`~/.local/state/iridium/setup-token`）。
  - 已被锁在 0 权限账号：在宿主机终端运行 `ir master <账号名>`。
  - 已有唯一本机账号：改跑 `ir invite --for <已有账号名>`。

### Q2.2 登录页默认显示「申请账号」，提交后一直「等待批准」且管理员无红点
- **标签**：`待修`（`50697392` 后）
- **原因**：「允许申请」（`public.apply`）默认关闭；关闭时申请不进「请求」、不通知、允许会回 `409 apply_off`，但登录页和桌面端未读取该开关。
- **解法**：管理员到 `设置 › 成员 › 本机 › 允许申请` 查看计数（打开后才可批准，关闭期间只能删除）；或直接用「设置 › 成员 › 邀请」/ `ir invite` 签发一次性链接。

### Q2.3 开了公网或 `0.0.0.0` 后，本机浏览器或 `ssh -L` 也要求登录
- **标签**：`现行`（`docs/public.md`）
- **原因**：为防止无转发头的本地转发器冒充本机绕过 Passkey，除桌面应用外，无 `ir_local` cookie 的请求一律进登录页。
- **解法**：在宿主机终端运行 `ir public`，打开它打印的 2 分钟一次性「本机」链接。

### Q2.4 Cloudflare 隧道检查报「无法区分外网请求」或 `forwarded_unmarked`
- **标签**：`现行`（`docs/public.md`）
- **原因**：前置转发器（如 TCP 模式 frp、socat、`ssh -R`、未开 `forwardfor` 的 HAProxy）保留了 `Host: 127.0.0.1` 且未加转发头。
- **解法**：改用 `ir public cloudflare` 托管隧道，或会附加 `X-Forwarded-For` 的反向代理（Nginx / Caddy / Tailscale Serve）。

### Q2.5 网页上「关闭公网访问 / 停用隧道 / 切监听」置灰，或网页终端报错
- **标签**：`现行`（kumo `#60`、`#73`、`#297`）
- **原因**：防止误断开当前连接。经公网地址访问时禁止关公网/切监听；这台 Iridium 自带网页终端只能查看不能改（`X-Iridium-Term`）。
- **解法**：到宿主机真终端运行 `ir public off` 或 `ir public listen local|all`。

### Q2.6 `http://IP:端口` 登录页没有「申请账号」「添加设备」，也无法绑 Passkey
- **标签**：`现行`（`docs/web.md`）
- **原因**：浏览器在非 HTTPS 且非回环地址下不提供 WebCrypto 和 WebAuthn。
- **解法**：`http://IP:端口` 仅支持邀请链接；需要 Passkey 或网页申请，需配 `https://` 域名（`ir public cloudflare` 或自有反代）。

### Q2.7 登录页来回切「添加设备」报 429「尝试太多次」
- **标签**：`已修`（2026-12-02，`docs/web.md`）
- **现状**：同一标签页复用 `sessionStorage` 请求，单来源超 5 个待批顶掉最旧的，不计失败；真正限速为 10 分钟 20 次失败（IPv6 按 `/64`）。若触发，等 10 分钟或换来源网络。

### Q2.8 「添加设备」报 `wrong_number` 或 `added_device`
- **标签**：`现行`（`docs/web.md`）
- **解法**：数字选错会直接拒绝该请求（`403 wrong_number`），须重新发起；由「添加设备」方式进来的浏览器不能再批准别的设备（`403 added_device`），请改用 Passkey 或签发登录的设备批准。签发链接不再提供二维码。

### Q2.9 退出本机登录后登不回去 / 登录频繁失效 / 临时断网被登出
- **标签**：`已修`（`0.2.121`、`0.2.122`、`#253`）
- **解法**：确认已升级；现设备密钥续期遇到临时断网会重试。到期设备可由管理员在 `设置 › 成员 › 登录设备` 点续签 180 天（未绑定密钥的临时会话会回 `422 unbound_device`，需重新签发或用 Passkey）。

### Q2.10 账号设备全丢怎么找回
- **标签**：`现行`（`docs/web.md`）
- **解法**：普通成员由 Master 在 `设置 › 成员` 对应卡片点「签发链接」（10 分钟一次性，不能给自己签发）；Master 自己丢号在宿主机终端运行 `ir login link <登录名>`。

---

## 3. Link 跨节点互联

### Q3.1 报 `peer_old` 或 `here_old`（版本过旧）
- **标签**：`现行`（`docs/link.md`、`docs/faults.md`）
- **原因**：Link 会话连接核对协议版本 `wire`（`0.2.126`、`0.2.127`、`0.3.0` 都曾升级不兼容）。
- **解法**：把两端都升到最新版本；可在 Link 页开「同步更新」让两边一起升。

### Q3.2 报 `node_sessions_down` 或 Link 半断后长时间卡住
- **标签**：`已修`（`0.2.126`、`docs/link.md`）
- **原因**：Link 已连但会话 WebSocket 断开或对方响应过慢（30s ping / 15s pong）。
- **解法**：检查对端网络与版本；若为 `node_unanswered`（504），表示请求已发出但断前未回，**可能已执行**，重试前先查状态。

### Q3.3 报 `fourth_hop_refused`（403）
- **标签**：`现行`（`docs/link.md`）
- **原因**：Link 调用链最多经过 3 个 Iridium 节点（2 跳，如 A → B → C），第 4 跳会被拒。
- **解法**：在目标节点与调用方之间直连一条 Link，缩短跳数。

### Q3.4 Link 配对时点了「给予管理权限」，对方仍看不到群组或用不了 Harness
- **标签**：`现行`（`2a387123`、`eade5938`、`docs/access.md`）
- **原因**：管理权限（Admin）不再附带群组和 Harness。
- **解法**：提供方管理员在 `设置 › 成员 › 来自 <对方> 的成员` 逐人授权，或设置最上方的「默认配置」（`<对方>/*`，不含管理员）。

### Q3.5 在对方频道里 `@` 本机 Agent 没反应，或提示未加入频道
- **标签**：`现行`（`0.2.127`）
- **解法**：跨节点不能 `@` 未加入频道的 Agent；先邀请该 Agent 加入频道，再 `@`。

### Q3.6 经 Link 叫起的本机 Agent 权限/终端/GitHub 身份丢失
- **标签**：`已修`（`0.3.1`、`211b7fd6`、`b.8668d4a`）
- **原因**：旧版跨节点唤醒或中断恢复时误用节点身份或丢失发起方。
- **解法**：两端均升到 `>= 0.3.1`（涉及跨 Link 设置与绑定账号归属需到 `b.8668d4a` 或更新）。

### Q3.7 容器重启后变成全新的 Iridium 节点
- **标签**：`现行`（`internal/irhelp/guide.md`）
- **解法**：必须持久化挂载状态目录。容器内无浏览器登录时，可用 `ir link <主节点地址> --share --member` 主动发起配对，再在主节点接受。

### Q3.8 Link 确认页没有配对码
- **标签**：`现行`（`internal/irhelp/guide.md`）
- **解法**：打开 `<对方>/_ir/link?code=…` 会直接走应用内确认；若对方管理员在 `设置 › 请求` 里看到无码待办，属正常入口。

---

## 4. 权限、403、Bot、凭据与 GitHub

### Q4.1 遇到 403 不知道缺什么权限
- **标签**：`现行`（`docs/access.md`）
- **解法**：直接读 403 的 `message`——现统一写明被拒操作、缺的权限/规则、当前调用者身份，以及谁能在哪一页授予（Agent 收到 403 时停下汇报并等待，勿绕路）。

### Q4.2 Bot 收不到频道消息、叫不醒 Agent 或读不到工具记录
- **标签**：`现行`（`docs/satori.md`、`docs/access.md`、`b.fc852a1`）
- **解法**：
  - Bot 必须显式列在频道 `people`（`<节点>/bot:<ID>`，`*` 不匹配）。
  - 权限随创建者走；历史无创建者的旧 Bot（无 `Owner`）须重新接入一次。
  - `b.fc852a1` 起 Bot 可读所在频道 Agent 的完整工具记录（只读、凭据打码），但事件仍只推摘要，客户端需按消息位置主动拉取。

### Q4.3 新建/连接 Bot 时页面置灰或找不到旧命令 `ir pair`
- **标签**：`已修`（`c210a9ad`）
- **解法**：现统一用 `ir bot`（`ir bot --help`），取代 `ir pair`；批准卡支持当场新建 Bot 并加入频道。

### Q4.4 Agent 调 GitHub 报 `409` 或 `403`
- **标签**：`现行`（`internal/irhelp/guide.md`）
- **解法**：当前回合权限持有者共绑定 ≥2 个 GitHub 账号时回 `409`，指定 `IR_GITHUB_USER=<名字或@login>` 再跑；所有持有者被撤权回 `403`；禁止运行 `gh auth login`。

### Q4.5 不想把密码/API Key 贴进聊天
- **标签**：`现行`（`docs/deploy.md`、`internal/irhelp/guide.md`）
- **解法**：在 `设置 › 凭据` 或 `<button type="secret" name="NAME" note="…">` 保存，执行时用 `ir run --secret NAME -- <命令>`（支持 `{{NAME}}`、`{{file:NAME}}` 与环境变量）；输出（含 base64/URL 编码）自动打码成 `[secret:NAME]`。

---

## 5. 轻量 Bash 连接、`ir sh`、`ir cp` 与跨机文件

### Q5.1 电脑接入后，文件管理器找不到或无法在上面新建群组
- **标签**：`现行`（`docs/exec.md`）
- **原因**：2026-12-08 起不再自动创建远端群组，且个人电脑只归配对账号。
- **解法**：桌面端右键服务器「授权操作」勾选文件夹与终端；或在 `设置 › 电脑 › 共享给` 授予成员。群组需手动新建。

### Q5.2 接入脚本报 `bad_code` 或依赖缺失
- **标签**：`现行`（`docs/exec.md`）
- **解法**：接入码 10 分钟有效、仅用一次，重新复制命令即可；macOS/Linux 需要 Python 3，Windows 需要 PowerShell。

### Q5.3 `ir sh` 命令里的 `$变量` 被提前展开，或含远端路径被拒绝
- **标签**：`已修`（`6aa9e79f`、`c219baa2`）
- **原因**：systemd 258+ 的 `systemd-run --scope` 默认展开 `$`；旧路径校验误拦了远端参数。升级到新版即可。

### Q5.4 Windows 跑 `ir sh` 失败或报 `line_too_long` / `use_cmd_or_ps`
- **标签**：`现行`（`internal/fault/kinds.go`、`docs/exec.md`）
- **解法**：新版 `connect.ps1` 会装自带 bash；若对端无 bash，改用 `ir ps` 或 `ir cmd`；超 Windows 命令行长度限制（`line_too_long`）时改用脚本文件或 stdin。

### Q5.5 远端路径报 `no_such_computer` / `no_such_node`
- **标签**：`现行`（`internal/irhelp/api.txt`）
- **解法**：统一写作 `/@ir/host@<node>/<path>` 或 `/@ir/<连接名>@<node>/<path>`，家目录用 `~`，Windows 盘符写 `/C/`；不要用裸相对路径指远端。

### Q5.6 跨机编辑报 `outside` / `system_denied` / `no_shell` / Claude 改不了 `/@ir/`
- **标签**：`现行`（`internal/fault/kinds.go`、`4ea863f3`）
- **解法**：
  - `outside`：路径不在授权根目录内，去连接设置加目录。
  - `system_denied`：目标机操作系统文件权限拒绝。
  - `no_shell`：连接关闭了命令行权限（仍可读写已授权文件）。
  - Claude 原生 Edit/Write 只看本机磁盘；操作 `/@ir/` 必须用 `ir` 的 read/edit/write 或 `ir cp`。

### Q5.7 慢网下 `ir cp` 断线
- **标签**：`已修`（`0.2.126`、4 MB 分片传输）
- **解法**：两端升到新版；传输报 `file_changed` 说明源文件在附加后被修改或删除，重新附加即可。

---

## 6. Agent 运行、频道与协作

### Q6.1 新实例无可用 Agent 时发消息没反应，或装了 pi 但未登录却静默失败
- **标签**：`待修`（Hidenori 正在按 `#28` 处理）
- **原因**：旧行为只检查安装未检查登录；pi 未登录拒收消息时回合未开始，错误只进日志。
- **解法**：先查 `GET internal/agents` 与本机 CLI 登录状态，在终端运行对应命令登录：`claude auth login`、`codex login`、`pi auth login`。

### Q6.2 在频道里 `@` 另一个 Agent 没反应
- **标签**：`现行`（`0.3.0`、`docs/channels.md`）
- **原因**：纯文本 `@名字`（以及代码、引用里的）在 Agent 之间不会唤醒对方；若目标正在运行或等待，会排队。
- **解法**：Agent 交接必须写 `<at name="…"/>`（重名加 `platform="…"`）。

### Q6.3 `agy` 回复出现 `⚠ agent executor error` 后整个频道静默卡死
- **标签**：`待修`（截至 `e724681a`，Satoe 正在跟进 `#9`）
- **原因**：`agy` 把执行错误当普通文本回复发出，未触发失败通知也未回叫派活方。
- **解法**：人工重新 `@` 或换模型重试。

### Q6.4 OpenCode 找不到、旧配置里不显示或查不到 Go 额度
- **标签**：`现行`（`README.md`）
- **解法**：确认 `opencode acp` 在 `PATH`（不在则在 `config.json` 的 `programs.opencode` 填绝对路径）；Homebrew 安装用 `brew install opencode`（不要用 `opencode-ai`）；旧配置需在控制台「Agent 驱动」里手动勾选 OpenCode。

### Q6.5 调 `message.*` / `channel.update` 报 `no_such_channel`（422）
- **标签**：`现行`（2026-12-06，`docs/satori.md`）
- **原因**：会话不再是频道。
- **解法**：改会话用 `PATCH /v1/internal/sessions/{id}`，不要对会话 ID 调 `channel.*` 或 `message.*`。

### Q6.6 改名报 `named`（409）/ 调用报 `no_desktop`（409）
- **标签**：`现行`（`internal/fault/kinds.go`）
- **解法**：`named` 表示人已手动起名，Agent 不允许覆盖；`no_desktop` 表示当前未连上 DSH Desktop。

### Q6.7 更新重启后长任务未接续 / 长时间运行变卡或内存高 / 附件失效
- **标签**：`已修`（`0.2.122`、`0.2.125`、`#273`、`#308`、`#313`）
- **解法**：确保为新版；注意空闲 Agent 默认 30 分钟后回收（`0.3.0`）。

---

## 7. ICU 桌面控制

### Q7.1 macOS 点击无反应或截图黑屏
- **标签**：`现行`（`docs/cu.md`）
- **解法**：去应用设置 › 系统授权补齐「设备控制和数据访问」（辅助功能）和「录屏」。注意 2026-08 之前的 Flutter 引擎窗口被全遮挡时，后台激活无法恢复出帧（回报 `covered=true`），需露出窗口或移到虚拟屏。

### Q7.2 Windows 管理员窗口点不了 / 实时键盘快捷键无效
- **标签**：`现行`（`docs/cu.md`）
- **原因**：UAC/UIPI 禁止普通进程控制高完整性窗口；读取实时硬件键盘状态的程序不做 DLL Hook。
- **解法**：遇 UAC 需用户手动或改用同权限窗口；需真实 `SendInput` 时在 RDP 会话中运行。

### Q7.3 Linux Wayland 下非无障碍像素拖动报错
- **标签**：`现行`（`docs/cu.md`）
- **原因**：GNOME / KDE 非 headless 桌面不调用 `libei`，避免抢占用户主光标 `seat0`。
- **解法**：改用 AT-SPI2 可达控件，或在 X11 / VNC 会话中运行。

### Q7.4 模型不相信 ICU 点击，改为自己估算坐标
- **标签**：`现行`（`0a31167d #30`、`e724681a`）
- **解法**：优先使用 ICU 提供的标记/元素点击，必要时用 `ir icu record start | stop` 录屏核对真实指针位置。

---

## 8. 存储、前端与通用排查

### Q8.1 磁盘或 SQLite 越来越大
- **标签**：`现行`（`internal/irhelp/guide.md`）
- **原因**：自动维护仅轮转旧备份（迁移后留 2 份、定期维护最多留 3 份）并清理过期临时备份、日志、堆栈与超 90 天额度记录；附件、归档会话和库内冗余行不会自动删除。
- **解法**：在 `设置 › 服务器存储` 先只读分析生成 15 分钟有效快照，按安全项勾选清理；或让 Agent 调 `ir api POST internal/storage action=scan days:=30 keep:=3` 汇总后由人确认。压缩门槛见 `ir api help storage`。

### Q8.2 前端偶现旧版缓存、白屏、跳动或手机复制异常
- **标签**：`已修`（`0.2.123`、`#278`、`9809b1ea`、`0171667b`）
- **解法**：先强刷或升级到新版；确认不是断线/更新中（`node_updating`）再报问题。
