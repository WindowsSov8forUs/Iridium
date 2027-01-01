# 执行端

“执行端”是协议名（exec）。接入方称为**电脑**，每个接入程序是电脑上的一条**连接**（`GLOSSARY.md`）。

另一台机器（Windows、Mac、Linux）跑一个**执行端**：替这边启动 agent 进程、转发它的输入输出、读写文件。会话还是这边托管，网页、驱动、记录解析、卡片全部照旧。第一个实现是 dsh 插件 `dsh-remote-iridium`（2026-11-08 定）；第二个是 Iridium 二进制自己的 `ir join <地址>`（Linux、Mac）；第三个是单独的小程序 `ir-computer <地址>`（Windows、Mac、Linux，2026-11-13），2026-11-22 起由 `ir` 本身取代（现在是网页给的那一行，或 `iridium computer join <地址>`，见“安装”）。接入的电脑只提供文件与命令行，远端节点上的 agent 经 `docs/link.md` 接入。

**2026-12-04 起（kumo）**：agent 只由它所在那台机器上的 Iridium 驱动。接入的电脑只有文件和命令行：握手里报的 agent 不收，能力只留 `run`、`grant`、分块写，它发来的事件（`desktop.*`、`session.attach`）不处理（`internal/remote/hub.go`）。下面讲在那边跑 agent 的部分（镜像、进程、问模型、远端工作区、远端 DSH、挂元素、通道、远端的 ir）现在只用于本机的门（`ServeLocal`：这台电脑上的 DSH Desktop 用执行端协议接进来），别的电脑上不再发生。以前在别的电脑上跑过的会话照旧列着、能读，不能再启动；别的 Iridium 上的 agent 经 Link 用（`docs/link.md`）。

执行端不懂会话、历史、审批，也不懂 agent 的协议：会话归这边托管，agent 的协议由这边现有的驱动讲。这边断开时，那边的回合照样跑完；断开期间不能发话、不能答审批。

## 镜像

托管进程（`internal/hold`）只用文件：`in` 管道、追加写的 `out.log`、`exit`。执行端在它那边原样维护这几样，这边的托管目录里放一份**按字节一致的镜像**：

- `out.log`：这边从镜像的大小开始要，执行端从那个偏移量推，只推整行；一行超过 1 MiB（base64 的图片）时分段推，每段在完整字符处断开。断线、这边重启都从镜像大小接着要，不丢不重。
- 输入：这边照旧写 `in` 管道；读管道的是这边的转发，按 `in.log` 的偏移量做序号发过去，执行端按序号去重。
- `exit`：执行端报了才写。
- agent 的对话记录：也是追加写的文件，镜像在托管目录的 `remote/` 下，按大小和开头 4KB 的哈希核对，对不上（改写过、迁移过格式）就整份重取。

所以会话这一层只换“谁启动托管进程”（`platform.Launcher`）和“记录在哪”，读写都还是本地文件。记录以那边的磁盘为准，镜像只是缓存。

## 连接

- 执行端主动连 `wss://<Iridium>/v1/internal/exec`（dsh 插件只接受 https，或到本机、内网地址的 http：公网的明文 http 拒绝），头 `Authorization: Bearer <TOKEN>`。电脑用自己的 TOKEN 接入（不代表任何人，见 `docs/gate.md`）。
- 配对（用户，2026-11-08）：插件里只有服务器地址，没有 TOKEN，人人同一个包。第一次不带 TOKEN 连 `/v1/internal/pair`（门外不用登录的口，什么也不给），报机器名、系统、装了哪些 agent，两边显示同一个 4 位配对码；网页弹确认卡片“home-pc 请求接入（Windows · dsh 0.2.2）”，带 Passkey 的面板点允许后，TOKEN 经这条连接发给执行端，它存起来以后自己用。限速，同时最多几个待批，10 分钟没人管作废。插件和 `ir join` 用同一个口：`POST /v1/internal/pair` 带握手内容（同 `hello` 的 `name`、`os`、`arch`、`program`、`shell`；dsh 插件报旧的 `noShell`、`agentShell`，照 `agentShell && !noShell` 换成 `shell`；卡片据此写能否执行命令），回 `{code, request}`；再轮询 `GET /v1/internal/pair/<request>`，等到允许（拿 TOKEN）或拒绝。不带 agent 的应用也用它（`ir bot`），见 `api.md`。配对一直开着，没有开关（kumo，2026-12-02）；待批的太多时对方收到 403 `too_many_pending`，过一会儿再申请。名字由申请方定（kumo，2026-12-06）：已被占用当即 409 `name_taken`，不出卡，卡上也不能改名；每次允许都是新的一台。
- 接入是单向的（用户，2026-11-08）：批准的一方能用申请方的 agent 和文件；反过来要对方也申请一次。
- 一个 TOKEN 同时只有一条连接，新连上的顶掉旧的。
- 断了执行端自己重连，退避 1 秒起、最多 30 秒。断开期间它启动的进程照跑，输出照写盘。
- 连接状态（2026-12-04，kumo：电脑上显示已连接，服务端说不在线）：电脑端每次断开说一行“已断开 <地址>：<原因>”（之前只在连上时说“已连接”，断了不说，应用的菜单一直停在“已连接”），连回来再说“已连接”；应用菜单和小窗口里显示“已断开”。握手（`hello`）得到回答才算连上（之前拨通就算）；`hello` 40 秒没回答就断开重拨。
- 心跳（用户，2026-11-08）：两边每 25 秒发一次事件 `{"event":"ping"}`（不用回），免得 Cloudflare 这类代理把闲着的连接切掉（约 100 秒）；对方发过 ping、之后 70 秒什么都没收到，就断开重连。从不发 ping 的旧版对方不因为安静被断。这边还用 WebSocket 的 ping 量往返时间，网页上机器名后的灯（顶上的切换和它的菜单里）：绿，慢（超过 300 ms）或刚断开为黄，断开超过 10 秒为红。断开 10 秒内连回来，网页不显示“已断开”；`ir sh` 遇到刚断开的机器先等最多 10 秒。
- 多个 Iridium（用户，2026-11-08）：执行端的 TOKEN 和托管进程按 Iridium 分开放，目录名是它的主机和端口（`ir.kumo.ltd`、`127.0.0.1-7811`，`ir computer`、dsh 插件、开发脚本都照这个）。换到另一个 Iridium 再换回来，原来的 TOKEN 还在，不用重新配对；那边的 Bot 被移除了（连接被拒，401/403）才删掉 TOKEN 重新申请。同一个 Iridium 只跑一份（加锁）：同一个 TOKEN 的新连接会顶掉旧的，两份会互相顶。Bot 被移除时，这边立刻断开它的连接（`Hub.Drop`），不等它下次连。
- 终端里的 `ir`（聊天）连别的 Iridium：不再用电脑的 TOKEN（kumo，2026-12-04 撤掉），走设备登录 `ir login <地址>`，见 `docs/web.md`“命令行”。电脑的 TOKEN 只连执行端。
- 不睡（用户，2026-11-08）：macOS 上执行端手上有进程在跑时，每 30 秒起一次 `caffeinate -i -t 60`，挡住闲置睡眠（挡不住合盖）；都跑完了就照常睡。
- 帧是 JSON 文本，一帧一个：
  - 请求 `{"id":7,"method":"hold.start","params":{…}}`，两边都能发。
  - 回答 `{"id":7,"result":{…}}` 或 `{"id":7,"error":{"code":"denied","message":"…"}}`。
  - 事件 `{"event":"out","params":{…}}`，只由执行端发（心跳的 `ping` 除外）。
- 错误码：`not_found`、`exists`、`denied`、`no_permission`、`bad_request`、`unsupported`、`failed`。`denied` 是执行端允许的目录不让，`no_permission` 是系统的文件权限不让（`fs.mkdir`，2026-11-30；旧执行端报成 `failed`，这边按错误文字认）。

## 握手（必需）

执行端连上先发 `hello`（请求），这边回 `{"name": "<终端名>"}`：

```json
{"protocol": 1, "program": "dsh-iridium 0.1.0",
 "os": "windows", "arch": "x64", "home": "C:\\Users\\kumo", "sep": "\\",
 "env": ["PATH=…", "…"],
 "agents": [{"agent": "dsh", "argv": ["C:\\…\\node.exe", "C:\\…\\dsh\\lib\\bin.js"],
             "scope": "C:\\…\\dsh\\node_modules\\@deepseek-ai", "version": "0.2.2-rc.1",
             "home": "C:\\Users\\kumo\\.dsh"}],
 "holds": [{"hold": "h_…", "outSize": 48211, "exit": null}]}
```

- `os`：`windows`、`darwin`、`linux`。`sep`：路径分隔符。
- `env`：执行端自己的环境。这边以它为底，按驱动的规则增删，启动时整份发过去。密钥不出那台机器（2026-11-08）：名字像密钥的（含 `KEY`、`TOKEN`、`SECRET`、`PASSW`、`CREDENTIAL`、`COOKIE`、`AUTH`、`SESSION`、`PRIVATE`，或以 `DEEPSEEK_`、`ANTHROPIC_`、`OPENAI_`、`AWS_`、`AZURE_`、`GOOGLE_`、`GH_`、`GITHUB_`、`NPM_`、`HF_` 开头）值换成占位 `(secret kept at the executor)`；`hold.start` 的 `env` 里值仍是占位的，执行端换回本机的值（本机没有就去掉）。这边设的值照用。执行端自己的 `IRIDIUM_SESSION`、`IRIDIUM_SOCKET`、`IRIDIUM_CONFIG`、`IRIDIUM_URL`、`IRIDIUM_TOKEN`（给它本机 Iridium 的）不报，子进程只拿到这边设的。旧执行端照旧报全值。
- `scratch`：执行端自己的一个目录，这边往里写启动用的文件（dsh 的 `--patch`）。
- `agents`：装了哪些 agent、怎么启动（`argv` 是程序部分，驱动接着加参数）。dsh 直接给 `node` 和 `bin.js`，不经 `.cmd`；`scope` 是它的 `@deepseek-ai` 包目录（这边从里面读预设），`home` 是 `DSH_HOME`。dsh 低于 0.2.2 不给开。Codex 给 `codex` 本身（npm 装的给 `node` 和 `codex.js`），不给 `home`：这边看那边环境里的 `CODEX_HOME`。
- `holds`：它手上全部进程（`{hold, outSize, inSeq, exit}`，`inSeq` 是写进去的最后一行的序号）。这边据此对账：哪些还在跑、输入从哪儿续；这边起过、它却没有的，算进程没了。
- `shell`（2026-11-10）：命令行开关，主人定，默认开（kumo，2026-11-18；此前默认关、`--shell` 才开，`--shell` 照收、不起作用），接入后在那台电脑的详情里关。开着：网页上的人（`$`）和这边 agent 的 `ir sh` 都能在那台机器上执行命令；关着：只启动自己的 agent，`hold.start` 的 `argv` 必须以某个 agent 的 `argv` 开头，否则报 `denied`，`run` 也报 `denied`。v0.2.0 起的执行端和 dsh 插件都报 `shell`；hello 里旧的 `noShell`、`agentShell` 不再看，也不再报（v0.2.109）。
- `roots`（2026-11-17）：可访问的文件夹（那边的完整路径），有 `grant` 能力的执行端才报；不报为不知道。
- `machineId`（2026-11-10）：这台电脑标识的哈希（Linux `/etc/machine-id`，Mac `IOPlatformUUID`，Windows `MachineGuid`；`sha256("iridium machine " + 标识)` 的前 16 字节，hex）。和这边自己的一样，就是主机上的应用：去掉它报的 agent（主机的 agent 只归主机），连接照收。环境变量 `IRIDIUM_MACHINE_ID` 换掉标识（测试、和主实例在同一台电脑的 ir-test 用；`none` 表示没有）。只防误操作，不防伪造。
- `caps`（2026-11-09）：会讲的可选部分。`dsh.inproc`：进程内运行并支持预设查询（`agent.presets` 为调用方法，见“dsh 插件”）；`session.attach`：发事件 `session.attach`、收事件 `session.button`（见“挂元素”）。dsh 插件报这些能力；没有的就没有对应功能，旧名（`held.features`）不再认。`run`（2026-11-10）：见“命令”；`ir join`、exec-mini 报，dsh 插件不报。`term`（2026-12-04）：见“终端”；Linux、macOS 的执行端报，Windows 不报。

**接入就是让这边能在那台机器上以那个账户运行程序。** `hold.start` 的 `argv` 由这边定，执行端不加限制（`shell` 关着时除外）；`roots` 只管文件读写，管不住进程。所以同不同意由那台机器的主人决定：装插件、跑 `ir join` 就是同意；不想让这边执行命令，就带 `--no-shell`；只开放部分文件夹，带 `--roots`。默认两样都不限（kumo，2026-11-18：这边和那台电脑是同一个人的，默认的限制只是添堵），凭据文件照旧不给（见“文件”）。

## 放开（`grant`，2026-11-17）

起因：Mac 上 `curl …/join | sh` 不带参数，家目录外的路径和命令行都被拒，只有 agent 看到一行 `denied`，人哪里都看不到，网页上也改不了（用户，2026-11-17）。

- 执行端拒绝时在自己终端打一行（同一件事一分钟一次）：`已拒绝访问 /Applications/…：不在可访问的文件夹内`、`已拒绝执行命令（agent「…」）：命令行未开`（agent 的名字，`Shown`；2026-12-08 前是会话的标题，可能是第一句话）；第一次再打一行怎么放开。连上时打一行现状：`可访问 ~；命令行未开`。
- agent 的请求被拒（`fs.*` 返回 `denied`，或命令行关着的 `no_shell`），它的会话里出一张卡（需要 `computer_grant`，2026-12-07 前叫 `machine_grant`：`computer`、`shell` 或 `path`；`path` 是被拒路径所在的文件夹，`fs.list`、`fs.mkdir` 是它本身）。同一会话同一件事只出一张。电脑归主人（kumo，2026-12-08：谁叫的给谁）：谁的回合都出卡，只有主人看得到、能放开或拒绝（主机和别的管理者都不行；kumo #1894，2026-12-06：弹出给我审批就行），agent 读到的都一样。没有主人的电脑谁都不能用（kumo #4755），不到执行端，不出卡。别的 Iridium 经 Link 跑的 agent 在这边叫起的一轮里同样算叫它的人（2026-12-09，`link.md`“用叫它的人的电脑”）；跨 Link 干活的 agent 只用 Link 里的主机和这一轮的人在他那边的电脑，这边接入的电脑不给（kumo，2026-12-09，#4334）。命令行被拒时这边还发事件 `denied` `{what: "shell", by}` 给执行端，让它在终端里打出来。
- 卡上点“放开”，或设置里这台电脑的页面（开启/关闭命令行、开放文件夹，`POST /v1/internal/computers/{id}/grant {shell?, roots?}`），这边调执行端的 `grant` `{shell?, roots?, by}`。比现有更宽的，执行端在终端里问 `<by> 请求开启命令行，访问 /x。允许？[y/N]`（读 `/dev/tty`，Windows `CONIN$`；80 秒没回答算拒绝），y 才生效；关命令行不问。回 `{shell, roots}`，这边据此改记下的握手，网页随之更新。拒绝回 `denied`，卡片结果为 denied，路由回 403 `declined`；没有 `grant` 能力的旧执行端回 422 `no_grant`。
- 设置里这台电脑的“目录”整组定下文件夹（`roots` 带 `only: true`，空即全部文件夹；kumo，2026-12-08）：收窄不问；更宽的（加一个文件夹、回到全部）照上面在那台电脑上问，拒了的那项不生效。执行端握手带 `grant.only` 能力；没有的旧执行端只能加文件夹（这边改成加的那几个），收窄回 422 `no_grant`。改了的（放开或收窄、关命令行）都告诉执行端的主人记下（桌面应用写进它的设置）。电脑的主人和管理者在页面上都能按这些键，那台电脑没连上时按了回 409 `offline`。
- 默认已全开，只有带了 `--roots`、`--no-shell` 的执行端才有可放开的。放开只在这次运行中有效，不写盘；重新运行按命令行参数来。主人定的规矩不变：这边只能请求，确认在那台电脑上。

## 进程（必需）

`hold` 是这边定的 ID（会话 ID 加进程序号），执行端照用。

| 请求 | 参数 → 回答 | 要求 |
|---|---|---|
| `hold.start` | `{hold, argv, env, cwd, stopGraceMs}` → `{pid}` | 幂等：已有就回现状。程序起不来报 `exit`，码 127 |
| `hold.write` | `{hold, seq, line}` → `{outSize}` | 写一行进 stdin（补 `\n`）。`seq` 不大于已写的就跳过 |
| `hold.tail` | `{hold, from}` → `{}` | 从字节偏移 `from` 推 `out` 事件，跟着往下推；进程结束且推完后推 `exit`。再发一次换起点（旧的停） |
| `hold.stop` | `{hold}` → `{}` | 关 stdin，等 `stopGraceMs`，还在就结束整棵进程树 |
| `hold.kill` | `{hold}` → `{}` | 立刻结束整棵进程树 |
| `hold.forget` | `{hold}` → `{}` | 删它的文件。这边拿到 `exit` 并写进镜像之后才发 |

| 事件 | 参数 |
|---|---|
| `out` | `{hold, off, data}`：`off` 是 `data` 第一个字节在 `out.log` 的偏移，`data` 是若干整行（UTF-8 文本） |
| `exit` | `{hold, from, code, signal, errTail}`：同 `hold.Exit`，`errTail` 是 stderr 的最后约 2KB（显示错误用）；进程被执行端自己的退出带走时 `from` 是 `holder` |

- stdout 原样追加到它那边的 `out.log`，stderr 另存（这边要时用 `fs.read` 读）。
- 执行端自己退出时，它启动的进程跟着结束（管道断了）。这边当作崩溃，等下一条消息再拉起。

## 命令（可选，`run`，2026-11-10）

agent 的 `ir sh`：每条命令一个新进程，不经托管进程，不写文件，边跑边推回。执行端在 `caps` 里报 `run` 才用；没报的（dsh 插件、旧执行端）照旧当一个托管进程（`sh-<ID>`）跑，这边轮询它的输出。网页上的 `$` 仍走托管进程。

| 请求 | 参数 → 回答 |
|---|---|
| `run` | `{run, line, cwd?, env?, shell?}` → `{}`：`run` 是这边定的 ID；`line` 交给那边的 shell（`/bin/sh -c`，Windows `cmd.exe /d /s /c`；Windows 上 `shell` 为 `sh` 时交给执行端自己的 bash（`caps` 里报 `run.sh`），为 `ps` 时交给 PowerShell，见 `docs/term.md`，执行端在 `caps` 里报 `run.ps` 才认，2026-12-08）；`cwd` 不给是家目录；`env` 同 `hold.start`（占位的密钥换回本机的值），不给用执行端自己的环境（去掉 `IRIDIUM_*`）。`shell` 关着报 `denied`，ID 重了报 `exists` |
| `run.stop` | `{run}` → `{}`：TERM 整棵进程树，2 秒后还在就 KILL；已结束的不报错 |

| 事件 | 参数 |
|---|---|
| `run.out` | `{run, data, err?}`：写出的内容，来多少推多少（UTF-8，不切开字符）；`err` 为真是 stderr |
| `run.exit` | `{run, code, signal?, error?}`，最后一条：退出码，或结束它的信号（不带 `SIG`）；起不来时 `code` 是 127，`error` 说原因 |

- 连接断了，执行端结束这条连接要的全部命令；这边告诉 `ir sh` 连接断了、命令已停。
- 进程退出后它留在后台、还占着输出的（`x &`），2 秒后一起结束。
- 这边：开不了终端的电脑（Windows，没有 `term` 的旧执行端），`POST /v1/internal/terms/run` 经 `run` 跑到结束再回（`runPlain`）；调用者断开就 `run.stop`。旧的 `POST /v1/internal/computers/{id}/shell` 2026-12-07 起回 410，后来删了。

## 终端（可选，`term`，2026-12-04）

一个伪终端里跑一个程序，归执行端：连接断了照跑，连回来接上（`docs/term.md`）。有 `term` 的电脑上 `ir sh` 走这里，不走 `run`。`shell` 关着一律 `denied`；关掉时已开的全部结束。

| 请求 | 参数 → 回答 |
|---|---|
| `term.open` | `{term, line?, cwd?, cols, rows, agent?, meta?}` → `{}`：`term` 是这边定的编号；`line` 给了是 `/bin/sh -c line`，不给是登录 shell（`$SHELL -l`）；`agent` 为真时环境里加 `PAGER=cat` 等；`meta` 原样存着，`term.list` 里还回来（这边重启后靠它知道是谁开的）。开了就听它的事件 |
| `term.in` | `{term, data}` → `{}`：键入的字节（base64） |
| `term.resize` | `{term, cols, rows}` → `{}` |
| `term.close` | `{term}` → `{}`：先挂断（SIGHUP），2 秒后还在就 KILL |
| `term.attach` | `{term, from}` → `{}`：这条连接从此听它；先补发 `from` 之后还留着的输出，已结束的再补 `term.exit` |
| `term.list` | → `{terms: [{term, line?, cwd?, cols, rows, agent?, meta?, started, base, end, exit?}]}`：那边的终端，结束的留十分钟；`base`、`end` 是还留着的输出的起止偏移 |

| 事件 | 参数 |
|---|---|
| `term.out` | `{term, at, data}`：程序写的字节（base64，可能切在字符中间），`at` 是它在全部输出里的偏移 |
| `term.exit` | `{term, code, signal?, error?}`，最后一条 |

- 每个终端留最后 1 MB 输出；`term.attach` 的 `from` 比 `base` 小时从 `base` 补起，这边告诉网页中间缺了一段。
- 执行端退出，它的终端全部结束。

## 文件（必需）

路径都是那边的绝对路径，这边当不透明字符串，只用握手给的 `sep` 拼接。

| 请求 | 参数 → 回答 |
|---|---|
| `fs.stat` | `{path}` → `{size, mtime, type, head?}`；`type`：`file`、`dir`、`link`、`other`；带 `"head": 4096` 时回开头那么多字节的 sha256 |
| `fs.list` | `{path}` → `{entries: [{name, size, mtime, type}]}`，只列一层 |
| `fs.read` | `{path, offset, length}` → `{data}`，`data` 是 base64，一次最多 4MB |
| `fs.write` | `{path, data, sha256, replace}` → `{}`；先写临时文件，核对后原子改名；`replace` 为假且已有就 `exists` |
| `fs.mkdir` | `{path}` → `{}`，连父目录一起建；系统不让报 `no_permission`，挡着的是文件报 `exists` |
| `fs.write.part` | `{path, upload, offset, data}` → `{}`（2026-11-30，`caps` 报 `fs.write.part` 才用）：一块（最多 4MB）写进目标旁边的隐藏分片 `.<名字>.<upload>.part`；`upload` 是这边生成的 16–64 位十六进制；`offset` 为 0 时新开，否则必须等于分片现有大小，不对报 `bad_request` |
| `fs.write.done` | `{path, upload, sha256, replace}` → `{}`：分片整体核对 sha256（不对就删掉分片、报 `bad_request`），再放到 `path`：`replace` 为假时用硬链接放进去、不覆盖，已有报 `exists`（不支持硬链接的文件系统先看一眼再改名） |
| `fs.write.drop` | `{path, upload}` → `{}`：删掉分片（拷贝中断时这边发） |
| 写的范围 | `fs.write`、`fs.write.part`、`fs.write.done`、`fs.mkdir` 可带 `scope`（2026-12-09，`caps` 报 `fs.write.scope` 才用）：同读的 `scope`，路径解析后要在其中一个目录里，不在报 `denied`。没有这个能力的旧执行端，带范围的写（Link 共享的组在电脑上的文件夹）不发，直接拒绝 |

- 允许的目录由执行端自己配，先解析符号链接再比。握手里 agent 的 `scope`（dsh 的包目录）另外可读、不可写（2026-11-18）：这边要从里面读预设才能起 dsh，它常在允许的目录之外（`/opt/homebrew/…`）。一律 `denied`（读写都是）：TOKEN、`~/.ssh`；dsh 家目录的 `.credentials.yaml`、`.env`、`profiles/`（含插件配置）；Claude 的 `.credentials.json`、Codex 的 `auth.json`、pi 的 `~/.pi/agent/auth.json`；`~/.aws`、`~/.config/gh`、`~/.gnupg`、`~/.netrc`、`~/.npmrc`、`~/.git-credentials`、`~/.docker/config.json`。对话记录等其余文件照常。
- 文件浏览器用 `fs.list.browser {path, scope?}`，回 `{entries, open}`。当前目录未开放但能通往开放目录时，`open` 为 `false`，只列路径入口。列表里不列点开头的；`fs.*.browser` 不再拒路上有点开头的路径（kumo #4740：谁都不能用的只由 `pathsafe.Deny` 定，在执行端里）。
- 大文件分块传输（见 `docs/api.md`“文件和上传”）。

## 平台差异

| | Windows | Mac | Linux |
|---|---|---|---|
| 整棵进程树 | Job Object（或 `taskkill /T /F`） | 新进程组，`kill(-pgid)`，先 TERM 后 KILL | 同 Mac |
| 常驻 | 插件跟着 `dsh web`；`ir start` 装成用户服务（计划任务），`ir serve` 只在终端里跑（见“安装”） | 同左（LaunchAgent） | 同左（systemd 用户服务） |
| 换行 | 只认 `\n`，行尾的 `\r` 去掉 | `\n` | `\n` |
| dsh 记录的目录名 | `C:\a\b` → `C-a-b`（`/ \ :` 换成 `-`） | `/Users/a` → `Users-a` | 同 Mac |
| 编码 | UTF-8，不带 BOM | UTF-8 | UTF-8 |

这边的路径处理不能用 `filepath`（它只懂本机）：远端路径一律按握手的 `sep` 处理。

## 安装（2026-11-22）

桌面端在[应用设置](app.md)的「终端与文件」中设置命令行和目录，从「权限配置」右侧的 + 开启服务器。也可运行下方的轻量 Bash 连接脚本，或用 `ir computer join`。

**没有窗口的电脑**（kumo，2026-12-06）：`iridium computer` 改同一份设置，不自己接入。

- `iridium computer join <地址> [--name <名字>] [--roots a,b] [--no-shell]`：加上或改这一项（`--name` 不给时沿用这一项的，没有就是主机名；没配对过的用配对卡），运行时没跑就起来，然后读运行时的记录说结果：已连接；等对方核对时的配对码；拒绝、名字已被占用、名字不能用（退出码 1，提示换 `--name`）；10 分钟没结果就说“等待中”，接入照样在运行时里继续。agent 不能跑（同 `ir start`），agent 走 `POST /v1/internal/joined`。
- `iridium computer ls`：每台一行：地址、名字、状态、命令行、文件夹。
- `iridium computer leave <地址>`：不再接入（运行时断开，TOKEN 留着，再 join 不用配对）。
- 运行时没跑而服务是单独装的服务器（`iridium install` 写的 `serve`）：先把本机服务器在设置里打开，换成运行时后服务器照旧跑，配置文件（`-config`）也沿用。服务的命令行从 systemd 单元、launchd 的 plist、任务计划的 XML 里读；读不出来时一样当它跑着服务器。

**轻量 Bash 连接（Lite Bash）**

- 在「设置 › 轻量 Bash 连接」点「添加轻量 Bash 连接」，选择是否开启命令行、注册后台服务，按需填写名称。
- 复制对应系统的命令到目标机运行（可选 `--no-shell`、`--root <目录>` 限制文件读写目录、`--name <名称>`）。macOS 和 Linux 需安装 Python 3，Windows 用 PowerShell。命令内含一次性接入码，绑定当前账号，10 分钟内有效。遇到 `bad_code` 请重新获取。
- 会话内 agent 也可调 `POST /v1/internal/computers/connect` 向频道成员发连接授权卡：桌面端经本机原生确认后直接接入，浏览器可授权名下指定在线电脑或运行带对应 `--no-shell` / `--root` 参数的单行命令，握手完成后自动唤醒原会话。
- 用 `ir sh <电脑>@<节点> -- <命令>` 运行命令，Windows 也用它，另有 `ir ps`、`ir cmd`。文件路径写作 `/@ir/<电脑>@<节点>/<路径>`。屏幕控制需用本机或 Link。
- Windows 接入时另从 `<地址>/install/iridium-bash-windows-<架构>.exe.gz` 下载 `ir sh` 用的 bash（约 2 MB），放到 `%LOCALAPPDATA%\iridium-connect\ir-bash.exe`。下载不到照样接入，只是没有 `ir sh`。更新它：重新接入。
- 在连接详情调整文件夹与命令行权限，或删除连接。
- 用 `ir computer join` 接入的机器，可在本机「设置 › Iridium › 当前主机」查看连接，或用 `ir computer ls` 列出、`ir computer leave <地址>` 断开。
- agent 来办：X 上的 agent `POST /v1/internal/joined {address}` 得到 202 和一条请求（`computer_join`），X 上非访客的人允许后，X 向 Y 发配对请求，Y 上出带配对码的卡，Y 的人核对后允许，电脑归允许的人；状态和配对码在 `GET /v1/internal/joined`。移除同理（`computer_leave`）。agent 拿不到接入码，也跑不了那一行。

- 安装脚本只装程序，之后的参数交给 `ir`（`internal/joinscript` 的 `install.sh`、`install.ps1`）：
  - `curl -fsSL <地址>/install | sh -s -- computer <地址> <接入码>`；Windows `powershell -c "& ([scriptblock]::Create((irm <地址>/install.ps1))) computer <地址> <接入码>"`（cmd、PowerShell 都能粘）。不带参数只安装（GitHub 发布里也有同一份脚本）。
  - 一个 Iridium 也给同一份脚本：`<地址>/install`、`/install.ps1`，免登录，装那个 Iridium 的版本（不是发布版的装 latest）。下载照样从 GitHub；带 `?proxy` 时经那个 Iridium 下载，给连不上 GitHub 的电脑。
- 脚本做的事：从 GitHub 下 `iridium-<系统>-<架构>.tar.gz` 和同一发布的 `SHA256SUMS`，校验后放到 `~/.local/opt/iridium/iridium`（Windows `%LOCALAPPDATA%\Programs\Iridium\iridium.exe`），`ir` 链到 `~/.local/bin`（Windows 旁边的 `ir.cmd`，那个目录加进用户 Path 和这次会话的 Path）；已装的替换（Windows 先把正在运行的改名为 `.old.<时间>`）。
  - Mac 有屏幕（不是 SSH）且发布里有应用时，改下 `iridium-app-darwin-<架构>.zip`，解到 `/Applications`（不可写就 `~/Applications`），`~/.local/opt/iridium/iridium` 链到 `Iridium.app` 里的程序，只有一份。`~/.local/bin` 不在 PATH 上时写进 `~/.zprofile`。
  - Linux 桌面（有 `DISPLAY` 或 `WAYLAND_DISPLAY`）：菜单里加 `iridium.desktop`，图标是压缩包里的 `icon.png`。Windows：开始菜单加 `Iridium.lnk`。
  - 校验对不上就不装。发布的 `SHA256SUMS` 含 macOS 应用的 zip（Mac 那一步补进去）。
- 经服务器下载（`proxy`）：`<地址>/install/<文件>` 免登录，文件是这个发布的压缩包、macOS 应用、`SHA256SUMS`；第一次有人要时从 GitHub 取、校验后存在 `<state>/install/<版本>/`，旧版本的删掉；不预先取。不是发布版的 302 到 GitHub 的 latest；只有 `iridium-bash-*`，beta 给自己那一版的，GitHub 上已删掉时才 302。
- 连上后跟上版本（用户，2026-11-17）：只当执行端时，握手的回答带这边的版本（`HelloReply.version`），两边是不同的发布版就下载那个版本的压缩包（默认 GitHub；`--proxy` 接入的经这边），按 `SHA256SUMS` 校验，取出 `iridium`，确认它说的版本对，替换正在运行的自己（Windows 先改名为 `.old`；在 `Iridium.app` 里的，换完用 `codesign --force --deep -s -` 把整个应用重新签名），然后原样参数重新运行：这边没有在跑的进程（agent、命令行；重启会把它们一起结束）就马上；有的话问终端“现在重启？”，y 就马上，否则（或没有终端可问，比如从服务里 `curl … | sh` 起的）等它们都结束再重启（2026-12-01：之前没人答就一直不重启，Kumo-2 的 ir-computer 停在 v0.2.41 两周）。常驻的 `ir start` 发现程序被换了，也等这些进程都结束再重启。执行端是 Iridium 自己的（`iridium`、`ir-app`、`ir-computer`）且发布版比这边旧时，应用管理里电脑那一行和它的页头写“版本过旧 v0.2.41”（`Computer.stale`，这边按握手的 `program` 算）。同一个进程里还跑着 Iridium 时不这样做：跟着那个 Iridium 自己的更新。
- 那边 agent 用的 `ir` 是它自己（按名字 `ir` 进命令行模式）。
- 那边 agent 的 `ir` 和主机上 agent 的 `ir` 一样（kumo，2026-11-18；此前按那台电脑的应用算，看不到主机、别的电脑和同频道的会话）：主机的，或这一回合所属登录的。只有一样不同：只在套接字上有的（凭据 `ir run`、读主机本地路径的 `files`）仍没有。
- 主机上的命令行：`POST /v1/internal/computers/host/shell`，给不在主机上的 agent 用（它自己的工具只够得到它那台电脑）。别的电脑上的会话，提示词的 `Where:` 一行写了这条命令。
- Mac 用 curl 下载的不带隔离标记，可直接运行；从终端起，文件夹的访问授权算在终端名下。

**ir-computer（已删，kumo，2026-12-04）**：`cmd/ir-computer` 和发布里的 `ir-computer-*` 都没有了。还在跑的旧 ir-computer 不再能自己更新，换成 `ir`。已经配对的旧电脑 TOKEN 照旧能连（只连执行端）；启动参数里的 `--join`、`--name`、`--roots`、`--no-shell`、`--agents`（2026-12-04 之前写下的服务的 `iridium serve` 还带着）：启动时每个 `--join` 只读一次（记在设置的 `imported`）：在设置里接入那一台，名字、文件夹、命令行照参数（窗口列表里已有、没接入的那台也接上）；之后再启动不再动它，退出、改名都留着，写进日志，之后这个进程照设置接入（同运行时，记录也是运行时的，`iridium computer ls` 看得到；记录带 `joinsOnly`：本机服务器只照它自己的命令行，不照设置起停，所以窗口打开“此电脑”、`ir server on` 时不等它，直接 `ir start` 换成运行时）；`ir start` 重写服务后就没有这些参数了。帮助里没有，`iridium install` 也不再写（kumo，2026-12-06）。没有这样的旧服务了就删掉。v0.2.112 及更早的 `ir`、应用和 dsh 插件不认 409 `name_taken`，名字被占时照旧隔一会儿再申请，不出卡也不会成功；换了名字或升级才停。

## 开发测试用的连接

`scripts/dev/shell-bot.mjs`：电脑接入的 Node 实现，用于在开发者的 Mac 上测试 `ir sh`，不进发布包。它借用 dsh 插件的执行端，配对一次后只提供命令执行（申请里报 `shell`），不带 agent；名字默认取主机名；`ir api help` 的 `internal/machines/{id}/shell` 说明里也写了怎么起，agent 连不上那台时照着告诉人。用时再起：30 分钟没起过命令就退出（`IDLE=分钟`，0 不退），TOKEN 不被接受（401）也退出并删掉 TOKEN，下次启动重新配对。这类连接可按协议自行实现；也可用 `ir join <地址> --shell`，再在应用管理中关闭它带的全部 agent，效果相同（`--no-agents` 已删，2026-11-11；旧常驻单元里还有的照收、不起作用）。

`scripts/dev/exec-mini.py`：只用 Python 标准库（WebSocket 也是手写）的最小执行端，证明照协议就能接入：配对、握手报本机找到的 agent（默认 pi）、进程、文件、心跳、重连、`run`。可同时接多个 Iridium，配置在 `~/.iridium-exec-mini/config.json`：`add <地址> [--name] [--agents pi,…] [--shell] [--agent-shell]`、`on`/`off`/`rm <地址>`、`ls`；`run` 常驻，配置改了 2 秒内跟上，`off` 断开并结束那边起的进程。默认只开自己的 agent，加 `--shell` 才执行命令。只有 401 才删 TOKEN 重新配对，403（带原因码）等一会儿再连。单个前台：`python3 -I scripts/dev/exec-mini.py https://<Iridium> [名字] [agent…] [--shell]`。要带自己的 User-Agent：Cloudflare 拒 Python 默认的（1010）。

## dsh 插件

一个 cordis 插件 `dsh-remote-iridium`（自己的仓库 [otae-1204/dsh-remote-iridium](https://github.com/otae-1204/dsh-remote-iridium)，npm 同名），在 DSH Desktop / `dsh web` 里运行。2026-11-27 重写后，有会话控制器时不再为每个会话另起 `dsh --profile sdk --patch` 子进程，也不再做 `held.*` 转交与 `agent.prepare` 拼补丁：

- **进程内运行（`dsh.inproc`）**：插件在 `hello` 报能力 `dsh.inproc`、`argv: ["@dsh-desktop"]` 和本进程 `pid`。`hold.start` 的 `argv[0] == "@dsh-desktop"` 时，插件在 Desktop 进程内起一份 dsh 自带 SDK JSON-RPC 服务（`inproc.js`，用流替代子进程 stdio），通过 Desktop 的 `sessionController` 创建或续接会话——同一会话在进程内只有一个 agent，与 Desktop 界面共用模型、预设、工作区与 OMD 插件，没有写锁冲突。新会话自动登记进对应目录的工作区；续接时若驱动没有显式指定模型则传 `--keep-model`，不覆盖 Desktop 里当前选的模型。审批与提问经 `AbortSignal.any` 与 Desktop 界面并行竞速，先答的一方生效并立刻收起另一方的卡片。
- **本机直连与离线兜底**：本机 Iridium 启动时在状态目录写 `local-exec.json`（Unix `0600`、Windows 单用户受保护 DACL，含 loopback WS 地址与随机 `irl_` token，退出清理；仅本机直连 loopback `GET /v1/internal/exec` 认它，拒带 `CF-Connecting-IP`/`X-Forwarded-For`）。插件的 `local.js` 自动发现并免配对连上本机 Iridium。本机 Desktop 未打开且其 `profiles/desktop` 装了本插件时，`internal/harness/dsh/headless.go` 按「hello 持久化 > 运行进程 > 系统应用索引（Windows Uninstall 注册表 / macOS mdfind / Linux `.desktop`）> 默认路径」找到 Desktop，以 `ELECTRON_RUN_AS_NODE=1` + `IRIDIUM_DESKTOP_HEADLESS=1` 无窗口拉起 `dsh-desktop-host`；真 Desktop 上线后发 `desktop.freeze` 冻结其 `storage.backend.json` 写盘、等在途回合结束平滑退出。未装插件或 Desktop 运行未连上时退回 `dsh --profile sdk`。
- **本机直连恢复**：执行器报了 PID 且系统能确认进程时，以 PID 和进程启动时间识别。连接断开期间会话离线，确认进程退出才结束。同一执行器重连后，按 `hello.holds` 恢复输出与排队输入，结束已丢失的托管会话。没有可识别进程的旧执行器保留托管会话 45 秒，以原托管 ID 恢复。Desktop 可以和仍在收尾的无窗口进程同时连接。
- **会话隔离**：系统提示按会话挂到 `systemPrompt.section`；`ir` 身份经 `ctx.shellEnv` 按会话注入 `DSH_IRIDIUM_URL` / `DSH_IRIDIUM_TOKEN` / `DSH_IRIDIUM_SESSION`（不碰全局 `process.env`，`ir` 本体与 `ir.js` 均识别）；Iridium 侧设定人格时 `argv` 传 `--persona own`，`persona.js` 仅对该会话屏蔽 DSH / OMD 自带人格。
- **实时的字**（otae-c，2026-12-07）：dsh 的 SDK 只推落盘的事件，一步的思考和话要等这一步完了才整条来（`assistant/message`）。进程内的会话由插件从 dsh 的 `agent/assistant-stream` 取 `reasoning-delta`、`text-delta`，经同一条连接发通知 `session.stream {sessionId, kind: "reasoning"|"text", text}`；驱动当作思考和草稿，这一步的 `assistant/message` 照旧封口。旧插件不发，就只有每步整条。`dsh --profile sdk` 子进程（没装插件）不做。
- **事件驱动（零业务轮询）**：模型目录由 `desktop.models` 与 `desktop.models.changed` 维护（不再每 3 分钟起探测子进程）；预设由 `agent.presets` 与 `desktop.presets.changed` 维护；开关由 `desktop.config` 推送（只由 dsh 通道一处接收，开关交给发现；`desktop.workspaces.changed`、`desktop.sessions.changed` 不收，本机会话读磁盘）；未同步会话经 `desktop.sessions` 按需搜索并 `Adopt`。`omd.js` 改为事件去抖，去掉 5 秒定时器。

插件从这个仓库独立出去（otae，2026-11-22 定，2026-11-27 拆出，历史一并带走）：这边只认协议，按握手的 `caps` 用，不比版本号；认识 OMD 和别的第三方包的代码只在插件里（`omd.js`）。2026-11-23（kumo）：release.yml 发 npm 的那一步和 `plugins/plugins_test.go` 已从这里删掉；插件在它的仓库按标签发 npm。这边几个测试把插件当执行端跑（`internal/testagent` 的 `DSHPlugin`）：环境变量 `IRIDIUM_DSH_PLUGIN` 指插件的检出目录，没设就跳过；CI 另检出插件仓库并设上。

实测（2026-11-27，dsh 0.2.2-rc.5）：本机直连、进程内开会话、`/permission`、会话内 `ir` 身份、与网页双向竞速审批、回合中断续接、设置页均端到端通过。

## 挂元素（2026-11-11）

会话页面上多出的东西：一段 Satori 元素，挂在会话的某个位置，网页照元素画。核心不看内容，只存、显示、把按下的按钮交回挂它的一方。现在网页认一个位置 `effort`：思考强度滑条右边，第一个按钮是那把键，其余的按钮在键按下时排在滑条下面一行（子模式）。`<button>` 多认 `pressed`（开着）、`disabled`、`title`（说明或原因）。

- 来源：Iridium 自己（Claude 的 UltraCode，`from` 为 `ir`）；执行端（`m:<机器>`，事件 `session.attach {session, place, content}`：`session` 是那台机器上 agent 自己的会话 id，执行端在本机时是本机的会话，`content` 是字符串或按语言的 `{"zh": …, "en": …}`，空即去掉；执行端断开，它挂的都去掉，重连后它再挂）；应用（`a:<应用>`，`PUT /v1/internal/sessions/{id}/attach/{place}`）。
- 限制：位置名 `a-z0-9-`，至多 16 字；一份至多 4KB；同一来源一个会话至多 4 段；存内存，重启后由挂的一方再挂。
- 按下：网页 `POST /v1/internal/button {id: "att:<会话>:<from>:<按钮 id>"}`，权限同改强度。`ir` 的就地切换；执行端的发事件 `session.button {session, id, user: {id, name}}`；应用的发 `interaction/button`，只给这个应用。
- dsh 插件：服务 `iridium`（Desktop 进程和会话进程里都有）`attach(session, place, content)`、`onButton(fn)`；会话进程里的经本地的桥（`bridge.js`）交给 Desktop 里的插件，再经执行端连接发给这边。OMD 的 Ultra 在插件里一个子插件（`omd.js`，插件里唯一认识 OMD 的文件，注入 `omd`、`iridium`，没装 OMD 时不启用），用这个服务挂键和子模式；Ultra 开着时别处改了档位（dsh 的 `model/selection` 事件），它按新档位把 Ultra 重新打开（用户，2026-11-11：并进 dsh 插件，只装一个）。

## 通道（2026-11-09）

核心（`internal/session`、`server`、`cli`、`chat`、`remote`）不认识具体的 agent：某个 agent 独有的事放在它的通道里（`internal/harness/<agent>`），核心按会话的 agent 取通道、只问能力（`harness.Stater`、`Sender`、`Setter`、`Launcher`、`Models`、`Presets`、`Syncer`、`Retuner`、`Imager`），在 `cmd/iridium` 接线。静态的差异仍写在 `agents.Info` 的行里，驱动的差异仍是驱动的可选接口。

- dsh 的通道（`internal/harness/dsh`）：模型目录（探测）、预设与 `agent.presets`（本机 DSH Desktop）。
- 工具读的图（`Imager`，2026-11-09）：记录里只写 handle、不带图的，由通道读。dsh 的 `read_image` 把图存进附件库（`<home>/attachments/v1/objects/<前两位>/<sha256>`），记录里是 `sha256:<hex>`；通道按会话所在的机器读本机的或经执行端 `fs.read`，核对 sha256，最近读的在内存里留 64MB。执行端不用改。
- `Setter` 对在这边跑着的会话也问（2026-11-09）：由通道说是不是它的。dsh 的不接在这边跑着的会话，照旧走驱动。
- Claude、Codex、pi 暂无通道：它们的差异都在 `agents.Info` 和驱动接口里。
- 新接口只加在核心真要做决定的地方（显示状态、发消息、改设置、启动、显示图片），形状按核心的决定定，不按某个 agent 的协议定；只属于 dsh 的概念留在它的通道里。
- 守护测试 `internal/harness/neutral_test.go`：核心包里出现 dsh 的名字就失败。尚未迁出的条目列在它的 `pending` 里。UltraCode 的键在核心里画（`internal/session/attach.go`），和插件挂的走同一条路。

## 会话 TOKEN 与转发（远端的 ir）

- 本机 `ServeLocal` 执行端（DSH Desktop 进程内托管）在握手声明 `irClient` 时，每次启动会话生成一个仅属于该会话的 `irs_` TOKEN（托管目录只存哈希，重启重发），并写入托管目录的 `bin/ir`（`ir.js` / `ir.cmd`）。
- 转发接口 `POST /v1/internal/cli` 将参数与当前目录流式转交本机 `ir` 执行并回传输出与退出码；身份代表该会话及其当前回合持有人（见 `docs/may.md`、`docs/gate.md`）。
- 目录复制已由 `ir cp` 与文件接口支持（`internal/cli/shcp.go`、`ir api help files`）。

## 停不掉的进程（2026-11-19）

- 执行端说没有这个进程（`hold.stop`、`hold.tail`、`hold.write` 回 `not_found`）：中继当场记成已结束，不再等一个不会来的退出。
- 停止没有被照办：2 分钟后杀掉，4 分钟后直接记成已结束，各在日志里说一次；电脑不在线时不算时间，停止等它回来再送到。空闲回收不再每 30 秒对同一个进程重说一遍。
- 打断 30 秒后回合还在跑：停掉它的进程（会话还在，下一条消息再启动）。
- 日志里每个回合结束记一行 `turn ended`。主机上 `kill -USR1 <iridium 的 pid>` 把所有协程的堆栈写到状态目录的 `stacks-<时间>.txt`，用来看卡在哪。
