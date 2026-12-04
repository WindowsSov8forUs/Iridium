# Satori with ir

应用用 Satori 协议和 Iridium 说话。规范版本：satorijs/docs@50fee9ef（副本 `~/kumo/satori-spec-50fee9ef/`）。频道见 `docs/channels.md`。实现在 `internal/satori`，server 侧的接线在 `internal/server/satori.go`。定下的事见 `docs/next/decisions.md` 1、25–31，计划见 `docs/next/draft.md` 三。

## 对应

| Satori | Iridium |
| --- | --- |
| `platform`（`Satori-Platform`） | 一律 `iridium`（kumo，2026-11-16，同 QQ 的都说 `qq`）；请求头里写应用 ID 也认 |
| `login.user.id`（`Satori-User-ID`） | 登录 ID（应用里的），名字是登录的名字。配对和新建带的登录，ID 由 Iridium 生成（16 位小写字母数字，同网页的登录），应用报的只当名字（kumo，2026-12-04：两个 Iridium 上的 bot 都叫 `bot`，Koishi 按 `platform:user.id` 认 bot，当成了一个） |
| `login.sn` | 每条链路按顺序给；HTTP 的 `login.get` 按登录的先后 |
| `login.adapter` | `iridium` |
| `channel` | 频道，`type` 0，`_data.bare`；agent 的会话也列成 `type` 0 的一项（`id` 即会话 ID，是它的记录，不是说话的地方：对它 `message.create` 见 `channels.md`）；`parent_id` 是它所在的上一层：子 agent 的上级、派出它的拉起者（没被拖出来时），否则它的文件夹；会话所在的文件夹是分类频道，`type` 2，`id` 是 `folder:<分组用的路径>`（本机绝对路径，或 `机器:路径`），`_data` 是 `FolderMark`（`path`、颜色、置顶、拖到的位置） |
| `guild` | 网页的文件夹组（`id` 是组号）；不在组里的会话归 `loose`（未分组） |
| `user` | 频道里的 agent（`agent:<会话ID>`，`is_bot`，`name`、`nick` 都是叫它的名字，全局唯一，它没起时是 `Claude-1b31` 这样的占位；它现在用什么跑的在 `_data.runs`，kumo，2026-12-04），以及说话的应用、登录、主机；`user.get` 也认 `claude`、`codex`… |
| `message` | 频道里说的一句话（`docs/channels.md`），`id` 是它在频道里的编号；提问的卡片是 `ask:<会话>:<请求>` |

鉴权：应用用 `Authorization: Bearer <应用 TOKEN>`（过 gate）。网页也是应用（一视同仁）：浏览器凭 cookie，`Satori-Platform: ir_web`、`Satori-User-ID: <登录 ID>`；没开公网时主机自己的页面是平台 `local` 的登录 `local`。这两种连接只代表这一个登录。会话 TOKEN 403 `no_login`。`Satori-Platform` 不是本应用 ID、没有 `Satori-User-ID`：403 `no_such_login`。新登录第一次说话：403 `login_pending`，产生“登录加入”需要（和 `/v1/internal/*` 一样）；配对时带上的登录（`ir pair --login <名字>`，默认同应用的名字）随应用一并批准，READY 里一开始就有，它的 ID 随 TOKEN 一起交还（`PairState.login`）。再配对一次（更新）时，应用已有 ID 或名字同它报的那个的登录照旧，不另建。之前建的登录（`bot`）不改 ID。

## HTTP `POST /v1/{资源}.{方法}`

- `message.create {channel_id, content}`：发进会话（插入正在跑的回合），发送者显示为 `应用·登录`。`<img>`/`<file>` 的 `src` 是本登录在这个会话 `upload.create` 得到的 `internal:` 地址时，作为附件；`data:` 地址存成上传的文件再作附件；其余元素按意思转成文字。顶层的 `<message>` 各发一条；合并转发 `<message forward>` 不拆，和前后的话是一条，照原样记下（`docs/channels.md`“元素”）。回 `[Message]`，`id` 是这条输入的 ID，拿去 `message.get` 能取到它（进了记录取记录里那块，还在排队取排队里的）。
- `message.get`、`message.list`：频道里说的话，一句一条，不含思考和工具调用，不含说在别处的（`_data.all` 才含，见“说在别处的话”）。`message.list` 是 BidiList，翻页标记是消息的编号；`limit` 默认 50，至多 500；没有 `next` 时只能 `before`。多一个 `_data {start, end, more}`：这页第一条和最后一条的编号、前面还有没有。`_data.q` 给词时只回有这些词的消息（`docs/channels.md`“搜索”）。`message.get` 的 `message_id` 也认输入的 ID 和提问的卡片。
- `POST /v1/internal/block.list`、`block.get`（参数同上）：一个会话自己的记录，一块一条消息，内容见下面“记录”；翻页标记是记录里行的偏移，`limit` 按块数、在行首截，可能略多。`_data {start, end, more}`：这页从哪行起、读时记录到哪、前面还有没有。网页读记录走它。agent 也能读别的会话的（只读，打码）。
- `channel.get`、`channel.list {guild_id?, next?, _data?: {all}}`（不给 `guild_id` 是全部；先列文件夹，再列会话；不列归档和子 agent，`_data.all` 都列）、`guild.get`、`guild.list`（只列范围里的）、`guild.member.list {guild_id, next?}`、`guild.member.get {guild_id, user_id}`（组里各会话的 agent：`user` 是 `agent:<会话>`，带 `nick` 和 `joined_at`；再加本应用的登录。`_data.channel_id` 只列那个频道的成员，`joined_at` 是加入频道的时间，2026-11-13）、`login.get`、`user.get`。`channel.get`、`channel.list` 的每个 channel 带 `_data`：会话本身（同 `GET /v1/internal/sessions` 的一项，名字、标题、最后一句打码）；`guild.get`、`guild.list` 的 guild 带 `_data`：文件夹组（`path`、`only`），`loose` 没有。网页拿不到携带状态 `guilds` 时用 `guild.list` 的 `_data`。
- `channel.create {guild_id?, data?: {name, parent_id}, _data: {agent, cwd, text?, model?, mode?, effort?, preset?}}`（2026-11-11）：建一个频道。带 `_data.agent`：频道建好后把这个 agent 作为第一个成员起在里面（kumo，2026-12-05），回的 ID 是频道的，不是 agent 会话的；agent 起不来则不建频道。不带 `_data.agent` 是建一个无 agent 的频道（`_data.cwd` 是它列在哪个文件夹，2026-11-13）。`guild_id` 是文件夹组（不给或 `loose` 按目录归组），`data.parent_id` 是拉起者（不给是发话的会话自己，`ir` 开的就挂在自己下面），`data.name` 是名字；`_data` 是 agent 怎么起。回这个频道的 Channel（同 `channel.get`），随后照常有 `channel-added`。`ir api channel.create` 先印 ID，带 `text` 等频道里那个 agent 接了再返回，`--wait` 等到它这一回合结束。
- `channel.update {channel_id, data?: {name, parent_id}, _data?: {archived, pinned, color, order, workspace}}` 改名，`_data.archived` 归档或恢复（挂在它下面的一起），`pinned` 置顶，`color` 颜色标签（`red`…`purple`，空串去掉），`order` 拖到的位置（毫秒，0 去掉），`workspace` 手动放进那个组（0 未归类）；`data.parent_id` 设成 `null` 或它自己的文件夹，就从拉起者下面拿出来（此后算人开的），别的值 422 `parent_fixed`。文件夹（`folder:…`）只收 `_data.color`（本机的文件夹）、`pinned`、`order`，只有面板和本机能改。
- `message.update {channel_id, message_id, content | _data.text}`（2026-11-11）：改还在排队的一条（`message_id` 是 `message.create` 回的 ID，或频道里的编号）；已经交给 agent 的 422 `no_such_message`。多 agent 或无 agent 的频道里，改的是它叫起的每个 agent 队列里的那条。人改自己在频道里说过的话（kumo，2026-12-01）：不管交没交给 agent，所有人那里都改，`_data.edited` 记改的时间，推 `message-updated`（整条）；还在队列里的副本一起改。别人的、agent 的不能这样改。
- `message.delete {channel_id, message_id}`：撤回频道里的一条（`message_id` 是编号，也认输入的 ID 和 `b:<会话>:<块>`），所有人那里都没有了（`docs/channels.md`“撤回”）；还在排队的副本一并撤下。提问和 Iridium 自己的行 422 `no_such_message`；不是频道成员 403。还没进频道的输入照旧只从队列撤下。
- `reaction.create {channel_id, message_id, emoji_id}`、`reaction.delete {…, user_id?}`（不给是自己的）、`reaction.clear {channel_id, message_id, emoji_id?}`、`reaction.list {channel_id, message_id, emoji_id}`（`List<User>`）：贴表情（`docs/channels.md`“表情”）。只收一个 Unicode 表情（也认 `emoji`），否则 400。`message.list`、`message.get` 的每条带 `_data.reactions`：`[{emoji, count, users, me}]`；`block.list` 里是频道消息的块带 `_data {seq, reactions}`。
- `block.list` 带 `_data.blocks: true` 时，回答的 `_data.blocks` 另给这一页 Iridium 自己的块（`api.Block`，打码），`ir` 的 `--wait` 靠它读回复。
- `channel.delete {channel_id}` 归档（记录不删）。归档会话时它的 agent 停下；归档频道不停里面的 agent。要能用它。agent 改会话的名不盖人起的（409 `named`）；agent 给已有名字的频道改名不生效（回 200）。
- `upload.create`：一个 multipart，带字段 `channel_id`，每个文件回 `internal:{应用}/{登录}/files/{会话}/{ref}`。网页用分块的 `/v1/internal/uploads`。
- `POST /v1/meta`：本应用已批准的登录，`proxy_urls` 为空。`/v1/meta/*`（webhook）不做。
- `GET /v1/proxy/internal:…`：只取本应用登录的文件。不是地址 400，不是本应用的登录 404，别的地址 403。
- 不支持的标准接口照规范 404。

错误体 `{code, message}`。404 只表示接口不存在；资源不存在 422 加原因码：`no_such_session`、`no_such_message`、`no_such_guild`、`no_such_user`、`no_such_file`、`no_such_ask`、`no_such_button`。

## ir

`ir api`（`internal/cli/api.go`，用法见 `plan.md`“ir”）走同样的 `/v1/`：本机 socket 上和远端会话的 `ir`（`POST /v1/internal/cli`）也挂着 Satori。

- Iridium 自己加的：`channel_id` 认 ID 开头（`Resolver`，见 `api.md`“会话 ID”）；`message.create` 的 `_data.text` 代替 `content`（纯文字，这边转义），`_data.paths` 是主机上的文件（只认本机 socket 的 `ir`）。

- 用哪个登录说话：`POST /v1/meta` 只回一个。主机的 `ir` 是 `local/local`；agent 的是它那一回合的登录（主机开的就是 `local/local`）；远端会话的 `ir` 也是那一回合的登录，不知道时用 `local/local` 的名义。
- 能做什么不看这个名义，看真正的调用方（`Caller.Self`），和 `/v1/internal` 一样：远端会话的 `ir` 按那一回合的登录，agent 的消息总是插话，agent 的改名不盖人起的。
- 标准方法照样要 `Satori-Platform`、`Satori-User-ID`，`ir` 按 meta 带上。

## 记录

`block.list` 的一块一条消息：标准元素放 Satori 有的（文字；文件按类型 `<img>`/`<video>`/`<audio>`/`<file>`，`src` 是 `internal:` 地址），其余用带适配器前缀的元素（advanced/internal.md），前缀 `iridium`。只认标准元素的客户端看到的是人和 agent 说的话。`created_at` 是块的时间。编码在 `internal/satori/blocks.go`，网页解码在 `web/src/satori.ts`，两边用同一张表 `internal/satori/testdata/blocks.json` 测，能原样还原。

| 块 | 内容 |
| --- | --- |
| 人说的 | `<iridium:user id from terminal length/>` 加文字和文件 |
| agent 说的 | 文字和文件；被截断时前面加 `<iridium:assistant length/>` |
| 思考 | `<iridium:thinking length>文字</iridium:thinking>` |
| 工具调用 | `<iridium:tool id name length error><iridium:input>参数 JSON</iridium:input><iridium:result at time length error>结果 <iridium:image/>…</iridium:result></iridium:tool>`，写出的文件跟在后面 |
| 结果（调用在别页） | `<iridium:result id length error>结果 <iridium:image/>…</iridium:result>` |
| 系统行 | `<iridium:system event from terminal id length>文字 <iridium:compact auto before after ms/></iridium:system>` |

- `length`：文字（或参数）被截到 2000 字时全文的长度，`message.get` 给全文。
- `<iridium:image mime width height unsent/>`：结果给模型的图，第 n 个用 `/v1/internal/sessions/{id}/image?at=<结果的 at>&n=`。
- 文件元素还带 `path`、`size`、`mime`、`mtime`、`thumb`、`sha256`，图片带 `width`、`height`。没有登录的调用方不带文件。
- 文字、参数、结果里的凭据打码。
- 频道消息（`message.list`、事件）的内容：文字，文件元素，agent 的话后面可以跟 `<iridium:activity bash failed cmds read search fetch agents other files add del ms>`，里面每个改过的文件一个 `<iridium:file path add del/>`（路径只给网页和主机）。

## Iridium 自己的接口 `/v1/internal/*`

照规范的 internal 路由（advanced/internal.md）：Iridium 自己的接口全在 `/v1/internal/<路径>`（`docs/api.md`），给 Satori 没有的东西：工具块、待发队列、模型和模式、文件夹组、设置、应用管理……带了 `Satori-Platform`、`Satori-User-ID` 就必须是调用者自己的。主机的 `ir` 经 unix socket 走同样的路径。网页只用这里和标准方法。

`message.create` 多收一个 `_data`：`{attachments?, caller?, id?, text?, paths?}`（上传好的引用、代替 `content` 的纯文字、主机上的文件；引用哪条写在内容里：`<quote id="编号"/>`；`id` 是发送方自己定的消息 ID，小写 UUID，同一个 `id` 再发不会写第二遍，回答它当时的结果，丢了回答可以放心重发，网页每条都带），回答的 Message 也带 `_data`，是发送的结果（`api.SendReply`：`input`、`queued`、`seq` 频道里的编号、`said` 说进了多 agent 或无 agent 的频道、`unseen` agent 用 `ir` 发话时它没读过的消息、`session`、`command`、`desktop`）。回合在跑时发的一律插进这一回合（`_data.steer` 2026-11-19 去掉，带了也不看）；`queued` 只在发的是命令或 agent 在等额度时为真。

## WebSocket `/v1/events`

另有两个 Iridium 自己的信令（不是 EVENT，不存、没有 `sn`）：客户端发 `op 6` WATCH `{keys}`（或在 IDENTIFY 里带 `_watch`），说要哪些携带状态（会话列表、某个会话的整份状态、上下文…，键同 `docs/api.md`“事件流”）；服务端用 `op 7` STATE `{type: "state"|"draft", data}` 推这些状态和草稿。每次 WATCH 取代上一次。只给网页和主机的连接。

- 连上后 10 秒内 IDENTIFY。`token` 是应用 TOKEN；升级请求已带 `Authorization` 时可不带，带了必须是同一个应用。不对就关闭 4004；先发别的关闭 4000。
- READY 回本应用已批准的登录。PING 回 PONG；60 秒没有任何帧就断开（应用每 10 秒 PING）。
- 网页连接点的延迟就是 PING 到 PONG 的往返；8 秒没回 PONG 就当断了，重连。断开后发一次 `POST /v1/meta`，回 401 就去登录（浏览器看不到升级失败的状态码）。
- 事件存库，留 24 小时（最多 1 万条），重启后照样能补发。IDENTIFY 带 `sn` 就补发之后还留着的。
- 一个事件发给本应用每个看得见这个会话的登录，各带自己的 `login` 和自己的 `sn`（事件序号 × 1024 + 第几个登录），所以断在两个登录之间也能接上。`sn` 只往上涨，重启后不会比之前的小。

事件：

| 事件 | 什么时候 | `_data.kind` |
| --- | --- | --- |
| `message-created` | 有人往会话里发了话（网页、别的应用的登录、主机的 `ir`；`message.id` 同 `message.create` 回的）；主机终端里直接对 agent 打的话，读记录时补进来（作者 `terminal`） | `user` |
| `message-created` | agent 回合中间说的话（下一段来了才发）；agent 用 `ir` 在频道里发的话 | `progress` |
| `message-created` | 回合最后一段话；订阅来的 agent 回合结束时替它说进频道的那句 | `reply` |
| `message-created` | 提问、审批、计划 | `ask` |
| `message-created` | agent 进程出错 | `error` |
| `message-created` | Iridium 自己的一行（没转交、没送达） | `note` |
| `message-updated` | 提问结束（答了或撤了）：去掉按钮，加“已结束” | `ask` |
| `message-deleted` | 频道里的一条被撤回：`message.id` 是编号，`_data` 是它原来的（`kind`、`session`、`block`、`input`，没有内容），`user` 是作者，`operator` 是撤回的人 | 它原来的 |
| `reaction-added` / `reaction-removed` | 有人贴上、撤下表情：`message.id` 是编号，`user` 是谁，`emoji {id, name}` 是那个表情 | — |
| `interaction/button` | 某个登录按了按钮 | — |
| `channel-added` / `channel-updated` / `channel-removed` | 会话出现、改名或换组、归档或消失（看得见它的登录） | — |
| `login-added` / `login-removed` | 本应用的登录被批准、被移除（发给本应用的连接；网页的连接只收自己的） | — |

实时消息（`docs/next/ui.md`，2026-11-24）：连接在 IDENTIFY 里带 `_live: true` 时，agent 在回合里说的话不再等写完才来：

- 它开始写一段话：`message-created`，`_data.writing: true`，内容是已经写出来的。
- 写的过程：`message-updated`，同一个 `message.id`，内容是整份，至多 120ms 一次；写完再来一次，不带 `writing`。这些中间的更新不存，断线重连只补最后一次。
- 它之后调工具：这条消息的内容后面跟 `<iridium:work steps running tool at ms from to/>`（`running` 只在干活时有，`tool` 是最近一次调用的名字，`from`、`to` 是它自己记录里的行号范围），每调一次来一次 `message-updated`；它再开口或回合结束时来最后一次，不带 `running`。
- 回合里还没说话就调工具：一条没有字的消息，`_data.kind` 是 `work`，只有这个元素。它再说话是下一条消息。
- 消息在它记录里找到时再来一次 `message-updated`（多了 `_data.block`）。
- 没带 `_live` 的连接照旧：每条话写完后一次 `message-created`（`progress`、`reply`），没有 `work` 的消息事件。`message.list` 对谁都带 `_data.writing` 和 `<iridium:work>`。
- 别的频道叫它、它在那里回的话也一样：它在自己频道开始写时，那个频道里就有同一句话的一条消息（写完前 `_data.input` 以 `t:` 开头），随着写、随着干活更新；写完后这条消息就是发到那里的那条（`input` 换成输入的 ID，带上 `from`、`to`），不另建。
- 为某个频道开的会话（邀请进来的 agent），自己的频道里没人说过话的，不算一个频道（kumo，2026-12-04，`relay.md`）：`channel.list` 不列，`message.list` 读出来是空的，它的消息事件不发；它的话在叫它的频道里。带 `_data.all` 照旧给。只对应用和 `ir` 这样；网页照旧。有人在它自己的频道里说过话，就是一个平常的频道。自己的频道里只有说在别处的话（下一条）、没人说过话的会话也一样。
- 说在别处的话（`relay.md` 第 1 步）：agent 写的话先进它自己的频道，再说到叫它的频道；自己频道里那条带 `_data.said_in`（说在了哪个频道），不算这个频道的：`message.list`、`message.get`、`_data.q` 都不给，带 `_data.all` 才给；对谁都一样，网页也是。它在自己频道里写着时已经发过的事件，打上标记时补一条 `message-deleted`，此后不再发它的事件。

`_type` 固定 `iridium`，`_data.origin` 是发起这个回合的应用或网页登录（知道时）。`message.id` 是消息在频道里的编号（提问是卡片的 ID）。几个 agent 的频道里，每个 agent 的话都发，`user` 是说话的那个。

## 提问和按钮

提问作为一条消息发出，按钮 `id` 是 `<卡片>#<选项>`：

- `<button type="action">`：应用按下时 `POST /v1/internal/button {id}`。只需一个选择的（审批、计划、单个单选问题）立即作答；多个问题或多选的按钮累计，按 `#submit` 提交。也可以一次答完：`{id: <卡片>, choices, words, message}`（同 CardAnswer）。
- `<button type="input">`：`text` 是 `<卡片>#w<题号> `、`#deny `、`#reject `，用户接着写的话用 `message.create` 发出，就是这一题自己的回答或拒绝的理由，不进会话。

## 元素

收发都用 Satori 元素（`internal/satori/elements.go`）。Iridium 发：文字、`<img>`/`<file>`（`internal:` 地址）、`<button>`、`<p>`、`<b>`。会话用 `<sharp>`，位置和文件用 `<a>`，叫 agent 是正文里的 `@nick`（`docs/channels.md`“叫起谁”），不发 `<at>`；收到的 `<at id="agent:<会话>"/>` 转成 `@nick`（等同点名），别的 `<at>` 转成 `@名字`，收到的 `<sharp>` 转成网页的写法 `[名字](ir:session/<id>)`（2026-11-12，`plan.md`“@”）。

## 和规范不一样的地方

- 资源不存在回 422 而不是 404（`/v1/internal` 也一样）。
- 按钮反过来：`interaction/button` 是登录按了 Iridium 发的按钮之后发出的；按下本身走 `/v1/internal/button`。
- 没有 `guild-added`、`guild-updated`、`guild-removed` 事件；有 `guild-member-added`、`guild-member-removed`（kumo，2026-12-02）：应用的登录进出一个频道的人（写了它或它的应用，`*` 全体成员不算）时发给它，`guild` 是频道所在的组，`channel` 是那个频道，`user`、`member.user` 是这个登录。`channel.update` 只改名字、位置和 Iridium 自己的（`_data`），`channel.delete` 是归档（不删记录）；文件夹（分类频道）由会话所在的目录生出，不能建也不能删。没有 `guild.update`：组的改名、顺序、拆开是 `PATCH /v1/internal/guilds/{id}`。
- 没有 META 信令、webhook、`proxy_urls`。
- 自定义 op：6 WATCH、7 STATE（见上），只给网页和主机的连接。
- 发起登录不叫 `referrer`，放在 `_data.origin`，目前是应用 ID。服务端已按回合记下发起的登录（agent 的 `ir` 按它算），事件里还没带出来。
- 看得见什么（kumo，2026-12-04）：应用和它的登录只看见人里写了它或它某个登录的频道（`*` 全体成员不算）和它是两人之一的私聊，文件夹组只看见装着这些频道的；不建频道（`channel.create` 403），不改频道（`channel.update`、`channel.delete`）。见 `docs/api.md`“身份”。
- 听见什么（kumo，2026-12-02，同真平台上 bot 只收所在群的消息）：应用的登录只收自己是成员的频道（人里写了它或它的应用；`*` 全体成员不算）的消息事件（`message-*`、`reaction-*`、`interaction/*`），和它看得见的一致。网页和主机照旧。
- 点名给应用（kumo，2026-12-02）：话里的 `@名字`（规则同 `docs/channels.md`“@nick”：独立成词，不在代码和引用行里，取最长的）给应用的连接时写成 `<at id="…" name="…"/>`：登录是它的用户 ID，agent 是 `agent:<会话>`，`@全体成员` 是 `<at type="all"/>`，`@全体Agent` 是 `<at role="agent"/>`；事件和 `message.get`/`message.list` 都是。NoneBot 的 `to_me`、Koishi 的 `session.stripped.atSelf` 据此认出点到自己。网页和主机收到的还是原文。
- `message.create` 里的 `<message>` 各发一条（`<message forward>` 除外）；`data:` 资源存成上传的文件；`https:` 资源不下载，转成文字。

## 应用边写边发

应用的登录可以发一条正在写的消息（`message.create` 带 `_data.writing`），用 `message.update` 接着写、写完，带着 `<iridium:work>`；这样的消息上的按钮（`far:<频道>:<消息>:<按钮>`）按下后作为 `interaction/button` 发给那个应用。应用的登录还能把它的 agent 的提问发成卡片（`message.create` 带 `_data.ask`，答案作为 `interaction/button` 的 `answer` 回给它）。另一个 Iridium 的 agent 就是这样出现在这边频道里的，细节在 `docs/link.md`“实时”“提问”。

## Link

另一个 Iridium 也是这样的应用：它连进来，把自己的 agent 作为它的登录带进这边的频道，agent 仍在它那边跑。见 `docs/link.md`。

## 接 Koishi 等框架

别的应用的登录，用户 ID 是 `<应用 ID>/<登录 ID>`（kumo #270，2026-12-02：几个 bot 的登录都叫 `bot`，看起来是同一个）：消息作者、`<at id>`、表情、卡片里都是这个；只有它自己的应用收到的是它自己的登录 ID（同 `self_id`）。应用只有一个登录时，人看到的（作者、@ 列表、成员菜单、表情）是应用的名字和头像，`@应用名` 点的就是它；改名后都跟着变。收到的 `<at id="登录ID"/>` 照旧认。网页的登录、主机不变。

bot 的名字和头像由 Iridium 定（kumo，2026-12-02，同 Discord、QQ）：应用只有一个登录时，`login.user` 的 `name` 是应用的名字，否则是登录的名字；`avatar` 是登录的头像，没有就用应用的（`data:` URL，只在 READY、`login.get`、`login-*` 事件里带，平常事件里不带）；`is_bot` 为真。应用改名、换头像或登录换头像时发 `login-updated`。

Koishi（`adapter-satori`）、NoneBot（`nonebot-adapter-satori`）、satori-python 这类客户端把登录当作 bot 自己：会话是频道，agent（`claude`…）和人是频道里的用户，bot 用 `message.create` 回话，前端显示为 `应用·登录`。bot 先要被放进频道的人里（非访客在成员里点名它或它的应用）才能在那里读和说话；它不能自己建频道，也叫不起频道里没有的 agent。

手填（kumo，2026-12-02，标准的 Satori 接法）：网页 管理 → 应用 → 新建，起名、选头像、创建；应用的详情里给出地址和 TOKEN（TOKEN 只显示这一次，丢了按“重新生成”，旧的当场作废、连接断开）。应用自带一个已批准的登录（ID 由 Iridium 生成，名字同应用，`Token.login`）。Koishi 里 `adapter-satori` 的 `endpoint` 填地址，`token` 填 TOKEN。agent 也能替人建：`ir api POST internal/apps name=koishi secret=KOISHI_TOKEN --wait`，非访客在卡片上允许后 TOKEN 存成凭据，agent 只拿到凭据名和地址，用 `ir run --secret KOISHI_TOKEN -- …` 填进配置（kumo，2026-12-02）。

也可以配对（本机或别的程序，TOKEN 直接写进文件）：

```
ir pair --name koishi --env ~/koishi/.env:IR_TOKEN   # 本机；网页上允许一次，连同一个登录，打印它的 ID
```

Koishi 的 `koishi.yml`：`adapter-satori` 的 `endpoint` 是打印出的地址（本机 `http://127.0.0.1:7810`，不带 `/v1`），`token: ${{ env.IR_TOKEN }}`。命令要带前缀（频道 `type` 0，按群聊）。

NoneBot 的 `.env`（`nonebot-adapter-satori` 1.3.0 的 `ClientInfo`：`host`、`port`、`path`、`token`、`secure`；对过源码，kumo，2026-12-02）：

```
SATORI_CLIENTS='[{"host": "127.0.0.1", "port": 7810, "path": "", "token": "<TOKEN>"}]'
# 公网地址：{"host": "ir.example.com", "port": 443, "path": "", "token": "<TOKEN>", "secure": true}
```

把 bot 拉进频道（成员里加上这个应用或它的登录）它才收到那个频道的消息；点它用 `@它的名字`。

## 还没做

- 提问多选时按到一半的按钮只在内存里，重启后要从头按。
