# Satori with ir

应用用 Satori 协议和 Iridium 说话。规范版本：satorijs/docs@50fee9ef（副本 `~/kumo/satori-spec-50fee9ef/`）。频道见 `docs/channels.md`。实现在 `internal/satori`，server 侧的接线在 `internal/server/satori.go`。相关权限与身份边界见 `docs/access.md` 与 `docs/node.md`。

## 对应

| Satori | Iridium |
| --- | --- |
| `platform`（`Satori-Platform`） | 一律 `iridium`（kumo，2026-11-16，同 QQ 的都说 `qq`）；请求头里写应用 ID 也认 |
| `login.user.id`（`Satori-User-ID`） | 说话的是谁。Bot 是它的全写 ID（`<节点>/bot:<ID>`，`docs/node.md`“身份”），一个 Bot 只有这一个登录；两个 Iridium 上的同名 Bot 由此分开（Koishi 按 `platform:user.id` 认 bot） |
| `login.sn` | 每条链路按顺序给；HTTP 的 `login.get` 按登录的先后 |
| `login.adapter` | `iridium` |
| `channel` | 频道，`type` 0，`_data.channel`；会话不是频道，不列（列会话用 `GET /v1/internal/sessions`）；`parent_id` 是它所在的上一层：子 agent 的上级、派出它的拉起者（没被拖出来时），否则它的文件夹；会话所在的文件夹是分类频道，`type` 2，`id` 是 `folder:<分组用的路径>`（本机绝对路径，或 `<电脑 ID>:路径`），`_data` 是 `FolderMark`（`path`、颜色、置顶、拖到的位置） |
| `guild` | 网页的文件夹组（`id` 是组号）；不在组里的会话归 `loose`（未分组） |
| `user` | ID 是全写（`docs/node.md`“身份”）。频道里的 agent（`<节点>/agent:<会话ID>`，`is_bot`，`name` 是它自己起的名字（可重名，没起时空；Iridium 不放角色名、模型名），`nick` 不用（kumo，2026-12-06，`channels.md`“称呼”）；它在一个频道里的名字是成员的 `nick`：`guild.member.*` 带 `_data.channel_id` 时给，频道消息的 `member.nick` 也是；它现在用什么跑的在 `_data.runs`），以及说话的人 `<节点>/<登录>`、Bot `<节点>/bot:<ID>`、主机 `local`；收 ID 的地方（`<at id>`、`user_id`、成员）写得不全 422 `bad_id`，写出全写；`user.get` 也认 `claude`、`codex`… |
| `message` | 频道里说的一句话（`docs/channels.md`），`id` 是它在频道里的编号；提问的卡片是 `ask:<会话>:<请求>` |

鉴权：应用用 `Authorization: Bearer <应用 TOKEN>`（过 gate）。网页也是应用（一视同仁）：浏览器凭 cookie，`Satori-Platform: <本机节点 ID>`、`Satori-User-ID: <登录 ID>`；本机的路子（窗口、socket、没开公网时的本机页面）登录了是那个人，没登录是 `local`（只读，不在频道说话，`docs/node.md`“本机”）。这两种连接只代表这一个登录。Bot 的 TOKEN 就代表这个 Bot，`Satori-Platform`、`Satori-User-ID` 可以不带；它看自己（`self_id`、`login.user.id`）和别人看它是同一个全写 ID。另一个 Iridium 看自己是它在这里的登录名，写下的话的作者是全写。会话 TOKEN 403 `no_login`。`Satori-Platform` 不是本应用 ID、没有 `Satori-User-ID`：403 `no_such_login`。

## HTTP `POST /v1/{资源}.{方法}`

- `message.create {channel_id, content}`：发进频道，按成员和唤醒叫起 agent，发送者显示为 `应用·登录`。`channel_id` 是会话 ID 时 422 `no_such_channel`。`<at id>`、`<at name>` 都叫人，照写的存（`<at>` 不再转成 `@称呼`）；agent 发的 `<at name>` 存成 `<at id name>`，点不到成员的 422 `no_such_member`，带现有名字（`docs/inputs.md`“@”）。`_data.text` 是纯文字，里面写的 `<at …/>` 仍算 @。给某个 agent 的命令：`<at id="<节点>/agent:<会话>"/> /compact`（或 `@<叫它的> /compact`），只交给它，不说进频道（`docs/channels.md`“叫起谁”）。`<img>`/`<file>` 的 `src` 是本登录在这个频道 `upload.create` 得到的 `internal:` 地址时，作为附件；`data:` 地址存成上传的文件再作附件；其余元素按意思转成文字。顶层的 `<message>` 各发一条；合并转发 `<message forward>` 不拆，和前后的话是一条，照原样记下（`docs/channels.md`“元素”）。回 `[Message]`，`id` 是这条在频道里的编号；命令是交给 agent 的输入的 ID（`internal/block.get` 在它的会话里取：进了记录取记录里那块，还在排队取排队里的）。
- `message.get`、`message.list`：频道里说的话，一句一条，不含思考和工具调用；会话 ID 422 `no_such_channel`（`route.md`）。`message.list` 是 BidiList，翻页标记是消息的编号；`limit` 默认 50，至多 500；没有 `next` 时只能 `before`。多一个 `_data {start, end, more}`：这页第一条和最后一条的编号、前面还有没有。`_data.q` 给词时只回有这些词的消息，`_data.by` 只回这个成员说的（`docs/channels.md`“搜索”）。`message.get` 的 `message_id` 也认输入的 ID 和提问的卡片。
- `POST /v1/internal/block.list`、`block.get`（参数同上）：一个会话自己的记录，一块一条消息，内容见下面“记录”；翻页标记是记录里行的偏移，`limit` 按块数、在行首截，可能略多。`_data {start, end, more}`：这页从哪行起、读时记录到哪、前面还有没有。网页读记录走它。agent 也能读别的会话的（只读，打码）。Bot 能读所在频道里 agent 的，见“Bot 读工具记录”。
- `channel.get`、`channel.list {guild_id?, next?, _data?: {all}}`（不给 `guild_id` 是全部；先列文件夹，再列频道；不列归档的，`_data.all` 也列归档的；`channel.get` 对会话 ID 422）、`guild.get`、`guild.list`（只列范围里的）、`guild.member.list {guild_id, next?}`、`guild.member.get {guild_id, user_id}`（组里各会话的 agent：`user` 是 `<节点>/agent:<会话>`，带 `joined_at`；带 `_data.channel_id` 时是那个频道的成员，`nick` 是它在那里的名字；再加本应用的登录，带 `_data.channel_id` 时只加其中是那个频道的人的，和 `GET …/members` 一致。`_data.channel_id` 只列那个频道的成员，`joined_at` 是加入频道的时间，2026-11-13）、`login.get`、`user.get`。`channel.get`、`channel.list` 的每个 channel 带 `_data`：频道的那一行（同 `GET /v1/internal/sessions` 的一项，`channel` 为真，名字、最后一句打码）；`guild.get`、`guild.list` 的 guild 带 `_data`：文件夹组（`path`、`only`，目录不在了 `gone`；别的电脑上的组另带 `computer`（应用 ID）、`computerName`、`folder`（那台电脑上的路径，不带前缀），2026-12-08），`loose` 没有。频道目录不在了照样 `channel.get` 得到，`_data` 带 `gone`、`archived`。网页拿不到携带状态 `guilds` 时用 `guild.list` 的 `_data`。
- `channel.create {guild_id?, data?: {name, parent_id}, _data: {agent, cwd, text?, model?, mode?, effort?, preset?}}`（2026-11-11）：建一个频道。带 `_data.agent`：频道建好后把这个 agent 作为第一个成员起在里面（kumo，2026-12-05），回的 ID 是频道的，不是 agent 会话的；agent 起不来则不建频道。不带 `_data.agent` 是建一个无 agent 的频道（显式指定 `_data.cwd` 时给完整地点如 `/@ir/host@<节点>/~/project`；不传时先取组目录，否则按调用方和默认工作目录处理，空频道与本机直接带 Claude 均可省）。`guild_id` 是文件夹组（不给或 `loose` 按目录归组），`data.parent_id` 是拉起者（不给是发话的会话自己，`ir` 开的就挂在自己下面），`data.name` 是名字；`_data` 是 agent 怎么起。回这个频道的 Channel（同 `channel.get`），随后照常有 `channel-added`。`ir api channel.create` 先印 ID，带 `text` 等频道里那个 agent 接了再返回，`--wait` 等到它这一回合结束。
- `channel.update {channel_id, data?: {name}, _data?: {archived, pinned, color, order, workspace}}`（只收频道，会话 ID 422；改会话用 `PATCH /v1/internal/sessions/{id}`）改名，`_data.archived` 归档或恢复（挂在它下面的一起），`pinned` 置顶，`color` 颜色标签（`red`…`purple`，空串去掉），`order` 拖到的位置（毫秒，0 去掉），`workspace` 手动放进那个组（0 未归类）。文件夹（`folder:…`）只收 `_data.color`（本机的文件夹）、`pinned`、`order`，只有面板和本机能改。
- `message.update {channel_id, message_id, content | _data.text}`（2026-11-11）：`message_id` 是频道里的编号（也认输入的 ID）。人改自己在频道里说过的话（kumo，2026-12-01）：不管交没交给 agent，所有人那里都改，`_data.edited` 记改的时间，推 `message-updated`（整条）；还在队列里的副本一起改。别人的话只改还在 agent 队列里的副本（它叫起的每个 agent 的那条），都交出去了 422 `no_such_message`。会话 ID 422 `no_such_channel`：会话队列里的输入只经频道里的那条改（2026-12-06）。
- `message.delete {channel_id, message_id}`：撤回频道里的一条（`message_id` 是编号，也认输入的 ID 和 `b:<会话>:<块>`），所有人那里都没有了（`docs/channels.md`“撤回”）；还在排队的副本一并撤下。提问和事件 422 `no_such_message`；不是频道成员 403。会话 ID 422 `no_such_channel`（2026-12-06：会话队列里的输入只经频道里的那条撤）。频道里说的命令（`@<叫它的> /compact`，不是频道的消息）还在 agent 队列里时，`message_id` 给 `message.create` 回的 ID（输入的 ID）就从队列撤下，不记一行、不发事件；已经交出去的、别的频道说的 422 `no_such_message`（`Channels.Unqueue` → `relay.Unqueue`）。
- `reaction.create {channel_id, message_id, emoji_id}`、`reaction.delete {…, user_id?}`（不给是自己的）、`reaction.clear {channel_id, message_id, emoji_id?}`、`reaction.list {channel_id, message_id, emoji_id}`（`List<User>`）：贴表情（`docs/channels.md`“表情”）。只收一个 Unicode 表情（也认 `emoji`），否则 400。`message.list`、`message.get` 的每条带 `_data.reactions`：`[{emoji, count, users, me}]`；`block.list` 里是频道消息的块带 `_data {seq, reactions}`。
- `block.list` 带 `_data.blocks: true` 时，回答的 `_data.blocks` 另给这一页 Iridium 自己的块（`api.Block`，打码），`ir` 的 `--wait` 靠它读回复。
- 折叠工作记录用 `block.list` 加 `_data.brief: true`。按原偏移翻页，`data` 为空，`_data.brief` 为真，`_data.blocks` 只含摘要与分段位置（空页可省略）。展开时用 `block.get` 取对应 `at` 的正文。
- `channel.delete {channel_id}` 归档（记录不删）。归档会话时它的 agent 停下，并从全部频道移入各自的“归档”名单；归档频道时，若频道型 agent 在其他未归档频道里，所属频道自动转走且不停用，若无其他未归档频道则停用并从全部已归档频道移入各自的“归档”名单；独立会话不动。要能用它。agent 改会话的名不盖人起的（409 `named`）；频道谁都能改名，agent 也能改人起的（kumo，2026-12-06），频道记着最后是谁起的（`channels.named_by`：agent 或人的 ID），给 agent 的说明里写出来。
- `upload.create`：一个 multipart，带字段 `channel_id`（频道；会话 ID 422 `no_such_channel`），每个文件回 `internal:{应用}/{登录}/files/{频道}/{ref}`。网页用分块的 `/v1/internal/uploads`。
- `POST /v1/meta`：本应用已批准的登录，`proxy_urls` 为空。`/v1/meta/*`（webhook）不做。
- `GET /v1/proxy/internal:…`：只取本应用登录的文件。不是地址 400，不是本应用的登录 404，别的地址 403。
- 不支持的标准接口照规范 404。

错误体 `{code, message}`。404 只表示接口不存在；资源不存在 422 加原因码：`no_such_session`、`no_such_message`、`no_such_guild`、`no_such_user`、`no_such_file`、`no_such_ask`、`no_such_button`。

## ir

`ir api`（`internal/cli/api.go`）走同样的 `/v1/`：本机 socket 上和远端会话的 `ir`（`POST /v1/internal/cli`）也挂着 Satori。

- Iridium 自己加的：`channel_id` 认 ID 开头（`Resolver`，见 `api.md`“会话 ID”）；`message.create` 的 `_data.text` 代替 `content`（纯文字，这边转义），`_data.paths` 是主机上的文件（只认本机 socket 的 `ir`）。

- 用哪个登录说话：`POST /v1/meta` 只回一个。主机的 `ir` 是 `local/local`；agent 的是它那一回合的登录（主机开的就是 `local/local`）；远端会话的 `ir` 也是那一回合的登录，不知道时用 `local/local` 的名义。
- 能做什么不看这个名义，看真正的调用方（`Caller.Self`），和 `/v1/internal` 一样：远端会话的 `ir` 按那一回合的登录，agent 的消息总是插话，agent 改会话的名不盖人起的。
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

`message.create` 多收一个 `_data`：`{attachments?, caller?, id?, text?, paths?}`（上传好的引用、代替 `content` 的纯文字、主机上的文件；引用哪条写在内容里：`<quote id="编号"/>`；`id` 是发送方自己定的消息 ID，小写 UUID，同一个 `id` 再发不会写第二遍，回答它当时的结果，丢了回答可以放心重发，网页每条都带），回答的 Message 也带 `_data`，是发送的结果（`api.SendReply`：`input`、`queued`、`seq` 频道里的编号、`said` 说进了多 agent 或无 agent 的频道、`unseen` agent 用 `ir` 发话时它没读过的消息、`session`、`to` 命令交给的 agent 会话、`command`、`desktop`）。回合在跑时发的一律插进这一回合（`_data.steer` 2026-11-19 去掉，带了也不看）；`queued` 只在发的是命令或 agent 在等额度时为真。

`message.create` 的 `_data.members`（kumo，2026-12-07，空频道手牌）：形状同 `channel.create` 的 `ChannelSetup`，只收 `agents`（带 `people`、`nick`、`on` 400，改人用 `PUT …/people`）。先把这些 agent 一个个加进频道，同 `POST …/members`：各发一次 `guild-member-added`、写一行“@X 加入了频道”，起不来的写“X 未加入：原因”；都加完了再说这句话，按各自的唤醒叫起。没给 `on` 的同添加面板：频道里原来没有 agent 时，第一个加进来的听请它的人说话（同建频道的第一个）；其余只听 @。这句话照原样说，不加 @（kumo，2026-12-08）：没被点到的这次不叫起。同一个 `_data.id` 再发不会再加。只邀请不说话照旧走 `POST …/members`。没有 `guild.member.add` 这类方法：Satori 标准里没有，扩展只放在 `_data`。

### Bot 读工具记录

Bot 能读所在频道里 agent 的完整记录（思考、工具的参数和结果，kumo，2026-12-25），前提是创建者自己能读。只读，凭据打码。记录包含这个 agent 在其他频道的工作。

- 事件只带摘要。完整内容用 `block.list`、`block.get`、`block.outline` 读，例 `{"channel_id":"<session>","next":"<from>","direction":"after"}`。`session`、`from`、`to` 取自 agent 那条消息的 `_data`：谁的记录，从哪行到哪行；别的节点的频道里，`channel_id` 写 `<节点>/<session>`。
- 结果里的图片用 `/v1/internal/sessions/{id}/image`，文件用 `/v1/proxy/{internal: 地址}`。
- 不在频道里的 agent、没有创建者的 Bot、创建者不能读的：403 `not_yours`；跨 Link 时 422 `no_such_session`。
- 跨 Link 由对端按创建者在那边的权限判断。

### Bot 的机器授权

Bot 用原有 `/v1/events` 收获准频道的消息，用 `message.get` 读原文，`message.create` 在原频道引用回复。收到消息或被 @ 不会自动获得机器权限。机器操作走 Iridium 的 internal 扩展，同一应用凭据和 `Satori-Platform`、`Satori-User-ID`，不需要管理员的登录凭据。

1. 本机 `Admin` 本人用 `POST /v1/internal/bot-work` 指定一个 Bot、一台机器和本人在该频道发的消息。例 `{"bot":"node/bot:abc","target":"box@home","access":"write","channel_id":"room","message_id":"42"}`。Bot 必须获准进入该频道。access 默认 read（只读文件），write 可读写文件，shell 还可执行任意命令。长期授权另传 `{"bot":"node/bot:abc","target":"box@home","permanent":true}`，不带频道和消息。
2. 创建、结束或撤销授权时，这个 Bot 收到 `internal` 事件，`_type` 为 `iridium`，`_data.type` 为 `bot-work-changed`。事件不带授权内容，收到后刷新列表。
3. `GET /v1/internal/bot-work` 返回数组。管理员可查看全部，Bot 只看到自己能用的授权。每项含 `id`、`by`、请求字段和临时授权的 `expires`。桥接程序按授权 ID 去重，重连时核对列表。按任务委托只处理对应的频道和消息。补充要求只接收同一频道里原发起人发给该 Bot 的消息。其他人的消息单独处理。
4. Bot 用 `POST /v1/internal/bot-work/{id}` 操作已绑定的机器。临时授权的每次操作都带原消息的 channel_id 和 message_id，长期授权不带。长期 shell 授权的命令例 `{"op":"run","line":"pwd","cwd":"~"}`，可带 `with`，结果为 TermScreen，不保留交互终端。第 1 步临时授权的文件读取例 `{"channel_id":"room","message_id":"42","op":"read","path":"~/a.txt"}`，返回 Base64 的 `data` 或 `missing:true`。提交用 `{"channel_id":"room","message_id":"42","op":"commit","path":"~/a.txt","base":"new","data":"YQ=="}`，已有文件的 `base` 为原始字节的 SHA-256 小写十六进制，版本冲突返回 409。单文件上限 720 KiB。
5. 任务结束由 Bot 调 `DELETE /v1/internal/bot-work/{id}`。编辑、撤回原消息或满一小时也失效。重复提交同一授权不续期。更改权限需先撤销原授权。管理员可用同一接口撤销任一种授权。长期授权允许无人值守运行，只有明确开启才生效。

授权覆盖目标机允许访问的文件。限制项目范围时使用独立工作区和受限的系统账号。shell 可执行任意命令，只授给可信应用。Ir 校验授权对应的消息，桥接程序负责隔离不同用户的输入。互不信任的程序各用各的 Bot。每次执行检查授权人和目标机的现有权限，Link 由提供端复核。日志记录 Bot、授权人、目标和操作种类。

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
| `message-created` | 频道里的事件（谁加入、改名、没转交…，`channels.md`“事件”）：`user` 是做的人，没人做的不带；`_data.event` 是事件。只发给 Iridium 自己的客户端（网页、`ir`、agent 的 `ir`、Link 的 Iridium），别的应用收不到，`message.list`、`message.get` 也不给它们 | `event` |
| `internal` | 只发给别的应用（Bot）：频道成员变了。`_type` 是 `iridium`，`_data` 是 `{type, channel, operator, user}`：`type` 是 `channel-member-added`（agent 加入、人或应用成了频道的人）、`channel-member-removed`、`channel-member-updated`（改名、资料变了）；`operator` 是做的人（没有就不带），`user` 是那个成员。频道自己的名字、头像变了发 `channel-updated` | — |
| `message-updated` | 提问结束（答了或撤了）：去掉按钮，加“已结束” | `ask` |
| `message-deleted` | 频道里的一条被撤回：`message.id` 是编号，`_data` 是它原来的（`kind`、`session`、`block`、`input`，没有内容），`user` 是作者，`operator` 是撤回的人 | 它原来的 |
| `reaction-added` / `reaction-removed` | 有人贴上、撤下表情：`message.id` 是编号，`user` 是谁，`emoji {id, name}` 是那个表情 | — |
| `interaction/button` | 某个登录按了按钮 | — |
| `channel-added` / `channel-updated` / `channel-removed` | 会话出现、改名或换组、归档或消失（看得见它的登录）；目录不在了也是 `channel-removed`，回来是 `channel-added`（`channels.md`“路径不存在”） | — |
| `login-added` / `login-removed` | 本应用的登录被批准、被移除（发给本应用的连接；网页的连接只收自己的） | — |

### 边写边发与工作行

连接在 IDENTIFY 里带 `_live: true` 时，agent 在回合里说的话不再等写完才来：

- 它开始写一段话：`message-created`，`_data.writing: true`，内容是已经写出来的。
- 写的过程：`message-updated`，同一个 `message.id`，内容是整份，至多 120ms 一次；写完再来一次，不带 `writing`。这些中间的更新不存，断线重连只补最后一次。
- 写的过程中出现完整的 `<at>`（代码里的不算）：被叫的 agent 若没在运行，先启动进程，不给它任何内容；整条写完才投递。改了或没说出来，就白启动一次。对端 Iridium 较旧、没有这个调用时，等写完再启动。写完之前网页在这个 @ 旁标“未送达”（kumo，2026-12-29）。
- 它说完 1 秒后回合还没结束、又没有别的动静（多半在写一个长的调用）：这条消息先带上 `<iridium:work running>`，写它在想。
- 它之后调工具：这条消息的内容后面跟 `<iridium:work steps running tool at ms from to/>`（`running` 只在干活时有，`tool` 是最近一次调用的名字，`from`、`to` 是它自己记录里的行号范围），每调一次来一次 `message-updated`；它再开口或回合结束时来最后一次，不带 `running`。
- 它在想时（otae-c，2026-12-07；第一步之前、两步之间都是），元素多带 `thinking`（这段思考开始的毫秒）和 `thought`（它想的最后一段的开头，一行，至多 160 字；不给思考内容的 agent 没有），每秒至多一次 `message-updated`；调工具、开口、回合结束时去掉。访客（访客模式的人，和他们创建的 Bot）推送和读到的都没有 `thought`，只有 `thinking`。
- 回合里还没说话就调工具：一条没有字的消息，`_data.kind` 是 `work`，只有这个元素。它再说话是下一条消息。
- 消息在它记录里找到时再来一次 `message-updated`（多了 `_data.block`）。
- 没带 `_live` 的连接照旧：每条话写完后一次 `message-created`（`progress`、`reply`），没有 `work` 的消息事件。`message.list` 对谁都带 `_data.writing` 和 `<iridium:work>`。
- 话写在叫起它的那个频道（`route.md`），写完带上 `from`、`to`（它记录里的那一段）。
- 会话不是频道（kumo，2026-12-06，`route.md`）：`channel.list` 不列会话，`message.*`、`channel.get` 对会话 ID 422 `no_such_channel`；agent 写的话直接写进叫它的频道。`message.list` 的 `_data.all` 没有了。`channel.update`、`channel.delete` 只收频道，对会话 ID 422（2026-12-06；改会话用 `PATCH /v1/internal/sessions/{id}`，`docs/api.md`）；`channel.update` 不再收 `data.parent_id`。人给 agent 的 `/` 命令改在频道里说（`@<叫它的> /compact`）；`message.update`、`message.delete` 不再收会话的队列（2026-12-06）。

`_type` 固定 `iridium`，`_data.origin` 是发起这个回合的应用或网页登录（知道时）。`message.id` 是消息在频道里的编号（提问是卡片的 ID）。几个 agent 的频道里，每个 agent 的话都发，`user` 是说话的那个。

## 提问和按钮

提问作为一条消息发出，按钮 `id` 是 `<卡片>#<选项>`：

- `<button type="action">`：应用按下时 `POST /v1/internal/button {id}`。只需一个选择的（审批、计划、单个单选问题）立即作答；多个问题或多选的按钮累计，按 `#submit` 提交。也可以一次答完：`{id: <卡片>, choices, words, message}`（同 CardAnswer）。
- `<button type="input">`：`text` 是 `<卡片>#w<题号> `、`#deny `、`#reject `，用户接着写的话用 `message.create` 发出，就是这一题自己的回答或拒绝的理由，不进会话。

提问多选时按到一半的按钮只在内存中保留，重启后需重新选择。

## 元素

收发都用 Satori 元素（`internal/satori/elements.go`）。Iridium 发：文字、`<img>`/`<file>`（`internal:` 地址）、`<button>`、`<p>`、`<b>`。会话用 `<sharp>`，位置和文件用 `<a>`，叫 agent 是 `<at id="<节点>/agent:<会话>" name/>`（agent 写的 `<at name>` 存成这样；人写的 `@称呼` 照原文）（`docs/channels.md`“叫起谁”）；收到的 `<at>` 照原样存，给出时仍是 `<at>`（2026-12-06 前转成 `@名字`），收到的 `<sharp>` 转成网页的写法 `[名字](ir:session/<id>)`（2026-11-12，`docs/channels.md`“元素”）。

## 和规范不一样的地方

- 资源不存在回 422 而不是 404（`/v1/internal` 也一样）。
- 按钮反过来：`interaction/button` 是登录按了 Iridium 发的按钮之后发出的；按下本身走 `/v1/internal/button`。
- 组的 `guild-added`、`guild-updated`（改名、换位置）、`guild-removed` 跟着 hub 的 `guilds` 发（`Service.Guilds`，第一次只记下），`guild` 同 `guild.get`，只给看得见那个组的（`SeesGuild`）。有 `guild-member-added`、`guild-member-removed`。agent 进频道（邀请、`channel.create`、`message.create` 的 `_data.members`、找回）时发 `guild-member-added` 给看得见这个频道的所有连接（kumo，2026-12-07），`user`、`member.user` 是 `<节点>/agent:<会话>`，`member.nick` 是它在这个频道里的名字，先于它进来后的任何消息；agent 离开暂不发。应用的登录（kumo，2026-12-02）：应用的登录进出一个频道的人（写了它或它的应用，`*` 全体成员不算）时发给它，`guild` 是频道所在的组，`channel` 是那个频道，`user`、`member.user` 是这个登录。`channel.update` 只改名字、位置和 Iridium 自己的（`_data`），`channel.delete` 是归档（不删记录）；文件夹（分类频道）由会话所在的目录生出，不能建也不能删。没有 `guild.update`：组的改名、顺序是 `PATCH /v1/internal/guilds/{id}`；手动建组是 `POST /v1/internal/guilds`。
- 没有 META 信令、webhook、`proxy_urls`。
- 自定义 op：6 WATCH、7 STATE（见上），只给网页和主机的连接。
- 发起登录不叫 `referrer`，放在 `_data.origin`，目前是应用 ID。服务端已按回合记下发起的登录（agent 的 `ir` 按它算），事件里还没带出来。
- 看得见什么（kumo，2026-12-04）：应用和它的登录只看见人里写了它或它某个登录的频道（`*` 全体成员不算），文件夹组只看见装着这些频道的；不建频道（`channel.create` 403），不改频道（`channel.update`、`channel.delete`）。见 `docs/api.md`“身份”。
- 听见什么（kumo，2026-12-02，同真平台上 bot 只收所在群的消息）：Bot 只收自己是成员的频道（人里写了它；`*` 全体成员不算）的消息事件（`message-*`、`reaction-*`、`interaction/*`），和它看得见的一致。网页和主机照旧。
- 点名给应用（kumo，2026-12-02）：话里的 `@名字`（规则同 `docs/channels.md`“叫起谁”的 `@名字`：独立成词，不在代码和引用行里，取最长的）给应用的连接时写成 `<at id="…" name="…"/>`：登录是它的用户 ID，agent 是 `<节点>/agent:<会话>`，`@全体成员` 是 `<at type="all"/>`，`@全体Agent` 是 `<at role="agent"/>`；事件和 `message.get`/`message.list` 都是。NoneBot 的 `to_me`、Koishi 的 `session.stripped.atSelf` 据此认出点到自己。网页和主机收到的还是原文。
- `message.create` 里的 `<message>` 各发一条（`<message forward>` 除外）；`data:` 资源存成上传的文件；`https:` 资源不下载，转成文字。

## Link

另一个 Iridium 也是这样的应用：它连进来，把自己的 agent 作为它的登录带进这边的频道，agent 仍在它那边跑。见 `docs/link.md`。

## 接 Koishi 等框架

Bot 是这台 Iridium 的一个用户（kumo，2026-12-24，权限随创建者，见 `docs/access.md`）：先建（名字、头像、颜色，创建者是建它的登录），再接程序；没接程序时照样在频道成员里，显示「未连接」。名字和这台的成员、别的 Bot 都不重复，`@名字` 点的就是它。

名字和头像由 Iridium 定（kumo，2026-12-02，同 Discord、QQ）：`login.user` 带 `name`、`avatar`（`data:` URL，只在 READY、`login.get`、`login-*` 事件里带）、`is_bot`。创建者或管理员用 `PUT /v1/internal/apps/{id}/profile` 改，Bot 收到 `login-updated`。同一个 TOKEN 可以有几条连接，任一条在线即在线。

Koishi（`adapter-satori`）、NoneBot（`nonebot-adapter-satori`）、satori-python 这类客户端把登录当作 bot 自己：会话是频道，agent（`claude`…）和人是频道里的用户，bot 用 `message.create` 回话，bot 先要被放进频道的人里才能在那里读和说话（`ir bot join`、频道成员菜单、Bot 卡片的「已加入频道」）；它叫起的 agent 用的是创建者的权限；它不能自己建频道，也叫不起频道里没有的 agent。

手填（kumo，2026-12-02，标准的 Satori 接法）：设置 › Bot › 新建 Bot，建好后打开它的「接入」，给出地址和 TOKEN（只显示这一次；「重新生成」后旧的当场作废、连接断开；「取消接入」后没有 TOKEN，Bot 保留）。Koishi 里 `adapter-satori` 的 `endpoint` 填地址，`token` 填 TOKEN。

命令（人和 agent 同一套，TOKEN 直接写进文件，不打印）：

```
ir bot new koishi --env ~/koishi/.env:IR_TOKEN --channel 闲聊   # 新建、接入、加入频道
ir bot connect koishi --env ~/koishi/.env:IR_TOKEN             # 接到已有的、还没有程序连过的 Bot
ir bot join|leave koishi 闲聊；ir bot disconnect koishi；ir bot   # 列出
```

管理员、Bot 的创建者，以及他们回合里的 agent 直接完成（新建归 `Admin`），新 Bot 的创建者就是那个人。别人、没登录的（`--at <地址>` 接到别的 Iridium）打印配对码，由人在请求卡片上允许：接到一个还没有程序连过的 Bot，或填名字新建，再选加入的频道；默认照申请填好。

Koishi 的 `koishi.yml`：`adapter-satori` 的 `endpoint` 是打印出的地址（端口以 `ir status` 为准，新实例从 `7650` 起；不带 `/v1`），`token: ${{ env.IR_TOKEN }}`。命令要带前缀（频道 `type` 0，按群聊）。

NoneBot 的 `.env`（`nonebot-adapter-satori` 1.3.0 的 `ClientInfo`：`host`、`port`、`path`、`token`、`secure`；对过源码，kumo，2026-12-02）：

```
SATORI_CLIENTS='[{"host": "127.0.0.1", "port": 7650, "path": "", "token": "<TOKEN>"}]'  # 端口以 ir status 为准
# 公网地址：{"host": "ir.example.com", "port": 443, "path": "", "token": "<TOKEN>", "secure": true}
```

把 Bot 加进频道，它才收到那个频道的消息；点它用 `@它的名字`。
