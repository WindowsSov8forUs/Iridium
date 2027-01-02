# Iridium 接口

Iridium 自己的接口都在 `/v1/internal/` 下：Satori 规范的 internal 路由（advanced/internal.md），Satori 的标准方法、事件和对应关系见 `docs/satori.md`。带了 `Satori-Platform`、`Satori-User-ID` 就必须是调用者自己的（否则 403 `login_mismatch`）。两个入口，路径相同：

- HTTP：新实例监听 `127.0.0.1` 从 `7650` 起首个空闲端口（配置 `listen`；以 `ir status` 为准），给网页和应用，前面是登录门（`docs/gate.md`、`docs/web.md`）。未开启登录门（`!config.Gated`）时只认回环主机名与 `hosts`、检查 `Origin`，本机请求带登录 cookie 是那个人；配了 `public.origin` 或监听非回环地址后，每个请求都要网页登录或 TOKEN（Passkey 可选）。
- unix socket：`$XDG_RUNTIME_DIR/iridium/ir.sock`（0600），给本机的 `ir`，不经过门，算本机：带 `X-Iridium-Login`（`ir login` 存下的）是那个人，没有是谁也不是，能管机器、不能在频道说话（403 `login_needed`）。`ir` 认出是 agent 在调（环境里有 `CLAUDECODE`、`CODEX_THREAD_ID`、`IRIDIUM_SESSION`，或者没有终端）时带头 `X-Iridium-Agent: 1`，这时不回任何秘密（见“需要”）。`ir` 还带 `X-Iridium-Session`（它所在的会话：`IRIDIUM_SESSION` 或 agent 自己的会话变量）；那个会话是别的终端经 Iridium 开的，这个请求就算那个终端的：信任与否照它，记它的用量和来源（agent 在某个应用开的会话里调 `ir`，等于那个应用自己做）。

来源：每条交给 agent 的消息开头是 `[终端名] `（`/` 开头的命令除外），名字取发送时终端的名字。库里记下这条输入是哪个终端（ID）发的、用的什么名字；读记录时服务端按 Iridium 自己写进去的输入认（Claude：发消息时给的 uuid；没有 ID 的 agent：`store.SourceByText` 比对输入记录），去掉前缀，消息块带 `from`（名字）和 `fromTerminal`、`fromLogin`：`fromTerminal/fromLogin` 是发它的人的全写 ID（按最后一个 `/` 切成 `<节点>`、`<登录>`），取头像用。用量行按终端 ID 记，改名不丢。经 unix socket 的 `ir api message.create`、`ir api channel.create` 只要带着它所在的会话（`X-Iridium-Session` 头，取自 `IRIDIUM_SESSION`、`CLAUDE_CODE_SESSION_ID` 等环境变量，或正文的 `caller`），前缀就是 `[ir:<会话 ID>] `，`from` 也是它，页面画成那个会话的来信（名字：会话改过的名字，否则“Claude · 工作区名或文件夹名”）；有没有 `X-Iridium-Agent` 都一样。终端（`fromTerminal`，记用量的）照旧：开那个会话的终端，否则本机。网页和 TOKEN 来的请求不认 `caller`。

类型都在 `internal/api`。`go generate ./internal/api` 用 tygo 生成 `web/src/api/types.gen.ts`，前端只用它。生成的文件进库，改了 Go 的类型要一起重新生成提交；`scripts/check-types.sh`（CI、发布和 preflight 都跑）重新生成一遍，对不上就失败。

出错时状态码非 2xx，正文 `{"code": "…", "message": "…"}`（决定 8）：`code` 是登记过的原因（`internal/fault/kinds.go`，见 `docs/faults.md`），判断出了什么事只看它，不看状态码。状态码只分大类：400 请求不对；401 TOKEN 或登录无效；403 拒绝；404 没有这个接口（头像没设、网页的页面不在也是 404）；409 现在的状态做不了；422 东西不在或不对；429 到了上限；502、503、504 别处没答或正在重启。

### 节点和电脑（`docs/node.md`，2026-12-07）

- 存的是 ID，写的是名字。名字按种类唯一（电脑和电脑比，节点和节点比，本节点自己的名字（`server:name`，没设是主机名）算节点的）；占了 409 `name_taken`。`host`、`主机`、`本机`、`local`、`Iridium` 保留，都指本节点；形如终端编号（`t-1a2b`）的名字不收。
- 改名后旧名字留作别名（每个至多 8 个），照样找得到，回答里写新名字；别的应用拿走这个名字时别名作废。
- 地点写作 `/@ir/<电脑>@<节点>/<路径>`，主机写作 `host@<节点>`（`node.md`“名字”）；相对路径在 agent 运行的机器上从工作目录算起，在别处从家目录算起。名字由收到请求的这个 Ir 解析。`C:\x`、`c:/x`、`C:` 是 Windows 盘符，不是名字。写得不全 422 `bad_place`，写出全写。回答里的地点都写全。
- 名字什么也找不到：422 `no_such_node` 或 `no_such_computer`；找到但没连着：电脑 `offline`，节点按原因分（`docs/faults.md`“节点没答”）。
- `GET /v1/internal/nodes` → `Node[]`：`{id, name, kind, online, aliases}`，本节点在前（`kind: "self"`，`id` 空，`aliases` 是保留名），然后各个连过来的 Ir（`kind: "link"`，按名字）。
- 每次配对都是新应用：不再按名字或机器标识认“同一台”（没有 `onHost`、`hostHome`、`under`）。
- 0.3 之前的字段已删（kumo，2026-12-09）：`NewSession.machine`、`NewMember.machine`/`app`/`login`（`agent: link` 也不收）、`?machine=`（文件、目录、用量）、用量的 `?terminal=`、`Copy.fromMachine`/`toMachine`、资料的 `nick`（用 `name`）、会话状态的 `nick`（用 `agentName`）。`/v1/internal` 的请求体里带了 400；Satori 的 `_data`、查询参数里的不认（当没有）。

## 请求

`/api` 与 `/api/*` 旧路径固定返回 404 JSON，不落回网页首页（`internal/server/legacy.go`）。

会话列表是 `GET /v1/internal/sessions[?node=<名字或 ID>]`（`Session[]`；`node` 只列在那个节点上的，`host` 是本节点；会话行的 `node` 是它在哪个 Ir 上（空是本节点），`computer` 是目录在哪台电脑上；频道是其中 `channel` 为真的行；2026-12-06 起 `channel.list` 只列频道）。频道的开、改、归档，读记录（`block.list`），频道消息的修改和撤回（排队的副本跟着），回答提问，走 Satori（`docs/satori.md`：`channel.create`、`channel.list`、`message.list`、`message.get`、`message.create`、`channel.update`、`message.update`、`message.delete`、`/v1/internal/button`）；会话的改名、归档、置顶、位置、拖出来走 `PATCH /v1/internal/sessions/{id}`（2026-12-06，之前是对会话 ID 的 `channel.update`、`channel.delete`）。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `GET /v1/internal/sessions/{id}` | → `SessionState` | 打开的会话的状态，和携带状态 `session:<id>` 同一份 |
| `PATCH /v1/internal/sessions/{id}` | `SessionPatch{name?, cwd?, pinned?, archived?, workspace?, order?, detach?}` → `{ok}` | 改一个会话；频道 ID 422 `no_such_session`（频道用 `channel.update`）。`workspace` 没有这个组 422 `no_such_workspace`；网页来的，`byAgent` 不算 |
| `GET /v1/internal/sessions/{id}/first[?record=0&since=<ms>]` | → `{session, page?, members?, reads?, log?, sessions?, work?}` | 会话页的首屏，一次给齐：状态、记录最新一页（`block.list`）、成员；频道里还有别的 agent 时再加已读、频道日志（`message.list`，往前补到记录这一页的开头）、其他 agent 的状态、它们每条话底下的工作（`work`：所在记录的位置和那里的块）。每一部分就是对应接口以调用者身份的回答，取不到的不给，网页照旧单独去取。`record=0`：网页已有记录，不给 `page`，`since` 是日志要补到的时间（0：全部） |
| `GET /v1/internal/sessions/{id}/image?at=<at>&n=<n>&size=` | → 图片 | 工具结果（`Result.images`，`at` 是结果的）给模型的第 `n` 张图，取自 agent 的记录，不读文件现在的样子：Claude、pi 和 MCP 工具的在结果里，Codex 的 view_image 在脚本的输出里（脚本只看了一张、只交出一张，当时没有别的调用、也没有后台还在跑的脚本时，才认得出是哪张；认不出的不列进 `images`），dsh 的 read_image 在它的附件库（经通道，远端经执行端）。只给 PNG、JPEG、GIF、WebP，按内容的 ETag；带 `size`（32 到 4096）给最长边不超过它的小图，本来就不超过的给原图。没有这张 422 `no_such_image`，不在了 410，所在机器没连上 409，脚本还没跑完 425（稍后再问） |
| `POST /v1/internal/sessions/{id}/interrupt` | → `{ok}` | 停掉当前回合（Esc），agent 留着。队列暂停 |
| `POST /v1/internal/sessions/{id}/tasks/{task}/stop` | → `{ok}` | 停掉一个后台任务（`tasks[].stop` 为真的才行，Claude 的 `stop_task`），回合和别的任务照常 |
| `POST /v1/internal/sessions/{id}/stop` | → `{ok}` | 停掉 agent 进程（关 stdin，写完记录自己退出）。会话还在，下一条消息再拉起。队列暂停 |
| `DELETE /v1/internal/sessions/{id}/turn/permission` | → `{ok, changed, turnHolders, turnRevoked}` | 仅本人可调：从当前运行回合撤销自己的权限（含已绑定登录），不停止回合；若全部撤销，后续机器调用立即返回 403 |
| `POST /v1/internal/sessions/{id}/recheck` | → `{gone}` | 立刻再看一次它的目录在不在（`channels.md`“路径不存在”）：还不在 `gone` 为真；回来了就出归档。访客不能 |
| `POST /v1/internal/sessions/{id}/confirm` | `ApprovalAsk{reason}` → `ApprovalState` | Claude 的 auto 模式拦下它要的一步时，一条命令：进程立刻切到 manual，只为下一步，交人确认（见“一步确认”）；只有会话自己的 agent 能问，别人 403 |
| `GET /v1/internal/approvals` | — → `Approvals` | 等这个人批的（`Approval`：`kind` `step` 是会话要跑的一步，`ask` 是它的卡；以后别的种类也进这里）；只给人，只列这个人自己触发的回合提的（`origin.go`；别人触发的不列，会话里的卡照旧能答；kumo，2026-12-04） |
| `GET /v1/internal/agents` | → `AgentInfo[]` | 能开的 agent：审批模式（`modes`、`defaultMode`、`modeSwitch`：now / next turn / restart）、有没有上下文分项、有没有额度窗口、能不能开 ultracode（`ultracode`）、程序装没装（`missing`：PATH 上找不到；这时 `channel.create` 立刻 400，不等 agent 自更新那 30 秒，网页把它画淡，点了只提示未安装） |
| `GET /v1/internal/settings` | → `Settings` | 设置的配置项：空闲回收（设置页不放，只改配置文件或经接口）、隐藏的额度条、各 agent 新会话的审批模式（设置页暂不放）。管理权 |
| `PUT /v1/internal/settings` | `SettingsPatch` → `Settings` | 只改给了的项，写进配置文件，马上生效。面板权 |

## 消息页

- 一页最多 20 条消息（你的话、agent 的话），中间的块跟着走，最多 200 块。
- `start`：这页第一行的字节位置，往回翻用 `before=<start>`。`end`：这页覆盖到哪，取新的用 `after=<end>`。`more`：前面还有。
- 块（`Block.kind`）：`user`、`assistant`、`thinking`、`tool`（同页的结果在 `result` 里）、`result`（调用在别的页，按 `id` 拼）、`system`（`event`：`compact`、`api_error`、`local_command`、`interrupted`、`unreadable`、`iridium`）。`iridium`：Iridium 自己写给 agent 的话（恢复提示、“继续”），`text` 是原文，页面画成居中一行淡字。
- 工具参数、结果、思考、系统行超过 2000 字只给开头，`length` 是全长，全文按 `at` 取。你的话和 agent 的话不截。

## 携带状态

网页和本机页面连接 Satori 的 `/v1/events` 时，可在 IDENTIFY 里带 `_watch` 指定订阅键。切换会话时发 op 6 WATCH `{keys}`，每次传完整的键列表，最多 512 个。服务端用 op 7 STATE `{type, data}` 推送，`type` 为 `state` 或 `draft`。只接受网页登录和本机连接的订阅，其他应用发来的 WATCH 会被忽略。

状态每次整份推送。例外：IDENTIFY 带 `_rows: true` 时，`live` 和 `archived` 第一次整份，之后 `data` 里没有 `value`，换成 `rows`，只含上次推送之后变了的行：

```json
{"key": "live", "rows": {"set": [{"at": 0, "row": {"id": "…"}}], "gone": ["…"]}}
```

先去掉 `gone` 和 `set` 里的行，再把 `set` 的行按顺序插到 `at`。没变的行换了次序，或变的行比没变的多，仍整份推送。

| 键 | 值 |
|---|---|
| `list` | `Session[]`：全部 |
| `live`、`archived` | `Session[]`：`list` 拆成两份，没归档的、归档的，各按 `list` 的顺序。页面订这两份、自己合成 `list`：归档的占大半又很少变，其余的一变不用连它整份再发（kumo，2026-12-18：主实例 2336 个里 1567 个归档，每次 1.6 MB） |
| `guilds` | `Guilds`：文件夹组（按拖成的顺序，没拖过的随后）和文件夹的标记（`FolderMark`：颜色、置顶、拖到的位置），2026-11-11 取代 `workspaces`、`places`、`colors` |
| `session:<id>` | `SessionState`：状态、提问（带 `card`）、后台任务、等着的 `ir sh` 命令（`waits`，带所属频道，不计入进程保活任务）、模型（`model` 在用的，`pick` 设的）、审批模式、思考强度（`effort` 设的，`effortNow` agent 说在用的）、可选的模型/模式/强度、`ultracode`（只 Claude）、`attached`（挂在页面上的元素，见“会话设置”）、待发队列、上下文总数、`tokens`（会话累计的输入：未缓存、读缓存、写缓存，和用量同一批记录；页面在上下文弹窗里算缓存命中率）、等额度到几点、`tail`（块带 `files`）、`end`、`proc`、出错原因、`next`（Claude 自己清空了：对话接着在这个会话里，页面跟过去）、`commands`（给输入框的命令面板：人人都有的 `clear`、`compact`、`context`、`usage`、`model`、`effort`、`mode`，不带说明，页面按语言写；再接 agent 握手报的） |
| `context:<id>` | `Context`：上下文用了多少、分项。回合结束、压缩后，回合中调用工具时最多 30 秒一次更新；存在托管目录，没进程时也有 |
| `needs` | `Needs`：等人处理的需要（见“需要”） |
| `update` | `UpdateState`：有没有新版本、更新到哪一步 |
| `terminals` | 一个计数：应用或机器变了，重新取 `GET /v1/internal/apps`；首次变化立即推送，随后 2 秒内的连续变化合并为窗口末尾补推一次 |

不认识的键、不给这个连接的键（如 `needs` 给主机和非访客的网页登录全部，给访客和应用只有它自己发起的回合的提问，同 `GET needs`）不让 WATCH 失败：先为每个发一条 `state`，`{key, value: null, ignored: "unknown" | "forbidden"}`，其余照常。

`list` 和会话按调用方看得到的给（见 `docs/access.md`“成员”）。应用被移除、网页登录退出、`public.origin` 改了，连接就断开。值里的凭据打码（见“凭据”）。

事件：

- `state`：`{key, value}`，一样东西的整份。不存在时 `value` 是 `null`。
- `draft`：`{session, proc, n, text, done?}`，agent 正在打的字，接在第 `n` 段草稿后面。`done: true`：这段写完了，不会再有字（开始调工具、写下一段），页面去掉光标；它的话随后在记录里来。
- 思考（otae-c，2026-12-07）：同一个事件带 `thinking: true` 和 `at`（这段思考开始的毫秒）。`n` 是思考自己的段号，和字的草稿分开数；它开始写字、调工具、回合结束就算想完，不另发 `done`。Claude Code 现在不给思考的字，只有空的 `text`：只说它在想。只发给看得到这个会话本身的连接（访客只经频道看到它的话时不发）。

规则：

- 同一连接切换频道时，保留仍在订阅的键及其状态，服务端只发这些键的变化和新增键的完整状态。传空列表取消全部订阅。重新订阅、断线重连或权限变化时，按当前权限发完整状态。
- 每个键的状态有变化时发送整份，250ms 内最多一次，只发最新的。
- 读得慢时中间的状态直接丢掉，只送最新的。
- 草稿每 100ms 攒一包，只拼接不丢。有状态要发时，攒着的草稿先发、排在它前面：带了块的状态不会抢在这段话的草稿之前。

页面怎么用：

- 打开会话：取最新一页，记下 `end`。`session:<id>` 的 `end` 比自己的大：
  - `tail.blocks` 不是 `null`，且自己的 `end` 在 `[tail.start, tail.end]` 里：直接用。位置在自己 `end` 之后的追加；`at` 已有的换掉（工具的结果来了）。`end` 记成 `tail.end`。
  - 否则（块大、块多、中间丢过状态）`after=<自己的 end>` 取新块。
  - `tail` 至少往回盖 1 秒；只装没截短的块，JSON 不超过 16KB。
- 草稿：同一 `proc`、同一 `n` 的 `text` 接起来；`n` 变了或来了 `done`，这段封口（记录里马上会有这段话）；`proc` 变了，丢掉所有草稿。只有空白的草稿封口就丢（记录不收空白）。
  - 记录里来了 agent 的话，按字找它的草稿（开头 32 个字一样），换掉它和它前面的；找不到（字先到、草稿后到），记下，等那段草稿封口时字一样就丢掉。
  - 光标只画在没封口的最后一段，会话不在忙时不画。重连后清掉草稿，照 `end` 取新块。

## Iridium 重启后

托管进程和 agent 照跑；新的 Iridium 接上每个还在跑的托管进程：

- 托管目录 `seen.json` 记着上一个 Iridium 读 `out.log` 读到哪（每秒最多写一次，退出时写一次）。那之前的输出重放，只为恢复驱动的状态；之后的（停机期间回合结束、用量、提问）照新来的处理。没有这个文件的（旧版）当全读过。`parts`：上一个 Iridium 是边跑边记用量的；没有它的（只在回合结束时记），进行中那一轮已花的在接上时补记。
- 再发一次握手。Claude 回 `initialize` 时带 `pending_permission_requests`（还在等答复的提问，原样的 `control_request`），挂着的提问以它为准：没答的回来，带卡片，照常能答；答过的不再出现。
- 上下文（托管目录 `context.json`）和额度（状态目录 `quota.json`）是上次读到的值和读的时间（`at`）。上下文随回合读（回合结束、长回合里每隔一阵）；额度不随回合，每分钟单独读一次：每个 agent 和账号找一个在跑的进程问（Claude `get_usage`，Codex `account/rateLimits/read`，都不花额度），没有在跑的进程时通常不自己读（`agy` 与 `opencode-go/` 支持独立查额度，详单见 `ir api help quota`）；有人展开额度条、打开电脑的详情或为它打开用量时主动读一次（`POST /v1/internal/quota/refresh`，kumo，2026-12-04）：Claude、Codex 起一个不跑回合的进程问完就停，同一个 agent 一分钟至多一次；额度的 `live` 要等这个 agent 和账号又有进程在跑。额度只有 Iridium 这台的（kumo，2026-12-04：agent 只在这台跑），以前在别的电脑读到的不留。窗口的每次变动另记在库里（`quota_readings`，`docs/schema.md`），供估算用，接口还不给。
- 托管进程在停机期间已经退出的：不补读它的输出，按它的退出处理。

## 状态灯（`Status`）

`idle` 无灯，`starting` 启动中，`running` 运行中，`compacting` 压缩中，`waiting` 需要你（有提问），`error` 上次进程出错退出（原因在 `SessionState.error`），`elsewhere` 在别处运行（只读）。`live` 说 agent 进程在不在跑。

`workChannel`：agent 在干活时，这一轮接的是哪个频道的呼叫（路由 `WorkChannel`，server 经 `SetWorking` 注入）；空是在歇着，或这一轮是它自己起的。频道的灯（侧栏、顶栏工作键）只在这个频道算它在干活，别的频道不亮（kumo，2026-12-07）。

## 文件夹组和目录

群组可手动创建、可不绑定文件夹、允许同目录多组，支持一层子群组（`Workspace.parent`，见 `docs/前端设计规范.md`）以及获准使用的共享节点目录。

- **自动归组（`GroupFor`）**：新会话或频道归入包含其目录的**最深**的组（`len(w.Path) > depth`）；本机若无匹配组则按该目录新建组，接入电脑上的目录不自动建组（须手建）；标为已移除组的目录留在未分组。家目录、`/` 与盘符根绑定的组只收正好位于该层的会话与频道，不会吞并子目录项目。
- **子代理**：`subagent: true`，`parent` 为父会话；只读，发消息回 409。
- **显示与归档（`shown`）**：会话带显示标记时在主列表显示，否则为归档（`Session.archived: true`）；归档会移除标记、记录长度并停止托管 agent，恢复时重新设标记；归档后的托管会话在 agent 开始回合或收到消息时会自动设回显示标记回到主列表。
- **会话环境变量识别顺序**（`internal/agents/agents.go` `SessionVars`）：`IRIDIUM_SESSION`、`CLAUDE_CODE_SESSION_ID`、`CODEX_THREAD_ID`、`CODEX_SESSION_ID`、`DSH_IRIDIUM_SESSION`、`DSH_SESSION_ID`、`PI_SESSION_ID`、`ANTIGRAVITY_CONVERSATION_ID`、`OPENCODE_IRIDIUM_SESSION`。
- **人开的和挂着的（`Session.own` / `detach`）**：有 `launcher` 的会话需手动拖出或 `detach` 才算 `own`；无 `launcher` 的托管会话经创建打开（`openers` 表记录）算 `own`。`launcher` 缺失、已归档或为子代理时按独立会话展示（服务端 `session.standOf` 与前端 `tree.ts` `standing` 共用 `internal/session/testdata/standing.json`）。
- **列表推送**：列表变化攒 200ms 推一次 `list`（`live` / `archived` 仅推变化的一份），变更会话另推 `session:<id>`。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `POST /v1/internal/guilds` | `NewGuild{name?, path?, color?}` → `Workspace` | 群名和目录至少填一项；无目录或本机目录须非访客。`path` 可为空（未绑定）、本机目录、本人接入电脑的目录（`usesComputer` + `ownComputer`）或获准共享的 Link 节点目录（`readsShared`），写成地点（`/@ir/<电脑>@<节点>/<路径>`）；目录不存在回 422 `no_such_path`，非目录回 400。允许同目录建多个组（不回 409）。建的人没有“全部群组”时自动加入其可见群组；有目录时清掉“删过组”标记并收纳未分组中落在其下的行。 |
| `PATCH /v1/internal/guilds/{id}` | `GuildPatch{name?, color?, path?, position?, parent?}` → `{ok}` | `path` 可绑定或更换目录，传空串只解绑，组内频道保留。`name` 改名。`position` 移到第几个（0 最前，和 `guilds` 的顺序一致；拖动或菜单上移下移）。以前的 `split`（按子文件夹拆开）去掉了（kumo，2026-12-01），拆开过的组照旧（`flat`）。管理成员可用；组在自己电脑上的，主人可改 `name`、`color`，其余仍归管理成员 |
| `DELETE /v1/internal/guilds/{id}` | → `{ok}` | 删掉组，频道留在未分组，文件夹不动。管理成员，或组所在电脑的主人。删的人没有“全部群组”时，先把本人写进组内各频道的人里，删后仍看得到这些频道 |
| `GET /v1/internal/actors?node=<节点>` | → `ActorList` | 严格只读列出已批准的 Bot、频道脚本与定时唤醒（不含令牌与脚本源码）；带 `node` 时转发到对应节点（`Member` 可读，无跨节点写接口） |
| `GET / PUT / DELETE /v1/internal/guilds/{id}/avatar` | 图片或 JSON 中的 `avatar` | 看得到群组即可读头像，设置和删除头像限管理成员，或组所在电脑的主人。图片格式和大小限制同频道头像。 |
| `PUT /v1/internal/guilds/order` | `GuildOrder{keys}` → `{ok}` | 侧边栏文件夹组完整排序：支持本机分组 `w<id>` 与 Link 远端分组 `w<node>/<id>` 自由混排，持久化至 `group_order` 并通过 `guilds` 状态 `order` 下发。只有面板和本机 |
| `GET /v1/internal/folders?path=` | → `Folders` | 选择器：只列文件夹，不列隐藏的，按名字排；链接只在指向能进的文件夹时列。`path` 是地点（`/@ir/<电脑>@<节点>/<路径>`）；路径为空或 `~` 是家目录（本机是第一个根）。`parent` 为空表示到顶了 |
| `POST /v1/internal/folders` | `NewFolder` → `{path}` | 在 `path`（地点）里新建文件夹 `name`：`path` 要是文件浏览器读得到的（路上有点开头的也行，kumo #4740），选择器的根外也行；`name` 可以以 `.` 开头，不能带 `/`、`\` 和 Windows 不许的字符（`:*?"<>`、竖线），最长 255 字节。已有 409 `exists`，系统不让 403 `no_permission`；别的 Iridium 共享的文件夹里也能建（那边是旧版时不能） |

- 本机、电脑、别的 Iridium 是同一条路（`Server.folder` 的 `folder.Folder`，`internal/server/picker.go`），各处自己的限制照旧（本机的守卫、执行端的根、共享的文件夹）。本机的选择器默认只能在家目录里（配置 `folderRoots` 可改），先解析符号链接再比；`~/.ssh`、`~/.claude`、`~/.codex`、`~/.pi`、`~/.dsh`、`~/.gemini`、OpenCode 的配置、数据和状态目录和 Iridium 的状态、配置目录一律不给（403）。不存在 422 `no_such_path`。

## 文件和上传

代码在 `internal/files`（路径检查在 `internal/pathsafe`），路由在 `internal/server/routes_files.go`。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `GET /v1/internal/sessions/{id}/files/{ref}` | → 文件 | 支持 `Range`/`If-Range`；`ETag`（大小 + 修改时间）；`X-Sha256` 和 `Repr-Digest`（64MB 以下当场算，大的算过才有）。`?download` 强制下载 |
| `GET /v1/internal/sessions/{id}/files/{ref}/thumb?size=1024` | → 图片 | 缩略图，最长边默认 1024（32–4096）。png/jpeg/gif/webp；按路径 + 大小 + 修改时间缓存在状态目录 `thumbs/`；SVG 原样给 |
| `GET /v1/internal/sessions/{id}/files/{ref}/info` | → `FileRef` | 带 `sha256` |
| `POST /v1/internal/sessions/{id}/uploads` | `NewUpload` → `Upload` | 建上传任务。超过 `uploads.maxFile`（默认 2GB）是 413 |
| `PUT /v1/internal/uploads/{upload}?offset=<n>` | 块 → `Upload` | `offset` 必须等于 `received`，否则 409（正文也带 `Upload`）。一块最多 64MB；块大小客户端定（8–50MB，按测到的速度） |
| `GET /v1/internal/uploads/{upload}` | → `Upload` | 已收多少（续传从 `received` 接着发）。断在半块时，到达的部分也算 |
| `POST /v1/internal/uploads/{upload}/complete` | `{sha256}` → `Upload` | 核对 sha256，对上了原子改名，`file` 里是引用。对不上 422，已收的丢掉，从 0 重传 |
| `DELETE /v1/internal/uploads/{upload}` | → `{ok}` | 取消 |

只走 unix socket（本机 `ir`）：

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `POST /v1/internal/sessions/{id}/attach` | `{path}` → `FileRef` | 把本机文件当这个会话的附件（给它一个文件链接，64MB 以内复制），`ref` 是链接 id、`path` 是原路径 |
| `POST /v1/internal/links` | `{path}` → `FileLink` | 给文件一个文件链接，见“文件链接”；`path` 是地点（`/@ir/<电脑>@<节点>/<路径>`）；HTTP 上只给别的电脑上 agent 的 `ir`（会话 TOKEN）和别的 Iridium 转来的 agent（普通本地调用给 `ref` 返回 400，须传 `path`；`{ref}` 仅用于对端运行该会话并通过 Link 转回的已有文件链接，`docs/link.md`“文件链接”） |
| `GET /v1/internal/files?path=<位置>` | → `DirListing` | 列一层；`path` 是地点 `/@ir/<电脑>@<节点>/<路径>`（电脑上的路径是它自己的写法，空是家目录） |
| `GET /v1/internal/files/stat`、`files/read`、`PUT files/write`、`PUT files/commit`、`POST files/mkdir`（`?path=/@ir/<电脑>@<节点>/<路径>`） | | 文件夹的读写（`folderWire`），HTTP 上只给经 app 来的 agent 的 `ir`（`callerFiles`）以及连着的节点以 `linkLogin` 转来的文件请求（`nodeFiles`），由本机 `placeFolder` 和 `watchdog`（`checkMachine`）实时判权（仅 `Admin` 可访问整机，无 `files only`）。HTTP 上的 `links`、`files/tool`、`files/copy` 只给经 app 来的 agent 的 `ir` |
| `POST /v1/internal/files/copy` | `{from 或 sources, to}` → NDJSON | 拷文件或文件夹（`ir cp`），两边都是地点（`/@ir/<电脑>@<节点>/<路径>`）。文件夹在那边一层层列出、这边逐个建目录写文件，链接不拷，目标已有东西 409，不覆盖；`sources` 是几个，一起放进 `to` 这个文件夹（没有就建），重名 409；最后一行带 `files`（几个文件）、`skipped`（略过的链接等）（kumo，2026-12-07）。单个文件：每 250ms 一行 `CopyProgress`，最后一行带 `path`、`sha256` 或 `error`。不论两边在哪（本机、电脑），都是同一个拷贝任务（`folder.Copies`）：由 Iridium 拷，`ir` 断了也接着拷；同样的请求还在拷时再来就接上。写到本机：先写目标旁的 `.<名字>.<key>.part`，拷断了（重启）再来从分片末尾接着拷；写到电脑：分块写进那边目标旁的分片，完了核对 sha256 再放到目标（不覆盖），断了分片删掉，不接续（执行端 `fs.write.part`）；没有这个能力的旧执行端仍限 4MB（413，开拷前就回）；目标已有文件 409。文件夹里的文件也逐个走这个任务，`ir` 断了，正在拷的那个拷完，后面的不拷 |
| `POST /v1/internal/cli` | `CLIRun{args, cwd}` → NDJSON `CLIOutput` | 执行端上的会话里 agent 的 `ir`（只认会话 TOKEN，见 `docs/exec.md`“远端的 ir”）：这边照常跑这条 `ir`，算那台机器的 Bot、代表这个会话；输出按行流回（`out`、`err`），最后一行 `exit` |

规则：

- **引用**：`ref` 只对这个会话有效，同一路径每次一样（状态目录 `files.key` 做的 HMAC），看不出路径。只有会话记录里出现过的路径、它的上传和附件才有引用；服务器取不到就从上次读到的地方往后读记录。
- **文件链接**：`POST internal/links` 给文件一个 id（10 位小写 base32，状态目录 `files.key` 对会话、路径、大小、修改时间做的 HMAC），打印 `![名字](ir:id)`（图片、音视频）或 `[名字](ir:id)`（其余）；回复把它写在正文里该放的位置。64MB 以内复制到状态目录 `links/<id>/<名字>`（原文件改了、删了照样显示）；更大的不复制，原文件变了就不再给（410）。记录在 `links/<id>.json`，同一会话同一文件没变时给同一个 id，重启后也一样，不再复制。id 不认会话：`/v1/internal/sessions/<任一会话>/files/<id>` 都能取，知道 id 才取得到。路径照样过 `pathsafe`。`Block.files` 里它的 `ref` 是 id、`path` 是 `ir:<id>`；网页在链接处显示（图片缩略图、音视频播放、其余卡片或行内下载），取不到的划掉，标“文件不可用”。只认 agent 的话，围栏代码块里的不算。别的电脑上的文件（`/@ir/<电脑>@<节点>/<路径>`）经执行端读来复制一份（最多 64MB，更大的 413），之后那边改了、删了照样显示；不在、读不了在建链接时就报错（422 等），不等到显示时。别的 Iridium 跑的 agent 见 `docs/link.md`“文件链接”。
- **按路径嵌文件**（kumo，2026-12-22）：agent 的话里直接写 `![说明](/路径)`，不用先建链接。路径可以是绝对路径、`~/`、相对会话目录，或地点 `/@ir/<电脑>@<节点>/<路径>`；带空格的写在 `<>` 里。话说完（频道存下那条消息之前）Iridium 按文件链接建一份，把路径换成 `ir:<id>`（`server/embed.go`、`files/embedpath.go`），`message.create`、`message.update` 里 agent 的话也一样。代码里的、网址、读不到的不换，读不到的显示成路径。会话记录不改：`links/visualizations/` 记着会话里这个路径最后一份，读记录时换上（同一路径先后两张图，记录里都是后一张，频道里各是各的）。`[文字](/路径)` 不算，是普通链接。`POST internal/links` 和 `ir:<id>` 的写法照旧认。
- **交互图**：`.html`、`.htm` 用 `[说明](ir:id)` 打开预览，用 `![说明](ir:id)` 在消息内显示。预览最多 8 MB，网页在隔离框内运行，下载仍取原文件。Codex 官方图表运行库按原文件指定的版本加载。本机 Codex 消息的 `visualize` 引用只接受该线程自己的 `visualizations` 导出文件，读时换成 `![说明](ir:id)`：第一次读到时照文件链接复制一份，`links/visualizations/` 记着会话、路径最后一份；原文件删了给这一份。给不出的是划掉的“文件不可用”，引用的原文和路径不显示。
- **认文件**（`Block.files`）：只认单独一行的 `` [文件] `路径` ``（绝对路径或 `~/`），你的话里另认 `` [附件] `路径` ``；`Write` 调用的 `file_path` 只给引用、不显示。行内的路径、链接、`![]()`、围栏代码块里的都不算。只认存在的普通文件。
- **Office 预览**（kumo，2026-12-22）：`.docx`、`.xlsx`、`.pptx`（含带宏的和模板）加 `?preview=document` 给 JSON（`api.Document`：文字与图片、各工作表、各幻灯片和备注），由 `internal/office` 用标准库读，只给内容，不还原排版；图表、公式排版和旧格式（`.doc`、`.xls`、`.ppt`）不读。本机、接入的电脑、别的 Iridium 给的文件都在页面所在的这台解析。文件最大 64 MB，解开后最多 256 MB，每张表 5000 行、256 列，图片共 100 张、16 MB，超出的标“仅显示部分内容”。读不了的是 `not_document`。
- **音视频预览**（kumo，2026-12-22、2026-12-24）：文件地址加 `?preview=media` 给压缩件，由 `ffmpeg` 做，留在状态目录，支持 `Range`。视频是 720p 以内的 H.264（CRF 30，至多 1.2 Mbps）；wav、flac 是 192 kbps 的 AAC。mp3、m4a、ogg、webm、aac 已经压缩过，不再压，给原文件；没有 `ffmpeg`、文件很小或做不成时也给原文件。`GET` 等到做好；`HEAD` 不等，并让服务器开始做：做好了是 200，还在做是 202（隔一阵再问）。别的 Iridium 的文件在那边做，`HEAD` 也等到做好才回。
- **agent 读 Office 和 PDF**：每家 agent 都有 `ir` 的工具 `read_document`（本机路径或 `/@ir/…`，后者最大 4 MB）。Office 与上面同一套解析；PDF 每页给文字和一张图，一次最多 10 页，靠 agent 所在电脑的 poppler（`pdfinfo`、`pdftotext`、`pdftoppm`），没装就报缺哪个。
- **类型**：先看扩展名，没有再嗅前 512 字节。图片、音视频、PDF、纯文本内联显示，其余下载。所有文件都带 `Content-Security-Policy: …; sandbox` 和 `nosniff`（别的 Iridium 给的文件也一样，类型在这里按名字和前 512 字节定，不用对方说的），SVG 里的脚本不会跑；HTML 的脚本只在交互图预览（`?preview=html`）里跑：`sandbox allow-scripts`，独立的源，取不到 Iridium 的页面、Cookie 和接口，只能连 Codex 图表运行库。消息里嵌的（`![说明](ir:<id>)`，`&embed`）文末多一段内联脚本，把文档高度（`{type:"ir-embed-height",h}`）在载入时和每次变化时 `postMessage` 给页面，页面只认来自这个 iframe 的；预览 `private, no-cache`，ETag 是文件的大小、修改时间加注入内容的版本（别的 Iridium 给的按内容），没变就 304；不用 `immutable`：链接的路径可能一直在变。
- **上传位置**：会话目录的 `.iridium/uploads/`（建目录时写一个只有 `*` 的 `.gitignore`）。会话目录是 `$HOME`、写不进或不许写时，放状态目录 `uploads/files/<会话>/`。同名不覆盖，改叫 `名 (2).扩展名`。先写 `.<id>.part`，核对后用硬链接放到位（原子、不覆盖）。上传记录在状态目录 `uploads/records/`，重启后能续传。
- **给别的电脑上的 agent**（kumo，2026-12-03）：附件是主机上的文件，那边的 agent 打不开主机路径。交给跑在别的电脑上的会话时（频道里叫醒它的那条、直接发给它的），每行 `[附件] \`路径\`` 先拷到那台电脑的 `~/Iridium/uploads/<频道>/`，这一行写成那边的路径；同一台电脑同一个文件只拷一次，那边同名的另一个文件改叫 `名-2.扩展名`。拷不成的（电脑断开、超过 64MB、旧执行端超过 4MB）留主机路径，下面一行写用 `ir cp /@ir/host@<本机名>/<路径> /@ir/<电脑>@<本机名>/.` 拷过去。格式照原样（webp 不转）。频道上下文里没叫它的消息照旧只写文件名。
- **清理**：`uploads.keep`（默认 `720h`，`"0"` 不清）以前的上传连同文件（没改过的才删）和缩略图，每小时一次。
- **附件**：`Send.attachments` 是引用。按路径附的（`…/attach`、`message.create` 的 `_data.paths`）是文件链接，存在状态目录，重启后频道里的消息照样显示（2026-12-08；以前的引用只在内存里，频道没有会话记录可重读，重启后取不到）；交给 agent 时原文件没变写原路径，变了、删了写那份副本。0.2.121 起的升级（`0.2.121-attached-links`）把旧消息里这种取不到的引用按消息存的路径换成链接，文件已经不在的找不回。网页取不到的图片、音视频、HTML 预览显示一张小卡“文件不可用”（对方 Iridium 断开时“已断开”），不留空框。每个附件在消息末尾占一行 `` [附件] `路径` ``；图片另作为图片块给 Claude（超过 5MB 或边长 8000 时给缩到 1568 的副本，一条消息的图片共 20MB 以内），最多 20 个附件。
- **路径检查**（`pathsafe.Guard`）：先解析符号链接（不存在的路径解析到最深的已有上层）再比允许的目录；写着的路径和解析后的都不能落在 Iridium 的状态和配置目录、`~/.ssh`、`~/.claude`（及 `CLAUDE_CONFIG_DIR`）、`~/.codex`（及 `CODEX_HOME`）、`~/.pi`、`~/.dsh`、`~/.gemini`、OpenCode 的配置、数据和状态目录、`/proc` 里，状态目录的 `uploads/files` 例外。被拒是 403。
## `ir`（agent 用的部分）

- 代码在 `internal/cli`；socket 用 `IRIDIUM_SOCKET`，没有就读配置（`IRIDIUM_CONFIG` 或默认位置）。`ir api` 原样透传，接口说明在 `internal/irhelp/api.txt`。
- 会话 ID（服务端认，2026-11-11）：`/v1/internal/sessions/{id}/…` 和 Satori 的 `channel_id` 可写 ID 的开头（唯一即可，不足 32 位才查）。几个会话同一个开头 400。agent 的提示里直接写着它会话的 ID（系统提示 `Session:`）和频道的 ID（频道上下文），命令照抄。改名在会话里跑算 agent 起的（`byAgent`）。
- 输出给 agent 看：只打最后一段回复（`channel.create --wait` 先一行 ID）；`cp` 一行 `路径 大小 sha256`；需要你时每个提问一行 `需要你：…`。进度只在 stderr 是终端时画。
- `message.create`、`channel.create`（带 `_data.text`）不带 `--wait` 时等到 agent 接了这条消息（最多 15 秒）再返回；带 `--wait` 等回合结束。
- 回合在跑时发的话插进这一回合（和网页回车一样；2026-11-19 起没有“排到回合结束”的选项，`_data.steer` 已去掉）；`--wait` 等到这一回合结束，打印最后一段回复（可能还在说别的事）。只有命令（`/compact` 等）进待发队列：不带 `--wait` 马上返回，带 `--wait` 等它发出去、再等它那一回合（队列暂停了就退出码 2）。
- 退出码：0 结束，2 需要你，1 出错（agent 出错退出、回合中被停、`ir` 自己出错）。

- `NewSession.caller`、`Send.caller`：调用者会话，记成新会话的 `launcher`（谁开的；新会话进它所在的频道，`docs/channels.md`“拉起”；归档时一起归档）。不给时取请求所在的会话：socket 上 `X-Iridium-Session`（`ir` 从 `IRIDIUM_SESSION`、`CLAUDE_CODE_SESSION_ID`、`CODEX_THREAD_ID`… 取），远端是会话自己的 TOKEN；网页来的没有。不想挂：之后 `PATCH … detach:=true`（2026-11-11）。没给 `workspace` 时，调用者的组包含新会话的目录才进那个组，否则按自己的目录归组（2026-11-10）。

## 待发队列

回合在跑时发的话直接插进这一回合，不进队列（kumo，2026-11-19：去掉“排队”发送方式）。队列只留给必须等的：

- 回合在跑时发的命令（`/compact`、`/clear` 等，写进回合会被当成普通的话）：等回合正常结束，排着的一起作为下一个回合发出（第一条开回合，其余并进去）。
- 打断、停止、进程退出或崩溃：队列暂停（`queue[].paused`）。放开：下一条消息（没有回合在跑时，暂停的先按原顺序发出，再发这一条）、“继续”，或那一条的“插话”；别的回合结束都不放。
- 队列存在库里（`inputs` 表），重启后还在。`SessionState.queue` 带着整份。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `POST /v1/internal/sessions/{id}/queue/{input}/steer` | → `{ok}` | 这一条马上发，并进正在跑的回合（没有就开新回合） |
| `POST /v1/internal/sessions/{id}/continue` | → `{ok}` | 放开暂停的队列：没有回合在跑就马上发，否则等这个回合结束 |

改这一条、删这一条：经频道里叫它的那条，Satori 的 `message.update`、`message.delete`（`channel_id` 是频道，`message_id` 是编号），还在队列里的副本跟着改、撤（2026-12-06：不再收会话 ID 加输入 ID）。频道里给 agent 的命令（`@<叫它的> /compact`）不是频道的消息，在队列里能插话，或 `message.delete` 撤下（`message_id` 是发它时回的 ID），不能改。`queue[]` 的 `channel`、`seq`：它是哪个频道的第几条（`seq` 没有：那个频道里说的命令），存在 `inputs` 表（迁移 67）；网页据此在自己那条的左下角画撤回键（`docs/前端设计规范.md`“撤回键”）。插话、继续仍是上面两条（网页不再用）。

## 命令

在会话所在的机器和目录直接执行一行命令，不经 agent、不花 token（用户，2026-11-08）。网页上在输入框里以 `$` 开头（`$ git status`）；`!` 已用于插话。只有面板和本机能用，Bot 不能（执行端也不能，它只是命令落地的机器）；Bot 开的会话里 agent 调 `ir sh` 算那个 Bot，同样 403。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `POST /v1/internal/sessions/{id}/shell` | `{line, cwd?}` → `{run?, cwd}` | `cwd` 省略为会话目录。`cd <目录>` 不执行，确认那边有这个目录后回 `{cwd}`（`~` 是家目录，相对路径接在 `cwd` 后）；网页记住它，下一条带上 |
| `GET /v1/internal/shell/{run}?from=N` | → `{data, next, done, code?, signal?, err?}` | 从字节偏移 `N` 读输出（一次至多 64KB），`next` 是下一次的 `from`。`done` 时输出已读完，`err` 是起不来时的原因 |
| `DELETE /v1/internal/shell/{run}` | → `{ok}` | 停止（连同它起的进程） |

- 每条命令一个进程：Linux、macOS 是 `/bin/sh -c`（stderr 并进 stdout），Windows 是 `cmd.exe /c`（stderr 在结束时给）。stdin 不接，读 stdin 的命令要手动停止。全屏程序（`vim`、`top`）不支持。
- 进程照托管 agent 的方式起（本机的 `platform.Launcher`，别的机器经执行端），目录是托管目录下的 `sh-<id>`；结束 10 分钟后删。
- 机器刚断开：等它连回来，至多 10 秒（`ir sh`、开终端同一处等）；仍不在线：409；机器的主人关着命令行（`Machine.shell` 为假）：403 `no_shell`；目录不存在：422 `no_such_path`。

agent 用 `ir sh /@ir/<电脑>@<节点>/[目录] -- 命令`（或 `<电脑>@<节点>`）：2026-12-04 起在终端里跑（`docs/term.md`）；Windows 的电脑另有 `ir cmd`、`ir ps`（2026-12-08）。只在主人开了 `shell` 的电脑上能用（默认关；否则 403 `no_shell`）。旧的 `POST /v1/internal/computers/{id}/shell` 2026-12-07 起回 410，后来删了。

终端的路由（应用和它的登录一概 403；别人电脑的终端按编号问是 422 `no_such_terminal`）：

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `GET /v1/internal/terms?mine` | → `Term[]` | 调用者用得了的终端，结束的留十分钟；`computer` 是电脑的 ID（空是本节点自己这台；2026-12-07 前另有 `at`）。终端不属于频道。`mine`：只列调用者开的（agent：它的会话开的；人：自己手开的）。有变化时 hub 键 `terms`（一个计数）加一 |
| `POST /v1/internal/terms` | `{computer?, cwd?, cols?, rows?}` → `Term` | 人开一个登录 shell；`computer` 省略是 Iridium 自己这台；`cwd` 省略是那里的家目录。只给人 |
| `POST /v1/internal/terms/run` | `{computer, line?, shell?, cwd?, wait?}` → `TermScreen` | `computer` 是电脑的 ID 或名字，空或 `host` 是本节点自己这台。一条命令一个新终端，等它结束或安静下来（`wait` 秒，默认 100），回屏幕；还在跑时 `running: true` 带 `term`，结束后叫起 agent 接着做（开它的回合里已读到结束的不叫）；`shell: true` 不带 `line` 是开一个 shell 留着；`open` 是这个会话开的还在跑的个数 |
| `GET /v1/internal/terms/{id}` | → `Term` | |
| `GET /v1/internal/terms/{id}/screen?wait&full&tail&now` | → `TermScreen` | 读屏幕（记下“读过”）；`full` 给全部，`tail=N` 给最后 N 行（历史加屏幕），`now` 不等 |
| `POST /v1/internal/terms/{id}/input` | `{text?, raw?, keys?, wait?}` → `TermScreen` | 输入 `text` 加回车（`raw` 为真不加），或按 `keys` 里的键。agent 没读过现在的样子时不输入，`refused: true` 带当前屏幕 |
| `DELETE /v1/internal/terms/{id}` | → `{ok}` | 结束它 |
| `GET /v1/internal/terms/{id}/ws?from=N` | WebSocket | 网页画终端用，只给人；帧见 `docs/term.md` |

`GET internal/apps` 列出应用，带电脑的另列系统、连接、agent（关掉的标“关”）、能否 `ir sh`、家目录。系统提示里只有 `ir --help` 的一行。

## 会话设置

按会话记在库里：马上设给在跑的 agent，之后每次拉起都带上（Claude：`--model`、`--permission-mode`、`--effort`，设过 ultracode 带 `--settings '{"ultracode":…}'`，关也带，压过你自己设置里的）。

| 请求 | 正文 | 说明 |
|---|---|---|
| `PUT /v1/internal/sessions/{id}/model` | `{model}` | `""` 是 agent 的默认。Claude：`set_model`。dsh（用户，2026-11-08：模型和供应商不写死）：会话状态的 `models` 是会话所在机器上 dsh 的 sdk profile 注册的全部供应商的模型，值是 `供应商/模型`，思考强度按模型，默认是 dsh 的默认模型。Iridium 在那台机器上起一次探测（`dsh --profile sdk --patch` 插一个 cordis 插件，读 `llm` 的 `listProviders`、`listModels`、`resolveModelInfo` 和 `agentDefaultModel`，打一行就退出），每台机器缓存 3 分钟，失败 1 分钟内不重试；启动时按值里的供应商初始化。以前存的不带供应商的值（`deepseek-flash`）升级后一次改成 `deepseek-official/…`（会话，0.2.109）；不带供应商的值启动和切换时报错。本机 DSH Desktop 装了插件并连上时，模型目录直接向它取（`internal/harness/dsh/catalog.go`）；没连上才起探测。agent 还没启动的会话也有模型可选（用户，2026-11-09）：页面打开它时后台取一次模型目录，取到后更新 `models`，没选过模型的显示默认模型。dsh 只在 Iridium 本机驱动。|
| `PUT /v1/internal/sessions/{id}/mode` | `{mode}` | 审批模式，只收 `SessionState.modes` 里的。Claude：`set_permission_mode` |
| `PUT /v1/internal/sessions/{id}/effort` | `{effort}` | 思考强度，只收 `SessionState.efforts` 里的。Claude：先 `get_settings` 问 ultracode 开没开，再 `apply_flag_settings` 照原样带上 |
| `PUT /v1/internal/sessions/{id}/ultracode` | `{ultracode}` | 只 Claude（`GET /v1/internal/agents` 的 `ultracode`），别的 400。在跑时先 `get_settings`，要开而 `ultracodeAvailable` 不为真（CLI 不认 `get_settings` 也算）就 400；只发 `apply_flag_settings {ultracode}`，强度不变。没在跑时不查，只记下，下次拉起带上 |
| `PUT /v1/internal/sessions/{id}/attach/{place}` | `{content}` | 应用往会话页面上挂一段 Satori 元素（2026-11-11，`docs/exec.md`“挂元素”）：`content` 是字符串或按语言的 `{"zh": …, "en": …}`，空即去掉；`DELETE` 同路径也去掉。只限能用这个会话的应用（网页、本机、agent 的 `ir` 不行）。里面的按钮按下时，这个应用收到 `interaction/button`（`button.id` 是它自己的 id）。至多 4KB 一份、每个会话 4 段，存内存 |
| `GET /v1/internal/sessions/{id}/presets` | | `{presets: [{id, name?, description?}], default}`：会话所在那台 dsh 注册的 Agent 预设（用户，2026-11-08：不写死）。有 dsh 插件时（远端，或本机配对了的 Desktop）问 DSH Desktop 自己的注册表（`agent.presets`，含插件包和用户自建、改过的，按它的顺序，默认是它设置里选的，坏掉的不列）；没有插件的读 dsh 包里登记的补丁（`dsh-web-app` 的 `package.json` 里 `dsh.bundle.patch`）。按机器缓存 30 秒。内置的几个不带 `name`，网页用自己的文案；带 `name` 的照它写的显示。`GET /v1/internal/agents` 的 `presets` 只说这个 agent 有没有预设 |
| `PUT /v1/internal/sessions/{id}/preset` | `{preset}` | Agent 预设（只 dsh：上一行列出的，没有的 400），`""` 是 `default`。只在启动时装，也只在会话第一条消息前能改（同 dsh 自己的界面）：开始后改是 400，因为 dsh 会把新工具当成追加的延迟加载工具，PTC 那样全是延迟的，API 会拒绝。在跑时改就重启（空闲马上，否则等回合结束），重启时状态仍显示空闲。网页放在额度条的位置（dsh 没额度，用户定的，2026-11-06）。新会话用 `NewSession.preset`，`/clear` 照原样带上 |
| `GET /v1/internal/sessions/{id}/rules` | → `AllowRule[]` | “本会话一直允许”记下的规则 |
| `DELETE /v1/internal/sessions/{id}/rules` | → `{ok}` | 清掉 |

- 新会话的审批模式：`NewSession.mode`，没给就用配置 `modes.<agent>`，再没有就是 agent 的默认（`GET /v1/internal/agents` 的 `defaultMode`）。默认一律自动批准（用户定的，2026-11-05）：Claude `auto`；Codex `auto`（Codex 的 `approvalPolicy: never`，`never` 也认），更严的 `untrusted`、`on-request`、`granular` 照样能选；pi `auto`，不装审批扩展，选了 `ask` 才装。配置默认就写着这三项。
- 模式和强度按 agent 登记表（`GET /v1/internal/agents`）：Codex 从下一回合起生效（`turn/start` 带上）；pi 的模式只在启动时装（`modeSwitch: restart`），在跑时改了就重启它（空闲时马上，否则等这个回合结束；接着 `--session-id` 续上，队列照常发）。强度：Codex `effort`、pi `set_thinking_level`，启动时 pi 用 `--thinking`；模型自己带 `:级别` 的以模型的为准。
- 模型和强度怎么显示：
  - `models[]` 带 `resolved`（这个值实际跑的完整 id，Claude 的 `resolvedModel`）和 `efforts`（这个模型收的强度）；`noEffort` 是不收强度（Haiku 4.5）。两样都没有就是 agent 没说，用 `SessionState.efforts`。
  - 不出现“默认”（用户，2026-11-16）：`model` 是在用的模型，常是完整 id；agent 还没报时是设的值，没设就是 `models` 里 `default: true` 的那个。`pick` 是设的值，没设是空，不回 `default`（写入照旧收 `""` 和 `default`）。`models` 里没有 `default` 这一项：它并进所指向的模型（`resolved` 对上的那行标 `default: true`），不在表里就按真名加一行（描述 ` · ` 前那段，再不行用 id）。Codex、dsh 自己报的默认同样标 `default`。
  - `GET /v1/internal/agents/{agent}/choices` → `AgentChoices`：还没开的会话能选的模型，同上。agent 没说默认时（pi）带 `ran`：这台机器上这种 agent 上次跑的模型（会话报模型时记在 `meta` 的 `ran:<agent>:<机器>`），表里没有就加一行。`picked`：这台机器上每个模型（按 `value`）上次有人选的强度（新建时给的或会话里改的，记在 `meta` 的 `effort:<agent>:<机器>:<模型 id>`；agent 自报的默认档不记），网页邀请/新建时按要跑的模型带上；没记的模型不带，用 agent 自己的。旧的 `ran-effort:` 不再读。
    - 换号、换配置（otae-c，2026-12-05：Codex 从 Free 换到 Plus 后，邀请里还是 Free 的那一个模型）：记下模型时同时记下那时 agent 的登录标记（`choices-mark:<agent>:<机器>`，`internal/agentlogin`），和现在的不一样就带 `stale`，照样先给记下的。
      - 账号看字段，不看文件修改时间（token 每小时左右重写一次，账号不变）：Claude 是 `.claude.json` 的 `oauthAccount`（各系统都有，macOS 的登录本身在钥匙串里），Codex 是 `auth.json` 的登录方式、账号和套餐，agy 是 token 文件的登录方式和邮箱，OpenCode 2 按活动凭据的提供商、标识和更新时间区分登录，目录还跟踪配置变更，pi 是 `~/.pi/agent/auth.json` 里每个 provider 的登录方式和除 token、过期时间外的字段（OAuth 刷新时整个文件重写）。Claude 的 `settings.json` 也看字段（`/model`、强度、主题都会重写它）：`env` 里 `ANTHROPIC_*`、`CLAUDE_CODE_USE_*`、`AWS_*` 等指向别处的变量，`apiKeyHelper`、`forceLoginMethod`、`forceLoginOrgUUID`、`availableModels`、`modelOverrides` 等。其余配置文件（Codex 的 `config.toml`、agy 的 `settings.json`、pi 的 `models.json`）和 dsh（`.credentials.yaml`、`cordis.patch.yml`、`profiles/`）看修改时间。pi 的 `settings.json` 不看：每次选模型、强度都会重写。
      - 没设 `LoginHome`（测试）就什么都不读，标记都是空。也看指向别处的环境变量（`ANTHROPIC_BASE_URL`、`OPENAI_API_KEY` 等）。
      - 标记是这台 Iridium 自己的密钥（`meta` 的 `agentlogin:key`）对这些内容做的 HMAC，从中拿不回 key、邮箱或账号；读到的东西不记、不进日志、不出接口。
      - 换号前起的会话一直报旧账号的模型，不再拿来记。带 `probe=1` 而 `stale` 时，先答记下的，后面问 agent（有换号后起的会话就用它的，没有就起进程问），问的期间（和这次刚起的问，哪怕已经问完）带 `refreshing`，页面每秒再要一次，直到拿到新的；读失败时每 5 秒一次，上次拿到回答一分钟后不再要。
  - `effortNow`：Claude 握手后、换模型或强度后读 `get_settings` 的 `applied`（也拿到 `applied.model`，第一回合前就有）；Codex 取 `thread/start` 的 `reasoningEffort`；pi 取 `get_state` 的 `thinkingLevel`。没设过强度时显示它，但不记进库。
  - `ultracode`：`{on, active, available}`，`on` 是开没开（`ultracodeRequested`），`active` 是开了且生效，`available` 是这个模型能不能开（读到之前、进程没在跑时算能；CLI 不认 `get_settings` 算不能）。进程一结束，读到的就作废，下个进程再问。
  - `attached`：挂在会话页面上的元素（2026-11-11），每段 `{place, from, content}`：`content` 按语言（`""` 不分语言），`from` 是 `ir`（Claude 的 UltraCode）、`m:<机器>`（执行端的插件，如 OMD 的 Ultra）或 `a:<应用>`。`place` 现在网页只画 `effort`：第一个按钮是强度滑条右边的键，其余的在键按下时排在滑条下面一行。按钮按下：`POST /v1/internal/button {id: "att:<会话>:<from>:<按钮 id>"}`。见 `docs/exec.md`“挂元素”。
  - 面板里选了模型就收起；强度滑条和挂在 `effort` 的键（UltraCode 等）在面板底下，调了不收。
- 本会话一直允许：`answer` 带 `always: true`（或卡片选 `always`）。记下工具和 `Ask.pattern`（Claude 自己建议的规则，例如 `ls *`；没有时 shell 命令取第一个词加 ` *`，别的工具不带模式＝这个工具全部）。之后这个会话里匹配的审批自动允许，不通知、不出卡片。
- 一步确认（kumo，2026-12-01）：Claude 的 auto 模式分类器拦下的一步不经 Iridium，直接回给模型（结果开头是 `Permission for this action was denied by the Claude Code auto mode classifier`），在页面上就是一步失败的调用（红色），没有单独的卡。Claude 真要这一步时，跑一条 `ir api POST internal/sessions/<自己的 ID>/confirm reason=…`，进程立刻切到 `manual`（不先问人：manual 只会多问，不会多放；不写进会话设置，进程重启就回到原模式），然后马上重跑那一步：这一步就是要人批的那一项，卡片上带它给的理由（`Ask.description`，卡片标题下、键的上方）。批了就跑，拒了就不跑；答了（不管哪种），或回合先结束，都切回原来的模式；期间手动换了模式就不切回。切换记在 hold 目录的 `release.json`：守护进程重启接管仍在 manual 的同一进程时接着算，新进程就删掉。已在 manual 的再问 400；那一步还没问到时再问只换理由。系统提示里只给这一条（`host.manual`），并叫它别停下来解释，交人确认；人拦下的一步不算，照停。路由原叫 `…/approval`（“审批”）：读来像让一步放行，其实是把这一步交给人，人在卡片上确认或拒绝。改名为 `…/confirm`（kumo，2026-12-07），旧名已删。更早的“请人临时切换至 manual”（`…/manual`，`kind: "manual"` 的 ask，最多 3 步）已整个删掉（kumo，2026-12-09）；频道里留下的这种 ask 的消息升级时丢掉（`0.2.121-no-manual-ask`）。等人批的一步都在 `GET internal/approvals` 里，桌面应用按它在角落弹窗（`docs/app.md`“审批”）。回合结束的回复不带“auto 拦了 N 步”（kumo，2026-12-02）。
- 匹配：`*` 是任意一段字；`前缀:*` 同 `前缀*`。shell 命令里有 `;`、`&&`、`||`、`|`、`` ` ``、`$(`、换行的，一律不按模式放行。

## 设置

`GET /v1/internal/settings` 给 `Settings`：`idleReap`（默认 `"30m"`，`"0"` 是不回收）、`modes`（agent → 新会话的审批模式，没列的用 agent 自己的）、`lang`（用户的语言 `zh`/`en`，网页设置里选的；`""` 是还没告诉过，网页发现是空的就报自己的；托管 agent 下次启动时写进系统提示）、`beta`（Beta 更新：查更新也算 beta 版并自动安装，配置 `update.beta`，默认关；见“更新”）、`apply`（允许申请，配置 `public.apply`，默认关；见 `docs/web.md`“申请账号”）、`sync`（同步更新：和哪些 Link 的 Iridium 两边互相跟着升，节点 ID 的列表；配置 `update.sync`；只读，由 `PUT internal/apps/{id}/sync` 改，见 `docs/link.md`“同步更新”）。

- `PUT /v1/internal/settings` 带 `SettingsPatch`，只改给了的项；`modes` 里给 `""` 是去掉那个 agent 的。时长不对、agent 没有这个模式回 400。
- 先读配置文件，只改这几项再写回（文件里别的照旧），同时改内存：空闲回收下次判断时就用新的，审批模式从下一次拉起起。
- 会话自己的设置（库里的）照样盖过这里的。
- `quotaLimits`（订阅额度上限，仅 Master 可读写，非 Master 改回 403）：按本机订阅周/月窗口（`agent`、`provider`、`account`、`group`、`model`，不含 5 小时 `session` 窗口）存模式（`off` / `step` 阶段 / `linear` 线性）、三档上限（`caps.{basic,admin,all}`，0–99 或省略不限）和 `overdraftPercent`（任务宽限 %）。`PUT` 仅传 `quotaLimit` 单条原子合并（并发改两项不互盖）。
- `reserve`（为系统预留）：`memory`（MB）和 `cpu`（核）各有 `now` 生效的、`auto` 按机器算的、`max` 最多能设的（一半）、`total` 机器的、`set` 是否手动设过；不能限制的那项全是 0（macOS 的 `cpu`），两项都不能限制（没有 systemd 用户管理器的 Linux）时没有 `reserve`。`PUT` 带 `{"reserve": {"memoryMB": 4096, "cpuCores": 2}}`，给哪项改哪项，`0` 不预留，`-1` 恢复自动，超出范围 400；马上生效。见 `docs/deploy.md`“为系统预留”。

## 崩溃和额度用完

- 崩溃：Iridium 没要求的退出（非 0、信号、托管进程没了），状态停在 `error`，挂着的提问作废，队列暂停；下一条消息再拉起。
- 额度用完：之后的消息照常直接发给它，不进队列。本机会话在收到额度恢复时间后由 relay 登记定时续跑（Claude、Codex、pi、agy；跨节点和 dsh 不自动续跑，见 `docs/inputs.md`）。若同一频道后续已正常完成一轮，会撤掉该频道待触发的纯额度续跑。频道事件带 `reason: "额度用完"` 与可选 `resets`（毫秒时间戳），网页按浏览者时区显示恢复时间；已自行说出原因的（Claude、Codex、agy）不重复发提示。
- 订阅额度上限：Master 为本机订阅设了上限时，成员/管理员按后端统一算出的各档估算自用占比判断，「全部」按窗口总水位判断，查不到来源的只计入「全部」。新回合被拦时不封频道发言、不拦运行中插话与 `/model`/`/context` 等本地命令（`/compact` 仍拦），回写含恢复钟点的提示并保留原归属人登记定时续跑；运行中回合在任务宽限内不停，触顶时停止并合发单条带 `resets` 的停止事件。Master 放宽或关闭上限时，只唤醒因本功能暂停且当前已放行的任务，不动官方额度耗尽的等待。

## 卡片（`Card`）

网页和应用用同一份：`id`、`kind`（`permission`、`question`、`plan`）、`title`、`summary`（几行）、`options`（`id`、`text`、`primary`、`group`）。

- 提问的卡片在 `SessionState.asks[].card`，`id` 是 `ask:<会话>:<requestId>`。
  - 审批：`allow`、`deny`、`always`（被列入 `approvers` 的 agent 仅限单次 `allow`、`deny` 或 `escalate`，严禁 `always`）。计划：`approve`、`reject`。
  - 选择题：每个问题一组（`group` 是问题序号），选项 `id` 是 `<问题>.<选项>`；`multi` 列出可多选的组。

回答：`POST /v1/internal/button`（Satori 的，要带登录头），`{id: <卡片>, option}` 或 `{id, choices: [...]}`（每组一个，多选组可多个）；选择题自己写的答案放 `words`（按组，空串是没写）；拒绝时可带 `message` → `{}`。没有这张卡、已答过或撤回 422 `no_such_ask`。也可以一个一个按钮按（`id` 是 `<卡片>#<选项>`，见 `docs/satori.md`）。


## 频道

agent 在频道里（`docs/channels.md`）。`{id}` 是频道的 ID；给会话的 ID 时读到的是它的记录，不能往里加成员。

| 接口 | 做什么 |
| --- | --- |
| `GET /v1/internal/channels/{id}/members` | `ChannelMembers {channel, members}`：成员（`member`、`session`、`agent`、`color`、`name`（在跑什么）、`agentName`（只读本名）、`nick`（它在这个频道里的名字，`<at name>` 按它叫；没起名字时空）、`shown`（显示的：`nick`，没有是模型名；`channels.md`“称呼”）、`on`、`approvers`（审批转发名单，空为默认）、`seen`、`status`）；`apps`、`logins`：频道的人里的应用（`id`、`name`、`type`、`avatar`、`web`、`member`（它的全部登录，`<id>/*`）、`whole`（频道的人写了 `*` 或 `<id>/*`，或 Link 默认配置给了该频道的组；个人行未给该组的账号仍不列入 `logins`））和登录（`app`、`id`、`name`、`avatar`、`member`、`node`），不含电脑；唤醒列表按它们分行，另一个 Ir 的频道由那边给，id 换成这边的 |
| `POST /v1/internal/channels/{id}/members` | `NewMember {session? | agent, node?, cwd?, model?, mode?, effort?, preset?, nick?, color?, previewNick?, previewColor?, template?, templateNode?, appearance?, appearanceNode?, greet?, on?}`：邀请一个已有的会话（`session`，要能用它；已在里面 409 `member`），或新开一个会话再邀请（不给 `cwd` 就在频道的文件夹）。新建时 `nick` 定本名，传 `session` 时只定本频道昵称。`node` 是另一个 Ir 时开在那边（`agent` 是它分享过来的种类，`docs/link.md`）；省略是本节点。模板和外观的来源见 `docs/channels.md`“模板与外观”。agent 只在节点上开（kumo，2026-12-04），不给 `cwd` 而频道的文件夹在别的电脑上时开在本节点的临时文件夹。能起这个 agent 的调用方都行，频道里的 agent 也行 |
| `GET`、`POST /v1/internal/channels/{id}/scripts`；`PATCH`、`DELETE …/scripts/{name}`；`GET …/scripts/{name}/runs`；`POST …/scripts/{name}/run {text?}` | 频道的脚本（`Script`、`NewScript`、`ScriptPatch`、`ScriptRun`），见 `docs/channels.md`“脚本”；频道里的人和 agent 都能改；携带状态 `scripts` 在脚本变了、跑了一次时加一 |
| `GET`、`PUT`、`DELETE /v1/internal/channels/{id}/avatar` | 频道（会话）的头像，见 `docs/channels.md`“头像” |
| `GET`、`PATCH /v1/internal/self` | `GET` 返回自己的资料卡、所在频道和之前的上下文。`name` 是显示名，`agentName` 是本名，`color` 是当前颜色。本名创建后只读。修改 Agent 资料时传 `name` 会整单返回 `400 bad_request`。改频道昵称见下文的频道成员接口。传 `color` 改色，传 `{"color":""}` 清除颜色。与同频道其他 Agent 颜色过近时返回 409 `color_taken`，请换色重试。见 `docs/channels.md`“资料” |
| `POST /v1/internal/self/ran-away` | `RanAway {line?}`：agent 在自己运行的电脑上跑了编译或测试（Claude 的钩子问）；它这一轮的频道，目录在别的电脑上时，`line` 说在哪台，一轮一次（`docs/inputs.md`“在别的电脑上干活”）；在叫起这一轮的 Iridium 上答 |
| `GET`、`PATCH /v1/internal/members/{who}` | 成员资料卡。可用本名定位 Agent，不能修改本名 |
| `GET /v1/internal/channels/{id}/profile`、`PATCH /v1/internal/channels/{id}` | 频道的资料卡。改工作目录可传 `cwd`，或用 `channel.update` 的 `_data.cwd`。本频道新建且仍沿用原目录的本机 Agent 随之切换。单独改会话目录用 `PATCH /v1/internal/sessions/{id}`。运行中的进程下一轮收到新目录提示，下次启动时切换进程目录。 |
| `POST /v1/internal/recall` | 跨频道搜消息 |
| `GET /v1/internal/storage` | 本机存储快照、清理任务和 `locations`。后者含生效的 `scratch`、`cache`，默认的 `defaultScratch`、`defaultCache`，以及 `goCache`（空串沿用环境）。限具备本机 Bash 权限的管理员。 |
| `POST /v1/internal/storage` | 完整参数与动作见 `ir api help storage`。`action=locations scratch=… cache=… goCache=…`（三项字符串须同时提交）免扫描计划，其余清理/修复/压缩动作需 15 分钟内由本人生成的扫描 `plan`；维护期间返回 409；`vacuum` 要求至少 `2×库大小 + 64 MiB` 空闲空间。 |
| `GET /v1/internal/harness` | 本机 CLI 的安装来源、版本、可用操作、运行数、任务阶段和错误。pi 和 dsh 的 `addons` 列出额度插件，`installed` 表示已登记，`version` 为读到的实际版本，`newer` 为查到的 npm 更新版本（无更新、未查、未装或 `other` 非空时省略），`other` 为另行管理的来源。限 Member 或代其执行的 Agent。 |
| `POST /v1/internal/harness` | 同上权限。管理 CLI 传 `{agent, action, stopIdle?}`，操作为 `check/install/upgrade/reinstall/uninstall`，`check` 同时查 CLI 与从 npm 安装的额度插件。操作程序时不可有回合或审批，停空闲进程须明确 `stopIdle:true`。额度插件操作传 `{"agent":"pi","action":"...","addon":"usage"}`（`agent` 也可为 `dsh`）：`addon-check` 只查插件（返回 200 与该行，不占任务位；任务运行中回 409 `busy`），`addon-install` 安装，`addon-upgrade` 由服务端重查 npm 最新版并升级，`addon-remove` 移除。pi 管理用户级 `pi-usage-for-iridium`，`dsh` 管理 `sdk` 配置下的 `dsh-usage-for-iridium`。插件变更在新会话生效，已有会话继续运行。`other` 非空时在原安装位置管理。除 `addon-check` 外所有操作返回 202 后轮询 GET，同一 Agent 同时只能执行一项。 |
| `GET /v1/internal/agents/managed` | 管理员列出本节点的全部 Agent，其他登录只列自己开启的。每行的 `in` 只含可见频道。 |
| `POST /v1/internal/agents/archive` | 传 `{sessions: [会话 ID], archived: true}` 归档并移出本节点及已连接节点上的全部频道（清空无剩余 agent 的频道会直接归档而不发离开事件）。传 `false` 恢复会话，恢复后不属于任何频道、仍留在原频道的“归档”名单里，重新入群请在相应频道带回。仍挂在所选会话下的子会话一同处理。管理员指定不存在的会话时整批返回 404。普通登录指定未知或他人的会话时整批返回 403。 |
| `GET`、`POST /v1/internal/templates`、`PATCH`、`DELETE /v1/internal/templates/{id}` | 模板含 `name`、`persona`、`avatar?`、`folder?`、`sort?`。省略头像保留原图，`PATCH` 传 `{"avatar":""}` 清除默认头像。见 `docs/channels.md`“模板与外观” |
| `GET /v1/internal/templates/{id}/avatar` | 模板默认头像。默认返回 128px，`?size=large` 返回 512px，无头像时返回 404 |
| `GET`、`POST /v1/internal/appearances`、`PATCH`、`DELETE /v1/internal/appearances/{id}` | 外观含 `name`、`avatar?`、`folder?`、`sort?`。两类卡均可在创建时给 `session` 从会话复制，给 `over` 覆盖指定 ID |
| `GET`、`DELETE /v1/internal/model-uses` | 查看或隐藏本人最近使用的模型 |
| `GET /v1/internal/personas` | `HostPersona[]`：各台电脑上 agent 的宿主给的人格（报了 `agent.personas` 的执行端，本机的在前，每台按 30 秒缓存），`{machine, machineName, agent, id, name, description?, text, from?}`，整段 `text` 拿来当设定；没有就是空表（otae，2026-11-22；`docs/exec.md`） |
| `GET /v1/internal/channels/{id}/reads` | `ChannelReads {channel, end, readers[]}`：每个成员读到第几条（`docs/channels.md`“已读”） |
| `GET /v1/internal/channels/{id}/work[?before=&after=&limit=]` | `{work}`：频道这一页消息下的工作步骤摘要，复用 `firstWorks`，按调用方自身身份走 `message.list` 与 `block.list`（权限与密钥打码同现状）；跨节点调用时重写 `work[].session` 为查看者视角 |
| `POST /v1/internal/channels/{id}/read` | `Read {seq}`：我读到这条了；只给人。读到的位置之前点到我的标记一并清掉 |
| `GET /v1/internal/ats` | `ChannelAts`：`{频道ID: ChannelAt {seq, everyone}}`，各频道里第一条点到我、我还没读的消息（`docs/channels.md`“有人 @ 我”）；`everyone`：只是 `@全体成员`。agent 的 `ir` 得到空的 |
| `GET /v1/internal/side` | `Side`：我的收件箱（`needs` 需要你（含 @ 我未读的；`asked` 表示有待处理的请求，`mine` 表示本行有我发起的工作或未读的直接 @我，折叠时应保留）、`done` 已完成、`running` 运行中：正在干的这一轮是我发起的，各自新的在上；`asks` 不在任何一行上的待确认数）和收藏（`favs`，我的顺序），每行是侧栏画它要的：标题、状态灯、未读、@我、最后一句、颜色、头像地址（带版本）、所在工作区。桌面应用拿它显示别台的（`docs/app.md`“跨服”）；agent 的 `ir` 得到空的 |
| `PUT /v1/internal/channels/{id}/people` | `People {people}`：谁能在频道里说话，`["*"]` 或不给是所有人；人，或他回合里在这个频道的 agent，要在群里 |
| `PUT`、`DELETE /v1/internal/channels/{id}/people/{person}` | → `ChannelMembers`：加一个、去一个，全写的 ID（Bot 是 `<节点>/bot:<ID>`）；同上 |
| `PATCH /v1/internal/channels/{id}/members/{member}` | `MemberPatch {nick?, on?}`；`nick` 由真人或 Agent 设置，仅当前频道查重。`""` 回退到只读本名 `agentName`。Agent 改自己可用 `self`。重名返回 `409 nick_taken`。`on` 是唤醒（整份替换，`docs/channels.md`“唤醒”），频道里任何成员都能改任何 agent 的；回答的 `warn` 是订阅连成的圈 |
| `DELETE /v1/internal/channels/{id}/members/{member}` | 移出一个 agent（`<节点>/agent:<会话>`；写得不全 422 `bad_id`，别的 400）。普通移出时，若它仍在其他未归档频道里，会话继续工作（移出所属频道时归属转给最早加入的未归档频道）；从最后一个未归档频道移出也会归档。传 `?archive=1` 仅限所属频道执行（其他频道 403；传 `?expectedRev=` 且归属已变返回 409），归档并从本节点及已连接节点的全部频道移出。真人归档仍在其他未归档频道里的 agent 时，须在该频道是非访客（含共享了该频道的 Link 上的管理成员）。频道里的 agent 也能移出 agent（含自身），但只能归档它启动的会话；若该会话仍在其他未归档频道里，其持有人也须是非访客。 |
| `GET /v1/internal/sessions/{id}/injections` | 频道给过这个 agent 什么，新的在前：`Injection {id, seq, input, at, record}`；`record` 是 `{kind, parts: [{kind, sections: [{name, chars}], chars}], chars, text}`（`docs/inputs.md`“记账”） |

- 携带状态 `channels`：一个只增的数，任何频道的成员变了就加一；页面据此重读成员。
- 携带状态 `ats`：同 `GET /v1/internal/ats`，每条连接只带自己的那份；标记出现、读掉都整份重发。
- 携带状态 `side`：同 `GET /v1/internal/side`，每条连接只带自己的那份；列表、未读、@、待确认、收藏、头像有变，合并 0.3 秒后整份重发。预先给每个登录的人和本机（窗口没登录时以本机身份）各算一份，谁的变了就重发谁的；一个人经本机登录时带着本机的权限，看得到的比他自己多（访客），这时另算一份给他本机的连接；不在其中的来访者，它那份在发出时当场算。
- `GET /v1/internal/unread` → `ChannelUnreads`：`{频道ID: {read, end, n, mine?}}`，我读过一部分的频道（`channel_reads` 有我的位置）：读到哪、最后一条、之后不是我说的话（人或 agent 的，撤回的、说在别处的不算：`satori.md`）有几条；`mine`：频道里最后一句人话（`user`）是我说的（收件箱的“已完成”）；从没读过的不在里面，网页自己数。携带状态 `unread` 同它，每条连接只带自己的那份；读了（`…/read`、`/reads`）和频道有新话时（攒 300ms）整份重发（otae，2026-11-30）。
- `POST /v1/internal/reads` → `ReadsDone {channels}`（全部已读）：我看得到的每个频道读到最后一条（一个事务），点到我的标记一起清掉，`reads:<频道>`、`ats`、`unread` 各推一次；回挪动了的频道。agent 的 `ir` 403。
- 会话列表里：几个 agent 的频道带 `agents`；订阅了别的频道的会话带 `in`；为频道新开的会话带 `spawned {by, channel}`；频道带 `channel: true`（2026-12-06 前是 `bare`）。
- 发消息的回答多一个 `seq`：这条消息在频道里的编号。几个 agent 的频道里还有 `said: true`（没有可等的输入）；agent 用 `ir` 发的带 `unseen`（它没读过的消息，文字）。落后太多回 409 `behind`。
- `ChannelMembers.joined`：调用者在不在群里；`me`：调用者作为成员的写法。不在群里的只能读，写的接口回 403。
- `channel.create` 的 `_data.members`：`ChannelSetup {agents, people, nick, on}`，建的同时配好成员。
- `message.create` 的 `_data.members`：同一个 `ChannelSetup`，只收 `agents`：先加这些 agent（同 `POST …/members`），再说这句话（`docs/satori.md`）。


## 应用的接口

应用用 **Satori with ir**：见 `docs/satori.md`。官方应用不由 Iridium 安装（见“应用和登录”）。

## 应用和登录

本机的路子（窗口、socket、本机页面）登录了算那个人的网页登录，没登录谁也不是（`docs/node.md`“本机”）；节点自己（ID `local`）只是一行，不可被管理。别的都是应用（表 `apps`，`type` 只用来显示），应用下面是登录（表 `logins`，主键 `(app, id)`）。本机的人和 Bot 都是本机节点这个应用的登录，Bot 的登录 ID 是 `bot:<ID>`。本机的人是本机节点这个内置应用（ID 是节点 ID，`Me.node`）的登录，ID `<节点>/<登录>`（`docs/node.md`“身份”）；它的 Passkey、设备、访客这些路径是 `apps/{app}/logins/{login}/…`：`{app}` 是本机节点 ID（别的回 422 `no_such_app`），`{login}` 是登录 ID，一台设备一个 Passkey（`docs/web.md`），只在设了公网地址或已有登录时列出。设备 `device`（`computer`、`laptop`、`phone`、`none`）仅网页的登录有；为应用设置返回 422 `no_device`。网页登录的 `device` 是它最近活跃的浏览器的；它自己 `PUT /v1/internal/me/device` 设的是当前这个 Passkey 的。人发的消息带 `fromDevice`（块、排队的消息；Satori 消息的 `device` 属性，频道消息的 `_data.device`）：发它的浏览器的设备。

另一个 Iridium 说话时用头 `Satori-User-ID`（或 `X-Iridium-Login`）指明登录；Bot 的 TOKEN 只有它自己一个登录，不用指明。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `GET /v1/internal/me` | → `Me` | 当前身份与本机的 `master`、`admin`、`bash`、`guilds`。终端入口看 `shell`。 |
| `GET /v1/internal/machines/{m}/access` | → `MachineAccess` | Master 与管理员可看整张名单，其他成员只看自己。 |
| `PUT /v1/internal/machines/{m}/access/{who}` | `{admin?, bash?, icu?, guilds?}` → `MachineMember` | 整行替换。只给组时传组 ID 数组，给 `bash` 时清空组。Link 上 `{who}` 为 `<对面节点>/*` 是默认配置（`docs/access.md`）。 |
| `DELETE /v1/internal/machines/{m}/access/{who}` | → `{ok}` | 撤销该机器上的授权。 |
| `PUT /v1/internal/machines/{m}/master` | `{who}` → `{ok}` | 本机入口指定本机机主（Master），也可运行 `ir master <登录>`；或指定接入电脑归属。对 `link:*` 返回 400 拒绝。 |
| `GET /v1/internal/phones` | → `Phones` | 返回调用者可用或可管理的手机与实时 `adb` 状态（含完整目标名 `host` 即 `<手机>@<节点>`）；跨节点回合智能体调用时一并返回调用节点可用手机；调用节点旧版或失联时若本节点有可用手机则仍返回 `200` 并在 `warnings` 中写明原因，本节点也无可用手机时直接返回错误而非空列表。无可见手机时不执行任何 `adb` 命令。`adb` 字段仅对管理者返回。 |
| `GET /v1/internal/phones/attached` | `?machine=<host\|电脑>&adb=<路径?>` → `AttachedPhones` | 仅对应电脑手机管理者本人：列出该电脑当前 `adb` 看到的设备与已添加标记；无权直接 403，不执行命令。 |
| `POST /v1/internal/phones` | `NewPhone {machine, serial, name, adb?}` → `Phone` | 仅对应电脑手机管理者本人：添加手机（允许 `unauthorized` 先入库）；名称与电脑、手机共享命名空间，重名 409 `name_taken`，同机同序列号 409 `phone_taken`。 |
| `PATCH /v1/internal/phones/{id}` | `PhonePatch {name?, serial?, adb?}` → `Phone` | 仅管理者本人：改名（不跑 `adb`，省略 `state`）、换序列号（保留名单）或改 `adb` 位置（空串按 `PATH` 与常见安装位置查找）；`state` 含 `ready`、`computer_offline`、`no_shell`、`disconnected`、`unauthorized`、`no_adb`、`too_old`。 |
| `DELETE /v1/internal/phones/{id}` | → `{ok}` | 仅管理者本人：移除手机及 `phone:<ID>` 名单。 |
| `POST /v1/internal/phones/run` | `{phone, script, image?, session?, noZones?, force?}` → `CUResult` | 查看与操作安卓手机：先判权后校验整段脚本，每行执行前重查权限；含防点错、真人抢占停脚本与三态故障提示；经 Link 转发，旧节点返回 409 `peer_old`。 |
| `POST /v1/internal/phones/input` | `PhoneInput {phone, kind, x?, y?, x2?, y2?, durationMs?}` → `CUInputResult` | 仅限本人从实时画面直接点击、长按、滑动或按返回/桌面/最近任务；立即中断正在运行的 agent 脚本与慢截图，不等 `1.2s` 稳定；旧节点返回 409 `peer_old`。 |
| `GET /v1/internal/phones/stream` | `?phone=<手机>@<节点>` → 二进制帧流 | 约 1fps、720px 宽的手机实时画面；同一手机共用帧源，最后一个观看者断开即停截；息屏或 `FLAG_SECURE` 发 `clear: true` 清屏错误帧，撤权立即断流。 |
| `POST /v1/internal/local/login` | `{login?, name?, avatar?, window?, verifier?, id?, secret?}` → `{login?, name?, device?, token?, pending?, id?, code?, url?}` | 本机的路子登录成一个人（本机登录，他的一台设备）：本机页面传 `login`（ID 或名字）或 `name`（同名或新建）；socket 上在开启公网且已有登录时传 `verifier` 发起、用 `id`+`secret` 轮询，代码在已登录的设备上输入并允许，未开公网或尚无登录时直接登录唯一的非访客（几个 409 `several`）；socket 拿到 `token`，页面拿到 cookie。只给本机、本人，托管进程和本机网页终端一律拒绝 |
| `GET`、`DELETE /v1/internal/local/login` | → `{login, name, device}`、`{ok}` | 看现在的本机登录（没有 404 `not_logged_in`）；退出（那台设备的登录删掉，页面的 cookie 清掉） |
| `PUT /v1/internal/me/profile`、`PUT /v1/internal/apps/{id}/profile` | 资料 → `EndpointInfo` | 改名字、头像（见 `docs/gate.md`）。本机的路子登录了改的是那个人的，没登录 403。名字不合法 422 `bad_name`，带 `nameError`（`empty`、`too_long`、`invalid`、`reserved`、`letter`、`taken`）。Bot 的改了，它收到 `login-updated`（kumo，2026-12-02） |
| `PUT /v1/internal/me/device`、`PUT /v1/internal/apps/{id}/device` | `SetDevice` | 设备 |
| `GET /v1/internal/apps` | → `Apps` | 按调用者权限列出登录和连接。能管理时 `full: true`，同时返回成员权限和待处理的邀请；Iridium 的 `inOnly`：只有它连过来，这边问不到它；电脑的 `node` 是同一台机器上那个连着的 Iridium（见 `docs/access.md`「同一台机器」）。 |
| `POST /v1/internal/apps` | `NewApp {name, color?, appearance?}` → `App` | 新建 Bot（kumo，2026-12-24），创建者是调用者；还没有 TOKEN（`hasToken` 不给）。`Apps` 里它是 `type: "bot"` 的一行应用加同 ID 的一行登录。名字不合法 422 `bad_name`，已占用 409 `name_taken`。`Admin`、主机，和他们回合里的 agent；访客 403。别人回合里的 agent（`{name, secret?}`）回 202 `Pending`（需要 `app_make`），`Admin` 本人允许后才建，TOKEN 存成凭据 `secret`（不给就是 `<名字>_TOKEN`，存的人算允许的那个人），`--wait` 拿到 `{app, secret, endpoint}`，从不给 agent TOKEN（kumo，2026-12-02） |
| `POST /v1/internal/apps/{id}/token` | → `AppToken {token}` | 给 Bot 一个新 TOKEN，只给这一次；旧的当场作废、连接断开。只有 Bot 有（别的 422 `no_such_app`）。`Admin`、它的创建者，和他们回合里的 agent；别人的 agent（`{secret?}`）同上，需要 `app_token`，允许后换掉凭据的值。没有创建者的 Bot，创建者从此是这个人 |
| `DELETE /v1/internal/apps/{id}/token` | → `App` | 取消接入：TOKEN 作废、连接断开，Bot 保留 |
| `DELETE /v1/internal/apps/{id}` | → `{ok}` | 删 Bot、应用（连同 TOKEN、连接）或网页的登录、未用的邀请。只有人（主机、网页登录），agent 不行 |
| `DELETE /v1/internal/apps/{id}/logins/{login}` | → `{ok}` | 删一个登录 |
| `GET /v1/internal/apps/{id}/logins/{login}/avatar` | 图片 | 另一个 Iridium 的登录的头像，`Login.avatar` 指向它 |
| `GET /v1/internal/apps/{app}/logins/{login}/passkeys` | → `Passkeys` | 列出该登录的通行密钥（按设备）；本人或管理员可读（待用加设备链接在同一登录的 `GET …/devices` 返回的 `links` 字段中，不在本接口返回） |
| `POST /v1/internal/apps/{app}/logins/{login}/passkeys/link` | → `{url}` | 生成在公网地址打开的一次性浏览器绑定通行密钥链接；仅限本人 |
| `POST /v1/internal/apps/{app}/logins/{login}/passkeys/options` | → `PasskeyCeremony` | 开始在本设备绑定通行密钥；仅限本人 |
| `POST /v1/internal/apps/{app}/logins/{login}/passkeys` | `BindPasskey` → `{ok}` | 完成本设备通行密钥绑定；仅限本人 |
| `PUT /v1/internal/apps/{app}/logins/{login}/passkeys/{passkey}/device` | `PasskeyDevice` → `{ok}` | 设置通行密钥所属设备（`""` 为自动）；本人或管理员 |
| `DELETE /v1/internal/apps/{app}/logins/{login}/passkeys/{passkey}` | → `{ok}` | 删除一把通行密钥并结束用其签发的设备会话；本人或管理员 |
| `POST /v1/internal/invites` | `{name?, admin?, bash?, all?, guilds?, harness?, login?}` → `Invite` | 一次性邀请有效期 10 分钟。只传 `admin` 会给全部 Harness 和全部群组，传非空 `guilds` 则只给所选组，显式传 `harness:[]` 不再推断全部，单传 `bash` 给全部 Harness 且不自动给群组，其余没写的不给。只能授予自己已有的权限。传 `login` 为已有登录签发设备链接，只有 Master 能给别人签发。 |
| `PATCH /v1/internal/invites/{id}` | `MachineGrant {admin?, all?, guilds?, harness?}` → `MachineGrant` | 整行替换未接受邀请的权限（`GET apps` 的 `invites[].grant`），接受时原样写成成员的一行；邀请指定的频道保留。已接受、撤销或过期 404 `no_such_invite`。 |
| `GET /v1/internal/usage?days=N&app=<ID、名字或 me>` | → `Usage` | 按日期、应用或登录、agent、模型合计的用量（`by=hour`、`by=weekhour` 同前）；`node=<名字或 ID>` 只算在那里的会话（页面从别的电脑上的会话打开用量时用）。`offset=<东偏秒数>`（-50400 到 50400，别的回 400）：按这个时钟分日、分小时，页面带它自己的（otae #1260：服务器和浏览器不在一个时区，小时键差了几小时）；不带按服务器的；问别的 Iridium 的（`session=`、`scope=used`）同样带过去。`scope=used`：这台自己的人用的，在哪跑都算（见 `link.md`“用量”），不带 `node`、`channel`、`app`，带了回 400。子代理花的算进开它的回合和会话（会话的 `tokens` 同样），记在主线程的模型下（Claude 按 `modelUsage` 分模型）；回合进行中就记，不等结束（kumo，2026-12-23）：Codex、pi、dsh、Antigravity 每次回答后记，Claude 由 `get_usage` 读累计值，在跑的会话至少每 5 分钟读一次，停止进程前再读一次；同一回合、同一小时、同一模型、同一人的合成一行（`open`），回合结束才算一个回合（`turns`）。回合结束后才花的另记一笔（Codex：子代理回合结束时；dsh：子代理结束或下个回合开始时；Claude：下次读到时）。上下文只算主线程（kumo，2026-12-03）。行带 `via`：经哪个应用来的（kumo，2026-12-03）——电脑用自己的 TOKEN 代主人说话时是那台电脑，记在主人的登录上；Bot 说的是它自己（`<本机>/bot:<ID>`），`terminals` 里有它的名字；网页登录和主机自己的为空。按应用查（`app=`）也包括经它来的。看别人的要管理权。一轮算给谁：每一轮记给起它的人（kumo，2026-12-06：每行都要有来源，“来源不明”只说明有 bug）：输入起的是发这条输入的人（Bot 记 `<本机>/bot:<ID>`，别处的人 `<那边>/<登录>`；Iridium 自己的转达、提示算给这一轮为之而起的人，`Owner`）；一轮里单独跑的消息从那里起算给它的人；agent 自己起的一轮：后台任务结束起的算给开这个任务的那一轮的人，别的算给最后一条输入的人。重启不丢：最后一条输入从库里读回（`inputs`），进行中的那一轮记在 `turnsource:<会话>`，从开始到结束；服务端还没起来时结束的一轮等它起来再记（`session.Options.Wired`）。这样仍会“来源不明”的只有从没收到过任何输入、也没有记下谁开的会话 |
| `GET /v1/internal/usage?channel=<ID>`、`?by=channel` | → `Usage` | 回合记下了在哪里跑的（`rows.machine`，空是本节点）和替哪个频道干的（2026-12-04 起）。`channel=`：只算替这个频道干的回合，别的 Iridium 的 agent 替它跑的也算（问各个 Link，行的 `machine` 是那台；没答的、太老不会按频道答的在 `missing`，见 `link.md`“用量”）。`by=channel`：每行的 `day` 是频道 ID（空是之前没记的），名字在 `channels`；范围由 `scope` 定，和按日期的合计相等：默认只算在这台跑的，`scope=used` 算这台自己的人用的、在哪跑都算；`days=1` 是最近 24 小时，同 `by=hour` |
| `GET /v1/internal/home` | → `Home` | 主页的数字，谁都能取（访客、应用、agent 也行；kumo，2026-12-07：这些东西没什么不能看的）：近 7 天每天全部的 token（`days[].tokens`，同 `scope=used` 含跨节点用量，输入、输出、缓存读写合计，今天在最后；可选 `?offset=<东偏秒数>` 按调用方时钟分日，不带按服务器）、额度窗口（`quota[]`：`agent`、`group`、`model`、`percent`，名字网页按 `windowName` 起；别的 Iridium 的，只向给了看的人 agent 的那些要）、电脑数和在线数（含 Iridium 这台）、在线的登录数、版本；还有在线的登录（`online[]`，最近见到的在前，最多 8 个：`id` 即 `app/login`、`name`、`avatar` 带版本，没有别的字段；kumo，2026-12-08：主页曲线上走的是在线的人）。不带路径、会话 |
| `POST /v1/internal/quota/refresh` | `{agent}` → `Quota` | 现在读一次这个 agent 的额度，至多等 20 秒，答的是读完后的 `Quota`。管理权 |
| `POST /v1/internal/usage/reassign` | `{from: [ID], to, opener?}` → `{moved}` | 把记在 `from`（记录里的 ID：`""` 来源不明、已删除的；0.2.115 前的 `local`、`Iridium` 升级时已改记给人）名下的用量改记到 `to`（ID、名字或 `me`）；`opener`：会话是某个登录开的，记给那个登录。只有管理的人，agent 的 `ir` 不行；不能撤回 |
| `GET /v1/internal/quota` | → `Quota` | 每个 agent 一个账号：它现在登录的那个（kumo，2026-12-09；按 agent 自己的登录文件认，`agentlogin` 的账号标记，读到时记在 `quota.json` 里），这个账号还没读过、或认不出登录（dsh；登录在钥匙串里、没有登录文件的 agy）时给最近读到的那个；别的账号的照样存着，换回去就给它。账号（Claude：邮箱和套餐）的额度窗口或余额（dsh）、读到的时间 `at`、`live`（有进程在跑）。能读到的：Claude 5 小时、7 天和单个模型的窗口；Codex 各窗口；agy 按模型组；OpenCode Go 按 5 小时、周和账单月（按下次重置时间回推一个月估算来源，退出登录后不显示旧额度）；dsh 余额；pi 没有。每个窗口有它是什么时候的数 `at`（读到时；Claude 用上一次回答的响应头答时是那次回答的时间，用自己的快照答时不知道，没有 `at`）；Claude 或 OpenCode Go 只读到部分窗口时，缺的和比存着的旧的沿用上次的，标 `cached`，过了重置时间 `percent` 为 0；套餐（`planType`，即 `get_usage` 的 `subscription_type`，没有时比 `plan`）变了就不沿用；套餐不知道时只沿用到重置时间或读到后 6 小时。不推送：网页每分钟取一次，取不到就显示上次读到是多久前（kumo，2026-11-24）。管理权。窗口带后端统一算出的 `shares`（各来源占比，含 `via` 保留经 Link 来的人的归属，供用量页直接渲染）、`linearProgress`（线性模式进度）及按查看者身份算出的 `limit`（真实上限 `limitPercent`、阻挡起点 `veilPercent`、状态 `phase` 与恢复时间 `unlockAt`）。加 `scope=used` 可取本机及在线 Link 共享的额度窗口；`node` 标识远端，`otherTokens` 是窗口内其他来源的 token 总数。可带与用量请求相同的 `offset`（UTC 以东秒数）。 |

## 配对

配对是应用唯一的来路（电脑接入、轻量 Bash 连接、`ir bot`、dsh 插件、Link 都走它）。电脑带接入码（`joinCode`）来的不出配对卡：直接归要码的人，`GET …/pair/{request}` 第一次就给 TOKEN；码不对 403 `bad_code`，不是电脑带码 422 `bad_code`（码不消耗）。接入码：`POST /v1/internal/computers/code` → `{code, expiresAt}`，人本人（访客也行），一次，10 分钟；答复 `computer_connect` 时可带 `{need, computer?, shareOrigin?}` 只绑定该码新配对的电脑或本人指定的已有电脑 ID。会话内 agent 可调 `POST /v1/internal/computers/connect {who?, shell?, path?, note?, channel?}` 向频道成员发 `computer_connect` 授权卡。这台机器接到了哪些 Iridium：`GET /v1/internal/joined`、`POST /v1/internal/joined {address}`、`DELETE /v1/internal/joined/{host}`（非访客；agent 的得 202 和请求 `computer_join`、`computer_leave`），见 `docs/exec.md`“接入码”。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `POST /v1/internal/pair` | `PairRequest` → `Pairing` | 不用登录。Iridium 来配对可带 `back`（它自己的公网地址，允许的一方可回连）。配对一直开着，没有开关（kumo，2026-12-02：以前的开关、`pair_closed`、hub 键 `pairing`、配置 `pairing` 都没了；旧配置里的照旧读得进）；带 `logins [{id, name?}]` 的（另一个 Iridium 提供的登录，`link.md`“建立”；至多 20 个，电脑的不收），批准时各按它说的 ID 建好、已批准；每来源（IP，IPv6 按 /64）最多 4 个待批、总共 20 个，多了 403 `too_many_pending`；名字由申请方定（kumo，2026-12-06）：已被占用当即 409 `name_taken`（带 `nameError: "taken"`），不合法 422 `bad_name`，都不出卡、不消耗接入码，换个名字再申请。程序来接 Bot：`{name, make?, channel?, program?}`，`name` 是 Bot 的名字，`make` 新建，`channel` 要加入的频道；`Admin`、Bot 的创建者或他们回合里的 agent 当场完成，不给 `code`，做不到时直接报错（422 `no_such_app`、409 `bot_connected`、`name_taken`）。回配对码 `code` 和 `request` |
| `GET /v1/internal/pair/{request}` | → `PairState` | `pending`、`allowed`（带 `token`，只给一次；Bot 的程序另带 `login`、`name`：它接到的 Bot，`endpoint`：连接地址，`channels`：加入了的频道）、`denied`、`expired`；允许它的 Iridium 要回连时带 `back`（它提供过来的登录，`link.md`“双向”）；不认识的 422 `no_such_request` |
| `POST /v1/internal/pair/back` | `{token}` → `{ok}` | 另一个 Iridium（类型 `iridium` 的应用，用它自己的 TOKEN）把“这台连回去用的 TOKEN”交过来：这台建好回连的连接（`link.md`“双向”）。没有欠它回连 422 `no_link_back`；别的调用者 403 |
| `PUT /v1/internal/me/logins/{login}/avatar` | 图片或 `{avatar}` → `{ok}` | 应用用自己的 TOKEN 给自己的一个登录头像；不是应用 403，没有这个登录 422 `no_such_login` |

旧应用申请里的 `wants` 不再收（400）。dsh 插件申请里报的 agent 不收（kumo，2026-12-04）。申请里的 `machineId` 不记（2026-12-07 起不再判断和主机是不是同一台）。每次允许都是一个新应用，名字就是申请时的名字：没有按名字更新旧应用（以前的 `app_update`），允许时也不改名（kumo，2026-12-06）。

### Link 共享的文件夹组

见 `docs/link.md`“共享（文件夹组）”，五个 Link 路由见 `ir api help serverlink`，共享组拒收与节点头像见 `ir api help shared`。单向 Link 配对、范围、权限名单与身份边界统一以 `docs/access.md` 为准。

## 需要（`Need`）

等一个人决定的事，一个队列。申请（`app_join`、`invite`、`secret_set`、`secret_use`、`app_make`、`app_token`）内存里存 10 分钟，主机和非访客的网页登录看得到（凭据的按它的名单，见“凭据”）。另有：

- `ask`：会话开着的提问、审批、计划，`id` 和 `card.id` 一样（`ask:<会话>:<请求>`），带 `session`、`card`、`origin`（发起这个回合的应用或登录）。只给看得见这个会话的。用 `POST /v1/internal/button` 回答，不走 `POST /v1/internal/needs/{id}`。

- `connect`：没有登录的人从桌面应用申请连接，或在登录页申请账号（`docs/web.md`“申请账号”；`connect` 是 `{way: "use", page: true, browser, place}`），`id` 是 `connect:<id>`，带 `name`、`code`、`connect: {way, computer, os, node}`，等到答复或撤回为止。只有管理员本人能看和批；设置的 `apply` 关着时不在 `pending`，在 `Needs.applied`，只能拒绝（删除），允许回 409 `apply_off`。`member: true` 时新登录获得管理权限，不带群组和 Harness（`docs/app.md`“申请连接”）。

- `computer_connect`：会话内 agent 请求频道成员将其个人电脑接入本机（`POST /v1/internal/computers/connect`），仅目标成员本人可见并可批；通过绑定接入码配对、桌面端桥接或指定名下在线电脑完成后自动唤醒会话，触发回合者非本人时默认开启长期授予使用权（写明长期有效与可在成员名单移除，关闭则本回合无法使用此电脑）。

网页在设置 › 请求和侧栏“需要你”里画成卡片（会话里的提问仍在会话里画，不重复）（命令行走 `ir api internal/needs`）。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `GET /v1/internal/needs` | → `Needs` | 按调用方过滤（见上）；agent 的 `ir` 403。hub 键 `needs` 每条流也按它的调用方过滤 |
| `POST /v1/internal/needs/{id}` | `NeedAnswer` → `NeedReply` | 允许或拒绝。按请求种类决定谁能批（主机上的人或带管理权限的本机登录本人；电脑配对和绑定等另有指定本人，见 `internal/server/needs_more.go:135–164`；agent 的 `ir` 一律 403）。程序来接 Bot 时：`bot` 接到哪个（它的 ID；都没给或没有 422 `no_such_app`，已有程序连过 409 `bot_connected`），或 `make` 新建的名字，`channels` 加入的频道；`value`、`forSession`：凭据用；`guilds`、`member`、`githubNode` 及旧配对 `back`（详单见 `ir api help needs/{id}`） |
| `GET /v1/internal/needs/{id}?wait=<秒>` | → `NeedState` | 结果，从不带秘密 |

agent 调 `ir invite` 或发起凭据请求时秘密不进它的对话：变成一条需要，允许后链接只给点允许的那一处，agent 只拿到结果。

## 凭据

权限规则见 `docs/access.md`。表 `secrets`（名字、说明、范围、`always`（每次确认）、密文、谁存的、Master、时间）、`secret_uses`（凭据、会话、终端、命令开头、时间）。值用 AES-256-GCM 加密，密钥 `<状态目录>/secrets.key`（0600，第一次用时生成）。名字：大写字母、数字、`_`，字母开头，≤64。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `GET /v1/internal/secrets` | → `Secrets` | 调用者能用的（名单上的，主机看全部）：名字、说明、范围、谁存的、`master`、`manage`（调用者能不能管）、用量和这些凭据最近 50 次使用。从不带值。主机和网页登录，和它们回合里 agent 的 `ir` |
| `PUT /v1/internal/secrets/{name}` | `SetSecret` → `SecretInfo` | 存或换（值、说明、范围、`always`）。不带值：已有的只改说明和范围。新名字：主机和本机的任一网页登录本人（访客也是），存的人成为 Master（输入框认出的密钥点“存”也走这里）；已有的：能管它的人。agent 调的回 202 `Pending`（需要卡片带密码框，值由点“存”的那一处交上来，见下） |
| `DELETE /v1/internal/secrets/{name}` | → `{ok}` | 能管它的人本人，名单一起删 |
| `POST /v1/internal/secrets/use` | `UseSecrets` → `SecretValues` | 只给 `ir run`，只走 unix socket：会话、名字、命令开头。查范围；要确认时回 202 `Pending`，`ir run` 等到同意后带 `confirm`（确认的 ID）再取，一个确认只能用一次。值只交给 `ir` 进程，它不打印 |

- 名单：机器 `secret:<名>`（`GET/PUT/DELETE machines/{m}/access[/{who}]`）。任一行能看见和使用，`{admin}` 行还能管；`<本机>/*` 是本机全部成员的登录（不含 Bot、应用），只能使用。能管的是 Master、`admin` 行和主机。Master 本人可以用 `PUT machines/secret:<名>/master {who}` 转让给本机另一个登录，名单清空。
- 需要里的 `secret_set`（`Need.note`、`replace`；允许时 `NeedAnswer.value` 带值，服务端存好，谁存的记点“存”的面板；已有的只有能管它的人能答，新的由答的人成为 Master；回答和 `ConfirmState` 不带值）、`secret_use`（`Need.secrets`、`command`、`origin`（回合代表的登录）；允许 / 本会话一直允许（`NeedAnswer.forSession`）/ 拒绝，记在内存里，会话的进程停了就忘；有 `always` 的凭据不给“本会话一直允许”）。
- 名单：`ir run` 查完范围，再看回合代表的登录在不在名单上。不在的发 `secret_use`（`always`），只有能管它的人能批；在的照下一条。`app_make`、`app_token` 的凭据名已有、批准的人管不了时回 409 `name_taken`。
- 要不要确认：同时核对凭据范围、调用方名单使用权、`always` 每次确认标记与当前会话进程内许可（详见 `docs/access.md` 与 `internal/server/routes_secrets.go`）；范围不对直接 403。
- 输入框发送前检出疑似密钥时提示存为凭据，确认后将正文中的明文替换为 `{{名}}` 再发出；带会话保存后仅向频道内 agent 提示一次，不给出值。
- 对话记录出接口前（会话列表、会话状态、消息页、整段原文、携带状态、Satori 的消息和事件；`ir api message.list`），已知的值（原样、URL 编码、base64）换成 `[secret:名]`；短于 6 个字符的不换（误伤太多）。
- `ir run` 自己起子进程（同目录、同环境，加上凭据），stdout/stderr 照转，按最长值的长度留尾巴再打码；退出码照子进程。

## GitHub

每个人把自己的 GitHub 账号绑到自己的登录上（网页登录或本机）。代理的 git、gh 与最新权限模型统一，严格跟随当前回合的活跃权限持有人（`turnHolders` / `liveTurnHolders`）：

- 存：meta 表 `github:<登录 ID>`，令牌与凭据同样加密（附加数据是键名）；绑定时先用 `GET https://api.github.com/user` 验过。令牌也进凭据的遮挡。
- 代理环境（`internal/ghenv`，含本机代理及其打开的本机与 Link 主机 `ir sh` 终端；执行器与 Lite Bash 不加）：`GIT_CONFIG_*` 给 `credential.https://github.com.helper` 先放一个空值、再放 `iridium ir github credential`；PATH 最前是 `<状态目录>/bin`，里面 `gh` 链到 iridium（以 gh 名启动即 `ir github gh`）。都不碰用户自己的文件。
- 每次用时现取令牌（仅限当前回合的活跃 `turnHolders`）：
  - 全部持有人已撤权（`allRevoked`）：回 `403`（`quit=true`），不回落本机登录。
  - 确认 0 个绑定：回 `204`，git 交回原来的凭据助手（`git credential fill`，去掉 Iridium 加的配置），gh 用它自己的登录。
  - 跨节点回查失败（对端离线、超时、拒绝或返回错误）：回 `503 github_lookup_failed` 并写明未答复节点，**不**静默回落本机登录；若同时传了 `IR_GITHUB_USER` 且唯一命中已解析出的活跃持有人，仍回 `200`。
  - 恰好 1 个绑定（含发起人未绑或已撤权、仅插话 `Member` 绑定）：自动使用该唯一账号。
  - 用哪份授权（kumo，2026-12-23）：`gh` 所在机器自己登录的就是选中的这个账号，且有 `repo`、`read:org`、`workflow` 权限时，git、gh 用机器自己的登录；账号不同、登录失效、权限不够或查不到时，用绑定的令牌。组织可以限制第三方 OAuth 应用，Iridium 的绑定会因此 403，GitHub 自己的 gh 不受限。由 `ir github` 在 `gh` 所在的机器上判断（`gh auth token`，再问一次 GitHub `/user`），机器的令牌不经服务器。
  - 2 个及以上绑定：未传 `IR_GITHUB_USER` 时回 `409 multiple_github` 并列出候选（`名字 (@login)`），由代理显式指定 `IR_GITHUB_USER=<名字或 @login>`；插话使可用账号达到 2 个及以上时，`turnPermLine` 也会附一行提示。`IR_GITHUB_USER` 只能从当前回合活跃持有人中挑选，指代非持有人回 `403`。
- 绑定的两个登录选了用哪边的 GitHub 时（`docs/link.md`“账号绑定”），先用选中的那边；没选时本机优先。
- 跨节点 1 跳回查：若某位持有人在本节点未绑定，且是远端登录（`!o.Web()`）或经 `binds` 绑定了对端登录，则向其所属在线节点发起单跳查询（`GET /v1/internal/link/github` 或 `PeerGitHub` RPC；不落盘、本机优先；仅 `204` 或未支持该接口的旧版对端 `404`/`ErrOlder` 视为无绑定，离线/超时/拒绝/错误返回 `503`）。被问节点仅放行与该对端存在已确认 `binds` 或该人曾向该对端发起写操作的登录。
- 别的 Iridium 叫起的一轮（替它跑的 agent）：令牌向叫起的那台要，按那边这一轮的活跃持有人（`docs/link.md`“能用什么”）。
- 不改提交作者。
- 绑定走 GitHub 设备码（kumo 2026-11-27）：用 Iridium 的 OAuth App（kumoSleeping 名下，Client ID 写在程序里，配置 `github.clientId` 可换成自己的；不用 secret，不需要回调地址，内网也能用）。服务器向 GitHub 要码，页面显示码和 github.com/login/device，按 GitHub 给的间隔再问服务器；设备码只留在服务器内存里。权限 `repo read:org workflow`，令牌不过期。粘贴令牌留作备用。

| 路由 | 说明 |
|---|---|
| `GET /v1/internal/github` | `GitHubList`：代理调用时仅返回当前回合活跃 `turnHolders` 的绑定（不含令牌）；`turn` 仅在恰好 1 个且无 `warnings` 时填充，`ambiguous` 表示 ≥2 个，`revoked` 表示已全撤，`warnings` 列出跨节点回查失败；人直接调用时照旧列本机绑定 |
| `PUT /v1/internal/github` | `SetGitHub` → `GitHubBinding`：绑自己的；面板或本机，代理不行 |
| `POST /v1/internal/github/device` | → `GitHubDevice`：开始设备码绑定（自己的）；面板或本机 |
| `GET /v1/internal/github/pull/{owner}/{repo}/{number}` | → `GitHubPull`：频道里点到的 PR 的卡片，用看的人自己绑的账号读（不用别人的）；没绑 204；只给人 |
| `POST /v1/internal/github/device/{id}` | → `GitHubDeviceState`：`waiting`、`done`（带绑定）、`expired`、`denied`；早于间隔不去问 GitHub |
| `DELETE /v1/internal/github[/{member}]` | 面板或本机省略 `member` 时解绑自己的账号。非访客可用完整成员 ID `<node>/<login>` 解绑他人的账号。 |
| `GET /v1/internal/github/token?user=` | `GitHubToken`：只给代理的 `ir`（有会话）或本机 `ir`；仅限当前回合活跃持有人。确认 0 个绑定回 204，1 个回 200，≥2 个未传 `user` 回 409 并列候选，全撤权或 `user` 不在活跃持有人中回 403，跨节点回查失败（且 `user` 未命中已解析持有人）回 503 并写明节点（不静默回落） |

## 公网入口

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `GET /v1/internal/public` | → `PublicState` | `public.origin`，有没有面板注册过 Passkey，方式（`method`：`cloudflare`、`url`），隧道在不在跑，开通的步骤（`flow`，也在事件里的 `public`）。本机 Master 和 `Admin`（和他们回合里的 agent），哪里来的都行。见 `docs/public.md` |
| `POST /v1/internal/public/flow` | `StartPublic` → `PublicState` | 开始或接着开通：`method` `cloudflare`（`host` 想要的地址）或 `url`（`url` 自定义域名）。本机 Master 和 `Admin` 本人，哪里来的都行；这台网页里的终端不行 |
| `POST /v1/internal/public/flow/answer` | `PublicAnswer` → `PublicState` | 回答问的子域名（`flow.ask`）。同上 |
| `POST /v1/internal/public/flow/retry` | → `PublicState` | 从停下的那一步接着做。同上 |
| `DELETE /v1/internal/public` | → `PublicState` | 关闭：清 `public.origin`；Cloudflare 的隧道和它的 DNS 记录一起删。同上，但不能经公网地址本身（`Me.viaPublic`） |
| `POST /v1/internal/public/local` | → `LocalWindow` | 公网开着时本机窗口的入口：一次性本机链接 `link`（2 分钟、一次）、本机 cookie（`cookie`、`cookieValue`，给桌面应用）；只限主机的 `ir`，agent 不行。见 `docs/public.md`“本机窗口” |
| `POST /v1/internal/public/tunnel` | → `{ok}` | 隧道当场对上 `ir public` 写的 `public.json`（起或停）。同 `POST …/flow`。见 `docs/public.md`“隧道” |
| `PUT /v1/internal/public` | `SetPublic` → `PublicState` | 设 `public.origin`（`""` 关掉）：写进配置文件，门马上换成新的，旧门放进来的连接全断开。同 `POST …/flow`；`""` 同 `DELETE` |

`ir public` 在终端里跑（不是终端、或者是 agent 调的，就拒绝），一步步做到能用为止：

1. 找 `cloudflared`（`~/.local/bin`，再 `PATH`）；没有就从 GitHub 最新版下载到 `~/.local/bin`，sha256 对上 release 的 digest（或说明里列的）、能跑才放进去。
2. `HOME=<状态目录>/cloudflared cloudflared tunnel login`：打印登录链接，你在 Cloudflare 上选域名。登录凭证在 `<状态目录>/cloudflared/.cloudflared/cert.pem`，不碰 `~/.cloudflared`。没成就说缺一个托管在 Cloudflare 的域名。
3. 用凭证问 Cloudflare 这个站点的域名（问不到就让你填），问子域名（默认 `ir`）。
4. 建隧道 `iridium-<机器名>`（已有就接着用、重新取凭证），`route dns`；已有记录时问要不要覆盖（`--overwrite-dns`）。写 `config.yml`：这个主机名 → `http://127.0.0.1:<端口>`，其余 404，`ingress validate` 过了才用。
5. 写用户级单元 `iridium-cloudflared.service`（`cloudflared tunnel --no-autoupdate --config … run`），`daemon-reload`、`enable`、`restart`。机器上的 `cloudflared` 服务和 `/etc/cloudflared` 不碰。
6. `PUT /v1/internal/public`，再从外网（先问 1.1.1.1 解析）取 `https://<主机名>/_ir/health`，等到通（3 分钟）。
7. 生成第一个面板邀请，打印链接。

`ir public off`：停掉并删掉单元，清 `public.origin`，删隧道和它的文件（登录凭证留着，下次不用再登录）。DNS 记录 `cloudflared` 删不了，提示去控制台删。

## 更新

`GET /v1/internal/changelog` → `Release[] {version, zh, en}`（新的在前，每条 `{kind, text}`，`kind` 是 `added`/`changed`/`fixed`/`removed`）：编进二进制的更新日志（`docs/changelog.md`）。

| 请求 | 正文 → 回答 | 说明 |
|---|---|---|
| `GET /v1/internal/update` | → `UpdateState` | 现在的版本、最新版本和说明、`size`（下载多大）、`available`、`phase`（`idle`、`checking`、`downloading`（`got` 是下了多少）、`restarting`、`failed`）；经本机 Unix socket 的裸连接还带 `pid`（当前进程号）与 `managed`（是否由 `ir run` 拉起）。携带状态 `update` 是同一份 |
| `POST /v1/internal/update/check` | → `UpdateState` | 马上查一次，不下载。设置 › Iridium 每次打开都调一次（有管理权、有更新源时） |
| `POST /v1/internal/update` | `ApplyUpdate` → `UpdateState` | 设置里的“更新”（仅 `Admin` 本人或本机入口）：现在下（核对 sha256、跑一次 `iridium version` 看版本对不对），原子替换二进制（换下的留在旁边，叫 `iridium.prev`）、重启服务。新版要升库时，先把库复制成 `iridium.db.v<旧版本号>.bak`。回滚：放回这两个文件。没有更新的（`force` 除外）回 409。安装已发布的新版本时，同时通知启用了同步更新的在线节点 |
| `POST /v1/internal/update/runtime?pid=123&version=b.1a2b3c4` | → 204 | 仅本机 socket 的主机身份，限非 agent。运行时接管服务器后请求原地重启。`pid`（整数）须为该服务器进程号，`version`（字符串）须为磁盘上已安装的新版本。更新器忙回 503，不匹配回 409 |
| `POST /v1/internal/link/update` | `{version}` → 204 | 仅接受已配对节点自己的 TOKEN。这里未对该节点开启同步更新时回 409 `sync_off` |

更新源是配置 `update.url`：不填是 `github:kumoSleeping/Iridium`（GitHub Releases 的最新版），`off` 不查。更新全部手动（kumo，2026-11-26；打开 Beta 更新时的 beta 例外，见下，kumo，2026-12-09）：不定时查、不预先下载，“自动更新”开关去掉（配置里旧的 `update.manual`、`update.every` 读时忽略）；只在请求时查，“更新”时才下到二进制旁边的 `.iridium-update-*` 再替换。守护进程启动时清掉上次剩下的。

GitHub 源：最新 Release 的 tag 是版本，正文（`<!-- iridium:assets -->` 之前，后面的大小表只给 Release 页看）是说明，资源 `iridium-<GOOS>-<GOARCH>.tar.gz`（里面的 `iridium`）或 `iridium-<GOOS>-<GOARCH>`；sha256 用资源自带的 `digest`，没有就看同一 Release 里的 `SHA256SUMS`。别的地址返回清单：

```json
{"version": "1.2.0", "notes": "…", "url": "https://…/iridium-linux-amd64", "sha256": "<hex>",
 "platforms": {"linux-arm64": {"url": "…", "sha256": "…"}}}
```

Beta 版（`b.1a2b3c4`，CI 从 main 构建的 GitHub 预发布；kumo，2026-12-09）：设置的 `beta`（配置 `update.beta`，默认关）开着时读 release 列表（`/releases?per_page=50`），取按发布时间最新的一版：比本机的正式版（本机是正式版时是它自己，beta 是说明里 `<!-- iridium:base vX.Y.Z -->` 那个）新的正式版，和基于这个正式版或更新的正式版的 beta；beta 提交和本机不同才算新版，正式版只提示不自动装。关着只看正式版（`releases/latest`），有新版时再读列表取中间各版。`notes` 是比本机新的各版的说明，新的在前，每版一个标题 `# <版本>`，最多 10 版。开着时守护进程每 10 分钟查一次，后台下载 beta，最近 5 分钟没人操作就装（`update.Auto`）；只装说明里库版本（`<!-- iridium:schema N -->`，清单的 `schema`）和本机相同的，别的只提示。自动装上的 beta 两次启动都没撑过 2 分钟就换回原来的程序（只换程序）并记进 `<程序>.refused`。改了这个开关，守护进程马上重查一次；关掉时丢掉已下载的 beta。同步更新（`sync`）走同一套自动安装，但下好就装，见 `docs/link.md`“同步更新”。

`platforms` 里有本机的（`GOOS-GOARCH`）就用它；`url` 以 `.tar.gz` 结尾的同样解包。正式版的版本是带点的数字（可有 `v`，按 semver 排），比本机新才提示，本机是 beta 时比它基于的正式版新才提示；`dev` 版不提示正式版，`{force: true}` 照样装。重启：在 systemd 单元里就 `systemctl --user restart --no-block <单元>`，否则原地重新执行。托管进程在自己的单元里，不受影响。

增量（kumo，2026-12-11；`internal/update/patch.go`，补丁怎么出见 `docs/deploy.md`“增量”）：GitHub 的 release 每版每个平台有一个 `iridium-<系统>-<arch>.patch`，是从上一版（说明里的 `from`）的程序到这一版的 zstd 补丁。查更新时（Beta 的列表、正式版的列表、同步更新按标签取的那一版），顺着 `from` 从要装的那版往回找到本机这一版，找不到的按标签再查一次；最多 5 步，补丁加起来不超过那版压缩包的 60%，每一步都有补丁和程序的 sha256（说明里的 `bin`），才走补丁（`Manifest.Patches`、`Base`），查的过程出什么错都只是不走补丁，不报错。下载时（`stage`，装、预先下载、自动安装都是它）先看本机程序的 sha256 是不是本机那版说明里的（自己编的、Mac 上签过名的应用、被改过的都不是），再一个个下补丁、按 GitHub 的 digest 校验，在内存里拿上一个程序当字典解出下一个（解码窗口至多 128 MB，单线程省内存），每解出一个对一次 `bin`；最后写到程序旁边，照常试运行再替换。任何一步不对（包括本机程序对不上），记一行日志，改下完整压缩包，进度换成压缩包的大小从 0 算起。补丁名字里带点，旧版不当它是哪个平台的下载，照旧下压缩包。

设置里（有面板权的才有）：“检查更新”一个键，按下即 `POST /v1/internal/update/check`，只查；查到新版弹出一个确认框（浮在设置上，不占列表的地方）：“更新到 vX”、当前版本、大小、这一版的说明，“取消”或“更新并重启”，按了才 `POST /v1/internal/update`（下载、替换、重启；otae，2026-11-22，原先查到就直接更新）。有新版时那一行是“● 版本 vX ›”，没有自己的更新键，点这一行弹同一个框；侧栏设置键旁的“更新”也弹这个框（只留一个“更新”，otae）。旁边写状态（检查中、下载中 37%、重启中、已是最新 · 时间、更新失败）。打开设置时上次查过超过一小时就查一次（只查）。下载中那一行写进度。在这个页面上按了更新，新版一上线页面就刷新（有没发出的内容除外）；否则连接状态那里换成“↻ 刷新”，点了刷新。
