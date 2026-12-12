# Link（服务端之间的连接）

一台机器上的 agent 只由那台机器自己的 Iridium 驱动：会话、审批、模型、用量、额度都归它（kumo，2026-12-04）。别的 Iridium 要用它：它的 Iridium（A）以 Satori 应用的身份连**出去**到那个 Iridium（B），agent 在 B 的频道里是成员。一条连接是单向的；配对一次建两条，两边互为对方的应用（见“双向”，kumo，2026-12-05）。实现在 `internal/link`，server 侧的接线和路由在 `internal/server/links.go`。

## 配置（A 上）

- 一条连接：B 的地址、A 的应用在 B 的 TOKEN、提供哪些 agent（`offered`）。存在 A 的状态目录 `links.json`（0600）；TOKEN 不从任何接口给出，也不打印，A 显示的文字里按凭据打码（`[secret:LINK_<ID>]`）。
- 路由：`GET`、`POST /v1/internal/serverlinks`，`POST /v1/internal/serverlinks/{id}/pair`，`DELETE /v1/internal/serverlinks/{id}`。只有主机或非访客的网页登录本人（同公网入口），agent 的 `ir` 和应用都不行。同一份列表也在 `GET /v1/internal/apps` 的 `links` 里（给能建的人），变了走 hub 的 `terminals`。
- `POST {url, offered: [{login, agent, cwd?}], name?, as?, token?}`：`name` 是 B 在这里叫什么（见“名字”）。每项是 A 的应用在 B 的一个登录，背后是 A 的一种 agent（`claude`、`codex`…）；登录的 ID 和名字就是种类，每种一个，给的 `login` 不用（kumo，2026-12-07：以前另起名字的 Fable、角色名、Claude 和 claude 在 B 是同一个 claude 的几份）。0.2.114 起：A 读出以前存下的共享时按种类合并；B 不认另一个 Iridium 不是种类名的登录（422 `bad_login`），升级时删掉以前留下的这类登录，连同它们和已删应用留在频道里的成员；删掉应用或登录时，它们也离开所有频道。只提供 agent 种类，不提供角色（kumo，2026-12-06：角色只是开会话的快捷方式）：`role` 不认，只给它没给 `agent` 的 400；以前存下的角色项读出时去掉。B 可以按 A 的角色在 A 开会话，同本地：角色的种类要在共享里（见“会话接口”的“新建”）。不是某个会话：B 的频道成员要比 A 的任何一个会话活得久。
- 列表里每项带连接是否在线、每个登录在 B 的状态（`ok`、`pending` 等 B 的人批准）、配对的状态。删掉一条：断开、连同 TOKEN 忘掉，B 在这里的应用一起删掉（没有别的连接用它时；它的 TOKEN 作废，B 连回来的那条也断了），名字空出来，再连同一个 B 不会撞上自己留下的应用（kumo，2026-12-06）。

## 建立

- 不抄 TOKEN（kumo，2026-12-04）：`POST` 不带 `token` 就是配对。A 向 B 的 `POST /v1/internal/pair` 申请（名字 `as`，不给时是 A 的公网地址的主机名，没有公网地址用机器名；类型 `iridium`；`logins` 是要提供的登录；`node` 是 A 的节点 ID），B 回配对码；A 的列表里这条 `pairing: "pending"`、`code` 是配对码。B 的人在“请求”里看到同一个码和带来的登录，允许一次：应用建好（ID 是 A 的节点 ID；这个节点已是这里的应用时沿用它，只换 TOKEN，登录留着，名字不再查重）、这些登录一并批准，A 轮询（2 秒一次）拿到 TOKEN 和 B 的节点 ID（`PairState.node`）存下，接着连；B 在 A 这里的应用 ID 就是这个节点 ID。
- 配对请求的 `request`（凭它取 TOKEN）只存在 `links.json`，不从接口给出；A 重启后接着问。
- 没成：`pairing` 是 `denied`（B 拒绝）、`expired`（10 分钟没人管）或 `refused`（B 不收，`error` 是原因，如名字不合法）。停在那里，`POST …/{id}/pair` 再申请一次（新的码）。B 连不上、待批太多时自己退避重试，`pairing: "asking"`。
- B 上已有这个名字（同一个 A 再配一次也一样）：B 当即回 409 `name_taken`，不出卡；A 的这条是 `refused`（`refusal: "name_taken"`），列表里写“east 在对方已被占用”；详情里改“在对方的名字”再点重试（`POST …/{id}/pair {as}`），按新名字申请（kumo，2026-12-06）。
- 带 `token` 的照旧：B 上手工建一个应用（设置 › 应用 › 新建），把 TOKEN 给 A；这时每个登录第一次说话（`login.get`）在 B 是新登录，`login_pending`，B 的人各批准一次。
- 界面：A 的设置 › Link › 新建，填地址、名字（可不填）、在对方的名字（`as`，可不填，提示是本服务器自己的名字 `Apps.ownName`）、勾要提供的 agent 种类；这条连接是 Link 组里的一行（配对码、已连接、已拒绝…），B 在 A 上的那个应用不另占一行。

## 双向

配对一次，两边各有一条连到对方的连接（kumo，2026-12-05）。每条都是普通的 Satori 连接，互不依赖。

1. A 的配对请求带 `back`：A 自己的公网地址（`public.origin`；没有就不带。2026-12-11 M3 起没有地址也双向：B 那条连接没有地址，由 A 经两台之间的连接连入，见“连接”）。
2. B 的人在请求卡片上勾“提供给对方的 Agent”，点允许：`POST internal/needs/{id} {allow, offered}`。不勾就是不提供，只有 A → B 一条。
3. A 取 TOKEN 时（`GET /v1/internal/pair/{request}`）同时拿到 `back`：B 要提供过来的登录。A 把 B 做成自己这里的一个应用（已有的换新 TOKEN）、批准这些登录，再用刚拿到的 TOKEN 调 B 的 `POST /v1/internal/pair/back {token}`，把 B 在 A 这里的 TOKEN 交过去。
4. B 收到后建自己的连接：地址是配对请求里的 `back`（没有就空着：页面写“对方连入”，B 不拨它，B 对 A 的请求都走两台之间的连接，`link.CheckBack`），提供的是第 2 步勾的。B 上原来连到这个应用的连接被换掉。
- B 记着“欠 A 一条回连”只在内存里，10 分钟；A 交不过去（B 连不上）下次拨号再交，B 说没有这回事（B 重启过）就算了，剩单向。
- 页面上两边各是 Link 组里的一行，对方在这里的那个应用不另占一行。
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
只管对方替这边跑的会话（已有），加：开会话带目录（在共享组的文件夹里）、文件（列目录、读、在不在，范围同上）。

已做（2026-12-08）：`sessions.PeerFolders`（`Folders`、`FolderList`、`FolderStat`、`FolderRead`，每次至多 4 MB）在 `PeerCalls` 里；`Open.New.Cwd`。答的一边按这条 Link 当下的 `groups` 查一次（`Server.linkShares`），问的一边当一个地方（`folder.Node`，见 `docs/node.md`“目标”）。对方是旧版（没有这些方法）就当断开。Link 默认自由，不为 Link 另设防线（kumo #4276，2026-12-09）：共享的文件夹同本机的。为此（2026-12-09）加 `FolderWritePart`（分块写新文件，每块至多 4 MB，最后一块答写完）、`FolderMkdir`；点开头的名字照给；组的文件夹在那边电脑上的也给（`<电脑>@<节点>:<路径>`，见 `node.md`“目标”）。对方是旧版：写回“版本过旧”。

### 模块和依赖注入
- `internal/link`：连接（配对、拨号、事件流、按登录调对方的 HTTP）。给 server 一个 `Client`：按登录调对方的 Satori 方法、收事件、注册登录。
- `internal/satori`：可选后端 `Forwarder`（取代 `Sharer`），`<节点>/<ID>` 交给它；server 实现：节点 → 那条 Link 的 `Client`。
- 一个用户是谁只问一个口：`satori.Users.UserOf(id)`（名字、头像、`is_bot`、`_data {node, agent, runs}`），server 实现（应用唯一的登录按应用名；节点应用的登录按它的资料）。Satori 不认 Link 的 ID 写法；`Peers.Peer(应用)` 只管对方 Iridium 这个应用怎么收事件、读自己登录的 ID。
- 网页同理：对方的 agent 走这边的组件，传能做什么（见“谁”）。
- server：`linkPeer`（会话连接上对方调这边）只管会话、开会话、文件；权限表加“Link 应用的登录 = 共享的组”。
- `place`：名字查到节点时，文件调用走会话连接（`placeRef`、`Server.folder`）。

### 对外接口
- Satori：`channel_id`、`guild_id` 可以是 `<节点>/<ID>`；用户 ID 照上面改写，`_data.node`。
- 删：`internal/shared/*`、`Shared`/`SharedPage`/`SharedSay` 等类型、`ReadShared`/`SharedFile`/`SayShared` 调用、共享窗口。

### 第一步（已做，2026-12-08）
- 审批：`gate.Config.LoginApproved(应用)`，server 注入，是 Link 节点的应用就答是；`withLogin` 见到这样的新登录直接加上、放行（照常发 `login-added`）。别的审批不变。
- `internal/link.Client`（`*Manager` 实现，server 里是 `Server.linkc`，测试可换）：`Of(应用)`、`Online`、`Self`（这边在对方的应用 ID，读 `GET me`）、`Call(节点, 登录, 方法, body)`、`Register`、`OnEvent`。`Call` 前先注册：资料（名字、头像、agent 的种类和跑的是什么）变了才再注册（`login.get`，再 `PUT /v1/internal/me/logins/{登录}/profile {name, avatar, agent, runs}`）；body 加 `_data.for {id, name}`。
- 对方（答的一边）：入口（`linkEntry`）：2026-12-09 起没有 Link 专有的方法名单和改删限制，同本地的非访客（见“Link 互信”）；`_data.for` 记在 `linkfor:<成员>`（最新一条）。说话照外来应用的登录记，用登录自己的名字，撞了也不加后缀；agent 的登录（`agent:…`，应用里的登录名）带 `_data.seen` 做发送检查。`_data.for`（这一回合替谁）写全写 `<节点>/<登录>`，只认对方节点下的。用量里只写登录名，节点由头像角标标出。
- 这边（问的一边）：`satori.Forwarder`，`<节点>/<ID>` 交给它，访客拒绝；对方断开回 409 `offline`。事件经 `Service.Put` 进事件流（不带对方的序号，这边自己编）。远端的用户、频道、组带 `_data.node`（节点应用 ID）；断开时列记着的行，频道、组的 `_data.offline` 为真。

### 第二步（已做，2026-12-08）
- 共享窗口删了：`GET/POST internal/shared…`、会话连接上的 `Shared`/`ReadShared`/`SharedFile`、`api.Shared*`、网页的 `shared.tsx`。远端频道在侧栏（`guild.list`、`channel.list` 里带 `_data.node` 的行，空闲时先取、远端事件后再取），点开是普通的频道页，ID `<节点>/<ID>`；消息、发送、表情、成员都走转发的 Satori。加成员、脚本这些本机才有的不显示（附件见“附件”）。
- 头像：对方给的头像地址（它自己的路径）改写成 `GET internal/nodes/{节点}/avatar?src=<路径>&v=<版本>`，经 Link 取（`link.Client.Image`，只取头像的路径），存在这边（`nodeface:` 头像），版本变了再取；断开时给存着的。远端频道、agent 的头像走原来的 `GET internal/channels/{<节点>/<ID>}/avatar`，同样经节点取。
- 文件：远端话里的 `ir:<ID>` 改写成 `ir:<节点>/<ID>`；`GET internal/sessions/{<节点>/<频道>}/files/{<节点>/<ID>}`（`/thumb`、`/info`）经 Link 原样取（`link.Client.Fetch`，带 Range）。对方那边：另一个 Iridium 的登录读文件，只给共享频道里读得到的话写到的链接（`lookupAs` 的 `namedIn`），别的一律“找不到”。
- 已读：这边的人的已读本来就在 `channel_reads`（按 `<节点>/<ID>`）；agent 读到哪也记在那里（成员 `<节点>/agent:<会话>`，原来只在内存），重启后发送检查照旧。
- 表情：对方的人和 agent 同这边的非访客（2026-12-09 起，见“Link 互信”）。
- 叫醒（2026-12-11 改，见“加入”）：这边的 agent 要在远端频道干活，先把自己加进去，成为那边的成员，由那边照本地成员叫醒、经会话接口驱动。原来那边的 `<at>` 经事件在这边叫醒、回合里的话经 `message.create` 发回去的做法（`relay.DeliverThere`、`remoteWake`、`wakeSent`、`Remoter.SayThere`）删了，“只有人的话叫醒，agent 的不算”跟着删：成员之间互相 @ 照频道所在那台的规矩叫醒，跳数由那台的 `relay.Chain` 按会话记。
- 往对方去的调用里，话中的 `<at id>`、`user_id` 改成对方的写法（`<节点>/<ID>` → `<ID>`，这边的 → `<这边的应用>/<ID>`）；对方给另一个 Iridium 的 `<at>` 不再去掉应用前缀（同用户 ID）。
- 还没做：列表要翻完本机的频道才到远端的，远端未读不进标签页标题的数。

### 附件（2026-12-08）
- 发：远端频道的输入框照常能附文件（选、贴、拖）。网页照本地的分块上传：`POST internal/sessions/{<节点>/<频道>}/uploads`、`PUT/GET/DELETE internal/uploads/{<节点>/<ID>}`、`…/complete`，这边经 Link（`link.Client.Send`，以这个人的登录）原样转到对方，任务和文件都在对方，大小上限是对方的；回答里的 ID、频道、文件的 `ref` 加 `<节点>/`，对方的路径不给（链接的照旧 `ir:<节点>/<ID>`）。`message.create` 的 `_data.attachments` 里 `<节点>/<ref>` 去掉节点再转过去。
- 给 A 跑的 agent 的附件：见“会话接口”的“附件”（经 `UploadPart` 传到 A）。
- 这边的文件写进远端的话里（`server/linkuploads.go`）：话里这边的 `ir:` 链接、这边会话的 `_data.attachments`、`_data.paths`（只有本机 socket 上的 `ir`）先各传到对方那个频道，换成对方的附件随话发出；Markdown 图片从字里去掉，链接留字，光秃秃的链接写成文件名。
- 对方（答的一边）：另一个 Iridium 的登录发的话可以带附件，只认这个频道里上传的（`ref`），不认文件链接；可以只有附件没有字。
- 读：对方的话带的附件（Satori `<img|video|audio|file src="internal:…">`）这边加上 `node="<节点>"`、去掉对方的路径；网页按 `<节点>/<ref>` 走 `GET internal/sessions/{<节点>/<频道>}/files/{<节点>/<ref>}`（`/thumb`、`/info`），和 `ir:` 链接一样经节点取。对方只给共享频道里看得到的话带着的附件（`carriedIn`：按那条话的文件归属的会话找；按路径附的是文件链接，话带着它也认，不必写在字里），没发出去的上传、别的频道的一律“找不到”。

### 谁（kumo，2026-12-08：对方的 Kaede 在这边画成了人）
- 网页读一个 ID 是谁只在一处（`web/src/who.ts`），按 ID 本身（`docs/node.md`“身份”）：第一段是节点，其后是 agent（`agent:<会话>`）、命令（`script:`）、Bot 的登录（再有一段）或人。
- 对方的 agent 和这边的一样画：自己的头像和名字、一个回合的几条在一个头下、每条带它的工作行。头像是对方给的（`_data.agent` 是种类，没有头像时画种类的标志），带节点角标；按下是它的卡（名字、跑的是什么、灯和状态、节点、提及、上下文）。会话在对方：这边不请求任何以它本地会话 ID 为参数的接口，读的、做的都以 `<节点>/<会话>` 经节点（见“对方 agent 的操作”）。
- 状态、额度（kumo，2026-12-08：远端和本地一样）：`GET internal/sessions/{<节点>/<会话>}`、`…/quota` 这边经 Link 原样转给对方（`linkc.Fetch`，`nodeSession`），状态的 ID 改成 `<节点>/<会话>`、`node` 是节点，地方（目录、电脑、工作频道）不给。对方（`nonGuestAt`）只答这条 Link 共享的组里频道的 agent 成员（同 `linkRecord`），状态是全的（2026-12-09 起；之前是频道访客看到的那份 `guestView`），别的一律“没有这个会话”；停、改模型等见“对方 agent 的操作”。网页把它当本地的状态放在 `session:<节点>/<会话>`（`chats.ts` `nodeStateAhead`）：远端频道第一屏连成员一起取各 agent 的状态和额度，指到它的头像再取，它说话后 1.5 秒再取一次（灯）。于是头像的灯、卡上的状态、消息头模型名后的上下文环和额度条、成员列表里的上下文环和本地一样画；上下文窗口读它的记录（`block.list`），没有“给了它什么”（对方的）。额度条右键与弹窗底部「用量」打开本节点在该对端的用量（`GET /v1/internal/usage?session=<节点>/<会话>`，经 `PeerUsage` 查询，仅管理者可见，不泄露对端无关用户）。
- 节点角标（kumo，2026-12-08）：节点自己的头像；没有就是节点名字的第一个字母，底色按节点 ID 定色相（`PeerFace`），不画 Ir 标（每个节点都是 Iridium，Ir 标分不出是哪个）；指上去是节点的名字。Link 列表、用量、频道顶栏里节点的脸同样。
- 工作行能展开（kumo，2026-12-08）：和本地一样读它的记录（`block.list`、`block.get`），ID 写 `<节点>/<会话>`（`who.ts` `recordID`；能做什么是 `CAN_NODE`）。这边按 `<节点>/…` 转给对方（`satori.Forwarder`，以这个人在对方的登录）；对方入口（`linkRecordEntry`）只给这条 Link 共享的组里频道的 agent 成员的记录（清过的会话按现在的会话查），只读，打码同别的会话的读者；别的会话一律“没有这个会话”，对方的人 `block.outline` 也给（2026-12-09）；回答经 `nodeIDs` 改写。对方是旧版、读不到：工作行照消息说的画（几步、多久），不展开。
- 网页里不另写一套（kumo，2026-12-08：依赖注入，复用驱动器）：对方的 agent 和这边的是同一个 `AgentFace`、`AgentCard`、`WorkLine`，传入能做什么（`who.ts` `Can`，`canOf` 按 `localSession` 判断），对方的是对方给这个人的（`CAN_NODE`）；右键菜单和本地同一个（`Items`），数据在 `session:<节点>/<会话>`。远端频道的成员里对方的 agent 是 agent 的行，人是人的行（`usePeople`）。对方的人带对方给的名字和头像，和这边的人一样画。
- 服务端：这边节点应用的登录做作者、放表情的人、成员时（对方的人 `<节点>/<登录>`，对方的 agent `<节点>/agent:<会话>`），名字、头像是登录的（对方注册时给的资料），带 `_data.node`；对方的 agent 是 bot（`is_bot`），`_data.agent` 是种类、`_data.runs` 是跑的是什么（`Opus 5.5 High`），都是登录的资料，存在登录上（`logins.agent`、`runs`；0.2.121 之前记在旁边 `linkagent:`，升级 `0.2.121-link-kinds` 挪过来），变了对方再注册。
- 对方的人以自己的名字注册（`Tag`），不是来的应用的名字（以前网页的登录在对方叫 `ir_web`）；名字改了再注册，那边的登录跟着改名，旧消息照登录现在的名字显示。替它跑的会话的调用带着这个人的名字（`Call.Name`），也给那边的登录改名；0.2.122 的升级把以前留下、叫 `ir_web` 的登录改成调用记下的名字（没有记下的不动）。
- 事件是谁做的看那条消息的作者（ID，照用户改写）；事件里的 `by` 只有 0.2.118 之前的行有，是名字。`linkfor:`（这一调用替谁干）每次调用都变，是用量的事，不是登录的资料，不挪。
- 事件的话（`@Claude 加入了频道`、`@Claude 改名为 @Kaede`）给应用时，里面的名字是事件的成员（`member`），按 ID 写成 `<at>`，不按名字找（对方提供的登录也叫 claude）。对方的回答里，表情的人、事件说到的成员（`member`、`added`、`removed`）同样改写；这边自己的登录回来不带 `_data.node`。

### 对方 agent 的操作（kumo，2026-12-08：远端和本地一样）
- 规则一（kumo #760、#823、#827，2026-12-11：可见即可用）：频道共享给了对方的 Link，对方的人在这个频道里就是非访客，同这边的人一样往里加：加 agent（这边连着的别的节点的也行，`memberAdd` 按 `nonGuestAt`，不走访客的限制）、设频道里的人（`PUT …/people`，加 Bot）；对方叫起的本机 agent 回合在共享组里的本机频道同样按 `nonGuestAt` 判（`joinsAny`），可自己加入并管理，未共享的照旧拒绝。对方页面的 `+` 照这边的样子画：`GET internal/apps?channel=<这边>/<频道>` 转到这边，拿这边的 Bot 和 Link（Link 带 `shares`、`far`；这个频道不共享给它就照旧只给访客那份）；切到这边连着的节点 C，读它的种类、角色、人设、模型选项带 `channel` 和 `node=<C>`，这边以自己（主机）的身份去 C 读（那是 C 给这边的，不是谁私有的；对方的人在 C 也没有登录），头像经两层改写（`nodes/<这边>/avatar?src=/v1/internal/nodes/<C>/avatar?src=…`，`nodeFacePath` 认这一层，`src` 一路带过去；节点的头像对方的人也能读）。加 C 的 agent 是这边自己经它连 C 的那条 Link 开（`farMember`），不是对方经这边去第三台。
- 远端频道和它的 agent 上做的事，就是这个人在对方以自己的登录做的，权限由对方定：对方把 Link 上的登录（人的、agent 的）在共享的组里当非访客（`nonGuestAt`，见“Link 互信”；之前当访客）。对方拒绝时这边原样回对方的错误（401 改 403），网页照本地报错。
- 这边转发（`nodeSend`，以 `linkLogin`，查询和正文里的 ID 经 `nodeIDs` 改写，头像经 `nodeFaceURL`）：
  - `internal/sessions/{<节点>/<会话>}` 的 PATCH 和 `/…` 的一切（`nodeSessionAct`；状态、额度、文件、上传另走）；`internal/members/{<节点>/agent:<会话>}` 的 GET、PATCH（agent 资料，`nodeMember`）；
  - `internal/channels/{<节点>/<频道>}`：`members`（读、加 agent、`on` 叫醒、移出、`?archive=1` 移出并归档）、`archived/{成员}`（找回）、`profile` 和 PATCH（频道资料）、`avatar`（PUT、DELETE）、`scripts`（读；改、跑照转，对方不给访客）；
  - `agents`、`roles`、`personas`、`agents/{种类}/choices` 带 `?channel=<节点>/<频道>`：对方有的种类、角色、模型，加 agent 从这里挑，会话在对方建。`agents`、`roles`、`personas` 也可带 `?node=<节点>`（这边频道的 + 里那个节点的页），转法相同。
- Satori：`channel.update`（改名、置顶、颜色、归档、列表里的位置 `order`）本来就按 `channel_id` 转发，对方让 Link 上的人调，按非访客判（2026-12-09 起：能归档、能挪组）。`channel.create` 带 `guild_id: <节点>/<组>` 同样转发，对方建在这条 Link 共享的组里，目录是组的目录或其下（`guestChannel`），可写 `people`，agent 可用不问人的模式；回来的 ID 是 `<节点>/<ID>`。`message.create` 带 `_data.members`（空频道的卡片）对方拉人（`bringIn`）。
- 命令（`/compact` 等）：远端频道里人的 `message.create` 在对方照本地命令给 agent（`relay.Command`），不写成消息。
- 提问、按钮（`internal/button`，含 UltraCode 这类附加键 `att:`）：正文带 `channel_id: <节点>/<频道>` 时经节点在对方按，ID 是对方的。
- 存为角色在这边：读对方的状态和成员卡（名字、人设、头像），存成这边的角色。
- 编辑 agent 资料（#3681：远端菜单漏了编辑资料）：同本地的编辑资料（`CAN_NODE.edit`），ID 写 `<节点>/<会话>`（`who.ts` `agentOfRecord` 换成成员 ID）。资料 `internal/members/{<节点>/agent:<会话>}`、唤醒（频道成员）、记忆（`internal/memory?session=<节点>/<会话>`，`nodeForward`）、存为角色都转给对方，对方给共享频道里的 agent（`itselfOrLinked`、`ownMemory`）。上下文在卡上，菜单里没有（同本地）。
- 网页：和本地同一套组件。远端组的 +（建频道，`newChannelThere`，建完再读一次远端的行；节点断开时按不下）、远端频道行在组里拖动排序（`order`，组里按 `order` 排，同本地）、频道行菜单（归档、收藏、置顶、免打扰、改名、颜色）、顶栏 + 和 ⋯ 的添加 Agent（非访客同本地显示目标节点的 Iridium / Bot / 各 Link 页签，切 Bot 用目标节点前缀，切 Link 页签带 `channel` 和 `node` 读角色与模型）、标题双击改名、频道卡的编辑资料、成员列表（+、已归档的找回、命令）、空频道的卡片（对方的角色和种类，不给编辑角色卡）、唤醒里的应用页（按成员行的应用分组）、上下文窗口的“给了它什么”。数据先取（指到、空闲时），对方的种类、角色、apps（含其 Link 角色与模型）、频道资料同样。

### Link 互信
- 电脑只有一条限制：只在它的人（主人和共享给的登录）起的回合里用（kumo #4726）。
- 默认放开（kumo #3011，2026-12-08；#4276）：本地能做的，经 Link 一样能做，以这个人转过去，由对方照常的规则定。共享的东西对方的人都能用；访客没有 Link 功能（这边 `readsShared` 挡：主机、非访客、它们回合里的 agent，和对方叫起的回合里的 agent）。没有服务器主人。
- 这边（B）：`nodeSession`、`nodeFile`、头像、`nodeSend`、上传对这边的 agent 和 `Forward` 一样放行（`readsShared`），以它的登录 `agent:<会话>` 转过去。
- 没共享的频道（2026-12-11，kumo #895、#900）：对方的人和 agent 问这边一个没共享给它的频道，拒绝里写明“这个频道没共享给你那边的 Link，或者没有这个频道”（`errNotShared`，两种不分，不透露私密频道在不在），不再是访客那句。
- 只走一跳（2026-12-11）：别的 Iridium 的人、它叫起的回合，经这边的 Link 去第三台一律拒，原因写明“不能经本机的 Link 去第三台”（`errThirdHop`），不和访客的拒绝（`errSharedGuest`）混在一起。别的 Iridium 叫起的回合里，agent 的 `ir` 按路径和 Satori 请求体里的 ID 判断它在哪（`idAtOf`，路径 `pathIDAt` 与 Satori `routeSatori` 共用同一解析；Satori 看 `channel_id`、`_data.channel_id` 和带节点前缀的 `guild_id`，裸 `guild_id` 照旧给叫起的那台）：`<本机>/<ID>` 去前缀后在本机处理，`<节点>/<ID>` 是这边连着的节点的留在这边处理，本机有的在本机处理，都不是才交给叫起的那台（`upload.create` 从 query 的 `channel_id` 走同一 `idAtOf` 判断，不解析 multipart；旧 `ir` 没带 query 时仍转给叫起的那台）。
- 对方（A）：Link 上的登录（人的；agent 的算它在 B 为之干活的人）在共享的组里的频道和其中的 agent 上算非访客（`nonGuestAt`，一处判断）：Satori 的方法都能调（撤回、改同本地，`reaction.delete` 别人的、`reaction.clear`、`user.get`、`channel.delete`、`block.outline`），能撤回排队的命令；状态是全的（提问、队列、任务），`rules`、`recheck`、不问人的模式、agent 资料、命令行（`sessions/{id}/shell`、`shell/{run}`；B 那边 run 写 `<节点>/<run>`，`nodeForward`，在 `sessionGuard` 里转，处理函数不分远近）和终端都照本地非访客的规则。共享之外照旧看不到。入口不再有 Link 专有的方法名单、只改删自己的话、只删自己的表情：改话只改自己的，同本地（`amend`）。
- 对方 agent 说的话叫起的回合算它在 B 为之干活的人（`_data.for`，`<B>/<人>`），不算 agent 的登录；`linkLogin` 的 `for` 对应用的登录写 `<应用>/<登录>`，不并成应用。
- 一个会话的 Agent 身份只能是 `<跑它的节点>/agent:<会话>`：入口（`withLogin`）拒绝另一台 Iridium 以本机 `s.m` 自己跑的会话的 `agent:<会话>` 登录进来且不建登录（403 `errOwnAgent`）；发出方（`linkLogin`）转发到跑该会话的那台节点时不再用 `agent:<会话>`，改以回合替跑的人转过去；升级步骤 `0.2.125-own-agent-logins` 将全库残留的此类 ID 改回 `<本机>/agent:<会话>` 并删除登录。
- 还留着：加 agent 只能是对方这台的新 agent、在频道的文件夹（`guestMember`），或者对方的 agent 把它自己加进来（见“加入”）；新频道的目录在共享组的目录下：这是共享的边界，不是访客的限制。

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

- 存在共享的一方（A）：`links.json` 里这条 Link 的 `groups`，默认空，什么都不共享。建 Link、允许对方配对（`NeedAnswer.groups`，给回连）时可选；之后在 Link 详情的“共享”里改（`PATCH internal/serverlinks/{id} {groups}`），当即生效。选择器和访客的文件夹组是同一个（只有组，没有单个频道）。
- 由 A 把关：B 以这边应用的登录调 A 的 Satori（见“重新设计”），A 在入口按这条 Link 当下的 `groups` 答。下面几条是第二步以前经会话连接的做法（已删），规则照旧：
  - `Shared()` → `api.Shared`：共享的组（ID、名字）和组里没归档的频道（ID、名字、种类、时间；不带目录，不带别的会话 ID）。
  - `ReadShared(频道, before)` → `api.SharedPage`：这个频道（ID，或共享的频道里唯一的开头）的一页消息（人和 agent 说的话，不含事件、提问、在写的），凭据的值打码；`id` 是频道完整的 ID。频道不在共享的组里：和没有一样，“找不到”。
  - 每条消息带上它的话里写到的文件链接（`files`，`ir:<id>`，和回复的 `Files` 一样）。`SharedFile(频道, 链接)` → 文件本身（至多 `sessions.MaxFile`）：只给共享的频道里、B 读得到的消息写到的链接；没写到、频道没共享、链接不存在，都是“找不到”。A 别的文件 B 一个也拿不到（kumo，2026-12-07：共享频道里的图打不开）。
  - `SayShared(频道, SharedSay)` → `SharedSaid`：B 的人或 agent 在这个频道说一句（见下）。
- 没共享的组 B 看不到，也不知道有：不列，读它的频道和读不存在的频道是同一个错误。A 版本太旧就当没共享。
- 谁能读（B）：主机、非访客的网页登录，和它们回合里的 agent（`ir api help shared`），读到的一样；访客、应用、访客回合里的 agent 不能。
- 说话（kumo，2026-12-07：共享的组也能说话，不另设开关）：能读的就能说，Satori `message.create`，`channel_id` 写 `<节点>/<频道>`。B 填上说话的是谁（人：登录和名字；agent：登录 `agent:<会话>`、它的名字和种类），A 照外来应用的登录那样记下：作者是它的 ID `<B>/<登录>`，名字“<名字> · <B 在 A 叫什么>”，原文照存不打码；话里的 @ 照人的话叫起 A 频道里的 agent，回合算在 B 的这个登录名下。B 的 agent 把自己加进 A 的频道后，同 A 的成员叫醒（见“加入”）。
- 发送检查（同 `docs/channels.md`）：B 记着每个 agent 读到每个共享频道的哪一条（读最新一页时记下，存在 `channel_reads`，重启不丢），说话时带过去（`seen`）；A 数那之后别人说的话（人的话和 agent 的回答、用 `ir` 发的话，不数进度行；同 `relay.Weighs`），超过 `relay.BehindMax` 条或有一条点了它的名字，就不发，回 409 `behind`，`missed` 是这些话（最多一页），B 记作已读，再说就能发。发出时没读的几条也随回答给它。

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

## 还没做

- 界面上改一条连接提供的 agent（现在删了重建）。共享的文件夹组可以改。
- 共享的频道只给消息，不给里面 agent 的会话记录；A 的人 @ B 的人还不提醒（B 的 agent 加进来后 @ 它叫醒它，见“加入”）。

## v0.2.98（kumo，2026-12-05）

- 配对一律双向：两边什么都不共享也各建一条连接；同地址重连替换旧连接、认回旧应用。
- 名字不用网址：这台在对方那里叫建 Link 的人的名字，对方在这里叫点允许的人的名字（`PairState.name`）；没有人名（本机窗口、`ir`）时用机器名。
- 界面：设置里 Link 一行只放 Iridium，Bot 在“应用”一行；共享哪些 Agent 的那一栏标题是「共享」，每行打勾，默认不勾；请求详情页也有这一栏；频道 + 面板顶上每个连上的 Iridium 一个标签，下面直接是它共享的 Agent。

## 连接（kumo #988，2026-12-11；`internal/link/peer.go`、`server/linkpeer.go`）

两台之间只要一条连接：一条 WebSocket（`GET internal/link/peer`，拨的一方用对方给它的 TOKEN），上面跑 `hashicorp/yamux` 的流，每条流就是一条普通的 HTTP 连接，两边都能开。对方开过来的流交给这边和 TCP 一样的核心（`gate.Wrap` 起那一串）处理，没带 TOKEN 的算那条 Link 的应用（`gate.AsApp`，只在进程里设，请求带什么都设不了它）。

- 一对节点任何时候只用一条：有一条通着（不管谁拨的）就不拨，等它断了再拨，失败了照常翻倍等到 30 秒。两边同时拨上来，两边都留节点 ID 小的那一方拨的那条，另一条收掉；同一方又拨上来的换掉它自己那条。
- 配对请求和建立 WebSocket 用公网地址。配对后的请求和反向 TOKEN 交接只走这条连接，对方没有公网地址也一样。连接断开后请求返回 `ErrOffline`，不会直连。对方没有 `internal/link/peer`（404）时显示离线，每分钟重试一次。
- 侧栏、节点列表和 `api.App.Online` 都按这条连接判定在线。连接恢复后，事件流和会话连接会重新拨入，无需等待退避。

## 会话接口（kumo 2026-12-05 定，v0.2.108）

别的 Iridium 的 agent 加进频道，和本机的 agent 是同一种成员：频道所在的 Iridium（下称 B）里成员 ID 是 `<A>/agent:<会话ID>`，唤醒、消息、上下文拼装都用本机那一套。名字在跑它的 A（kumo，2026-12-06）：A 的状态带 `agentName`（`SessionState`），B 显示，不存；B 的人改它的名字、颜色经会话接口在 A 改（`Sessions.PatchAgent`），颜色同样只存在 A、状态里带；它的 `PATCH internal/self` 在 A 办，不转给 B。它在 B 的频道里的名字（成员的 `nick`）是 B 的：撞名时 B 给它加 `-2`，B 的人和它自己都能在 B 改（`channels.md`“称呼”）；A 推来的状态里名字变了，B 在各频道重新排名字，成员和资料卡重读。会话本身只在跑它的那台（下称 A）：进程、记录、规则、用量都在 A。B 上没有这个会话的目录，也没有它的进程。

接在 `sessions.Sessions` 这一层（`internal/sessions`）：B 的服务端、频道、页面、Satori 只认这个接口。

- `sessions.Router` 是唯一判断本地还是远端的地方：按会话 ID，记在 B 的 `far:<ID>`（哪个应用、哪个登录）里的交给那个应用的 `Remote`，其余交给本机 `session.Manager`。
- 调用方不再各自问“是不是远端”，差别放在两个实现里（依赖注入，kumo，2026-12-08）：relay 按 Router 的回答给每个会话一个 `home`（`relay/home.go`）：`ownHome` 记账、说 Iridium 的话、记提示、给文件夹组、文件照这边的路径；`farHome` 这些都由 A 做，B 只给事件，频道的话写明是哪个 Iridium，文件传到 A（`relay.GiveFiles`）。服务端要远端的最后状态、对方给不给 ir 也问 Router（`FarLast`、`Gives`）。
- 仍按会话问的：身份和权限（文件链接、`ir cp`、Link 应用的 agent 是不是这个会话的、提问算谁的）、远端文件的读法（经 `FileRead` 分块取，不做缩略图，也不在 B 的磁盘上按 A 的路径找）、远端会话进出频道（A 那边 `Close`，本机归档）、频道里 agent 的名字（`channel.Service.Far`，名字在 A）、升级步骤。
- `Remote` 每个方法一行，转成一次调用；A 那边 `sessions.Serve` 按方法名（反射）调自己的 `Sessions`。新加一个方法不用改两边的转发代码。
- 连接：A 在 Link 连上后拨 B 的 `GET /v1/internal/link/sessions`（应用 TOKEN、`X-Iridium-Machine`），一条 WebSocket，两边各每 30 秒 ping 一次，B 向 A 读状态（`State`）时也当即 ping。5 秒内没有 pong 就当断开（`sessions.PongWait`）：关掉连接，等着的调用都回“不在线”，状态用最后一次的（标 `Offline`），A 再拨。回 pong 的对方答得慢，照常等（至多 30 秒）。消息按 32 KB 一帧写（`FileRead`、`UploadPart` 一块 4 MB），ping、pong 夹在帧之间，不等整条消息：websocket 只给它们 5 秒。A 先说 `hello`（它答哪些方法、版本、`gives: [ir]`、`own_ids`、`node`）；B 发 `sub`（它在看的会话），紧接着自己的 `hello`（`takes`、`node`，`name` 是 B 自己的名字；A 按 Link 记在内存里，每次连上重说，`irAt.Name`）；之后 B→A 是调用 `{id, m, a}`，A→B 是回答 `{id, r|e}` 和推送 `{s, notice|state|draft}`。错误按种类（找不到、不在线、拒绝……）在 B 还原成同样的错误。
- 版本（kumo，2026-12-09；2026-12-11 只看 `wire`）：两边的会话连接要同一个版本（`wire`），不按发版号说。`hello` 带连接的版本（`wire`，现在是 1：叫起的 Ir 的话随调用的字段走，`inputs.md`“跨 Ir”），没有或低于本机的、A 在 B 的 `hello` 之前收到调用（之前只能有 `sub`）、30 秒内没收到，都当场断开（`sessions.ErrPeerOld`，WebSocket 关闭原因以它开头，写着要升级和两边的连接版本；被拒的一边读成 `sessions.ErrHereOld`），不降级接着用。被拒后 A 照样重连，但间隔照常翻倍到每分钟一次（2026-12-11：原来连上就重置成 1 秒，被拒也算连上，两边日志每秒各一行）；同一个原因两边日志各只记一次，原因变了或连上过才再记；版本够的 `hello` 必然带节点 ID 和 `ir`，不另查。对方在线、会话接口没连上时，B 的加成员菜单写“对方版本过旧”。`hello` 还带自己的发布版本（`version`，只给人看、给“同步更新”用，不拿来判断）；两边按对方的应用记下它和被拒的情形（`Server.stood`：对方旧是 `peer`，本机旧是 `here`，再连上就清掉），在 `api.App` 的 `version`、`old` 里：设置里 Link 那一行和它的页写“对方版本过旧”或“本机版本过旧”，页里一行“版本”；这台的 agent 资料卡的节点行后面也写；叫它没叫到时频道里写“#n 未送达 X：对方 Iridium 版本过旧”（`channel.Event.Reason` 是 `peer_old` 或 `here_old`，由 `sessions.Remote` 离线时的错误带出）。`hello` 带自己的节点 ID（`node`）：收到的一方这条 Link 的应用 ID 不是它时，把应用改名成它（`RenameApp`，节点 ID 已被别的应用占着就不改、记一行、断开），断开重连，按旧 ID 留在内存里的一律丢掉重读（见 `node.md`“身份”）。
- A 只答它替 B 跑的会话（`driven:` 记录）和 A 自己加进 B 频道的会话（`joined:`，见“加入”），别的一律“找不到”。B 能调的是频道里的人对 agent 做的事：读、发、停、答、选模型和思考强度、文件（`sessions.PeerMay`）。B 发来的话在 A 记作来自 B（下面“用量”），agent 看到的标签仍是 `[link]`。
- 审批模式、规则、命令行、名字和颜色（见“Link 互信”）：同改模型，都在 `PeerMay` 里，B 按自己的规则判（访客的模式、命令行只给非访客），A 照办。命令行的 run 在 B 叫 `<会话>~<A 的 run>`，`Router` 按它把读、停（`ShellRead`、`ShellStop`）交回 A。审批请求（`AskApproval`）不转：它是 agent 自己在 A 上问的（`ir` 的 confirm 不经 B）。
- 资料（人设、头像、记忆）在跑它的那台，同名字和颜色：读 `Sessions.Card`（人设、头像，不带记忆）、`Face`、`Memories`，改 `PatchAgent`（人设、头像；头像由改的一方做好图，`model` 时也是那个模型的头像），忘掉一条 `ForgetMemory`。B 不存它的资料：成员卡、头像（地址的 `v` 是状态的 `face`）、记忆、存为角色都读 A 的。0.2.123 之前 B 存过的（`c:<ID>` 下的资料、头像、记忆，`far:<ID>` 的会话）由升级步骤 `0.2.123-far-cards` 全部删掉。`<节点>/<会话>` 那种（对方频道里对方自己的 agent）不经这里，经节点转给对方（见“对方 agent 的操作”）。
- 归档（远端和本地一样，kumo，2026-12-08，#3681）：移出并归档时 `Sessions.Archive`，本机是 `ArchiveTree`；远端的在 B 照本机会话的记法标成归档（`shown` 标记，按种类；`farHere` 读它），不在任何频道后照常 `Close`，但 `far:`、`far-state:` 留着：A 那边已不是它的，状态用最后一次的。找回时 B 先照本地查权限，再 `Open{resume, only}` 让 A 接着跑（A 在 `Close` 时记下 `drove:<ID>`，只认原来那个 B）。
- 新建：B 加成员时调 `Open{login, channel, new}`，`new` 是 B 本机加成员时开会话用的同一份 `NewSession`（角色、模型、努力、模式、预设、按键、人设、名字、目录），A 用开自己会话的同一条路（`create`：角色在 A 找，种类须是共享的那种）新建一个会话（不进侧边栏），只换掉 B 那边的东西（种类取共享的；目录须在共享给 B 的组里，没给是共享时定的；B 的会话和组不带）。资料（人设、头像、记忆）在 A，按角色开的照本地抄角色的。头像同 `PatchAgent`：B 做好图（文件在 B 读，相对路径按频道的目录），以 data: URL 放进 `new.avatar`，A 照本地开会话的路存。移出频道调 `Close`。
- B 上的状态：A 推来的状态叠上 B 自己的名字、分组、所在频道（颜色是 A 的）；`Machine` 是那个应用。A 不在线时用最后一次存下的状态（`far-state:<ID>`，10 秒最多存一次；启动时读回的也是），标 `Offline`，调用直接报“不在线”。
- 列表里频道的行（2026-12-10，#159）：每个 agent 带它在这个频道的灯（`ChannelAgent.status`：为这个频道干活、等人时亮；不在线、为别的频道干活不亮），侧边栏、组卡和 `GET internal/side` 照它点亮频道；A 跑的那些在 B 没有自己的行，头像也带在这里（状态的 `face`）。A 的状态里带 `workChannel`；显示的东西变了 B 才重排列表。别的节点的频道的行照样画它的 agent 的头像和灯：头像经那个节点取（`nodeFaceURL`），那边没给的按会话经那个节点取。
- 文件：B 的页面打开这个会话里的文件时经 `FileRead` 从 A 分块取（每块至多 4 MB，同共享文件夹的 `FolderRead`），大小同本机。A 是旧版（没有 `FileRead`）：对方版本过旧，取不到。
- 附件（kumo，2026-12-08）：B 把带附件的话交给 A 跑的 agent 时（整条给的附件：叫它的那条和它之前同一人的几条；`relay.GiveFiles`，命令也走这里），先经 `UploadPart` 分块（每块至多 4 MB）把每个文件传进 A 上这个会话的上传目录（同 A 页面上的上传：`.iridium/uploads`），话里写 A 的路径。B 的路径从不给 A 的 agent。大小同本机的上传（`uploads.maxFile`，默认 2 GB）。传不过去的（过大、A 不在线、A 太旧、失败）写成 `[附件] 名字（未传到本机：原因）`。
- 文件链接（2026-12-07）：链接由频道所在的 B 给。A 跑的 agent 在 B 叫起的一轮里 `POST internal/links path=<A 上的路径>`：A 先照常建自己的链接（路径不对、读不了当场报错），再把 `{ref: A 的链接 id}` 经 Link 转给 B（同 `TakesIr` 的转发）；B 经 `FileRead` 从 A 取来复制一份（大小同本机从别的电脑建的链接），给出 B 的 `ir:<id>`，agent 拿到的是这个，写进 B 的频道就显示。B 的握手要带 `TakesLinks`，旧的 B 不带：仍是 A 的链接，B 上显示不出。不在 B 的一轮里（自己起的）是 A 的链接。B 不替 A 的 agent 读路径（400），`ref` 只认 A 转来的。B 上这个会话的文件 id 是 B 自己的链接时在 B 取，不问 A。
- 能用什么（kumo，2026-12-09，#4334：Link 是互信）：跨 Link 干活的 agent 只能用两样：Link 里每台 Iridium 的主机（A 的、B 的，不管是谁的一轮）；发这条话的人（这一轮的人）在他自己那台 Iridium 上能用的电脑，由那边判断。别的都不行：A 上接入的电脑（A 的登录的）在 B 叫起的一轮里不开放，照旧归各自的主人。Link 上不记任何登录，没有“主人”一说。主机用本机原有的条件（`agentHere`：在这台跑的 agent，或经 Link 来的；`usesComputer` 的主机一关、`termsAt`、终端、列目录都是它，访客的一轮除外：`hostAgent`）；列的是 B 那边的地点时交 B 判断（`callerAgent`）。
  - 主机：这一轮是那台 Iridium 自己的（没有具体的人，比如它的 agent 自己起的一轮）也一样，那台的人能用的，它的 agent 也能用（`termsAt`，2026-12-11 #1164：之前 `<iridium>` 列出了 `host@<这边>`，一调就 403）。
  - A 的 agent 在 B 叫起的一轮里，它经 A 转来的 `ir` 在 B 算叫它的那个人，同 B 的本机 agent（`actsAs`，同一个 `originOf`：远端会话里不是 B 的人给的部分——A 自己起的一轮、混进了不是 B 给的话——算 Link 的应用，`farSelf`；用量仍记给最后给它话的人）。B 上它照本机 agent 解析名字（`placeRef`）：B 的主机、B 的电脑（这一轮的人的，`usesComputer`）、B 连的节点。
  - A 这边名字只在 `placeRef` 一处分，写法同处处（`<电脑>@<节点>`，见 `node.md`“名字”）：`host@<A>` 是 A 的主机，`<电脑>@<A>` 是 A 的电脑（这一轮不是它主人的，`usesComputer` 拒绝，列出能用的）；`host@<B>` 是 B 的主机，`<电脑>@<B>` 是 B 的电脑（`<B>` 是 A 给 B 起的名字或 B 自己的名字；B 自己的名字来自它的 `hello`，交给 B 时一律按它写），交 B 按这一轮的人判断，“没有这台电脑”A 补上能用的（`farPlaces`）。
  - B 的电脑在 A 是一个文件夹（`Server.folder` 里的 `callerFiles`：`folder.Node` 加写），`ir ls`、`ir cp`（两边在 A 拷，同一个拷贝任务）、`POST internal/links`（A 读来建链接，再照“文件链接”交 B）、选文件夹都走它，每次读、写、建目录、查看问 B 的 `files`、`files/stat`、`files/read`、`files/write`、`files/mkdir`。B 上这几条和 `linkPeer` 的读法是同一个服务（`folderWire`），按这一轮的人查；守卫同本机：电脑只看一条，这一轮的人是不是它的人（`usesComputer`），拷贝的几步也给 agent（`agentHere`）。B 的拒绝原样给回（`callerAnswer`），越出文件夹照样出卡给那台电脑的主人。
  - A 上的分流（`farRoute`）：`GET internal/apps` 交 B，名字改成 A 这边的写法；`GET internal/terms` 是 B 的加它在 A 开的；`terms/{id}` 在 A 有就在 A，否则交 B；`ir sh` 点到 B 的交 B（改成 B 那边的名字），别的在 A。
  - GitHub 交 B（2026-12-10，#159）：`GET internal/github`、`github/token`。GitHub 跟着人：B 照本机 agent 判断，令牌是这一轮的人在 B 绑的（非访客的一轮可指名别人的），经 Link 回到 A，交给 agent 的 git、gh，A 不存；B 上没绑的，git、gh 照旧用 A 这台机器自己的登录。B 没连上时拒绝，不用 A 的。秘密是实例的（`docs/api.md`“凭据”），不交 B：命令在 A 跑，用 A 的，同本机。
  - 本机的一轮里（不是别的 Iridium 叫起的），对方主机的终端同本机的：`ir sh host@<对方>`（`POST internal/terms/run`）、页面的 shell（`POST internal/terms`）在 `termComputer` 认出是 Link 上另一台的主机（`placeNode`），经这边连到对方的那条 Link 原样转去（`nodeTermSend`，同频道那些路由的 `nodeSend`），对方照自己主机的条件判断（`termsAt`），终端开在对方。算谁：同 `nodeSend` 的每条路由（`linkLogin`）：人是他在对方的登录 `<这边的应用>/<登录>`，agent 是它自己的登录 `<这边的应用>/agent:<会话>`，同它在对方频道里说话；不管这一轮是谁的（这边的人，或对方的人经 Link 在这边频道里叫起的）。对方认得它是 agent（`agentAsks`：Link 应用的 `agent:` 登录）。对方开的终端在这边的 ID 是 `<对方的应用>/<ID>`，同对方的频道和会话（`remoteID` 一处认；回答里的 `term`、`id`、`computer` 由 `termHere` 改写），`terms/{id}` 和它下面的读、输入、置顶、停按这个 ID 转去；页面的连接（`…/ws`）是这边接页面、再经同一条 Link 连对方的 `…/ws`，两头的消息互相转（`nodeTermSocket`）。shell 和页面的连接只给人，agent 两边都拒绝，话同本机。`GET internal/terms` 只列本机的，不等任何一台对方；调用者在一台对方主机上开的另问 `GET internal/terms?node=<对方>`（`nodeTermList`：对方的 `?mine`，至多等 3 秒；Link 没连上的不问，回 409），ID、`computer` 同上。`ir sh` 的列表先出本机的，再向每台连着的对方各问一次，谁先答先出。这边的访客和访客一轮里的 agent 在这边挡住（`readsShared`）。对方的电脑（`<电脑>@<对方>`）归它的主人，在对方叫起的一轮里用。
  - 告诉它：一轮开始时 A 的话里列这一轮的人在 B 能用的电脑和 B 的主机（`farComputersFor`）。这份列表随调用来：B 每次 `SendAs` 的 `Call.computers`（`callComputers`：主机在前、名字为空，再是这个人的电脑，各带系统、是否离线），A 记在这次调用上（`route.Call.Computers`，只在内存），按 B 自己的名字写出。回合里 agent 自己问的（`GET internal/apps`、`ir sh`、拒绝里列能用的 `farPlaces`）当场问 B，随它的请求结束。B 给频道的话带文件夹组，写全（`<电脑>@<B>:`、`host@<B>:`，`<B>` 是 B 自己的名字，A 也认；`farHome.folder`）。
- 额度、用量：B 页面上这个 agent 的额度条经 `Quota`、按住或右键打开的用量经 `Usage`（`GET usage?session=<ID>`）都向 A 要；A 答它替 B 跑的那些会话的用量，不含 A 自己的（kumo，2026-12-06：用量原先总是 B 这台的）；A 自己加进 B 频道的会话，只答 B 叫起的那几回合（`via` 是 B 的行，`UsageAsk.ir` 由 A 的 `Serve` 填）。A 答的行的 ID 两边一样（B 的人就是 `<B>/<登录>`），名字和头像地址是 A 的；B 收到后（`farUsage`，挂在 `sessions.Remote.UsageHere`）：B 自己的身份（`<B>/…`）的行，名字、头像、`via` 同 B 自己的用量；其余的名字照 A 给的，头像经 A 取（`nodeFaceURL`，同远端频道的头像）（2026-12-10：B 的页面上这些人原先只有首字母）。向 A 要用量（`Usage`、`PeerUsage`）都带看的人的时差（`UsageAsk.Offset`，秒：页面带的 `offset`，没带是 B 现在的），A 按这个固定时差分日、分小时；跨夏令时切换的日子差一小时（连着的节点在中日，没有夏令时）。
- 频道的用量（#1255）：A 把 B 叫起的一轮记成替 B 那个频道干的，频道写成 `<B 在 A 这边的叫法>/<频道 ID>`（B 是 A 的应用就是应用 ID，单向的是 `link:<Link ID>`，同 `driven:`；`TurnFor` 从这条输入的叫起取，`linkWhose`）。B 查自己频道的用量（`?channel=`、`by=channel`）时也问各个 Link（`PeerUsage` 带 `UsageAsk.channel`，或 `by: "channel"`）：A 只答 B 的人的、B 的频道的，频道 ID 换回 B 的，行的 `node` 是 A；B 带 `node=` 时只问那一台。A 在 hello 的 `gives` 里说 `channelusage`，没说的（老的，会把 B 的全部用量都答回来）不问，记在 `missing`。之前记下的这些回合没有频道，不算进任何频道，不补。

### 同步更新（kumo #765、#771、#798，2026-12-11；取代当天的单向“跟随升级”）

设置里一个 Link 的页（这边连出去的那条，或只是连进来的那个 Iridium 的应用页）有一个“同步更新”开关，默认关。配对本来就是双向互信，所以一个开关管两边：打开后两边互相跟，哪边先升到更新的已发布版本，另一边自己跟上。

- 改：`PUT internal/apps/{节点}/sync {on}`，这边不是访客的人或主机（`panelOnly` 的同一判断）。这边先以自己（Link 的 TOKEN，不借谁的登录）请对方把它那一半改好（对方收到时调用方就是那个节点自己，只改自己、不再转回来），对方答应了这边再存。打开时对方没连上：两边都不改，回 409 `node_offline`，页面提示“节点离线”；关闭时对方没连上：只关这边。存在各自的配置 `update.sync`（节点 ID 的列表）；开关的状态只看这边的，不显示对方的。
- 装：点“更新并重启”后，本机选定已发布的新版本，就并行通知启用了同步更新的在线节点。对方也为本机开启了同步更新才会接受通知，收到后立即检查，无需等待本机下载或重启。离线节点重连时仍通过会话连接的 `hello` 获取版本。更新器从通知和 `hello` 的版本中，选择发布时间最晚且比本机版本新的那一版。对方只说版本号，不给程序；本机从自己的更新源按标签取，能走补丁就走补丁，校验，下好就装（kumo #1227：不等没人用，同那边有人点了“更新”一样照样重启；Beta 更新自己找到的仍等 5 分钟没人用），先试运行，起不来就换回原来的。连不上 GitHub、下载失败：记一行日志，下一分钟再查，不等 10 分钟。
- 只升不降：两边的版本都要在 GitHub 上发布过，对方的发布时间晚于本机的才装；正式版、beta 都跟，Beta 更新关着也跟。自己编的（没发布）两边都不跟、不覆盖。要迁移数据库的版本只提示，不自己装。
- 那条 Link 删了，列表里它那一项不起作用。对方版本一变（它重启后的 `hello`）、这边打开开关，当场就去查（`Updater.Poke`）。本机旧到被对方拒绝时也知道对方的版本：B 拒绝 A 之前照样先发自己的 `hello`。
- 当天先做过单向的“跟随升级”（配置 `update.follow`，一个节点）：含义不同（只这边跟、没问过对方），不转过来，读配置时丢掉（`config.legacy`），用的人重新点一下“同步更新”。

### 加入（kumo #168，2026-12-11）

A 上已有的会话（A 自己的 agent）把自己加进 B 共享给 A 的频道，同本机的 agent 加入：`POST internal/channels/<B>/<频道>/members session=<自己>`，A 照常转给 B（`nodeMembersAt`）。

- B：认出是 Link 上的 agent 把自己加进来（`joinsItself`：调用的登录 `agent:<会话>` 就是 `session`，频道在共享的组里），记成 `far:<会话>`（同 B 让 A 开的会话），成员 `<B>/agent:<会话>`，之后照本地成员叫醒、拼上下文，经会话接口驱动（`sessions.Router` → `Remote.SendAs`），回写同 B 让 A 开的 agent。只放开把自己加进来，不另加路由、参数。
- A：转之前记下 B 可以驱动它（`joined:<B>/<会话>`，B 读它的状态时已在；B 拒绝了就删）。这只是 A 的同意，不是成员表，不拿来列、显示。会话接口上 A 除了 `driven:` 也认它（`Peer.Joined`）。
- 离开：同本机 `DELETE …/members/self`（A 转时 `self` 写成它在 B 的成员 ID）。B 上它不在任何频道后照旧调 `Close`；A 对 `joined:` 的只删这条记录，不停、不归档（`linkPeer.Close`）。B 的人只能“移出”，不给归档：它不是为 B 的频道开的（`channels.md`“移出”，`?archive=1` 拒绝）。
- 只给 B 它的那几回合：会话是 A 的，A 自己的频道也叫它。回合归谁只有一处定义（`relay.Whose`）：拿了叫起的归那个叫起的 Iridium；它自己起的、没有回合在跑时，归驱动这个会话的那一台（`driven:` 的是那个 B，其余是 A）。A 只把 B 的回合的通知和边写边显示推给 B（`Peer.Theirs`），会话本身的（压缩、重启、模型）照推；状态里的提问、排队只留 B 的；用量见“用量”，提问见“审批归谁”。B 驱动的会话（替 B 开的、加入的）在 `Serve` 里只认 `Peer.Drives`。
- 记录和停：加入以后 B 的人能读它的完整记录、能停它正在跑的回合（A 自己的也算），同本机频道的成员（#4276：不为 Link 另设防线）。
- 还是两个 ID（`node.md`“身份”）：B 叫起的一轮里它的 `ir` 转给 B，是 `<B>/agent:<会话>`；A 自己的一轮里它往 B 的频道说话经 A 转，是 `<A>/agent:<会话>`。下一轮“运行节点唯一驱动”再统一。
- 持有它的那台也能把它加进来（规则二，kumo #760、#780，2026-12-11）：A 替 B 开的会话（`driven:`，B 持有），在 B 叫起的一轮里把自己加进 A 连着的另一台 C 的频道，A 放行这一次（`holdsItself`），照常转给 C，C 按自己的规则定（`joinsItself`：频道共享给了 A）；同一回合里也能把自己退出来（`DELETE …/members/self`，kumo #905）。只放行“把它自己加进去、退出来”这两件，B 的这一轮经 A 去读、改 C 的别的一律拒（`errThirdHop`）；A 自己的会话（只是加入了 B 的频道）B 拿不走，也加不进 C。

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
- 本机使用（#162）：连着别的 Iridium 时，用量页左上角两项：本机 Agent（在这台跑的回合，谁的都算，默认）、本机使用（这台的人、Bot 的登录、Iridium 自己用的，在哪跑都算；选过的记在本机）。本机使用是 `GET usage?scope=used`：这台的行去掉记给别的节点的（`ownUsage`），加上每个连着的 Iridium 答的（`Peer.PeerUsage`：对方的 `usage?app=<这台>`，不分会话，问的是谁按这条 Link 认，不看 `ir`；只看部分人时带上这些人的 ID（`Only`），由对方筛；同上经 `farUsage` 命名，`machine` 空的写成对方）。没连上或 3 秒没答的不算进去，列在 `missing`，页面写“X 未计入”。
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

### 未做

1. 这种成员没有能到 B 的 `ir`（`HasIR` 为否）：不能自己读频道历史、起标题（名字在 A 改）。
2. 所有实例过了 0.2.121 后删：`drives:` 记录和 `linkPeer.Open` 里查它的那一处、`Hello.OwnIDs`、升级步骤 `0.2.121-far-ids`。
