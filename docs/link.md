# Link（服务端之间的连接）

一台机器上的 agent 只由那台机器自己的 Iridium 驱动：会话、审批、模型、用量、额度都归它（kumo，2026-12-04）。别的 Iridium 要用它：它的 Iridium（A）以 Satori 应用的身份连**出去**到那个 Iridium（B），agent 在 B 的频道里是成员。一条连接是单向的；配对一次建两条，两边互为对方的应用（见“双向”，kumo，2026-12-05）。实现在 `internal/link`，server 侧的接线和路由在 `internal/server/links.go`。

## 建立

- 单向配对协议（`v: 2`）见 `docs/access.md`“单向 Link”，三个方向的授权见本文“方向与 Member”，初始成员名单见 `ir api help serverlink` 的 `users`；本节仅记录底层传输连接与配对交互要点。
- 不抄 TOKEN：向对端 `POST /v1/internal/pair` 申请并展示配对码，轮询状态存状态目录 `links.json`（`0600`，TOKEN 不从接口给出，日志打码为 `[secret:LINK_<ID>]`）。对端已有同名时回 409 `name_taken`，可在详情修改“在对方的名字”后重试（`POST …/{id}/pair {as}`）。带 `token` 时由桌面应用直接交付。
- 路由：`GET`、`POST /v1/internal/serverlinks`，`POST /v1/internal/serverlinks/{id}/pair`，`DELETE /v1/internal/serverlinks/{id}`（五个 Link 路由见 `ir api help serverlink`；共享组拒收与节点头像见 `ir api help shared`）。删除一条会断开连接、忘掉 TOKEN 并移除没有其他连接共用的对端应用。

## 双向

- 反向交接通道（`pair/back`、`CheckBack`）：需要双向或无公网地址一侧接入时，由已建立的传输连接承载反向通道；配对方向、授权范围与确认页面统一见 `docs/access.md`“单向 Link”。

## 方向与 Member

- 三个方向（kumo，2026-12-22）：使用对方（默认，`back: {only: true}`）、共享本机（不带 `back`）、双向（`back: {}`）。两边的卡片写同一句，如“my-box 使用 Kumo-2”。旧版本的 B 不认识 `only`，按双向显示。
- 两边默认都是 0 权限。各自的卡片上有一个默认关闭的开关，只管自己这台：发起方给确认的账号 Member，确认方给发起的账号 Member，只有管理权限，不带群组和 Harness，要什么在成员卡上另选（kumo，2026-12-23）。对方申请管理员、批准后也一样。使用对方时发起方没有这个开关。
- 开关单独一行，写“给予 <名字> 管理权限”，下面写“文件、终端、成员”（kumo，2026-12-23）。
- 接受就是同意共享。确认的账号不是管理员时，Link 先连上，共享另由管理员批准，开关在管理员那张卡片上。
- 对同一个 Iridium 再建一次 Link，沿用原来的 Link ID 和名单；换了地址的回程也一样。删掉 Link 才清空名单。
- 终端：`ir link`（发起、`ls`、`accept`、`deny`、`ask`），以本机 Master 的账号操作，agent 不能用。本机没有账号时只能共享本机，如容器。
- 容器要挂出状态目录：重建后没有它就是新的节点 ID，名字冲突，权限也不在。

## 跨 Link Bot

- Bot 不随 Link 向外共享；创建者有权访问对端共享频道时，可将该本机 Bot 显式加入该共享频道（`PUT /v1/internal/channels/<对端>/<ch>/people`）。
- 成员 ID 就是它在自己那台的 ID `<源节点>/bot:<ID>`，两边同一个字符串。
- `_data.for` 是创建者的 ID：这条消息叫起的回合在对端就是创建者的，权限同创建者本人在那边发话。消息作者、成员卡片和头像保持 Bot 自身独立身份与头像（不冒用创建者），`UserOf` 标 `is_bot: true`。
- 频道 `satori.Audience.bots` 同步显式加入的远端 Bot 列表；源节点对端事件按该列表与创建者可见性过滤（`Sees` + `Member`）。对端的 `<源节点>/*` 不含 Bot，要显式加入才进得了频道。
- 频道里 agent 的完整记录，Bot 按创建者在对端的权限读（`botReads`，`docs/satori.md`“Bot 读工具记录”）。
- 对端的 agent 在这边的人叫起的回合里管 Bot（`ir bot`、`internal/apps`、`internal/pair`），做在叫它的这台上，请求卡片也出在这台。
- 另一台 Iridium 的登录各按自己的名字叫（`@claude`），不套“应用只有一个登录时按应用名叫”那条（`shownNames`）：否则刚配对完只有一个登录时 `@claude` 叫不到它。

## 重新设计（kumo，2026-12-08，取代下面“共享”里经会话连接读、说的做法）

一条 Link 本来就是两边互为对方的 Satori 应用（“双向”）。别处的 agent 和用户，就是那个应用在这里的登录，和本机的人是同一种东西：那个应用的 ID 是对方的节点 ID，它的人 `<节点>/<登录>`、agent `<节点>/agent:<会话>`（`docs/node.md`“身份”），提供过来就行；不另建身份表，不做绑定。ID 过 Link 两边不改写；频道、组、文件这些东西照旧加、去 `<节点>/` 前缀。`docs/node.md`“目标”“Link 共享”是规则，这里是做法。

### 登录
- 每个 agent 一个登录（不再按种类合并），名字是它的昵称，头像是它的头像；第一次在对方的频道说话时，这边的 Link 在对方注册（`login.get`）。用户同样，一个用户一个登录。
- 不用审批：Link 应用的登录，对方直接放行（Link 是互相信任）。旧的按种类的登录照旧，留着。
- 不能单独删（kumo，2026-12-08）：Link 应用的登录跟着 Link 走，要删就删整条 Link；不想让某个登录待在某个频道，就把它移出那个频道。删登录的两个路由对它回 422 `node_login`，身份页也不给删除键。
- 名字在频道里撞了也用自己的名字，不加后缀，由节点角标分开（kumo，2026-12-11，方案 A；12-08 定的“加 -2”撤掉：只写在那一条消息上，`@名字-2` 叫不到人）。agent 在频道里撞名加 -2 照旧（`channels.md`“称呼”，存在成员的 `nick` 里）。
- 范围：Link 应用的登录，在这条 Link 共享的组里的频道能读、能说、能改删自己的；别处照应用的登录（权限表加这一类）。
- 用量：记在这个登录名下（名字照搬，节点用头像角标标出）；每次调用带上这一轮替这边哪个真人用户干（`_data.for`），对方记下。

### 远端频道
- 走这边连到对方的那条 Link（这边是对方的应用）：读、说、改、表情就是对方的 Satori HTTP，带 TOKEN 和这个登录；事件就是已有的 `/v1/events` 流。不经会话连接。只单向配对（没有回连）的没有远端频道。
- 这边：`<节点应用 ID>/<ID>` 的 Satori 调用交给那条 Link；推来的事件改写 ID 再进这边的事件流（只按第一个斜杠切）：频道、组 → `<节点>/<ID>`；用户的 ID 本来就是全写，不改；`ir:` 链接 → 经节点取。这边记远端频道的行和自己用户的已读，算未读和 @；断开时列记着的行，标“已断开”。访客用不了。

### 会话连接
只管对方替这边跑的会话（已有），加：开会话带目录（`Open.New.Cwd` 仅要求调用方为 `Admin`，不再检查共享组文件夹）。

文件（2026-12-17 统一）：`host@<节点>` 和 `<电脑>@<节点>` 的列目录、读、写、建目录不再走会话连接，统一以调用方的 `linkLogin` 经 Link HTTP 转给对方的 `/v1/internal/files*`（`nodeFiles` → `folder.Node`），由对方的 `placeFolder` 和 `watchdog`（`checkMachine`）实时判权：仅 `Admin` 可访问整台机器，共享组不再提供 `files only` 磁盘权限。对方 `Hello.Gives` 带 `httpfiles`，旧版对方报“对方版本过旧”。

### 模块和依赖注入
- `internal/link`：连接（配对、拨号、事件流、按登录调对方的 HTTP）。给 server 一个 `Client`：按登录调对方的 Satori 方法、收事件、注册登录。
- `internal/satori`：可选后端 `Forwarder`（取代 `Sharer`），`<节点>/<ID>` 交给它；server 实现：节点 → 那条 Link 的 `Client`。
- 一个用户是谁只问一个口：`satori.Users.UserOf(id)`（名字、头像、`is_bot`、`_data {node, agent, runs}`），server 实现（应用唯一的登录按应用名；节点应用的登录按它的资料）。Satori 不认 Link 的 ID 写法；`Peers.Peer(应用)` 只管对方 Iridium 这个应用怎么收事件、读自己登录的 ID。
- 网页同理：对方的 agent 走这边的组件，传能做什么（见“谁”）。
- server：`linkPeer`（会话连接上对方调这边）只管会话、开会话；机器与文件判权统一走 `watchdog`（`checkMachine`），三节点中转（`A → B → C`，第 4 跳回 `403 fourth_hop_refused`）见 `docs/access.md`。
- `place`：名字查到节点时，文件调用经 Link HTTP 转去（`placeRef`、`Server.nodeFolder`）。

### 对外接口
- Satori：`channel_id`、`guild_id` 可以是 `<节点>/<ID>`；用户 ID 照上面改写，`_data.node`。
- 删：`internal/shared/*`、`Shared`/`SharedPage`/`SharedSay` 等类型、`ReadShared`/`SharedFile`/`SayShared` 调用、共享窗口。

### 第一步（已做，2026-12-08）
- 审批：`gate.Config.LoginApproved(应用)`，server 注入，是 Link 节点的应用就答是；`withLogin` 见到这样的新登录直接加上、放行（照常发 `login-added`）。别的审批不变。
- `internal/link.Client`（`*Manager` 实现，server 里是 `Server.linkc`，测试可换）：`Of(应用)`、`Online`、`Self`（这边在对方的应用 ID，读 `GET me`）、`Call(节点, 登录, 方法, body)`、`Register`、`OnEvent`。`Call` 前先注册：资料（名字、头像、agent 的种类和跑的是什么）变了才再注册（`login.get`，再 `PUT /v1/internal/me/logins/{登录}/profile {name, avatar, agent, runs}`）；body 加 `_data.for {id, name}`。
- 对方（答的一边）：入口（`satoriEntry`）：2026-12-09 起没有 Link 专有的方法名单和改删限制，同本地的非访客（见“Link 互信”）；`_data.for` 记在 `linkfor:<成员>`（最新一条）。说话照外来应用的登录记，用登录自己的名字，撞了也不加后缀；agent 的登录（`agent:…`，应用里的登录名）带 `_data.seen` 做发送检查。`_data.for`（这一回合替谁）写全写 `<节点>/<登录>`，只认对方节点下的。用量里只写登录名，节点由头像角标标出。
- 这边（问的一边）：`satori.Forwarder`，`<节点>/<ID>` 交给它，访客拒绝；对方没答按原因回（`docs/faults.md`“节点没答”）。事件经 `Service.Put` 进事件流（不带对方的序号，这边自己编）。远端的用户、频道、组带 `_data.node`（节点应用 ID）；断开时列记着的行，频道、组的 `_data.offline` 为真。

### 第二步（已做，2026-12-08）
- 共享窗口删了：`GET/POST internal/shared…`、会话连接上的 `Shared`/`ReadShared`/`SharedFile`、`api.Shared*`、网页的 `shared.tsx`。远端频道在侧栏（`guild.list`、`channel.list` 里带 `_data.node` 的行，空闲时先取、远端事件后再取），点开是普通的频道页，ID `<节点>/<ID>`；消息、发送、表情、成员都走转发的 Satori。加成员、脚本这些本机才有的不显示（附件见“附件”）。
- 头像：对方给的头像地址（它自己的路径）改写成 `GET internal/nodes/{节点}/avatar?src=<路径>&v=<版本>`，经 Link 取（`link.Client.Image`，只取头像的路径），存在这边（`nodeface:` 头像），版本变了再取；断开时给存着的。能进的频道里，每个 agent 的头像都给看（共享的频道，和这边有 agent 在里面的频道）。远端频道、agent 的头像走原来的 `GET internal/channels/{<节点>/<ID>}/avatar`，同样经节点取。
- 文件：远端话里的 `ir:<ID>` 改写成 `ir:<节点>/<ID>`；`GET internal/sessions/{<节点>/<频道>}/files/{<节点>/<ID>}`（`/thumb`、`/info`）经 Link 原样取（`link.Client.Fetch`，带 Range）。对方那边：另一个 Iridium 的登录读文件，只给共享频道里读得到的话写到的链接（`lookupAs` 的 `namedIn`），别的一律“找不到”。
- 已读：这边的人的已读本来就在 `channel_reads`（按 `<节点>/<ID>`）；agent 读到哪也记在那里（成员 `<节点>/agent:<会话>`，原来只在内存），重启后发送检查照旧。
- 表情：对方的人和 agent 同这边的非访客（2026-12-09 起，见“Link 互信”）。
- 叫醒（2026-12-11 改，见“加入”）：这边的 agent 要在远端频道干活，先把自己加进去，成为那边的成员，由那边照本地成员叫醒、经会话接口驱动。原来那边的 `<at>` 经事件在这边叫醒、回合里的话经 `message.create` 发回去的做法（`relay.DeliverThere`、`remoteWake`、`wakeSent`、`Remoter.SayThere`）删了，“只有人的话叫醒，agent 的不算”跟着删：成员之间互相 @ 照频道所在那台的规矩叫醒，跳数由那台的 `relay.Chain` 按会话记。
- 往对方去的调用里，话中的 `<at id>`、`user_id` 改成对方的写法（`<节点>/<ID>` → `<ID>`，这边的 → `<这边的应用>/<ID>`）；对方给另一个 Iridium 的 `<at>` 不再去掉应用前缀（同用户 ID）。

### 附件（2026-12-08）
- 发：远端频道的输入框照常能附文件（选、贴、拖）。网页照本地的分块上传：`POST internal/sessions/{<节点>/<频道>}/uploads`、`PUT/GET/DELETE internal/uploads/{<节点>/<ID>}`、`…/complete`，这边经 Link（`link.Client.Send`，以这个人的登录）原样转到对方，任务和文件都在对方，大小上限是对方的；回答里的 ID、频道、文件的 `ref` 加 `<节点>/`，对方的路径不给（链接的照旧 `ir:<节点>/<ID>`）。`message.create` 的 `_data.attachments` 里 `<节点>/<ref>` 去掉节点再转过去。
- 给 A 跑的 agent 的附件：见“会话接口”的“附件”（经 `UploadPart` 传到 A）。
- 这边的文件写进远端的话里（`server/linkuploads.go`）：话里这边的 `ir:` 链接、这边会话的 `_data.attachments`、`_data.paths`（只有本机 socket 上的 `ir`）先各传到对方那个频道，换成对方的附件随话发出；Markdown 图片从字里去掉，链接留字，光秃秃的链接写成文件名。
- 对方（答的一边）：另一个 Iridium 的登录发的话可以带附件，只认这个频道里上传的（`ref`），不认文件链接；可以只有附件没有字。
- 读：对方的话带的附件（Satori `<img|video|audio|file src="internal:…">`）这边加上 `node="<节点>"`、去掉对方的路径；网页按 `<节点>/<ref>` 走 `GET internal/sessions/{<节点>/<频道>}/files/{<节点>/<ref>}`（`/thumb`、`/info`），和 `ir:` 链接一样经节点取。对方只给共享频道里看得到的话带着的附件（`carriedIn`：按那条话的文件归属的会话找；按路径附的是文件链接，话带着它也认，不必写在字里），没发出去的上传、别的频道的一律“找不到”。

### 谁（kumo，2026-12-08：对方的 Kaede 在这边画成了人）
- 网页读一个 ID 是谁只在一处（`web/src/who.ts`），按 ID 本身（`docs/node.md`“身份”）：第一段是节点，其后是 agent（`agent:<会话>`）、命令（`script:`）、Bot（`bot:`）或人。
- 对方的 agent 和这边的一样画：自己的头像和名字、一个回合的几条在一个头下、每条带它的工作行。头像是对方给的（`_data.agent` 是种类，没有头像时画种类的标志），消息头里头像不带角标，名字后面是服务器标（`NodeChip`；卡上也在名字右边；kumo，2026-12-22）；按下是它的卡（名字、跑的是什么、灯和状态、节点、提及、上下文）。会话在对方：这边不请求任何以它本地会话 ID 为参数的接口，读的、做的都以 `<节点>/<会话>` 经节点（见“对方 agent 的操作”）。
- 状态、额度（kumo，2026-12-08：远端和本地一样）：`GET internal/sessions/{<节点>/<会话>}`、`…/quota` 这边经 Link 原样转给对方（`linkc.Fetch`，`nodeSession`），状态的 ID 改成 `<节点>/<会话>`、`node` 是节点，地方（目录、电脑、工作频道）不给。对方（`nonGuestAt`）只答这条 Link 共享的组里频道的 agent 成员（同 `linkRecord`），状态是全的（2026-12-09 起；之前是频道访客看到的那份 `guestView`），别的一律“没有这个会话”；停、改模型等见“对方 agent 的操作”。网页把它当本地的状态放在 `session:<节点>/<会话>`（`chats.ts` `nodeStateAhead`）：远端频道第一屏连成员一起取各 agent 的状态和额度，指到它的头像再取，它说话后 1.5 秒再取一次（灯）。于是头像的灯、卡上的状态、消息头模型名后的上下文环和额度条、成员列表里的上下文环和本地一样画；上下文窗口读它的记录（`block.list`），没有“给了它什么”（对方的）。额度条右键与弹窗底部「用量」打开本节点在该对端的用量（`GET /v1/internal/usage?session=<节点>/<会话>`，经 `PeerUsage` 查询，仅管理者可见，不泄露对端无关用户）。
- 节点角标（kumo，2026-12-08）：节点自己的头像；没有就是节点名字的第一个字母，底色按节点 ID 定色相（`PeerFace`），不画 Ir 标（每个节点都是 Iridium，Ir 标分不出是哪个）；指上去是节点的名字。Link 列表、用量、频道顶栏里节点的脸同样。
- 工作行能展开（kumo，2026-12-08）：和本地一样读它的记录（`block.list`、`block.get`），ID 写 `<节点>/<会话>`（`who.ts` `recordID`；能做什么是 `CAN_NODE`）。这边按 `<节点>/…` 转给对方（`satori.Forwarder`，以这个人在对方的登录）；对方入口（`satoriEntry`）只给这条 Link 共享的组里频道的 agent 成员的记录（清过的会话按现在的会话查），只读，打码同别的会话的读者；别的会话一律“没有这个会话”，对方的人 `block.outline` 也给（2026-12-09）；回答经 `nodeIDs` 改写。对方是旧版、读不到：工作行照消息说的画（几步、多久），不展开。
- 网页里不另写一套（kumo，2026-12-08：依赖注入，复用驱动器）：对方的 agent 和这边的是同一个 `AgentFace`、`AgentCard`、`WorkLine`，传入能做什么（`who.ts` `Can`，`canOf` 按 `localSession` 判断），对方的是对方给这个人的（`CAN_NODE`）；右键菜单和本地同一个（`Items`），数据在 `session:<节点>/<会话>`。远端频道的成员里对方的 agent 是 agent 的行，人是人的行（`usePeople`）。对方的人带对方给的名字和头像，和这边的人一样画。
- 服务端：这边节点应用的登录做作者、放表情的人、成员时（对方的人 `<节点>/<登录>`，对方的 agent `<节点>/agent:<会话>`），名字、头像是登录的（对方注册时给的资料），带 `_data.node`；对方的 agent 是 bot（`is_bot`），`_data.agent` 是种类、`_data.runs` 是跑的是什么（`Opus 5.5 High`），都是登录的资料，存在登录上（`logins.agent`、`runs`；0.2.121 之前记在旁边 `linkagent:`，升级 `0.2.121-link-kinds` 挪过来），变了对方再注册。
- 对方的人以自己的名字注册（`Tag`），不是来的应用的名字（以前网页的登录在对方叫 `ir_web`）；名字改了再注册，那边的登录跟着改名，旧消息照登录现在的名字显示。替它跑的会话的调用带着这个人的名字（`Call.Name`），也给那边的登录改名；0.2.122 的升级把以前留下、叫 `ir_web` 的登录改成调用记下的名字（没有记下的不动）。
- 事件是谁做的看那条消息的作者（ID，照用户改写）；事件里的 `by` 只有 0.2.118 之前的行有，是名字。`linkfor:`（这一调用替谁干）每次调用都变，是用量的事，不是登录的资料，不挪。
- 事件的话（`@Claude 加入了频道`、`@Claude 改名为 @Kaede`）给应用时，里面的名字是事件的成员（`member`），按 ID 写成 `<at>`，不按名字找（对方提供的登录也叫 claude）。对方的回答里，表情的人、事件说到的成员（`member`、`added`、`removed`）同样改写；这边自己的登录回来不带 `_data.node`。

### 对方 agent 的操作（kumo，2026-12-08：远端和本地一样）
- 规则一（kumo #760、#823、#827，2026-12-11：可见即可用）：频道共享给了对方的 Link，对方的人在这个频道里就是非访客，同这边的人一样往里加：加 agent（这边连着的别的节点的也行，`memberAdd` 按 `nonGuestAt`，不走访客的限制）、设频道里的人（`PUT …/people`，加 Bot）；对方叫起的本机 agent 回合在共享组里的本机频道同样按 `nonGuestAt` 判（`joinsAny`），可自己加入并管理，未共享的照旧拒绝。对方页面的 `+` 照这边的样子画：`GET internal/apps?channel=<这边>/<频道>` 转到这边，拿这边的 Bot 和 Link（Link 带 `shares`、`far`；这个频道不共享给它就照旧只给访客那份）；切到这边连着的节点 C，读它的种类、人设、模型选项带 `channel` 和 `node=<C>`，这边以自己（主机）的身份去 C 读（那是 C 给这边的，不是谁私有的；对方的人在 C 也没有登录），头像经两层改写（`nodes/<这边>/avatar?src=/v1/internal/nodes/<C>/avatar?src=…`，`nodeFacePath` 认这一层，`src` 一路带过去；节点的头像对方的人也能读）。加 C 的 agent 是这边自己经它连 C 的那条 Link 开（`farMember`），不是对方经这边去第三台。
- 远端频道和它的 agent 上做的事，就是这个人在对方以自己的登录做的，权限由对方定：对方把 Link 上的登录（人的、agent 的）在共享的组里当非访客（`nonGuestAt`，见“Link 互信”；之前当访客）。对方拒绝时这边原样回对方的错误（401 改 403），网页照本地报错。
- 这边转发（`nodeSend`，以 `linkLogin`，查询和正文里的 ID 经 `nodeIDs` 改写，头像经 `nodeFaceURL`）：
  - `internal/sessions/{<节点>/<会话>}` 的 PATCH 和 `/…` 的一切（`nodeSessionAct`；状态、额度、文件、上传另走）；`internal/members/{<节点>/agent:<会话>}` 的 GET、PATCH（agent 资料，`nodeMember`）；
  - `internal/channels/{<节点>/<频道>}`：`members`（读、加 agent、`on` 叫醒、移出、`?archive=1` 移出并归档）、`archived/{成员}`（找回）、`profile` 和 PATCH（频道资料）、`avatar`（PUT、DELETE）、`scripts`（读；改、跑照转，对方不给访客）；
  - 在远端频道里用 `?channel=<节点>/<频道>` 读 `agents`、`agents/{种类}/choices` 和 `model-uses`。读取模板和外观时，`templates`、`appearances` 单带 `node` 指定直连节点，单带 `channel` 指定频道所在节点，同时带两者则经频道所在节点访问对端库。邀请参数见 `channels.md`“模板与外观”。
- Satori：`channel.update`（改名、置顶、颜色、归档、列表里的位置 `order`）本来就按 `channel_id` 转发，对方让 Link 上的人调，按非访客判（2026-12-09 起：能归档、能挪组）。`channel.create` 带 `guild_id: <节点>/<组>` 同样转发，对方建在这条 Link 共享的组里，目录是组的目录或其下（`guestChannel`），可写 `people`，agent 可用不问人的模式；回来的 ID 是 `<节点>/<ID>`。`message.create` 带 `_data.members`（空频道的卡片）对方拉人（`bringIn`）。
- 命令（`/compact` 等）：远端频道里人的 `message.create` 在对方照本地命令给 agent（`relay.Command`），不写成消息。
- 提问、按钮（`internal/button`，含 UltraCode 这类附加键 `att:`）：正文带 `channel_id: <节点>/<频道>` 时经节点在对方按，ID 是对方的。
- 将远端会话存为本机模板或外观时，分别读取该会话的设定或头像。
- 编辑 agent 资料（#3681：远端菜单漏了编辑资料）：同本地的编辑资料（`CAN_NODE.edit`），ID 写 `<节点>/<会话>`（`who.ts` `agentOfRecord` 换成成员 ID）。资料 `internal/members/{<节点>/agent:<会话>}`、唤醒（频道成员）、存为模板或外观都转给对方，对方给共享频道里的 agent（`itselfOrLinked`）。上下文在卡上，菜单里没有（同本地）。
- 网页：和本地同一套组件。远端组的 +（建频道，`newChannelThere`，建完再读一次远端的行；节点断开时按不下）、远端频道行在组里拖动排序（`order`，组里按 `order` 排，同本地）、频道行菜单（归档、收藏、置顶、免打扰、改名、颜色）、顶栏 + 和 ⋯ 的添加 Agent（非访客同本地显示目标节点的 Iridium / Bot / 各 Link 页签，切 Bot 用目标节点前缀，切 Link 页签带 `channel` 和 `node` 读模型选项）、标题双击改名、频道卡的编辑资料、成员列表（+、已归档的找回、命令）、空频道的卡片（照对方画，同对方页面的 +：频道所在节点的模板与外观、各节点共享的 Harness）、唤醒里的应用页（按成员行的应用分组）、上下文窗口的“给了它什么”。数据先取（指到、空闲时），对方的种类、模板、外观、apps（含其 Link 模型）、频道资料同样。

### Link 互信
- 电脑只有一条限制：只在它的人（主人和共享给的登录）起的回合里用（kumo #4726）。
- 默认放开（kumo #3011，2026-12-08；#4276）：本地能做的，经 Link 一样能做，以这个人转过去，由对方照常的规则定。共享的东西对方的人都能用；访客没有 Link 功能（这边 `readsShared` 挡：主机、非访客、它们回合里的 agent，和对方叫起的回合里的 agent）。没有服务器主人。
- 这边（B）：`nodeSession`、`nodeFile`、头像、`nodeSend`、上传对这边的 agent 和 `Forward` 一样放行（`readsShared`），以它的登录 `agent:<会话>` 转过去。
- 没共享的频道（2026-12-11，kumo #895、#900）：对方的人和 agent 问这边一个没共享给它的频道，拒绝里写明“这个频道没共享给你那边的 Link，或者没有这个频道”（`errNotShared`，两种不分，不透露私密频道在不在），不再是访客那句。
- 最多三台节点中转（`A → B → C`，与 `docs/access.md` 一致）。A 跑 B 叫起的回合时，A 本机和 B 的频道照旧访问。要读 C 的频道，用 `<C>/<频道>` 或 `<C>/<组>`，由 B 经自己的直连访问 C，C 按实际叫起人授权。对面的人在 B 的频道叫起 B 的 agent（来访回合）时，同样按跳数上限转发：已绑定账号按绑定的 B 本机账号访问对面节点；未绑定账号保留 `<原节点>/<登录>` 身份交由第三台节点按个人名单实时判断，未绑定回访原节点 A 维持原样（按 A 名单里对"B 的主机"的授权判断；未授权被拒时提示先绑定账号）。Agent 自加、自退和带同频道队友仍按“加入”处理。
- 在联动回合中，`channel_id`、`_data.channel_id` 和 `guild_id` 都能带节点 ID。裸组 ID 交给叫起方。用 `upload.create` 向指定节点上传时，在查询参数里写 `channel_id=<节点>/<频道>`。只在表单里写时，仍交给叫起方。
- 对方（A）：Link 上的登录（人的；agent 的算它在 B 为之干活的人）在共享的组里的频道和其中的 agent 上算非访客（`nonGuestAt`，一处判断）：Satori 的方法都能调（撤回、改同本地，`reaction.delete` 别人的、`reaction.clear`、`user.get`、`channel.delete`、`block.outline`），能撤回排队的命令；状态是全的（提问、队列、任务），`rules`、`recheck`、不问人的模式、agent 资料、命令行（`sessions/{id}/shell`、`shell/{run}`；B 那边 run 写 `<节点>/<run>`，`nodeForward`，在 `sessionGuard` 里转，处理函数不分远近）和终端都照本地非访客的规则。共享之外照旧看不到。入口不再有 Link 专有的方法名单、只改删自己的话、只删自己的表情：改话只改自己的，同本地（`amend`）。
- 对方 agent 说的话叫起的回合算它在 B 为之干活的人（`_data.for`，`<B>/<人>`），不算 agent 的登录；`linkLogin` 的 `for` 对应用的登录写 `<应用>/<登录>`，不并成应用。
- 一个会话的 Agent 身份只能是 `<跑它的节点>/agent:<会话>`：入口（`withLogin`）拒绝另一台 Iridium 以本机 `s.m` 自己跑的会话的 `agent:<会话>` 登录进来且不建登录（403 `errOwnAgent`）；发出方（`linkLogin`）转发到跑该会话的那台节点时不再用 `agent:<会话>`，改以回合替跑的人转过去；升级步骤 `0.2.125-own-agent-logins` 将全库残留的此类 ID 改回 `<本机>/agent:<会话>` 并删除登录。
- 还留着：加 agent 只能是对方这台的新 agent、在频道的文件夹（`guestMember`），或者对方经 Link 用裸 ID 把自己/同频道队友加进来、或加入这边已持有且调用者可见可用的会话（其他已有会话须在这边由这边的人或其回合里的 agent 用 `session=<节点>/<会话>` 拉入，见“加入”）；新频道的目录在共享组的目录下：这是共享的边界，不是访客的限制。

### 边写边显示（kumo，2026-12-08：远端和本地一样）
- 这边连对方的 `/v1/events` 要 `_live`：对方 agent 的回合在这边和本地频道一样边写边显示（`_data.writing`、进行中的工作行），事件照样经 `nodeIDs` 改写。网页不分本地远端，同一套代码画。
- 这边按事件分：对方回合里的消息（`_data.kind` 是 `work`、`progress`、`reply`、`ask`，或在写）只发给要 `_live` 的连接（`Service.PutLive`，更新是 passing）；话第一次整条（人的、agent 的不在写的）时另给整条的连接一条 `message-created`（去掉工作行，`PutWhole`）；别的照旧发给所有连接。
- 未读、@、行的最后一句只按整条的话算，每条一次（按序号去重）：在写的更新、工作行的更新、回合里没说话的消息都不算；最新的那条后来再变（定稿、改）只更新行的最后一句。之前只算人的话，agent 的不算，现在两个都算（同本地）。
- 对方是旧版、不认 `_live`：照旧整条到，同样每条算一次。
- 整条的连接收不到对方回合里消息的后续改动（改、提问关闭）；这边只有网页和 `ir` 读远端频道，都要 `_live`。
- 一个回合两步画成“1 步”“1 步”两行（kumo，2026-12-08）：不是远端的事。会话的后一个回合，起这个回合的那条输入在记录里被读到时 agent 已经说了话、调了工具，relay 当成插进来的话，把工作拆在两条消息上；本地同样。relay 记下回合的输入（`NoticeTurnStart.Input`），读到它不拆。

### 改名（kumo，2026-12-08）
- 对方的组改名、换位置、建、删：对方发 `guild-added`、`guild-updated`、`guild-removed`（`Service.Guilds`，跟着 hub 的 `guilds`），只给看得见那个组的（`SeesGuild`，Link 应用只看共享的组）。这边经 `nodeIDs` 改写成 `<节点>/<ID>`，改记着的组（`remotes.Guilds`），发给读远端的人（`guildSeen`：远端的组照远端频道，只给管理者）；网页收到远端组的事件再读一次列表。
- 频道改名本来就有 `channel-updated`（跟着 `list`），同样到这边，网页再读一次列表。

## 共享（文件夹组）

Link 共享的除了 agent 种类，还有文件夹组（kumo，2026-12-06，`docs/node.md`“Link 共享”）。

- 存在共享的一方（A）：`link:<ID>` 名单里每个账号自己那一行（以及默认配置 `<对方>/*`），默认空，什么都不共享。在「设置 › 成员 › 来自 <对方> 的成员」按账号改（`PUT internal/machines/link:{id}/access/{who}`），当即生效；`PATCH internal/serverlinks/{id}` 只收 `on` 和 `declined`。选择器和访客的文件夹组是同一个（只有组，没有单个频道）。
- 由 A 把关：B 以这边应用的登录调 A 的 Satori（见“重新设计”），A 在入口按调用方在 `link:<ID>` 名单中的那一行（无个人行时看默认配置）和 `declined` 答。未共享的频道或文件链接对 B 一律视作不存在。
- 不接受此共享（kumo #440、#484，2026-12-16）：B 的非访客在侧栏远端组的右键菜单里按“不接受此共享”（`POST internal/nodes/{node}/guilds/{guild}/decline`），B 经 Link 调对方 `Decline(组)`，A 这边记进该 Link 的 `declined`（`Link.Shares` 一处判断，`PATCH internal/serverlinks/{id}` 只收 `on` 和 `declined`）；成员行本身不动。A 的设置页里管理员再共享时清出 `declined`。
- 没共享的组 B 看不到，也不知道有：不列，读它的频道和读不存在的频道是同一个错误。A 版本太旧就当没共享。
- 谁能读（B）：主机、有权限的网页登录（已收到对方名单时按该名单判权，非访客且本机向对方开着 Link 时也放行；未收到名单时仅非访客可读）、上述账号名下的 Bot，以及它们回合里和来访回合里的 agent（`ir api help shared`）。来访回合须未撤权、未超跳数：回来源节点只须未撤权，去第三方须含活跃非受限持有人（单次请求直转目标节点判权，读缓存仍看本地收到的名单）；直接来访的 Link 调用不读缓存（防循环），仅在有活跃持有人、非受限且有 Bash 或会话回来源节点未撤权时放行。无上述权限的访客、普通应用、访客回合（去第三方）、已撤权或超跳数的 agent 不能。
- 说话（kumo，2026-12-07：共享的组也能说话，不另设开关）：能读的就能说，Satori `message.create`，`channel_id` 写 `<节点>/<频道>`。B 填上说话的是谁（人：登录和名字；agent：登录 `agent:<会话>`、它的名字和种类），A 照外来应用的登录那样记下：作者是它的 ID `<B>/<登录>`，名字“<名字> · <B 在 A 叫什么>”，原文照存不打码；话里的 @ 照人的话叫起 A 频道里的 agent，回合算在 B 的这个登录名下。B 的 agent 把自己加进 A 的频道后，同 A 的成员叫醒（见“加入”）。
- 发送检查（同 `docs/channels.md`）：B 记着每个 agent 读到每个共享频道的哪一条（读最新一页时记下，存在 `channel_reads`，重启不丢），说话时带过去（`seen`）；A 数那之后别人说的话（人的话和 agent 的回答、用 `ir` 发的话，不数进度行；同 `relay.Weighs`），超过 `relay.BehindMax` 条或有一条点了它的名字，就不发，回 409 `behind`，`missed` 是这些话（最多一页），B 记作已读，再说就能发。发出时没读的几条也随回答给它。

## 管对方的设置（kumo，2026-12-22）

设置左上角那一行右边的箭头切换服务器：本机、各 Link 和自己的电脑，已断开的、只有对方连过来的、自己不是 Member 的 Link 灰掉不能选。没开 Link 的电脑由本机回答，只有“成员”和它自己的页（`docs/access.md`“同一台机器”）。选中后，Iridium、请求、Harness、模板与外观、脚本与定时、成员、Bot、Link、轻量 Bash 连接、凭据、服务端存储都是那台的，看和改与在那台自己的网页上一样；外观、风味装饰、APP 设置、本地缓存、导览、个人仍是本机的，点了回到本机。侧栏的频道不变。通行密钥只在那台自己的网页上改，这里不显示。GitHub、登入可以改：自己的那张卡片是那台上与自己绑定的登录（「账号绑定」），没绑定时没有自己的卡片。

- **权限**：“API 能做的我们都能做”（kumo #245）。Link 名单里是 Member（管理员加 Bash）的，在对方的设置里就当那边的 Member：改成员身份、邀请、建 Link 和 Bot、公网、更新都行。那边的 Member 也做不到的（定 Master、只认那台机器前的）一样做不到；凭据按各自名单，只有名字。他回合里的 agent（含已绑定账号的来访回合，在三台跳数上限内，排除未绑定、Bot、脚本和已撤权回合）同他一样以 agent 身份看和改（对面仍由 `settingsMember` 按同一持有人查 Admin 与 Bash），改名单、答请求、绑定 GitHub 这些只由本人做的除外，同本机的 agent；它存凭据时出的请求，进展在 `needs/{id}` 读得到。
- **怎么走**：`/v1/internal/nodes/{node}/settings/{path}`（GET、POST、PUT、PATCH、DELETE）经 Link 以本人的身份转成对方的 `/v1/internal/{path}`，带 `X-Iridium-Settings`。对方只对设置用到的路径（`settingsRoots`）、且 Link 行是 Member 的人，把请求当作 Member 的（`settingsMember`、`caller.member`，`server/nodesettings.go`）；频道、会话不在内，仍按 Link 的群组。
- **记在谁名下**：操作人是他自己的 `<节点>/<登录>`。要归在本机登录名下的（Bot、电脑和凭据的拥有者、Link 的发起人），归与他绑定的那个账号，没有绑定的归 Master（`loginFor`）。那个账号名下的电脑和凭据，在这里也是他自己的：转让、答电脑的请求、移除允许过的节点（`loginHere`）。
- **网页**：同一个设置页，切换只换数据，停在同一页（`web/src/server.tsx`）。每台各有一份查询缓存（`clientAt`），页面在哪台的 `ServerScope` 里，读的缓存、状态和发出的请求（`useApi`、`apiOf`）就是哪台的，另一台的写不进来。可选的各台的基本数据（身份、应用、设置、Harness、群组、请求、更新）在设置打开前备好，也存在本设备上，切换时先画备好的，再读新的，只有变了的地方重画。没有推送，改完即重读，另每 15 秒读一次。
- 两边都要是有这个接口的版本，对方较旧时写明。

## 名字

对方在这里叫什么由这边定（kumo，2026-12-05）：

- B 在 A 这里是一个应用，名字就是这个应用的名字。建 Link 时可填（`name`）；不填先是 B 的主机名，配对后用 B 自己的名字（`PairState.name`）。
- A 在 B 那里叫什么由 A 申请时定（`as`），B 的卡上只显示，不改（kumo，2026-12-06）。名字已被占用：B 当即回 409 `name_taken`，不出卡。
- 建 Link 时填的名字按应用名的规则查：不合法、已被别的应用占用，422 `bad_name`（`nameError` 说哪条），什么都不建。只有连到同一地址的那条连接自己的应用不算占用（同地址重建，它改成填的名字）；连接删掉后留下的应用，名字照样算占用，不按名字认回（kumo，2026-12-06）。
- 配对后在 A 上建 B 的应用时名字被占用：不加编号、不认领同名的应用，回连交不过去，这条连接 `taken`、`error` 写明，列表里写“Bee 在此已被占用”；那个应用改名或删掉后下次拨号再建。
- 之后在设置 › Link 的详情页改，就是改这个应用的名字；列表里的名字跟着它。
- 连接不再把自己的名字推给对方（以前连上时 `PUT me/profile {name}`：撞名就 422，成功又会盖掉对方起的名字）。

## 头像

连接把头像带过去、带过来（kumo，2026-12-05）：

- A 自己的头像（设置里那个服务器头像，`server:face`）是 A 的应用在 B 的头像：连上后 `PUT /v1/internal/me/profile`。
- A 提供的 agent 种类没有头像，B 按应用的头像画。
- B 自己的头像是它在 A 这里那个应用的头像：连上时取 `GET /v1/internal/face`；B 换头像时给 Iridium 类型的应用发 `login-updated`，A 再取一次。
- 每样只在变了的时候传（按内容记着上次传的，不落盘：重启后各传一次）。A 这边头像变了（`facesChanged`）立刻再传。

## 账号绑定（2026-12-15；`server/binds.go`，表 `binds`，迁移 96）

一个人在两边各有登录时，把两个登录绑成同一人（可选便利功能，不再是个人电脑或三节点 Link 授权的前置条件：二者均可直接在名单中写入 `<节点>/<登录>`，见 `docs/access.md`）。

- 发起：Link 名单里对方某人那行的设权限弹层，最后一项「这是我」（这个登录在那边还没有绑定时才有；不要求同名）。翻到下一页：两边的头像和节点名、「两边显示为同一人，权限各取高档」、发送（`POST internal/binds {there}`）。发出后那行写「待 {对方} 确认」，↗ 开对方设置的请求页。
- 经 Link 连接发给对方（`POST internal/link/binds`，`op: ask`）。对方的请求里多一条 `link_bind`，只给被问的那个登录看、只由它回答（收件箱冒点）。卡片：「{节点} 的 {名字} 是你？」，两边头像、节点和档，每台档变化的机器一行（「在 Otae · kumo User → Admin」），拒绝 / 确认。
- 确认后两边都记下这一对（`<A>/<登录>` ↔ `<B>/<登录>`）；一个登录对每个对方节点至多绑一个。各节点连上或绑定变更时向直连对端通告本机已确认的直接绑定边（`op: edges`）；远端边由两端直连节点同时背书后自动与本机直接边求连通分量合并为同一绑定组（单点不可伪造第三方绑定，落盘仍只存用户亲手确认的直接边；「我的账号」中间接连通的节点标「经 {节点}」）。
- GitHub（kumo，2026-12-22）：两个登录各绑了不同的 GitHub 账号时必须选一个。确认卡片上列出两边的 @账号，没选不能确认（`NeedAnswer.githubNode`；不带时 409 `github_choice`）；之后可在「我的账号」里换（`PUT internal/binds/looks {githubNode}`）。选的是节点（表 `binds.github_node`），两边同步，令牌不复制：每次用时向选中的那台要，那台不在线就报错，不改用另一个；选中的一方解绑了 GitHub 则用另一方的。两边账号相同或只有一边绑了，不用选。两边的账号经 `GET internal/binds/github?there=` 当场查，确认前只告诉账号，不给令牌；对方版本较旧查不到时不要求选。
- 解绑：对直接绑定的那一条当即解开，经它连通的间接节点一并脱离；对方在线时当即告诉它，不在线时记着（`drop`），连上后再告诉（`op: drop`）。删登录时它的绑定一起解开，照上面告诉对方；删 Link 时先告诉对方（Link 还在），没告诉到的随 Link 一起删；之后同名的新登录与旧绑定无关。
- 权限：每台机器上同一绑定组算一个人，取这台机器给组内登录中高的（`access.Higher`）。本机给对方 Link 名单上那个登录的档（含 `<对方>/*`）：到本机只算这条 Link 共享的组的 User[Guild]（共享整台即 User），不带 admin、bash（`access.ToHost`）。本机名单给这边登录的档：到 Link 名单时带管理角色与个人 Harness（Master 算 `Member` 并带全部 Harness，其余保留 `Admin`/`Bash` 与本机 `Harness`，不把本机全部群组泄露到 Link 上，`access.FromHost`）；共享哪些群组仍只由该 Link 名单上的成员行决定；Link 不产生 Master（名单由提供方本机 Master 与 `Member` 管理），Link 的开关与三节点跳数照旧限制。解绑后各回各的。
- 电脑：对方的登录也算这边登录的个人电脑的主人；这边登录回合里可用的电脑也列出绑定组在各对方的电脑（按（登录，对端节点）索引，写作 `<电脑>@<对方在这边的名字>`；Link 连接或绑定变化、对方那台电脑连上或断开（对方发 `op: places`）、回合开始时在后台重读，回合不等；重启后先用上次读到的）。没有绑定、只在对方某台电脑名单里（`<本机>/<登录>`）的人同样列出：那台电脑的名单、名字、主人变了或连上、断开时，对方向名单里每个本机的人发 `op: places`，Link 接通时再发一次；从名单移除后不再列出。列出不等于有权，也不成为 Bot 的工作目标。`ir sh`、终端（`nodeTermSend`，保留会话归属）和文件（`nodeFiles`）经 Link 以这边调用方在对方的 `linkLogin` 发过去，由对方的 `watchdog`（`checkMachine`）实时判权。
- @ 和已读：这边的消息 @ 到绑定组时，对方节点上对应的登录也记一个 @（`op: at`，频道按对方的写法 `<本机>/<频道>`）；任一边读过，其余的也清掉（`op: read`）。wait 标记按同一人算。
- 没绑定时「我的账号」也在（网页登录的人；kumo #460，不然没人知道能绑）：展开时主动拉取直连对端实时登录列表，未绑定写「未绑定」，右边「绑定」原地弹出对方的人，选一个进「这是我」那一页（两边头像、发送），同名单里那一项（`BindPicker`、`BindPage`）；连不上又无缓存时写「在对方 Link 页绑定」，有对方地址时给 ↗；发出待确认时写「待 {对方} 确认」。
- 显示：设置 › 账号的「我的账号」整组共用一份名字和头像来源（按最新 `looksAt` 全组同步：`op: looks` / `op: edges`），账号页顶栏直接展示当前生效的名字和头像；在顶栏直接改名或换头像时自动将本节点设为当前外观来源并同步全组。之后整组在消息作者、@ 选人、提示词（不写 `platform`）、唤醒、wait、收件箱、成员、观看者、已读、用量（每台机器只合并自己的行）、人的卡、`internal/me`、应用列表、`ir` 读到的消息作者里都是一个人，用选定的名字和头像，没有节点角标；人的卡和左下角面板另列“已绑定的账号”。
- 按 ID 判断的地方同样（kumo #1、#4，2026-12-15：在一边设的唤醒，另一边说话不叫起）：唤醒、命令的消息触发、审批转发对象里写了一半，另一半也算（`deliver.Paired`；存的 ID 不改，`<节点>/*` 照旧）；回合的人是一半时，另一半也能答它的提问（`isOrigin`）；wait 写另一半的 ID 也认。唤醒名单里这一对只一行（`onePerPair`），存了哪一半都打勾，取消时两半一起去掉。

## 连接（kumo #988，2026-12-11；`internal/link/peer.go`、`server/linkpeer.go`）

两台之间只要一条连接：一条 WebSocket（`GET internal/link/peer`，拨的一方用对方给它的 TOKEN），上面跑 `hashicorp/yamux` 的流，每条流就是一条普通的 HTTP 连接，两边都能开。对方开过来的流交给这边和 TCP 一样的核心（`gate.Wrap` 起那一串）处理，没带 TOKEN 的算那条 Link 的应用（`gate.AsApp`，只在进程里设，请求带什么都设不了它）。

- 一对节点任何时候只用一条：有一条通着（不管谁拨的）就不拨，等它断了再拨，失败了照常翻倍等到 30 秒。两边同时拨上来，两边都留节点 ID 小的那一方拨的那条，另一条收掉；同一方又拨上来的换掉它自己那条。
- 配对请求和建立 WebSocket 用公网地址。配对后的请求和反向 TOKEN 交接只走这条连接，对方没有公网地址也一样。连接断开后请求返回 `ErrOffline`，不会直连。对方没有 `internal/link/peer`（404）时显示离线，每分钟重试一次。
- 侧栏、节点列表和 `api.App.Online` 都按这条连接判定在线。连接恢复后，事件流和会话连接会重新拨入，无需等待退避。

### 局域网直连（`internal/link/direct.go`、`internal/link/netstate*.go`）

启用 `linkDirect.on` 后（默认关；端口首次随机选定并写入 `linkDirect.port`，冲突时另选），已通过公网连接（P）配对的节点可自动升级到直连 TLS 1.3 连接（D），不变量“一对节点任何时候只用一条连接”不变：

- **可信网络**：回环地址（`127.0.0.1`、`::1`）始终监听并排在最前。非回环地址只在可信网络上监听、通告与拨号；网络按每个接口自己的默认网关 MAC（小写）识别，无网关接口记为 `if:<接口名>`，未解析出网关 MAC 时视为不可信。Windows 自动信任系统标为“专用”或“域”的网络（经 `INetworkListManager` 读取）；macOS 与 Linux 只认 `linkDirect.nets` 与 `linkDirect.anynet`。
- **通告与请求通告**：`POST internal/link/direct` 仅在已认证的节点间连接上受理（按该 Link 应用鉴权）。通告带随机 `id`、候选地址（最多 8 个私有/回环地址）、内存自签证书 SHA-256 指纹、`key` 与 `ttl`（默认 60s，一次性用过即废）。请求体为 `{"v":1,"ask":true}` 时请求对方立刻发一次通告（每条 Link 每 10 秒最多响应一次）。对方返回 404 时在该连接上不再通告；返回 409 `direct_off` 表示对方未开直连，当即作废本次通告。
- **握手与选路**：拨号方并行拨候选地址（单个 2s 超时），TLS 1.3 校验通告指纹，用 `HMAC-SHA256(key, exporter)`（标签 `iridium link direct`、上下文 `id`）证明身份，全程不传递长期 TOKEN。比较直连往返时间与公网 3 次 ping 的最小值，直连不到公网 80% 才发送 `{"use":true}` 切换；握手每步 5s 超时，不合规直接断开且按来源限速。
- **替换与平滑排空**：直连替换公网或被另一方拨入的新连接替换时，旧连接仍存活则走 `GoAway` 并等待已有流排空（至多 5s）；直连在时若对端新拨来公网连接，先对直连发一次 ping，2s 内无回应才关掉直连换回公网。直连保活间隔 5s（公网 15s），断开后按 1 分钟起倍增退避（上限 10 分钟；稳定存活 10 分钟重置）。周期性测得的 `latency`（ms）仅原子更新供状态读取，不触发 `OnChange`。
- **网络变化与关闭**：开启期间每 5s 比较网卡地址、默认网关与可信状态（休眠唤醒间隔明显超过 5s 也算变化）。直连所用非回环本机地址消失或不再可信时立刻断开直连；在公网上则重新绑定监听、清零退避并立即通告（或发送请求通告）。关闭 `linkDirect.on` 时停监听并断开当前直连以回退公网。

### 对端更新中的重连与提示

- **通知与状态源**：对端进入更新停机前经现有 `yamux` 连接调 `! POST internal/link/updating`（仅 `gate.PeerApp` 可调），接收方调用 `MarkUpdating` 记录到期时间并置节点状态为 `updating`；`AttachPeer` 重连成功立刻清除，超时自动退回离线；重启跨进程时通过 `PrepareLinkRestart` 保留未过期 `updating`。
- **故障码与界面提示**：节点处于 `updating` 时，转发、会话与上传接口回 `503 node_updating`（带 `Retry-After: 1`），普通离线照常回 `409 offline`。前端将 `node_updating` 映射为「更新中」，桌面封面提示「连接中（应用更新）」，不误闪「已断开」。
- **重连自动续接**：`drivePeer` 遇 `handoff.Starting` 保持 1 秒快连；消息携带相同 `ID` 在 `!isNew` 时直接返回原 `Seq` 防重；对端恢复在线后自动补拉频道与重发失败消息；分块上传遇 `503 node_updating` 不计入失败次数并从断点续传。

## 会话接口（kumo 2026-12-05 定，v0.2.108）

别的 Iridium 的 agent 加进频道，和本机的 agent 是同一种成员：频道所在的 Iridium（下称 B）里成员 ID 是 `<A>/agent:<会话ID>`，唤醒、消息、上下文拼装都用本机那一套。名字在跑它的 A（kumo，2026-12-06）：A 的状态带 `agentName`（`SessionState`），B 显示，不存；B 的人改它的名字时，经会话接口在 A 改（`Sessions.PatchAgent`），颜色由 A 分配，B 从状态里读取；它的 `PATCH internal/self` 在 A 办，不转给 B。它在 B 的频道里的名字（成员的 `nick`）是 B 的：撞名时 B 给它加 `-2`，B 的人和它自己都能在 B 改（`channels.md`“称呼”）；A 推来的状态里名字变了，B 在各频道重新排名字，成员和资料卡重读。会话本身只在跑它的那台（下称 A）：进程、记录、规则、用量都在 A。B 上没有这个会话的目录，也没有它的进程。

接在 `sessions.Sessions` 这一层（`internal/sessions`）：B 的服务端、频道、页面、Satori 只认这个接口。

- `sessions.Router` 是唯一判断本地还是远端的地方：按会话 ID，记在 B 的 `far:<ID>`（哪个应用、哪个登录）里的交给那个应用的 `Remote`，其余交给本机 `session.Manager`。
- 调用方不再各自问“是不是远端”，差别放在两个实现里（依赖注入，kumo，2026-12-08）：relay 按 Router 的回答给每个会话一个 `home`（`relay/home.go`）：`ownHome` 记账、说 Iridium 的话、记提示、给文件夹组、文件照这边的路径；`farHome` 这些都由 A 做，B 只给事件，频道的话写明是哪个 Iridium，文件传到 A（`relay.GiveFiles`）。服务端要远端的最后状态、对方给不给 ir 也问 Router（`FarLast`、`Gives`）。
- 仍按会话问的：身份和权限（文件链接、`ir cp`、Link 应用的 agent 是不是这个会话的、提问算谁的）、远端文件的读法（经 `FileRead` 分块取，不做缩略图，也不在 B 的磁盘上按 A 的路径找）、远端会话进出频道（A 那边 `Close`，本机归档）、频道里 agent 的名字（`channel.Service.Far`，名字在 A）、升级步骤。
- `Remote` 每个方法一行，转成一次调用；A 那边 `sessions.Serve` 按方法名（反射）调自己的 `Sessions`。新加一个方法不用改两边的转发代码。
- 连接：A 在 Link 连上后拨 B 的 `GET /v1/internal/link/sessions`（应用 TOKEN、`X-Iridium-Machine`），一条 WebSocket，两边各每 30 秒 ping 一次，B 向 A 读状态（`State`）时也当即 ping。15 秒内没有 pong 就当断开（`sessions.PongWait`）：关掉连接，等着的调用都回“不在线”，状态用最后一次的（标 `Offline`），A 再拨。回 pong 的对方答得慢，照常等（至多 30 秒）。消息按 32 KB 一帧写（`FileRead`、`UploadPart` 一块 4 MB），ping、pong 夹在帧之间，不等整条消息：websocket 只给它们 5 秒。A 先说 `hello`（它答哪些方法、版本、`gives: [ir]`、`own_ids`、`node`）；B 发 `sub`（它在看的会话），紧接着自己的 `hello`（`takes`、`node`，`name` 是 B 自己的名字；A 按 Link 记在内存里，每次连上重说，`irAt.Name`）；之后 B→A 是调用 `{id, m, a}`，A→B 是回答 `{id, r|e}` 和推送 `{s, notice|state|draft}`。错误按种类（找不到、不在线、拒绝……）在 B 还原成同样的错误。调用可另带可选字段 `holders`（字符串数组，如 `["Alpha/kim"]`）：目标节点逐人判断，不把多人的权限拼起来；空数组直接拒绝；未带此字段时按 `who` 判断（两者都为空且未受限时按旧节点迁入的 `<对方>/*` 默认行）。
- 版本（kumo，2026-12-09；2026-12-11 只看 `wire`）：两边的会话连接要同一个版本（`wire`），不按发版号说。`hello` 带连接的版本（`wire`，现在是 1：叫起的 Ir 的话随调用的字段走，`inputs.md`“跨 Ir”），没有或低于本机的、A 在 B 的 `hello` 之前收到调用（之前只能有 `sub`）、30 秒内没收到，都当场断开（`sessions.ErrPeerOld`，WebSocket 关闭原因以它开头，写着要升级和两边的连接版本；被拒的一边读成 `sessions.ErrHereOld`），不降级接着用。被拒后 A 照样重连，但间隔照常翻倍到每分钟一次（2026-12-11：原来连上就重置成 1 秒，被拒也算连上，两边日志每秒各一行）；同一个原因两边日志各只记一次，原因变了或连上过才再记；版本够的 `hello` 必然带节点 ID 和 `ir`，不另查。对方在线、会话接口没连上时，B 的加成员菜单写“对方版本过旧”。`hello` 还带自己的发布版本（`version`，只给人看、给“同步更新”用，不拿来判断）；两边按对方的应用记下它和被拒的情形（`Server.stood`：对方旧是 `peer`，本机旧是 `here`，再连上就清掉），在 `api.App` 的 `version`、`old` 里：设置里 Link 那一行和它的页写“对方版本过旧”或“本机版本过旧”，页里一行“版本”；这台的 agent 资料卡的节点行后面也写；叫它没叫到时频道里写“#n 未送达 X：对方 Iridium 版本过旧”（`channel.Event.Reason` 是 `peer_old` 或 `here_old`，由 `sessions.Remote` 离线时的错误带出）。`hello` 带自己的节点 ID（`node`）：收到的一方这条 Link 的应用 ID 不是它时，把应用改名成它（`RenameApp`，节点 ID 已被别的应用占着就不改、记一行、断开），断开重连，按旧 ID 留在内存里的一律丢掉重读（见 `node.md`“身份”）。
- A 只答它替 B 跑的会话（`driven:` 记录）和 A 自己加进 B 频道的会话（`joined:`，见“加入”），别的一律“找不到”。B 能调的是频道里的人对 agent 做的事：读、发、停、答、选模型和思考强度、文件（`sessions.PeerMay`）。B 发来的话在 A 记作来自 B（下面“用量”），agent 看到的标签仍是 `[link]`。
- 审批模式、规则、命令行、名字（见“Link 互信”）：同改模型，都在 `PeerMay` 里，B 按自己的规则判（访客的模式、命令行只给非访客），A 照办。命令行的 run 在 B 叫 `<会话>~<A 的 run>`，`Router` 按它把读、停（`ShellRead`、`ShellStop`）交回 A。审批请求（`AskApproval`）不转：它是 agent 自己在 A 上问的（`ir` 的 confirm 不经 B）。
- 资料（人设、头像）在跑它的那台，同名字：读 `Sessions.Card`（人设、头像、`faceInfo` 层级及 `faceGlyph`）、`Face(ctx, id, size...)`（可变长参数传 `[]string{"large"}` 取 512px 大图，旧节点忽略多传参数并回 128px），改 `PatchAgent`（人设、头像；头像由改的一方做好 128px 小图与 512px `large` 大图，不再带 `model` 连带写模型默认）。B 不存它的资料：成员卡、头像（地址的 `v` 是状态的 `face`）、存为模板或外观都读 A 的；头像取回后和对方的其他头像一样存在 `nodeface:` 下，版本变了再取，A 断开时给存着的。0.2.123 之前 B 存过的（`c:<ID>` 下的资料、头像、记忆，`far:<ID>` 的会话）由升级步骤 `0.2.123-far-cards` 全部删掉。`<节点>/<会话>` 那种（对方频道里对方自己的 agent）不经这里，经节点转给对方（见“对方 agent 的操作”）。
- 归档（远端和本地一样，kumo，2026-12-08，#3681；按所属频道统一收口）：新版节点间在所属频道 `?archive=1` 走 `ArchiveFromHome` 由运行节点复核后全局归档并推送 `ownerArchived: true`，对端把成员从全部频道移入各自的“归档”名单；旧版运行节点（未宣告 `"ownership"`）照旧走 `Sessions.Archive` 与 `Close`，由频道节点按本机记录判断所属频道。远端已归档且仍在“归档”名单里的会话保留 `far:`、`far-state:`，找回时先查权限再 `Open{resume, only}` 让 A 接着跑（A 在 `Close` 时记下 `drove:<ID>`）。
- B 调 `Open{login, channel, new}` 在 A 上新建共享的 Agent。入口节点按调用者权限读取跨节点卡片。模板和头像来源无需与 A 直连。A 按本机规则检查模型与共享目录、分配名字和颜色。移出频道调 `Close`。
- B 上的状态：A 推来的状态叠上 B 自己的名字、分组、所在频道（颜色是 A 的）；`Machine` 是那个应用。A 不在线时用最后一次存下的状态（`far-state:<ID>`，10 秒最多存一次；启动时读回的也是），标 `Offline`，调用直接报“不在线”。
- 列表里频道的行（2026-12-10，#159）：每个 agent 带它在这个频道的灯（`ChannelAgent.status`：为这个频道干活、等人时亮；不在线、为别的频道干活不亮），侧边栏、组卡和 `GET internal/side` 照它点亮频道；A 跑的那些在 B 没有自己的行，头像也带在这里（状态的 `face`）。A 的状态里带 `workChannel`；回合以 `<iridium:working/>` 结束的（后台进行中）A 不知道是在 B 的哪个频道说的，由 B 记（`sessions.Remote.GoesOn`），加在 A 的状态上：只在 B 亮，A 自己的界面不亮；断线时不亮，重连后 A 的进程没换、记录没往前走才接着亮；显示的东西变了 B 才重排列表。别的节点的频道的行照样画它的 agent 的头像和灯：头像经那个节点取（`nodeFaceURL`），那边没给的按会话经那个节点取。
- 文件：B 的页面打开这个会话里的文件时经 `FileRead` 从 A 分块取（每块至多 4 MB，同共享文件夹的 `FolderRead`），大小同本机。A 是旧版（没有 `FileRead`）：对方版本过旧，取不到。
- 附件（kumo，2026-12-08）：B 把带附件的话交给 A 跑的 agent 时（整条给的附件：叫它的那条和它之前同一人的几条；`relay.GiveFiles`，命令也走这里），先经 `UploadPart` 分块（每块至多 4 MB）把每个文件传进 A 上这个会话的上传目录（同 A 页面上的上传：`.iridium/uploads`），话里写 A 的路径。B 的路径从不给 A 的 agent。大小同本机的上传（`uploads.maxFile`，默认 2 GB）。传不过去的（过大、A 不在线、A 太旧、失败）写成 `[附件] 名字（未传到本机：原因）`。
- 按路径嵌的文件（2026-12-22，`api.md`“按路径嵌文件”）：A 跑的 agent 说 `![说明](/路径)`，A 建自己的链接，告诉 B 的话里已是 `ir:<A 的 id>`（`Peer.Embed`；转给 B 的 `message.create` 同样，`embedBody`），B 收到时经 `FileRead` 取来建自己的（`embedFor`）。A 重启那段时间说完的话没人听见，B 之后从记录里补发时还是路径：B 请 A 建链接（`Peer.EmbedSaid`，只认那个会话记录最后一页里的原话），再照样取来；A 没连上或是旧版，保持路径。旧的 B 不取，显示“文件不可用”。
- 文件链接（2026-12-07）：链接由频道所在的 B 给。A 跑的 agent 在 B 叫起的一轮里 `POST internal/links path=<A 上的路径>`：A 先照常建自己的链接（路径不对、读不了当场报错），再把 `{ref: A 的链接 id}` 经 Link 转给 B（同 `TakesIr` 的转发）；B 经 `FileRead` 从 A 取来复制一份（大小同本机从别的电脑建的链接），给出 B 的 `ir:<id>`，agent 拿到的是这个，写进 B 的频道就显示。B 的握手要带 `TakesLinks`，旧的 B 不带：仍是 A 的链接，B 上显示不出。不在 B 的一轮里（自己起的）是 A 的链接。B 不替 A 的 agent 读路径（400），`ref` 只认 A 转来的。B 上这个会话的文件 id 是 B 自己的链接时在 B 取，不问 A。
- 能用什么（kumo，2026-12-09，#4334：Link 是互信）：跨 Link 干活的 agent 只能用两样：Link 里每台 Iridium 的主机（A 的、B 的，不管是谁的一轮）；发这条话的人（这一轮的人）在他自己那台 Iridium 上能用的电脑，由那边判断。个人电脑不随 Link 成员身份开放，而是按该电脑自己的主人（含已绑定账号）与名单里的 `<节点>/<登录>` 判权。Link 上不记任何登录，没有“主人”一说。主机用本机原有的条件（`agentHere`：在这台跑的 agent，或经 Link 来的；`usesComputer` 的主机一关、`termsAt`、终端、列目录都是它，访客的一轮除外：`hostAgent`）；列的是 B 那边的地点时交 B 判断（`callerAgent`）。
  - 主机：这一轮是那台 Iridium 自己的（没有具体的人，比如它的 agent 自己起的一轮）也一样，那台的人能用的，它的 agent 也能用（`termsAt`，2026-12-11 #1164：之前 `<iridium>` 列出了 `host@<这边>`，一调就 403）。
  - A 的 agent 在 B 叫起的一轮里，它经 A 转来的 `ir` 在 B 算叫它的那个人，同 B 的本机 agent（`actsAs`，同一个 `originOf`）。A 自己起的一轮（后台任务结束、自己定的唤醒）也同本机 agent（`selfBegun`；StarFreedomX，2026-12-14；kumo，2026-12-15）：回应为后台任务挂着的叫起时，算那个叫起所在那一轮的人（A 在这一轮开始的通知里写明回应的是哪一轮，`Notice.Reports`：A 知道任务归谁，B 的任务列表要等那一轮结束后从状态里才知道）；否则接着 B 上一轮的人，频道里有没有访客都一样。这样的一轮没有叫起（自己定的唤醒：ScheduleWakeup、Cron、/loop 都不算任务），A 也把它的 `ir` 交给它为之跑的 B（`calledIr`）。不是 B 给的话开的一轮，或 B 上从没给过它话，算 Link 的应用（`farSelf`）；用量仍记给最后给它话的人。B 上它照本机 agent 解析名字（`placeRef`）：B 的主机、B 的电脑（这一轮的人的，`usesComputer`）、B 连的节点。
  - A 这边名字只在 `placeRef` 一处分，写法同处处（`<电脑>@<节点>`，见 `node.md`“名字”）：`host@<A>` 是 A 的主机，`<电脑>@<A>` 是 A 的电脑（这一轮不是它主人的，`usesComputer` 拒绝，列出能用的）；`host@<B>` 是 B 的主机，`<电脑>@<B>` 是 B 的电脑（`<B>` 是 A 给 B 起的名字或 B 自己的名字；B 自己的名字来自它的 `hello`，交给 B 时一律按它写），交 B 按这一轮的人判断，“没有这台电脑”A 补上能用的（`farPlaces`）。
  - B 的电脑在 A 是一个文件夹（`Server.folder` 里的 `callerFiles`：`folder.Node` 加写），`ir ls`、`ir cp`（两边在 A 拷，同一个拷贝任务）、`POST internal/links`（A 读来建链接，再照“文件链接”交 B）、选文件夹都走它，每次读、写、建目录、查看问 B 的 `files`、`files/stat`、`files/read`、`files/write`、`files/commit`、`files/mkdir`。B 上这几条和 `nodeFiles` 转来的是同一个服务（`folderWire`），统一按 `watchdog`（`checkMachine`）判权（访客回合不再放行 `ir` 读本机文件）。B 的拒绝原样给回（`callerAnswer`），越出文件夹照样出卡给那台电脑的主人。
  - 在 B 叫起的回合里查队友会话或改它的设置，`internal/sessions/<ID>/…` 和会话本身用同一个 ID。A 找不到的裸 ID 交 B 解析并验权。要限定在 A 上查，用 `<A>/<ID>`。中断仍按 B 频道里的名字或 ID 操作。
  - A 上的分流（`farRoute`）：`GET internal/apps` 交 B，名字改成 A 这边的写法；`GET internal/terms` 是 B 的加它在 A 开的；`terms/{id}` 在 A 有就在 A，否则交 B；`ir sh` 点到 B 的交 B（改成 B 那边的名字），别的在 A。
  - GitHub 交 B（2026-12-10，#159；2026-12-18，#649/#652）：`GET internal/github`、`github/token`。GitHub 与权限模型统一，严格跟随当前回合活跃 `turnHolders`：B 按本机代理判断（支持对未在 B 绑定的远端或已 `binds` 持有人发起 1 跳 `GET internal/link/github` / `PeerGitHub` 回查），令牌经 Link 回到 A，交给 agent 的 git、gh，A 不存；确认 0 个绑定回 204 仍用 A 机器自己的登录，回查离线/超时/拒绝回 503（不静默回落），≥2 个未指明 `IR_GITHUB_USER` 回 409 列候选，全部撤权回 403。B 没连上时拒绝，不用 A 的。代理经 `ir sh host@<对方>` 打开的主机终端同样注入 `ghenv`，并沿该终端的 Link 回调回源到叫起回合的节点取令牌（对方不存，0 绑定仍用对方机器自己的登录）。秘密是实例的（`docs/api.md`“凭据”），不交 B：命令在 A 跑，用 A 的，同本机。
  - 本机的一轮里（不是别的 Iridium 叫起的），对方主机的终端同本机的：`ir sh host@<对方>`（`POST internal/terms/run`）、页面的 shell（`POST internal/terms`）在 `termComputer` 认出是 Link 上另一台的主机（`placeNode`），经这边连到对方的那条 Link 原样转去（`nodeTermSend`，同频道那些路由的 `nodeSend`），对方照自己主机的条件判断（`termsAt`），终端开在对方。算谁：同 `nodeSend` 的每条路由（`linkLogin`）：人是他在对方的登录 `<这边的应用>/<登录>`，agent 通常用它自己的登录 `<这边的应用>/agent:<会话>`，同它在对方频道里说话。对方认得它是 agent（`agentAsks` 判断 Link 应用的 `agent:` 登录）。如果这个会话正是对方替这边跑的，回到对方时用这边叫起该回合的登录。主机终端里再运行 `ir` 也遵循这条规则（见 `term.md`“谁能用”）。对方开的终端在这边的 ID 是 `<对方的应用>/<ID>`，同对方的频道和会话（`remoteID` 一处认；回答里的 `term`、`id`、`computer` 由 `termHere` 改写），`terms/{id}` 和它下面的读、输入、置顶、停按这个 ID 转去；页面的连接（`…/ws`）是这边接页面、再经同一条 Link 连对方的 `…/ws`，两头的消息互相转（`nodeTermSocket`）。shell 和页面的连接只给人，agent 两边都拒绝，话同本机。`GET internal/terms` 只列本机的，不等任何一台对方；调用者在一台对方主机上开的另问 `GET internal/terms?node=<对方>`（`nodeTermList`：对方的 `?mine`，至多等 3 秒；Link 没连上的不问，回 409），ID、`computer` 同上。`ir sh` 的列表先出本机的，再向每台连着的对方各问一次，谁先答先出。这边的访客和访客一轮里的 agent 在这边挡住（`readsShared`）。对方的电脑（`<电脑>@<对方>`）按对方该电脑自己的主人（含已绑定账号）与名单里的 `<节点>/<登录>` 判权，不随 Link 成员身份开放。
  - 告诉它：一轮开始时 A 的话里列这一轮的人在 B 能用的电脑和 B 的主机（`farComputersFor`）。这份列表随调用来：B 每次 `SendAs` 的 `Call.computers`（`callComputers`：主机在前、名字为空，再是这个人的电脑，各带系统、是否离线），A 记在这次调用上（`route.Call.Computers`，只在内存），按 B 自己的名字写出。回合里 agent 自己问的（`GET internal/apps`、`ir sh`、拒绝里列能用的 `farPlaces`）当场问 B，随它的请求结束。B 给频道的话带文件夹组，写全（`/@ir/<电脑>@<B>/`、`/@ir/host@<B>/`，`<B>` 是 B 自己的名字，A 也认；`farHome.folder`）。
- 额度、用量：B 页面上这个 agent 的额度条经 `Quota`、按住或右键打开的用量经 `Usage`（`GET usage?session=<ID>`）都向 A 要；A 答它替 B 跑的那些会话的用量，不含 A 自己的（kumo，2026-12-06：用量原先总是 B 这台的）；A 自己加进 B 频道的会话，只答 B 叫起的那几回合（`via` 是 B 的行，`UsageAsk.ir` 由 A 的 `Serve` 填）。A 答的行的 ID 两边一样（B 的人就是 `<B>/<登录>`），名字和头像地址是 A 的；B 收到后（`farUsage`，挂在 `sessions.Remote.UsageHere`）：B 自己的身份（`<B>/…`）的行，名字、头像、`via` 同 B 自己的用量；其余的名字照 A 给的，头像经 A 取（`nodeFaceURL`，同远端频道的头像）（2026-12-10：B 的页面上这些人原先只有首字母）。向 A 要用量（`Usage`、`PeerUsage`）都带看的人的时差（`UsageAsk.Offset`，秒：页面带的 `offset`，没带是 B 现在的），A 按这个固定时差分日、分小时；跨夏令时切换的日子差一小时（连着的节点在中日，没有夏令时）。
- 频道的用量（#1255）：A 把 B 叫起的一轮记成替 B 那个频道干的，频道写成 `<B 在 A 这边的叫法>/<频道 ID>`（B 是 A 的应用就是应用 ID，单向的是 `link:<Link ID>`，同 `driven:`；`TurnFor` 从这条输入的叫起取，`linkWhose`）。B 查自己频道的用量（`?channel=`；按频道分的要 `scope=used&by=channel`）时也问各个 Link（`PeerUsage` 带 `UsageAsk.channel`，或 `by: "channel"`）：A 只答 B 的人的、B 的频道的，频道 ID 换回 B 的，行的 `node` 是 A；B 带 `node=` 时只问那一台。A 在 hello 的 `gives` 里说 `channelusage`，没说的（老的，会把 B 的全部用量都答回来）不问，记在 `missing`。之前记下的这些回合没有频道，不算进任何频道，不补。

### 同步更新（kumo #765、#771、#798，2026-12-11；取代当天的单向“跟随升级”）

设置里一个 Link 的页（这边连出去的那条，或只是连进来的那个 Iridium 的应用页）有一个“同步更新”开关，默认关。配对本来就是双向互信，所以一个开关管两边：打开后两边互相跟，哪边先升到更新的已发布版本，另一边自己跟上。

- 改：`PUT internal/apps/{节点}/sync {on}`，这边不是访客的人或主机（`panelOnly` 的同一判断）。这边先以自己（Link 的 TOKEN，不借谁的登录）请对方把它那一半改好（对方收到时调用方就是那个节点自己，只改自己、不再转回来），对方答应了这边再存。这边是被连的一方、没有自己连过去的 Link（单向）时，经对方拨来的会话连接请它改（`sessions.Peer.PeerSync`），同样只改它自己那一半。打开时对方没连上：两边都不改，回 409 `node_offline`，页面提示“节点离线”；关闭时对方没连上：只关这边。存在各自的配置 `update.sync`（节点 ID 的列表）；开关的状态只看这边的，不显示对方的。
- 装：点“更新并重启”后，本机选定已发布的新版本，就并行通知启用了同步更新的在线节点。对方也为本机开启了同步更新才会接受通知，收到后立即检查，无需等待本机下载或重启。离线节点重连时仍通过会话连接的 `hello` 获取版本。更新器从通知和 `hello` 的版本中，选择发布时间最晚且比本机版本新的那一版。对方只说版本号，不给程序；本机从自己的更新源按标签取，能走补丁就走补丁，校验，下好就装（kumo #1227：不等没人用，同那边有人点了“更新”一样照样重启；Beta 更新自己找到的仍等 5 分钟没人用），先试运行，起不来就换回原来的。连不上 GitHub、下载失败：记一行日志，下一分钟再查，不等 10 分钟。
- 只升不降：两边的版本都要在 GitHub 上发布过，对方的发布时间晚于本机的才装；正式版、beta 都跟，Beta 更新关着也跟。自己编的（没发布）两边都不跟、不覆盖。要迁移数据库的版本只提示，不自己装。
- 那条 Link 删了，列表里它那一项不起作用。对方版本一变（它重启后的 `hello`）、这边打开开关，当场就去查（`Updater.Poke`）。本机旧到被对方拒绝时也知道对方的版本：B 拒绝 A 之前照样先发自己的 `hello`。
- 当天先做过单向的“跟随升级”（配置 `update.follow`，一个节点）：含义不同（只这边跟、没问过对方），不转过来，读配置时丢掉（`config.legacy`），用的人重新点一下“同步更新”。

### 加入（kumo #168，2026-12-11）

A 上已有的会话可通过两种方式加入 B 的频道：一是由 A 上的会话经 Link 用裸 ID 把自己或同频道队友加入 B 的共享频道（`POST internal/channels/<B>/<频道>/members session=<自己>`，A 照常转给 B；写明节点时仅限 B 已持有且调用者可见可用的会话，其余一律拒绝并提示从 B 拉入）；二是在 B 上直接按 `GET internal/sessions?node=<A>` 列出 A 已开放种类的既有会话，再由 B 自己的人或其在 B 叫起的 agent 用 `POST internal/channels/<频道>/members` 传 `{node, session}` 或 `session=<A>/<会话>` 拉入。

- B：认出是 Link 上的 agent 把自己或同运行节点且同属当前频道的队友加进来（频道在共享的组里），记成 `far:<会话>`（同 B 让 A 开的会话），成员 `<B>/agent:<会话>`，之后照本地成员叫醒、拼上下文，经会话接口驱动，回写同 B 让 A 开的 agent。不另加路由、参数。
- A：按会话记下各远端节点的持有关系（`held:<会话>/<B>`，并在值里记明是替远端新建还是 A 本机自有会话）。多个节点可平等持有同一会话；仅替远端新建且不在 A 本机频道里的会话不进 A 自己的侧栏列表，A 本机自有会话（含侧栏独立会话）照常显示。
- 离开：同本机 `DELETE …/members/self`（或指定同节点队友成员 ID）。某台节点上它不在任何频道后通知 A 结束持有：若是 A 本机自有会话，只删该节点的持有记录、绝不停进程；若是替远端新建的会话，仅当没有任何远端节点持有它且它也不在 A 本机任何频道里时才停掉进程。不是为该频道新建的成员照旧只能“移出”、不能从该频道归档（`channels.md`“移出”）。
- 只给 B 它的那几回合：会话是 A 的，A 自己的频道也叫它。回合归谁只有一处定义：拿了叫起的归那个叫起的 Iridium；它自己起的、没有回合在跑时，若不在 A 本机频道里则归持有它的远端节点（多台持有时归最后叫起它的那一台），其余归 A。A 只把 B 的回合的通知和边写边显示推给 B，会话本身的（压缩、重启、模型）照推；状态里的提问、排队只留 B 的；用量见“用量”，提问见“审批归谁”。会话接口只向当前持有该会话的节点开放。
- 记录和停：加入以后 B 的人能读它的完整记录、能停它正在跑的回合（A 自己的也算），同本机频道的成员（#4276：不为 Link 另设防线）。
- 还是两个 ID（`node.md`“身份”）：B 叫起的一轮里它的 `ir` 转给 B，是 `<B>/agent:<会话>`；A 自己的一轮里它往 B 的频道说话经 A 转，是 `<A>/agent:<会话>`。下一轮“运行节点唯一驱动”再统一。
- 持有它的那台也能把它加进来（规则二，kumo #760、#780，2026-12-11）：不在 A 本机任何频道里、由远端节点 B 持有的会话，在 B 叫起的一轮里可把自己或同运行节点且同属该频道的队友加进 A 连着的另一台 C 的共享频道（同一回合里也能退出来）；除此之外 B 的这一轮经 A 去读、改 C 的别的一律拒；A 本机频道自己的会话（哪怕也加入了 B 的频道）B 拿不走，也加不进 C。

### 排队（2026-12-11）

- 一个会话的回合只接同一台 Iridium 的叫起（`relay.Joins`，回合归谁见“加入”）：本机的回合里（A 自己的会话自己起的也算本机的），B 的叫起等这一回合结束，排在队里，结束后另起一回合；B 的回合里，本机频道的叫起同样排队。同一台的照旧插进当前回合（`event-joined-from`）；没有回合在跑就直接起一个。B 的页面上就是现有的“排队”（`Queued`）。
- 代价：A 的会话在干一个长活，B 的 @ 要等它干完。原生里别的频道的叫起会插进来，跨 Iridium 不插：插进去的话，这一回合剩下的话会写进另一台的频道。

### 审批归谁（kumo，2026-12-08）

审批只给叫醒那一回合的人，不给 A 的登录。

- A：B 经会话接口发来的话，回合记作 B 的那个人的（`<B>/<Who>`，同用量；`localSessions.SendAs` 的 `linkOrigin`）。重启后 agent 自己起的回合，算最后一个调用的人（`selfBegun`），不落到开会话的主机上。
- A 把每个提问是谁的回合带给 B：状态、提问通知里的 `Ask.For`，是 B 的 `Who`（`linkPeer.AskFor`）；不是 B 的人的为空。
- B：`askOriginOf` 先看 `Ask.For`；`GET internal/approvals` 也列 B 上远端会话的提问（`Router.FarStates`，不在线的不列），只给那个人。答走会话接口到 A。
- A 上这样的提问不进任何人的“需要你”（`theirsThere`），也不弹审批。
- A 自己加进 B 频道的会话（见“加入”）：A 自己那几回合的提问不给 B（状态、通知里都没有），B 答它一律“找不到”。
- 名字：审批、“需要你”里写 agent 的名字（`channel.Shown`），不写会话标题；频道成员的会话（本机频道里的，或替别的 Iridium 跑的）标题就是 agent 的名字（`Manager.SetMemberTitle`），不再是第一条输入。

### 用量（kumo，2026-12-06）

A 替 B 跑的会话花的是 A 的额度，算在 B 名下，不算 A 自己的，也不显示成“已删除”。

- B 每次调用带上这一轮算谁的（`session.Call` 的 `Who`、`Name`：B 上这一轮的来源，和 B 自己的用量一样按 `Owner` 算）。没有人的输入起的调用（脚本、订阅、Iridium 自己告诉 agent 的话）也带：B 按 `Owner` 算这个会话现在算谁的（`farCaller`，挂在 `sessions.Remote.Caller`）。A 把输入记作来自 B（`linkPeer.whose`：B 在 A 是应用就是那个应用，否则 `link:<连接ID>`），登录是 `Who`；名字存在 A 的 `usagename:<B>/<Who>`。
- 头像（kumo，2026-12-06）：调用还带 `Face`，是 `Who` 在 B 的头像地址（B 自己的路径，带 `?v=` 版本；没有头像为空）。A 换了版本才经 Link 取一次（`link.Manager.Image`，后台），存成登录 `<B>/<Who>` 的头像（`login:<B>/<Who>`，同应用登录的头像，`GET apps/{B}/logins/{Who}/avatar`），记下取自哪个地址（`usageface:<B>/<Who>`）；B 说没有了就删掉。
- 用量行：`via` 是 B，`terminal` 是 `<B>/<Who>`。调用没说是谁（B 上算不出是谁）：算给这个会话上一次说了是谁的那个调用的人；从来没有说过才只记 B。A 的 `driven:` 记录说这个会话替谁跑，`Owner` 先看它：agent 自己起的一轮同样算给最后一个调用的人。
- 用量页“来源”里 B 和 Bot 一样单独一组（头像 `PeerFace`），下面是 B 上调用它的各人，各用自己在 B 的头像。
- 本机使用（#162）：连着别的 Iridium 时，用量页左上角是一个只切换节点的下拉（本机与各 Link 节点；选 Link 节点时查 `GET usage?peer=<节点>`，离线标已断开、禁选，从该节点会话打开时仍保留当前项）；本机视图下图表右上角单独放「本机使用 | 本机 Agent」切换（`Pills`，与口径、图表切换键同尺寸；本机使用是这台的人、Bot 的登录、Iridium 自己用的，在哪跑都算，默认且选过的记在本机；本机 Agent 是在这台跑的回合，谁的都算）。首页 7 天用量同本机使用。本机 Agent 按来源分组。本机使用先列各执行节点的合计，点节点可展开各登录的用量，右键或长按节点可单看它的模型用量。额度按执行节点列出本机和在线节点已共享的 agent。点选用户或节点时可继续查看全部额度，按 Harness 图标可筛选 agent。对端其他调用只计入灰色的“其他”。本机使用是 `GET usage?scope=used`：这台的行去掉记给别的节点的（`ownUsage`），加上每个连着的 Iridium 答的（`Peer.PeerUsage`：对方的 `usage?app=<这台>`，不分会话，问的是谁按这条 Link 认，不看 `ir`；只看部分人时带上这些人的 ID（`Only`），由对方筛；同上经 `farUsage` 命名，`machine` 空的写成对方）。没连上或 3 秒没答的不算进去，列在 `missing`，节点列表末尾灰显一行标「已断开 未计入」（仅超时则标「未计入」）。
- 0.2.111 之前记成 `link` 的行由升级步骤 `0.2.111-usage-link` 改成 B（按会话的 `driven:`；记录已没了且 A 只连着一个 Iridium 时算它的），调用的人当时没记，只算 B。

### 旧会话迁移（v0.2.108 之前的 `link` 种类会话）

- 升级步骤（`internal/upgrade`，加载会话之前，`server.BeforeLoad`）一次做完：种类 `link` 的托管会话记成 `far:<ID>`（标 `Pending`，最后的状态只有种类）；不知道是哪个 Iridium 的（没有 `link:<ID>`）什么都不记。都停掉 holder，目录挪到 `<状态>/released/<ID>`。A 下次连上时 B 调 `Open{resume: ID, only: true}`，A 接着用它原来那个会话。
- 有些旧会话 B 的 ID 和 A 的不一样（A 当年另建的；0.2.120 及以前 A 每次调用都把 B 的 ID 换成自己的，`Peer.Alias`，0.2.121 删了）。A 那边改不了（Claude、pi、dsh 的记录按 Iridium 的会话 ID 命名，在 agent 自己的目录里），所以改 B：
  - B 的升级步骤 `0.2.121-far-ids`（`server/upgrade.go`）把每条 `far:` 记成 `Pending`；A 下次连上时 B 逐个 `Open{resume: B 的 ID, only: true}`。
  - A 收到的是它 `drives:` 里记着的 B 的 ID 时，答自己的会话 ID，`driven:` 也改成自己的 ID（`linkPeer.Open`，只在这里查 `drives:`）。
  - B 收到的 ID 和自己的不同：一个事务里把数据库里所有写着旧 ID 的地方换成新的（`store.RenameSession`：每张表的每个文本列，含 `far:`、`far-state:`、频道成员 `<A>/agent:<ID>`、名字、名片和头像 `c:<ID>`、名字分组颜色顺序、消息的作者、`data`、`ref`、正文，搜索索引重建），再改路由（`farRenamed`）。新 ID 已被占用时整个不改，留着 `Pending` 下次再问，日志里写原因。
  - 0.2.120 及以前的 A 总是原样答 B 的 ID：B 看 `hello.own_ids`，没有就不问，一直留 `Pending`，等 A 升级。
  - 之后两边同一个 ID，往返不再换。

## 复活（kumo，2026-12-05；`internal/revive`，所有实例升级后整个删掉）

12-04 以前，B 可以把 Agent 放到接入的电脑上跑（执行端）；之后不行了。如果那台电脑上现在跑着一个 Iridium（A），并且 A 和 B 之间有 Link，这些会话就原地改成 A 的：会话 ID、频道成员、名字、头像、频道里的历史都不变。

- A 连 B 时带头 `X-Iridium-Machine`（`machineid.Hash()`）。B 找出当年在机器标识相同的电脑上跑过、种类在这条 Link 的共享里（登录名等于种类，如 `claude`）的会话，记成 `far:<ID>`（`Pending`），本机这份放开（`Manager.Release`），随后 `Open{resume}`（`server/revive.go`）。
- A 只在这个会话的托管目录确实在“替 B 跑过”的执行端目录里（`<join 状态>/<B 的主机>/holds/iridium-hold-<ID>-*`，`revive.RanFor`）时接上本机这个会话，所以 B 不能点名接走 A 的其他会话。接上后它不在 A 的侧边栏里。

### 镜像（v0.2.108 之前，已删）

之前 A 为 B 的每个频道建一个镜像频道，agent 的话经 `satori/applive.go` 实时写回 B。代码已删（v0.2.109）：0.2.108 之前的 Iridium 连过来，带 `_data.writing`、`_data.ask` 的 `message.create` 一律 400，不当成普通消息。B 上已有的这种消息（`_data.far`）照 agent 的话画；A 上的镜像频道留着，是普通频道，`links.json` 不再记哪些是镜像。

## 归属同步接口（`GivesOwnership = "ownership"`）

- 会话连接握手宣告 `"ownership"` 能力后，频道节点在重连时串行发送 `SyncOwnership`（首包双向重置序号与版本基准，缺席会话清除对端在席位置），变更时发送 `SyncSession`（携带该会话本节点完整频道与可恢复名单快照）。
- 运行节点通过 `Msg.Ownership` 推送裁剪后的 `OwnershipPush`（仅含对端所属及共享给对端的频道，其余只给总数 `otherChannelsCount` 与 `hasOtherActive`）；会话在运行节点被全局归档时附带 `ownerArchived: true`，对端将成员从所有频道移入各自“归档”名单。
- 从远端所属频道执行 `?archive=1` 整个归档时，频道节点经 `ArchiveFromHome` 把 `{session, channel, expectedRev, allowShared, byAgent, holderNonGuest}` 发给运行节点做权威复核（`allowShared` 按该频道的 `nonGuestAt` 计算，含共享了该频道且有 Bash 权限的 Link 登录）（版本或所属频道变化返回 `409`，多频道无权限返回 `403`，运行节点写库失败返回 `500` 且频道节点不移出）。
- 跨节点 `/clear` 经 `ClearSession` 发往运行节点执行，保持 `held:`、`created_by` 与所属频道衔接（已有对话历史时生成新会话并把频道席位、昵称、头像、来源一并迁移）。
