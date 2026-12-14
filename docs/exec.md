# 执行端

“执行端”是协议名（exec）。接入方称为**电脑**，每个接入程序是电脑上的一条**连接**（`docs/next/k_glossary.md`“电脑”）。

另一台机器（Windows、Mac、Linux）跑一个**执行端**：替这边启动 agent 进程、转发它的输入输出、读写文件。会话还是这边托管，网页、驱动、记录解析、卡片全部照旧。第一个实现是 dsh 插件 `dsh-remote-iridium`（2026-11-08 定）；第二个是 Iridium 二进制自己的 `ir join <地址>`（Linux、Mac）；第三个是单独的小程序 `ir-computer <地址>`（Windows、Mac、Linux，2026-11-13），2026-11-22 起由 `ir` 本身取代（现在是网页给的那一行，或 `iridium computer join <地址>`，见“安装”）。不做节点：别的机器都以执行端接入，见 `plan.md`“别的机器”（用户，2026-11-08）。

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

- 执行端主动连 `wss://<Iridium>/v1/internal/exec`（dsh 插件只接受 https，或到本机、内网地址的 http：公网的明文 http 拒绝），头 `Authorization: Bearer <TOKEN>`。执行端就是一个 Bot（提供机器的那种，见 `plan.md`“交互终端”）：用 Bot 的 TOKEN 接入，终端类型也显示“Bot”，名字就是机器名（≤12 字符）。Claude 和别的 agent 一样：用那台机器上的登录、原样跑（不加 `--bare`）。
- 配对（用户，2026-11-08）：插件里只有服务器地址，没有 TOKEN，人人同一个包。第一次不带 TOKEN 连 `/v1/internal/pair`（门外不用登录的口，什么也不给），报机器名、系统、装了哪些 agent，两边显示同一个 4 位配对码；网页弹确认卡片“home-pc 请求接入（Windows · dsh 0.2.2）”，带 Passkey 的面板点允许后，TOKEN 经这条连接发给执行端，它存起来以后自己用。限速，同时最多几个待批，10 分钟没人管作废。插件和 `ir join` 用同一个口：`POST /v1/internal/pair` 带握手内容（同 `hello` 的 `name`、`os`、`arch`、`program`、`shell`；dsh 插件报旧的 `noShell`、`agentShell`，照 `agentShell && !noShell` 换成 `shell`；卡片据此写能否执行命令），回 `{code, request}`；再轮询 `GET /v1/internal/pair/<request>`，等到允许（拿 TOKEN）或拒绝。不带 agent 的应用也用它（`ir pair`），见 `api.md`。配对一直开着，没有开关（kumo，2026-12-02）；待批的太多时对方收到 403 `too_many_pending`，过一会儿再申请。名字由申请方定（kumo，2026-12-06）：已被占用当即 409 `name_taken`，不出卡，卡上也不能改名；每次允许都是新的一台。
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
- `shell`（2026-11-10）：命令行开关，主人定，默认开（kumo，2026-11-18；此前默认关、`--shell` 才开，`--shell` 照收、不起作用），接入后在那台电脑的详情里关（应用里是“授权操作”下的开关）。开着：网页上的人（`$`）和这边 agent 的 `ir sh` 都能在那台机器上执行命令；关着：只启动自己的 agent，`hold.start` 的 `argv` 必须以某个 agent 的 `argv` 开头，否则报 `denied`，`run` 也报 `denied`。v0.2.0 起的执行端和 dsh 插件都报 `shell`；hello 里旧的 `noShell`、`agentShell` 不再看，也不再报（v0.2.109）。
- `roots`（2026-11-17）：可访问的文件夹（那边的完整路径），有 `grant` 能力的执行端才报；不报为不知道。
- `machineId`（2026-11-10）：这台电脑标识的哈希（Linux `/etc/machine-id`，Mac `IOPlatformUUID`，Windows `MachineGuid`；`sha256("iridium machine " + 标识)` 的前 16 字节，hex）。和这边自己的一样，就是主机上的应用：去掉它报的 agent（主机的 agent 只归主机），连接照收。环境变量 `IRIDIUM_MACHINE_ID` 换掉标识（测试、和主实例在同一台电脑的 ir-test 用；`none` 表示没有）。只防误操作，不防伪造。
- `caps`（2026-11-09）：会讲的可选部分。`held`：`held.list`、`held.send`、`held.get`、`held.set` 和事件 `held.changed`（见“可选”）；`agent.prepare`：`agent.presets`、`agent.prepare`（2026-11-11，见“dsh 插件”）；`session.attach`：发事件 `session.attach`、收事件 `session.button`（见“挂元素”）。dsh 插件报这三项（`held` 在 dsh 有 `agents` 服务时）；没有的就没有这些功能，旧名（`dsh.*`、`held.features`）不再认。`run`（2026-11-10）：见“命令”；`ir join`、exec-mini 报，dsh 插件不报。`term`（2026-12-04）：见“终端”；Linux、macOS 的执行端报，Windows 不报。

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

## 问模型（kumo，2026-12-01）

一台电脑上某种 agent 有哪些模型，平时是它在那边跑过的会话说的（会话进程握手时报，这边记下，`choices:<种类>:<电脑>`）。还没跑过的，在有人要往那边加一个时（网页的 + 、那台电脑的键被指到或按下，`GET /v1/internal/agents/{agent}/choices?machine=&probe=1`）问一次：照开会话的路子在那边起它的进程（`hold.start`，协议不加东西，旧执行端、dsh 插件一样），等它握手报出模型就停掉（`hold.stop`、`hold.forget`），记下，以后照记下的答。页面开着、空闲时预取只读已知的，不起进程（不带 `probe`）。

- 只问 Claude（`initialize`）、Codex（`model/list`）、pi（`get_available_models`）；dsh 照旧用它自己的目录（`desktop.models` 或探测）。agy 的模型只在开会话时报，问一次就在那边留下一个空会话：不问，它在那边跑过一次之后才有。
- 一种 agent 一台电脑同时只问一个，答过的 10 分钟内照答；失败后 1、5、30 分钟（之后每次 30 分钟）内不再起，这期间直接答“没有”；问到了或那台电脑重连就重新算。
- 起的是什么：那边的 agent 程序本身，家目录里，那边的环境（这边的 `IRIDIUM_TOKEN` 去掉，不发 TOKEN，执行端也就不放 `ir`）；没有系统提示，不写任何启动文件到那边（scratch 不动；pi 用 `auto`，不放审批扩展）；不发消息，没有回合。这边的托管目录用完即删，不建会话、不进列表、不记用量、不通知谁；守护进程中途退出留下的，下次启动（本机）或那台电脑重连（那边）时停掉删掉。
- 它自己启动时做的事照做：Claude 带 `--settings '{"disableAllHooks":true}'`，用户的 hooks（`SessionStart` 在内）不跑（不认这个键的旧版 Claude 会跑）；Claude 在第一回合前不写记录，Codex 第一回合前不写 rollout（以代码和驱动里的注释为据，未用真 agent 实测）；pi 启动时照常加载它自己的扩展，第一回合前是否写会话文件未实测。

## 命令（可选，`run`，2026-11-10）

agent 的 `ir sh`：每条命令一个新进程，不经托管进程，不写文件，边跑边推回。执行端在 `caps` 里报 `run` 才用；没报的（dsh 插件、旧执行端）照旧当一个托管进程（`sh-<ID>`）跑，这边轮询它的输出。网页上的 `$` 仍走托管进程。

| 请求 | 参数 → 回答 |
|---|---|
| `run` | `{run, line, cwd?, env?, shell?}` → `{}`：`run` 是这边定的 ID；`line` 交给那边的 shell（`/bin/sh -c`，Windows `cmd.exe /d /s /c`；Windows 上 `shell` 为 `ps` 时交给 PowerShell，见 `docs/term.md`，执行端在 `caps` 里报 `run.ps` 才认，2026-12-08）；`cwd` 不给是家目录；`env` 同 `hold.start`（占位的密钥换回本机的值），不给用执行端自己的环境（去掉 `IRIDIUM_*`）。`shell` 关着报 `denied`，ID 重了报 `exists` |
| `run.stop` | `{run}` → `{}`：TERM 整棵进程树，2 秒后还在就 KILL；已结束的不报错 |

| 事件 | 参数 |
|---|---|
| `run.out` | `{run, data, err?}`：写出的内容，来多少推多少（UTF-8，不切开字符）；`err` 为真是 stderr |
| `run.exit` | `{run, code, signal?, error?}`，最后一条：退出码，或结束它的信号（不带 `SIG`）；起不来时 `code` 是 127，`error` 说原因 |

- 连接断了，执行端结束这条连接要的全部命令；这边告诉 `ir sh` 连接断了、命令已停。
- 进程退出后它留在后台、还占着输出的（`x &`），2 秒后一起结束。
- 这边：开不了终端的电脑（Windows 上的 `ir cmd`、`ir ps`，没有 `term` 的旧执行端），`POST /v1/internal/terms/run` 经 `run` 跑到结束再回（`runPlain`）；调用者断开就 `run.stop`。旧的 `POST /v1/internal/computers/{id}/shell` 2026-12-07 起回 410，后来删了。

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
- 大文件分块，同 `plan.md`“文件传输”。

## 可选

- `fs.watch {path}` 和事件 `changed {path, size}`：文件变了就报，合并着报。没有它这边定时 `fs.stat`。
- 余额：这边要读那边 DeepSeek 的密钥才能查；不做，那台机器上的会话不查余额（这边不拿它的环境、不读本机同名路径）。
- 额度窗口：照常问那边的 agent 进程（Codex `account/rateLimits/read`），是那台机器的登录的，可能是另一个账号（Codex 不报账号），所以按 agent、账号和机器分开记，不和这边的混。
- dsh 插件另有这些（见“远端 DSH”“dsh 插件”“挂元素”），别的执行端回 `unsupported`，照握手的 `caps` 用。
  - `held.list {}` → `{sessions, running, unsynced, unsyncedUngrouped}`：插件所在的 dsh 进程（DSH Desktop）里此刻打开着的会话（Desktop 载入了它、拿着写锁，下称“Desktop 拿着”），其中 agent 正在干活的，插件设置里不同步到这边的工作区（文件夹或名字），以及未分组的会话是否也不同步。
  - `held.send {session, text, steer?}` → `{}`：把消息交给 Desktop 里这个会话的 agent（没有就 `not_found`）。
  - `held.get {session}` → `{held, model?, effort?}`：会话在那边此刻的样子。`held`：Desktop 拿着它；只有这时才给 `model`（`供应商/模型`）和 `effort`（会话的模型选择里的档位）。
  - `held.set {session, model | effort}` → 同 `held.get`，改后的：每次只改一样，只对 Desktop 拿着的会话（否则 `not_found`）。经 dsh 的 `sessionController.selectModel`（同 Desktop 的模型选择）：换模型时新模型有原来的档位就保留。审批模式不经这里。
  - 事件 `held.changed {session, live}`：Desktop 里换了模型或档位；`live` 同 `held.get` 的回答，每个会话每秒最多两次。
  - `agent.presets {agent}` → `{presets: [{id, name?, description?, plugins, broken?}], default}`：插件所在 dsh 进程的 Agent 预设注册表（`agentPresets` 的 `list()`、`defaultId`，`plugins` 是 `readDocument` 给的子插件行 YAML）：这边按它列预设，自建和改过的预设也能用。
  - `agent.personas {agent}` → `{personas: [{id, name, description?, text, from?}]}`（otae，2026-11-22；`caps` 里报 `agent.personas` 才问）：插件所在 dsh 进程里能导入成设定的人格（见 `docs/channels.md`“角色”“从 dsh 人格导入”）。`text` 是插件拼好的整段正文，这边原样当设定，不知道它原来分几块；`from` 只用来在网页上写出处（“OMD 人格”）。没有可列的回空表。
  - `agent.prepare {agent, session?, cwd?, preset?, system?, persona?}` → `{patches, preset?}`（2026-11-11）：这边在那台机器上起 dsh（或探测模型）前问一次，插件按 Desktop 此刻的设置写几个补丁，只回路径，依次加在 `--profile sdk` 之后：Desktop 的模型（基础包里的 `dsh-llm*` 行和 `agent-default-model`，照它的配置和开关，`!!js` 原样）；预设用到 Desktop profile 里别的 bundle 时，整个预设（见下“第三方包的预设”，`system` 是这边的系统提示，接在预设人设后），`preset: true`；插件自己在会话进程里的那部分（`session.js`）。没有 `session` 时只给模型。里面可能有密钥和口令：文件只在那台机器上，执行端不对外读。插件起会话时顺手把它登记到 `cwd` 对应的工作区（没有就新建），Desktop 侧边栏里就有它。`persona: "own"`（otae，2026-11-22；`caps` 里报 `session.persona` 才给）：这个会话有 Iridium 的设定（在 `system` 里），插件让 dsh 里别的人格对这个会话让位；怎么让是插件的事。不给时插件照常，dsh 里的人格跟 Desktop 此刻选的一样。

## 机器并进应用（0.2，2026-11-11）

- 没有单独的“机器”：执行端就是一个带 Agent 的应用，`GET /v1/internal/apps` 里它的 `computer` 是最后一次 `hello` 报的情况加上在线、延迟。
- 接入的电脑不带 agent（kumo，2026-12-04）：握手里报的不收，`computer.agents` 只有 Iridium 这台有；逐个开关（`PUT /v1/internal/apps/{id}/agents`）和 `--agents` 都删了。
- 电脑与应用分组列出（2026-11-13）：配对申请带 `os` 的为电脑（`type` 固定为 `computer`），其余为应用。连接按 hello 的 `machineId` 归入电脑：同一台电脑的其余连接带最早配对的那条的应用 ID（`computer.under`，主机上的带 `local`），列表据此把它们排在一起，平铺不分层级。`machineId` 存于 `machines.info`，不新增表。

## 网页（用户，2026-11-08）

- 不做“添加 harness”：执行端连上就自动出现，终端列表里是一个 Bot。
- 新会话选 agent：别的机器上的 agent 在 logo 右下角带那个 Bot 的头像（插件上传，默认按系统），旁边写机器名，以区分本机和多台机器；没连上的画淡，点了提示“未连接”。
- 会话列表（用户，2026-11-10）：远端组名后带那个头像，组里会话不再带；不在远端组里的远端会话（挂在拉起者下面的）logo 右下角一朵云、名字后面带头像，头像按字形中线对齐。断开时状态灯显示“已断开”。

## 远端工作区（用户，2026-11-10）

**2026-12-08 起（kumo）**：别的电脑上的组只手动建（`POST /v1/internal/guilds`，那台电脑的主人；`plan.md`“分组”），不再按会话所在的文件夹自动建；那里没有手动建的组的会话、频道在未分组。下面讲自动列出远端组的部分是以前的做法。组里的频道在那台电脑的文件夹；agent 照 2026-12-04 的规矩在本机跑，用那台电脑（文件、`ir sh`）照旧只给主人（`usesComputer`）。

取代 11-08、11-09 的“远端组全部列出”“看哪台”和远端组里的本机协调者。（服务端：`Session.own`、`detach`、归档连带、DSH 工作区的会话数，见 `api.md`；会话列表、“+”、@、对话顶上的位置已做，2026-11-10）

- 默认只列本机。远端组（`/@ir/<电脑>@<节点>/<路径>`）里有人开的、没归档的会话才列；不另记状态。人开的：网页“+”开的、你在终端里 `ir new <agent> <电脑>@<节点>:路径` 开的、从拉起者下面拖出来的；agent 开的不算。列出来的组里会话全列。
- 不做“添加”键：在哪开会话，哪就显示。顶上的“+”选了远端机器，列它的 DSH 工作区（名字、路径、会话数，不标显示与否），点一行就在那里开 agent，这个组随之列出，里面原有的会话一起出来；没有 dsh 的机器用“其他文件夹…”。不想看了，组右键“归档这里的 N 个会话”。插件里关了“同步到 Iridium”的工作区不在这个列表里。
- 列出来的组：里面的会话全列，在那台机器上直接用 DSH 开的也算（约 30 秒内出现，“同步 DSH”立刻）。
- 不列的：没列的组，会话列表不列、跳转框搜不到；Desktop 里不在任何工作区的会话也不列。只是这边不列，照常扫描、托管。
- 组的“+”只开那台机器的 agent；不在文件夹里开别的机器的 agent，没有本机协调者挂在远端组里（API 的 `at` 删掉）。2026-11-18 起别的机器的 agent 可以邀请进频道，在它自己的家目录干活（`channels.md`“网页”）。
- “+”（2026-11-10）：顶上的每次从本机开。DSH 工作区每行名字、路径、会话数（`DshWorkspace.sessions`），点一行进那台机器的 agent 页。别处按了一个没列出的位置（消息里的位置卡片、对话顶上的位置），顶上的“+”直接开到那台机器、那个目录的 agent 页（手机先拉出面板）。机器已移除的组没有“+”，会话菜单的“新会话”只写“已移除的机器”。
- 派出的会话：会话里用 `ir new` 开的（本机、远端都算）是拉起者所在频道的成员（`docs/channels.md`“成员”“拉起”，kumo，2026-11-15），侧栏不列，从频道顶栏的成员键进去（远端的带那台机器的头像）。移出频道后按自己的目录归组照常列出。
- 会话列表（2026-11-10；2026-11-15 改）：子代理不列（kumo，2026-11-15），在父会话页里和成员键里（`docs/plan.md`）。为频道开的（邀请新开的、拉起的）不列。远端组只为人开的会话列出。
- 归档里：本机的、人开的、列出来的组里的、有拉起者的；没人开的远端组里的（DSH Desktop 那边归档的）不进。跳转框、标题和图标上的未读数也不算没列出的。没列出的会话请求的确认（邀请、TOKEN）照样单独一行在最上面，免得 agent 卡住。
- 配对就是授权，没有按文件夹、按提及给的授权。电脑的 TOKEN 只连 `/v1/internal/exec`（2026-11-30）；有主人的电脑上，主人的 `ir cli`（聊天）也用它，按主人的登录算（2026-12-03，见 `gate.md`“电脑的 TOKEN”）。远端会话回头用 `ir` 操作这边，按那一回合的登录算（见下）。`ir sh` 要那台机器开着 `shell`。
- 迁移：用 `at` 开的旧协调者回到它本机目录的组；组的 `hidden` 列不再用。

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

电脑一端就是 `ir` 本身（程序文件叫 `iridium`）；代码在 `internal/computer/join`，握手和配对里的 `program` 是 `ir-app <版本>`。电脑归个人，只管文件和命令行（kumo，2026-12-04）。设置是应用的 `app.json`，每台 Iridium 一项；运行时（`ir start`）照着接入。名字每台各一个（`computer`，kumo，2026-12-06），默认主机名，配对时报给那边；那边已有这个名字就当即 409 `name_taken`，这边写“名字已被占用”、不再申请，改了名才再申请。配对后显示的名字是那边的（每次连上那边告诉这边，设置跟着改）；这边再改（窗口的名字行、`computer join --name`）就在那边改名：`PUT /v1/internal/exec/name {name}`（只认电脑自己的 TOKEN），已被占用 409 `name_taken`，这边不改、写“已被占用”。

**没有窗口的电脑**（kumo，2026-12-06）：`iridium computer` 改同一份设置，不自己接入。

- `iridium computer join <地址> [--name <名字>] [--roots a,b] [--no-shell]`：加上或改这一项（`--name` 不给时沿用这一项的，没有就是主机名；没配对过的用配对卡），运行时没跑就起来，然后读运行时的记录说结果：已连接；等对方核对时的配对码；拒绝、名字已被占用、名字不能用（退出码 1，提示换 `--name`）；10 分钟没结果就说“等待中”，接入照样在运行时里继续。agent 不能跑（同 `ir start`），agent 走 `POST /v1/internal/joined`。
- `iridium computer ls`：每台一行：地址、名字、状态、命令行、文件夹。
- `iridium computer leave <地址>`：不再接入（运行时断开，TOKEN 留着，再 join 不用配对）。
- 运行时没跑而服务是单独装的服务器（`iridium install` 写的 `serve`）：先把本机服务器在设置里打开，换成运行时后服务器照旧跑，配置文件（`-config`）也沿用。服务的命令行从 systemd 单元、launchd 的 plist、任务计划的 XML 里读；读不出来时一样当它跑着服务器。

**接入码**（kumo，2026-12-04）：一台电脑怎么成为某个人的电脑，不用配对卡。

- 人在网页上（设置 › 电脑 › 添加电脑；访客在“你”里）拿到一行命令，里面带一次性的接入码：`POST /v1/internal/computers/code` → `{code, expiresAt}`，只有人本人能要（网页登录，访客也行；主机上要到的码不归谁），agent 和应用不行。一次有效，10 分钟，只在内存里。
- 那台电脑上粘贴这一行：安装脚本装好后跑 `ir computer <地址> <接入码> [--proxy]`（已装 ir 的只跑这一句；这个入口不在帮助里，agent 不能跑）。它把接入写进设置（`app.json` 的 `code`），运行时配对时带上 `PairRequest.joinCode`：不出配对卡、不用谁批，电脑直接归要码的人。名字是这台电脑自己报的（kumo，2026-12-06）：已被占用当即 409 `name_taken`，码不消耗，那边写“名字已被占用”，换个名字前不再申请；同一台机器再接也一样（每次接入都是新的一台，旧的先在服务器上删掉），不加编号、不按机器认回。码用过、过期或不对：403 `bad_code`，那边写“接入码已失效”。
- 桌面应用：应用登录了哪台服务器、那台的“授权操作”开着，就以那个登录的身份接入，不显示码、不出卡。应用窗口里那台服务器的网页（已登录）发现本机的接入在等（`AppServer.wants`），自己要一个接入码经桥交给应用（`ir:joincode`，只收这个窗口自己那台服务器的、只在接入开着又没有 TOKEN 时）；那台的网页没开着时应用在后台开一个。
- 在服务器上移除这台电脑：电脑这边 TOKEN 被拒，写“已移除”，设置里那台的接入关掉，不再重新申请。
- 一台无头的 Iridium（X）接到另一台（Y）当电脑：人在 Y 的网页拿那一行，在 X 上跑。X 的设置 › 电脑列出“已接入”（`GET /v1/internal/joined`，随 `apps` 一起给），每行有移除（`DELETE /v1/internal/joined/{host}`），页面上不能添加。
- agent 来办：X 上的 agent `POST /v1/internal/joined {address}` 得到 202 和一条请求（`computer_join`），X 上非访客的人允许后，X 向 Y 发配对请求，Y 上出带配对码的卡，Y 的人核对后允许，电脑归允许的人；状态和配对码在 `GET /v1/internal/joined`。移除同理（`computer_leave`）。agent 拿不到接入码，也跑不了那一行。

- 安装脚本只装程序，之后的参数交给 `ir`（`internal/joinscript` 的 `install.sh`、`install.ps1`）：
  - `curl -fsSL <地址>/install | sh -s -- computer <地址> <接入码>`；Windows `powershell -c "& ([scriptblock]::Create((irm <地址>/install.ps1))) computer <地址> <接入码>"`（cmd、PowerShell 都能粘）。不带参数只安装（GitHub 发布里也有同一份脚本）。
  - 一个 Iridium 也给同一份脚本：`<地址>/install`、`/install.ps1`，免登录，装那个 Iridium 的版本（不是发布版的装 latest）。下载照样从 GitHub；带 `?proxy` 时经那个 Iridium 下载，给连不上 GitHub 的电脑。
- 设置 › 电脑 › 添加电脑（kumo，2026-12-02，原来是电脑组的“+”；2026-12-04 起带接入码；2026-12-07 起在“电脑”一行）：选系统、经服务器下载（`?proxy` 和 `--proxy`），下面两条命令：未装 ir 的（安装脚本加 `computer <地址> <接入码>`）、已装 ir 的（`ir computer <地址> <接入码>`）。常驻、执行命令、agent、文件夹那几个开关都没有了。接入码进这一页之前就取好，电脑数变了换新的。
- 脚本做的事：从 GitHub 下 `iridium-<系统>-<架构>.tar.gz` 和同一发布的 `SHA256SUMS`，校验后放到 `~/.local/opt/iridium/iridium`（Windows `%LOCALAPPDATA%\Iridium\iridium.exe`），`ir` 链到 `~/.local/bin`（Windows 旁边的 `ir.cmd`，那个目录加进用户 Path 和这次会话的 Path）；已装的替换（Windows 先把正在运行的改名为 `.old.<时间>`）。
  - Mac 有屏幕（不是 SSH）且发布里有应用时，改下 `iridium-app-darwin-<架构>.zip`，解到 `/Applications`（不可写就 `~/Applications`），`~/.local/opt/iridium/iridium` 链到 `Iridium.app` 里的程序，只有一份。`~/.local/bin` 不在 PATH 上时写进 `~/.zprofile`。
  - Linux 桌面（有 `DISPLAY` 或 `WAYLAND_DISPLAY`）：菜单里加 `iridium.desktop`，图标是压缩包里的 `icon.png`。Windows：开始菜单加 `Iridium.lnk`。
  - 校验对不上就不装。发布的 `SHA256SUMS` 含 macOS 应用的 zip（Mac 那一步补进去）。
- 经服务器下载（`proxy`）：`<地址>/install/<文件>` 免登录，文件是这个发布的压缩包、macOS 应用、`SHA256SUMS`；第一次有人要时从 GitHub 取、校验后存在 `<state>/install/<版本>/`，旧版本的删掉；不预先取。不是发布版的 302 到 GitHub 的 latest。
- 连上后跟上版本（用户，2026-11-17）：只当执行端时，握手的回答带这边的版本（`HelloReply.version`），两边是不同的发布版就下载那个版本的压缩包（默认 GitHub；`--proxy` 接入的经这边），按 `SHA256SUMS` 校验，取出 `iridium`，确认它说的版本对，替换正在运行的自己（Windows 先改名为 `.old`；在 `Iridium.app` 里的，换完用 `codesign --force --deep -s -` 把整个应用重新签名），然后原样参数重新运行：这边没有在跑的进程（agent、命令行；重启会把它们一起结束）就马上；有的话问终端“现在重启？”，y 就马上，否则（或没有终端可问，比如从服务里 `curl … | sh` 起的）等它们都结束再重启（2026-12-01：之前没人答就一直不重启，Kumo-2 的 ir-computer 停在 v0.2.41 两周）。常驻的 `ir start` 发现程序被换了，也等这些进程都结束再重启。执行端是 Iridium 自己的（`iridium`、`ir-app`、`ir-computer`）且发布版比这边旧时，应用管理里电脑那一行和它的页头写“版本过旧 v0.2.41”（`Computer.stale`，这边按握手的 `program` 算）。同一个进程里还跑着 Iridium 时不这样做：跟着那个 Iridium 自己的更新。
- 那边 agent 用的 `ir` 是它自己（按名字 `ir` 进命令行模式）。
- 那边 agent 的 `ir` 和主机上 agent 的 `ir` 一样（kumo，2026-11-18；此前按那台电脑的应用算，看不到主机、别的电脑和同频道的会话）：主机的，或这一回合所属登录的。只有一样不同：只在套接字上有的（凭据 `ir run`、读主机本地路径的 `files`）仍没有。
- 主机上的命令行：`POST /v1/internal/computers/host/shell`，给不在主机上的 agent 用（它自己的工具只够得到它那台电脑）。别的电脑上的会话，提示词的 `Where:` 一行写了这条命令。
- Mac 用 curl 下载的不带隔离标记，可直接运行；从终端起，文件夹的访问授权算在终端名下。

**ir-computer（已删，kumo，2026-12-04）**：`cmd/ir-computer` 和发布里的 `ir-computer-*` 都没有了。还在跑的旧 ir-computer 不再能自己更新，换成 `ir`（网页上添加电脑的那一行）。已经配对的旧电脑 TOKEN 照旧能连（只连执行端）；启动参数里的 `--join`、`--name`、`--roots`、`--no-shell`、`--agents`（2026-12-04 之前写下的服务的 `iridium serve` 还带着）：启动时每个 `--join` 只读一次（记在设置的 `imported`）：在设置里接入那一台，名字、文件夹、命令行照参数（窗口列表里已有、没接入的那台也接上）；之后再启动不再动它，退出、改名都留着，写进日志，之后这个进程照设置接入（同运行时，记录也是运行时的，`iridium computer ls` 看得到；记录带 `joinsOnly`：本机服务器只照它自己的命令行，不照设置起停，所以窗口打开“此电脑”、`ir server on` 时不等它，直接 `ir start` 换成运行时）；`ir start` 重写服务后就没有这些参数了。帮助里没有，`iridium install` 也不再写（kumo，2026-12-06）。没有这样的旧服务了就删掉。v0.2.112 及更早的 `ir`、应用和 dsh 插件不认 409 `name_taken`，名字被占时照旧隔一会儿再申请，不出卡也不会成功；换了名字或升级才停。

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

## 这边要做的

已做（2026-11-08）：1、3、4、5 里的端点和“已断开”标记、7。代码：`internal/remote`（连接、转发、镜像）、`internal/remote/wire`（协议，各系统都能编）、`internal/remote/executor`（Go 写的参考执行端，测试用；dsh 插件照它做）、`internal/session/remote.go`。分组按 `机器ID:路径`（`/` 分隔）。配对口和网页的确认卡片也已做（`internal/server/routes_pair.go`）；机器列表（断开的也列，记在库里；0.2 起并进应用：`GET /v1/internal/apps` 的 `computer`）、新会话里别的机器的 agent、会话的机器角标和“已断开”灯已做（`internal/server/machines.go`、`web/src/machines.tsx`）。别的机器上选目录也已做（目录选择器上方切换机器，`GET /v1/internal/folders?machine=`，路径给网页时一律用 `/`）。还没做：上传到那边、`pathsafe`。

1. `platform.Launcher` 加远端实现：`Start` 读托管目录的 `spec.json` 发 `hold.start`，起转发（管道 → `hold.write`，`out` → 镜像 `out.log`，`exit` → 镜像 `exit`）；`State` 看执行端报的 `holds`。会话按所在机器选用哪个。
2. 会话的 `meta` 记机器；目录存作 `<电脑 ID>:路径`。分组、显示、`pathsafe` 认这种写法。
3. dsh 驱动的 `Spawn` 不再直接读本机：程序、包、家目录取握手的 `agents`；预设的 yml 用 `fs.read` 取到本地缓存再生成 patch，patch 和系统提示用 `fs.write` 写到那边。
4. 记录：找文件用 `fs.list`，读用镜像。
5. `/v1/internal/exec` 端点、TOKEN、在线状态；会话断开时状态灯显示“已断开”，不当作停止。
6. 网页：新会话选机器；列表标机器名。
7. 一个 Go 写的参考执行端（`internal/remote/executor`），测试用；回放录制的假 dsh 在 `internal/testagent/dsh.go`。
8. （已做）Claude 在执行端：驱动的 `Spawn` 按 `Remote` 走（系统提示文件写到那边），记录在那边的 `~/.claude/projects/` 用 `FindRemote` 找。只读那边的 `~/.claude`。项目目录名照 Claude 的规则（每个不是 ASCII 字母数字的 UTF-16 单元换成 `-`）；超过 200 的 Claude 会截断加哈希，这种找不到记录。
9. （已做，`internal/computer/join`）二进制的执行端模式（当时叫 `ir join <地址>`，2026-12-04 换成接入码），复用 `internal/remote/executor`，配对、存 TOKEN、常驻（见“平台差异”）、找 agent（npm 的 `.cmd` 垫片解析成 `node` + 入口 js）。
10. （已做）`ir cp`、列目录（`GET /v1/internal/files?path=<电脑>@<节点>:路径`）认执行端的地点（`fs.read`/`fs.write`/`fs.list`），只给本机的 `ir`：读按 `MaxRead` 分块不限大小；写到那边按 `MaxRead` 分块（`fs.write.part`，2026-11-30），不限大小；没报 `fs.write.part` 的旧执行端仍是一次 `fs.write`，限 4MB。`ir sh` 已做。
11. （已做）执行端上的会话里 agent 调 `ir`，见“远端的 ir”。
12. 任何 agent 都能在执行端跑（2026-11-08）：驱动不分本机和那边，程序取 `SpawnOptions.Command`（那边是握手的 `argv`），启动文件经 `LaunchFile`、系统提示经 `PromptFile`（那边写进 scratch）；agent 的不同只在注册表一行（`internal/agents`）：`FindRemote`（那边的记录在哪）、`HomeEnv`（握手给的家目录放进哪个变量）、`MinRemote`（最低版本）。已接：Claude、dsh、pi（已做，用 `scripts/dev/exec-mini.py` 在测试实例上实测：开会话、工具调用、记录镜像、执行端重启后续跑、停止）、Codex（2026-11-09，只有测试，实机待跑）。Codex 的家目录是那边的 `CODEX_HOME`，没有就 `~/.codex`；记录是 `sessions/YYYY/MM/DD/rollout-<那边本地时间>-<线程>.jsonl`，日期按那边的本地时间。线程 id 是 UUIDv7，前 48 位是毫秒时间：取它的 UTC 日期和前后各一天（任何时区的本地日期都在其中）三个目录，再看 `archived_sessions/`；不是 v7 的（旧版）从最新的日目录往回找，最多 400 个。没有线程（第一回合前）就没有记录；停了再开按线程 `thread/resume`。系统提示在这边读、经协议发过去，那边不写文件。测试：`internal/agents` 的 `TestCodexFindRemote`（三个日期、归档、旧 id、上限），`internal/session` 的 `TestRemoteCodex`（Go 参考执行端：用握手的 `argv` 和那边的 `CODEX_HOME` 启动、按线程找到记录并镜像；没有假的 Codex app-server，agent 是一个记下启动参数的 shell，回合没测）。
13. 发现那边自己开的会话：dsh 的已做（见“远端 DSH”），不用执行端新增请求；Claude、pi 还没做。

## 远端 DSH（用户，2026-11-08）

那台机器上 dsh 自己的工作区和会话（DSH Desktop 开的），这边照样能选、能看、能接着聊。只用现有的 `fs.list`、`fs.read`、`fs.stat`，执行端不用改。代码：`internal/dshhome`（读 dsh 家目录里的文件）、`internal/discover/remote.go`（扫描、镜像）。

- 读什么：家目录取 dsh 的 `home`（握手），没有就 `DSH_HOME`，再没有就 `~/.dsh`。
  - `storages/workspace.json`：工作区（`unit` 为 `workspace`、`version` 2；`global.workspaceIds` 是顺序，`tables.workspaces[id]` 有 `path`、`title`、`sessionIds`；`global.archivedSessionIds` 是 Desktop 里归档的会话）。
  - `storages/session_projcache/sessions/<id>.json`：每个会话一份小文件，`record.identity.cwd`、`rows.title.val`、`rows.timeContext.val.lastMessageTime`。
  - `sessions/--<目录>--/<id>/session.vN.jsonl.zstd`：记录。开头那一帧的第一行是会话头（`cwd`、`origin`、`parentSession`），读前 8KB（不够再读 64KB）就有，用来认子 agent。
  - 版本对不上的一律当没有：工作区退回用会话所在的文件夹，摘要退回用会话头。
- 扫描：每台连着、装了 dsh 的机器每 30 秒一次，连上时立刻一次；只看变了的：`sessions/` 下的目录按修改时间、摘要文件按修改时间；没有摘要的会话每 10 分钟逐个看一次。同时最多 8 个请求。结果存在状态目录 `remote-dsh/<机器>.json`，重启、机器断开时照样列出。
- 列表：全部扫描，有人开的会话的组才列（2026-11-10，见“远端工作区”）。不照本机“开始监视前就有的进归档”：第一次见到就显示，Desktop 里归档的进归档；之后 Desktop 里新归档的这边也归档，归档的有新内容再出来。显示标记的大小按那边记录文件的大小。分组照 `机器ID:路径`。
- 记录：打开时才拉（`Mirror`，增量），放在状态目录 `remote-dsh/<机器>/<会话>/`；拉过的会话，扫描看到变了就跟着拉。断开时用已拉的。
- 接着聊：发消息即接管（本机发现的 dsh 会话同样），在那台机器上 `session/resume`。插件每 5 秒报一次 Desktop 里开着哪些（`held.list`），这些会话显示“在别处运行”。Desktop 开着（拿着写锁）的会话，消息交给 Desktop 自己的那个 agent（插件的 `held.send`；`followup`／`steer`，来源 `user`，文本前带来源标记），任务在 Desktop 里接着跑，这边从镜像的记录里看（`SendReply.desktop`；`ir api message.create --wait` 等记录里出现回复、5 秒不再变化）；Desktop 没有它的 agent 时照常在那边 `session/resume`，被写锁拒绝（`session/writer-held`，Windows 上是命名信号量，这边查不到）就报“正在另一个 dsh（DSH Desktop）里打开”。用户，2026-11-08：执行端断开一次（Desktop 重启），Desktop 回来后会自己载入这些会话并拿着写锁，之前就再也接不上。接管后这边的进程运行期间 Desktop 写不了它，停掉就放开。Desktop 拿着、这边没在跑的会话，网页上改模型、强度直接在 Desktop 里改（`held.set`），不接管；会话状态的 `effortNow` 是它在 Desktop 里此刻跑的档位（2026-11-09）。
- 进 Desktop 的工作区：这边在那台机器上开的 dsh 会话，会话进程里插件的那部分一建出会话就告诉 Desktop 里的插件，由它登记到会话目录的工作区（没有就新建），只登记一次。Desktop 的会话列表只随它自己进程里的会话刷新，别的进程建的会话要重新载入窗口才出现：插件在浏览器里的那一半盯着工作区列表，工作区里有会话列表没有的会话时，让会话列表重新拉一次（每个会话最多三次）。
- 分组（用户，2026-11-08；2026-11-10 改）：Desktop 里不在任何工作区的会话（它的“未分组”）不归组（`workspace` 0，`loose`），不列，除非人开的或挂在拉起者下面；以前自动放进组的留在原组。读不到工作区登记表时照文件夹分组。执行端重新配对换了机器 ID，自动归到旧 ID 分组的会话改归新 ID 的分组。
- 不同步（用户，2026-11-08）：插件在 dsh 设置里有自己的一页“Iridium”（`settings.section`，不在“插件”里；dsh web 和 DSH Desktop 共用这套设置外壳），上面是地址，下面每个工作区一个开关“同步到 Iridium”，最后一行是“未分组”（不在任何工作区里的会话，多是一次性的对话）。关掉的工作区按文件夹记在插件配置的 `unsynced`，未分组记在 `ungrouped: false`，随 `held.list` 报给这边（`unsynced`、`unsyncedUngrouped`）；这些会话（连同它们的子 agent）不列出，新会话的工作区列表里也没有，改了几秒内生效。只是这边不列，执行端照样能读那些文件。
- 隐藏：撤了（2026-11-10）：组列不列由里面有没有人开的会话定，组的 `hidden`（库、`PATCH`）删掉。
- 同步（用户，2026-11-09）：远端组右键菜单的“同步 DSH”（那台机器装了 dsh 才有；2026-12-04 起接口已删）立刻重读那台机器：工作区和会话（不等 30 秒的扫描）、模型和供应商（带 Desktop 此刻的设置重新探测，不用 3 分钟的缓存）、预设；那台机器的会话随即刷新。在跑的 agent 用的还是启动时的，下次启动才换。
- 插件在 Desktop 进程里用 dsh 自己的服务：`sessions.list()`、`agents.get()`、`sessionController.selectModel`（插件的 `held.js`），`workspaceRegistry` 的 `resolveByPath`、`create`、`attachSession`。`ir` 的接入没有 `held.list`：不显示 Desktop 里开着的。

## 挂元素（2026-11-11）

会话页面上多出的东西（`docs/next/plugin.md`）：一段 Satori 元素，挂在会话的某个位置，网页照元素画。核心不看内容，只存、显示、把按下的按钮交回挂它的一方。现在网页认一个位置 `effort`：思考强度滑条右边，第一个按钮是那把键，其余的按钮在键按下时排在滑条下面一行（子模式）。`<button>` 多认 `pressed`（开着）、`disabled`、`title`（说明或原因）。

- 来源：Iridium 自己（Claude 的 UltraCode，`from` 为 `ir`）；执行端（`m:<机器>`，事件 `session.attach {session, place, content}`：`session` 是那台机器上 agent 自己的会话 id，执行端在本机时是本机的会话，`content` 是字符串或按语言的 `{"zh": …, "en": …}`，空即去掉；执行端断开，它挂的都去掉，重连后它再挂）；应用（`a:<应用>`，`PUT /v1/internal/sessions/{id}/attach/{place}`）。
- 限制：位置名 `a-z0-9-`，至多 16 字；一份至多 4KB；同一来源一个会话至多 4 段；存内存，重启后由挂的一方再挂。
- 按下：网页 `POST /v1/internal/button {id: "att:<会话>:<from>:<按钮 id>"}`，权限同改强度。`ir` 的就地切换；执行端的发事件 `session.button {session, id, user: {id, name}}`；应用的发 `interaction/button`，只给这个应用。
- dsh 插件：服务 `iridium`（Desktop 进程和会话进程里都有）`attach(session, place, content)`、`onButton(fn)`；会话进程里的经本地的桥（`bridge.js`）交给 Desktop 里的插件，再经执行端连接发给这边。OMD 的 Ultra 在插件里一个子插件（`omd.js`，插件里唯一认识 OMD 的文件，注入 `omd`、`iridium`，没装 OMD 时不启用），用这个服务挂键和子模式；Ultra 开着时别处改了档位（dsh 的 `model/selection` 事件），它按新档位把 Ultra 重新打开（用户，2026-11-11：并进 dsh 插件，只装一个）。

## 通道（2026-11-09）

核心（`internal/session`、`server`、`cli`、`chat`、`remote`）不认识具体的 agent：某个 agent 独有的事放在它的通道里（`internal/harness/<agent>`），核心按会话的 agent 取通道、只问能力（`harness.Stater`、`Sender`、`Setter`、`Launcher`、`Models`、`Presets`、`Syncer`、`Retuner`、`Imager`），在 `cmd/iridium` 接线。静态的差异仍写在 `agents.Info` 的行里，驱动的差异仍是驱动的可选接口。

- dsh 的通道（`internal/harness/dsh`）：DSH Desktop 拿着的会话（`held.*`：状态、转交消息、改模型强度）、模型目录（探测）、预设、启动时问插件的 `agent.presets`、`agent.prepare`（远端，和本机的 Desktop）。
- 工具读的图（`Imager`，2026-11-09）：记录里只写 handle、不带图的，由通道读。dsh 的 `read_image` 把图存进附件库（`<home>/attachments/v1/objects/<前两位>/<sha256>`），记录里是 `sha256:<hex>`；通道按会话所在的机器读本机的或经执行端 `fs.read`，核对 sha256，最近读的在内存里留 64MB。执行端不用改。
- `Setter` 对在这边跑着的会话也问（2026-11-09）：由通道说是不是它的。dsh 的不接在这边跑着的会话，照旧走驱动。
- Claude、Codex、pi 暂无通道：它们的差异都在 `agents.Info` 和驱动接口里。
- 新接口只加在核心真要做决定的地方（显示状态、发消息、改设置、启动、显示图片），形状按核心的决定定，不按某个 agent 的协议定；只属于 dsh 的概念留在它的通道里。
- 守护测试 `internal/harness/neutral_test.go`：核心包里出现 dsh 的名字就失败。还没搬的列在它的 `pending` 里：`/dsh/` 路由、`SendReply.desktop` 的等待、远端 dsh 会话的发现（`internal/discover/remote.go`，最大的一块，单独做）。UltraCode 的键在核心里画（`internal/session/attach.go`），和插件挂的走同一条路。

## 远端的 ir（用户，2026-11-08）

跨机器的多 agent 协同：本机的主 agent 经 @ 知道远端的位置，用 `ir new <agent> <电脑>@<节点>:路径` 给那边的 dsh 派活、看结果、搬文件；派出的会话挂在它下面（“远端工作区”）。那边的会话也能回过来找它。

- `ir new <agent> <电脑>@<节点>:路径 "任务"` 在那台机器上开（路径按那边的写法，`~` 和空是那边的家目录；`/@ir/host@<节点>/<路径>` 是主机，写法见 `node.md`“名字”）。`--workspace <组>` 放进指定的组。会话里跑的，新会话挂在拉起者下面。`ir api channel.list guild_id=<组>` 只列那个组的会话；`channel.list`、`guild.list` 的目录一律写全：`/@ir/host@<本机名>/~/ir`、`/@ir/mac@<本机名>/Users/k/x`。位置的写法见 `internal/place`（网页 `web/src/places.ts`，同一张用例表）。
- 那边的 `ir`：执行端握手声明 `irClient`，这边每次在那边启动 agent 时生成一个只属于这个会话的 TOKEN（前缀 `irs_`，托管目录只存它的哈希，重启一次换一个），经 `IRIDIUM_TOKEN` 给执行端；执行端在这个会话的托管目录里放一个 `ir`（`holds/<会话>/bin/`），排在它 PATH 的最前面，地址（自己连的那个，`IRIDIUM_URL` 给了就用它）和 TOKEN 直接写在里面：agent 跑的命令不一定拿得到它的环境变量（dsh 跑命令就不带 `IRIDIUM_*`，2026-11-08 实测）。dsh 插件的是 `ir.js`（`ir`、`ir.cmd` 用插件所在的 node 跑；DSH Desktop 里是它自己的程序，带 `ELECTRON_RUN_AS_NODE`）；`ir join` 的是这个二进制本身（脚本再执行 `bin/.ir/ir` 这个链接，按名字 `ir` 进命令行模式）。
- 那边的 `ir` 只转发：把参数和当前目录发到 `POST /v1/internal/cli`，这边照常跑 `ir`，输出一行一行流回去，最后是退出码。请求算那台机器的 Bot 发的、代表这个会话：Bot 的规则照旧，算 agent 发的（消息并进对方当前回合），信里写成来自这个会话。Bot 被删，它的会话 TOKEN 一起失效。
- 那边能用的：`new`（目录写全，可开到别的机器）、`send`、`wait`、`read`、`ls`、`find`、`stop`、`archive`、`unarchive`、`rename`、`ws`、`apps`。不能用：`cp`、`files`、`sh`、`run`、`secret`、`bot`、`usage` 和管理命令，这些碰的是 Iridium 所在机器的文件、命令和秘密，留给本机的会话和面板。
- 2026-11-11 起 `ir` 只剩 `ir api`、`ir run`；那边能用 `ir api`。2026-12-03 起（kumo）那边也能用 `ir sh (<电脑>@<节点> | /@ir/<电脑>@<节点>/<目录>) -- 命令` 和 `ir cp <从> <到>`：就是 `ir api` 的 `machines/{id}/shell`（等到结束，边跑边出，退出码照搬）和 `files/copy` 的简写，权限不变。`files/copy` 在 HTTP 上只给别的电脑上 agent 的 `ir`（会话 TOKEN），要不是访客，跟它已经能 `ir sh host@<本机名>` 一样；网页、Bot 的 TOKEN 照旧 403。`ir run` 仍只在主机上。
- 系统提示：执行端有 `ir` 的，给那边能用的命令（`irhelp.Remote`）；没有的，不提 `ir`。文件链接那行都给（2026-12-07 起，kumo 定）；秘密、Bot 两行只给主机上的。
- 2026-12-07 起那边的 `ir` 能用 `POST internal/links`：会话所在那台电脑上的路径（写全），经执行端读来复制到主机再给链接（`docs/api.md`“文件链接”）。

## 暂不做

目录传输。

## 停不掉的进程（2026-11-19）

- 执行端说没有这个进程（`hold.stop`、`hold.tail`、`hold.write` 回 `not_found`）：中继当场记成已结束，不再等一个不会来的退出。
- 停止没有被照办：2 分钟后杀掉，4 分钟后直接记成已结束，各在日志里说一次；电脑不在线时不算时间，停止等它回来再送到。空闲回收不再每 30 秒对同一个进程重说一遍。
- 打断 30 秒后回合还在跑：停掉它的进程（会话还在，下一条消息再启动）。
- 日志里每个回合结束记一行 `turn ended`。主机上 `kill -USR1 <iridium 的 pid>` 把所有协程的堆栈写到状态目录的 `stacks-<时间>.txt`，用来看卡在哪。
