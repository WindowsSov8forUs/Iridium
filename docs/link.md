# Link（服务端之间的连接）

一台机器上的 agent 只由那台机器自己的 Iridium 驱动：会话、审批、模型、用量、额度都归它（kumo，2026-12-04）。别的 Iridium 要用它：它的 Iridium（A）以 Satori 应用的身份连**出去**到那个 Iridium（B），agent 在 B 的频道里是成员。一条连接是单向的；配对一次建两条，两边互为对方的应用（见“双向”，kumo，2026-12-05）。实现在 `internal/link`，server 侧的接线和路由在 `internal/server/links.go`。

## 配置（A 上）

- 一条连接：B 的地址、A 的应用在 B 的 TOKEN、提供哪些 agent（`offered`）。存在 A 的状态目录 `links.json`（0600）；TOKEN 不从任何接口给出，也不打印，A 显示的文字里按凭据打码（`[secret:LINK_<ID>]`）。
- 路由：`GET`、`POST /v1/internal/serverlinks`，`POST /v1/internal/serverlinks/{id}/pair`，`DELETE /v1/internal/serverlinks/{id}`。只有主机或非访客的网页登录本人（同公网入口），agent 的 `ir` 和应用都不行。同一份列表也在 `GET /v1/internal/apps` 的 `links` 里（给能建的人），变了走 hub 的 `terminals`。
- `POST {url, offered: [{login, role | agent, cwd?}], name?, as?, token?}`：每项是 A 的应用在 B 的一个登录（`login` 是它在 B 的 ID 和名字，不给时用角色名或 agent 种类），背后是 A 的一个角色（ID 或名字），没有角色就是一种 agent（`claude`、`codex`…）。不是某个会话：B 的频道成员要比 A 的任何一个会话活得久。
- 列表里每项带连接是否在线、每个登录在 B 的状态（`ok`、`pending` 等 B 的人批准）、配对的状态，和已有的镜像频道。删掉一条：断开、连同 TOKEN 忘掉；A 上建的频道和 B 的应用留着。

## 建立

- 不抄 TOKEN（kumo，2026-12-04）：`POST` 不带 `token` 就是配对。A 向 B 的 `POST /v1/internal/pair` 申请（名字 `as`，不给时是 A 的公网地址的主机名，没有公网地址用机器名；类型 `iridium`；`logins` 是要提供的登录），B 回配对码；A 的列表里这条 `pairing: "pending"`、`code` 是配对码。B 的人在“请求”里看到同一个码和带来的登录，允许一次：应用建好、这些登录一并批准，A 轮询（2 秒一次）拿到 TOKEN 存下，接着连。
- 配对请求的 `request`（凭它取 TOKEN）只存在 `links.json`，不从接口给出；A 重启后接着问。
- 没成：`pairing` 是 `denied`（B 拒绝）、`expired`（10 分钟没人管）或 `refused`（B 不收，`error` 是原因，如名字不合法）。停在那里，`POST …/{id}/pair` 再申请一次（新的码）。B 连不上、待批太多时自己退避重试，`pairing: "asking"`。
- B 上已有同名的应用（同一个 A 再配一次）：B 的人看到的是“更新”那张卡，允许后旧 TOKEN 作废。
- 带 `token` 的照旧：B 上手工建一个应用（管理 → Link → 新建 → Bot），把 TOKEN 给 A；这时每个登录第一次说话（`login.get`）在 B 是新登录，`login_pending`，B 的人各批准一次。
- 界面：A 的管理 → Link → 新建 → Iridium，填地址、勾要提供的 agent 种类（不列角色，kumo，2026-12-05；接口仍收 `role`）；这条连接是 Link 组里的一行（配对码、已连接、已拒绝…），B 在 A 上的那个应用不另占一行。

## 双向

配对一次，两边各有一条连到对方的连接（kumo，2026-12-05）。每条都是普通的 Satori 连接，互不依赖。

1. A 的配对请求带 `back`：A 自己的公网地址（`public.origin`；没有就不带，这次只能单向）。
2. B 的人在请求卡片上勾“提供给对方的 Agent”，点允许：`POST internal/needs/{id} {allow, offered}`。不勾就是不提供，只有 A → B 一条。
3. A 取 TOKEN 时（`GET /v1/internal/pair/{request}`）同时拿到 `back`：B 要提供过来的登录。A 把 B 做成自己这里的一个应用（已有的换新 TOKEN）、批准这些登录，再用刚拿到的 TOKEN 调 B 的 `POST /v1/internal/pair/back {token}`，把 B 在 A 这里的 TOKEN 交过去。
4. B 收到后建自己的连接：地址是配对请求里的 `back`，提供的是第 2 步勾的。B 上原来连到这个应用的连接被换掉。
- B 记着“欠 A 一条回连”只在内存里，10 分钟；A 交不过去（B 连不上）下次拨号再交，B 说没有这回事（B 重启过）就算了，剩单向。
- 不套娃：A 为 B 的频道建的镜像频道，B 连回来的那条连接听不到（`satoriBackend.Member`，`link.Manager.PeerOf`）。否则 B 会给“自己频道的镜像”再建镜像。
- 页面上两边各是 Link 组里的一行，对方在这里的那个应用不另占一行。
- 另一台 Iridium 的登录各按自己的名字叫（`@claude`），不套“应用只有一个登录时按应用名叫”那条（`shownNames`）：否则刚配对完只有一个登录时 `@claude` 叫不到它。

## 头像

连接把头像带过去、带过来（kumo，2026-12-05）：

- A 自己的头像（设置里那个服务器头像，`server:face`）是 A 的应用在 B 的头像：连上后 `PUT /v1/internal/me/profile`。
- A 提供的角色的头像是那个登录在 B 的头像：`PUT /v1/internal/me/logins/{login}/avatar`（应用用自己的 TOKEN 给自己的登录）。agent 种类没有头像，B 按应用的头像画。
- B 自己的头像是它在 A 这里那个应用的头像：连上时取 `GET /v1/internal/face`；B 换头像时给 Iridium 类型的应用发 `login-updated`，A 再取一次。
- B 那边说话的人：第一次听到他说话时问 B（`user.get`），头像存成他在 A 这里那个登录的头像；一小时后再问一次。
- 每样只在变了的时候传（按内容记着上次传的，不落盘：重启后各传一次）。A 这边头像变了（`facesChanged`）立刻再传。

## B 那边

- 把登录写进 B 的频道的人里（`应用/登录`，或 `应用/*`），它才听得见那个频道（B 的固定规则：应用只在写了它的频道里读、说、听）。B 上按登录的名字点它（`@helper`）：手工建的应用自己带一个以应用名命名的登录，连接的登录是另一个，显示成 `应用名·登录名`（测试实例实跑，2026-12-04）。

## 对应

- 连接：`/v1/events`，带 TOKEN，IDENTIFY 带存下的上一个 `sn`（重启、重连接着补），每 10 秒 PING，断了退避重连，跟守护进程一起停。
- 镜像频道：A 每听到一个（B 的频道 C，提供的登录 L）就有一个 A 自己的频道 M：由 A 以主机身份建（应用不能建频道），名字同 C，无 agent，人里是默认的加上 B 的应用（`B应用/*`），成员是 L 背后角色或 agent 的一个会话，唤醒是 `[]`（只有被 @）。
- B 在 A 上是一个应用（类型 `iridium`，TOKEN 不给任何人）。B 那边说话的人成了它的登录（ID 同 B 的用户 ID，`/` 换成 `:`；名字同 B）。
- B → A：C 里的 `message-created`（人说的、B 的 agent 说的）写进 M，作者是 `B应用/那个人`。`<at id="L"/>` 换成 `@成员的称呼`，照 A 自己的规则叫起它；别的 `<at>`、文字里的 `@称呼`、`@全体成员`、`@全体Agent` 写成全角 `＠`，不叫任何人：没点 L 的话只是上下文。附件只写名字。
- A → B：M 里 agent 的消息从开始写就是 C 里 L 的一条消息（见“实时”）；去掉 A 自己的元素和引用。报错、Iridium 自己的行不发。A 听 M 是进程内的（`satori.Service.Follow`，同带 `_live` 的应用事件流，不经自己的 socket）。
- 不回声：B 来的事件里作者是 A 的应用自己的登录的，不收；M 里 B 来的话不发回去。去重：每个镜像记着写进来的 B 的最后编号、发出去的 M 的最后编号，只往上涨；重连、重启补发的不会写两遍。
- 从 B 开始的回合在 A 上就是应用开始的回合：它的 agent 的 `ir` 同访客的 agent（不能建频道等），用量记在 `B应用/那个人`（经 B 应用）。

## 实时

B 给应用的登录加了三样（`internal/satori/applive.go`），A 用它们把 M 里 agent 的每条消息原样带过去：

- `message.create` 带 `_data.writing: true`：一条正在写的消息，内容是已写出的字（可以没有），后面可跟 `<iridium:work steps running tool agents at ms/>`。存进 C、推给带 `_live` 的连接（网页），不交给 C 里的 agent，也不发给不带 `_live` 的连接。只有应用的登录能这样发。
- `message.update`：带 `_data.writing: true` 是又写了一些（整份内容，不存字，只存步骤）；不带就是写完了：这时才算发出，照这个登录平常说话那样交给 C 里它点到的 agent，还是这一条，不另建。写完后同样的字再 `message.update`，只改它带的步骤。没有字的：做过事就留下一条只有步骤的，没做过就拿掉。
- `message.delete` 一条还在写的：直接拿掉，不算撤回。
- 应用三分钟没再改、或它的连接断了 20 秒：正在写的按当时的样子留下（没字没步骤的拿掉）。
- 这样的消息带 `_data.far`，网页照 agent 的话画（Markdown、边写边出、下面一行步骤），不画成气泡。步骤只有数目、最近的工具、用时；每一步的内容在 A 的记录里，B 点不开。

停止：网页在这样一条消息还在写或还在干活时画停止键，按下是 `POST /v1/internal/button {id: "far:<频道>:<消息>:stop"}`；B 把它作为 `interaction/button`（`button.id` 是 `stop`，带消息、按的人）只发给那个应用、那个登录。A 收到后停掉 M 里的 agent：只有这一轮是他叫起来的那个人才停得了（`origin.go` 记的回合来源）。

## 提问

M 里 agent 的提问（提问、计划、要批的一步）也带到 C：

- A 在 C 里以那个登录 `message.create`，带 `_data.ask`（提问本身，`api.Ask`）、`_data.asked`（问了什么，结束后留着）、`_data.for`（这一轮是 B 的谁叫起来的，B 的用户 ID；不是 B 的人触发的就不带）。B 存成一条带 `_data.far` 的消息，网页画成原生的提问卡片；不交给 C 里的 agent。
- 谁能答按 A 自己的规矩：B 的人在 A 是访客，只能答自己叫起来的那一轮里的“提问”；计划和要批的一步归 A 的人，B 的卡片上不出键，写“等待对方批准”。不是自己触发的提问写“等待其他成员回答”。
- 在 B 答：`POST /v1/internal/button {id: "far:<频道>:<消息>", option|choices|words}`，不是 `_data.for` 那个人 403；B 作为 `interaction/button`（`button.id` 是 `answer`，答案在 `_data.answer`）发给那个应用、那个登录，A 以 B 那个人的登录按自己的规矩去答。
- 结束（答了、或那一轮先结束）：A `message.update` 那条消息，带 `_data.answer`（谁答的、选了什么，可以稍后再补一次）；B 的卡片变成一行。应用的连接断了 20 秒，开着的提问在 B 也按结束算。

## 还没做

- 查看会话（B 看不到 A 的记录，步骤点不开）；A 的出错和 Iridium 的提示行不过去。
- 界面上改一条连接提供的 agent（现在删了重建）、看镜像频道。
- 附件、表情、撤回、编辑不过去。
