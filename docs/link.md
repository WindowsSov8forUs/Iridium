# Link（服务端之间的连接）

一台机器上的 agent 只由那台机器自己的 Iridium 驱动：会话、审批、模型、用量、额度都归它（kumo，2026-12-04）。别的 Iridium 要用它：它的 Iridium（A）以 Satori 应用的身份连**出去**到那个 Iridium（B），agent 在 B 的频道里是成员。单向；反过来要另一条反向的连接。实现在 `internal/link`，server 侧的接线和路由在 `internal/server/links.go`。

## 配置（A 上）

- 一条连接：B 的地址、A 的应用在 B 的 TOKEN、提供哪些 agent（`offered`）。存在 A 的状态目录 `links.json`（0600，同 `ir join` 存配对的 TOKEN）；TOKEN 不从任何接口给出，也不打印，A 显示的文字里按凭据打码（`[secret:LINK_<ID>]`）。
- 路由：`GET`、`POST /v1/internal/serverlinks`，`DELETE /v1/internal/serverlinks/{id}`。只有主机或非访客的网页登录本人（同公网入口），agent 的 `ir` 和应用都不行。
- `POST {url, token, offered: [{login, role | agent, cwd?}], name?}`：每项是 A 的应用在 B 的一个登录（`login` 是它在 B 的 ID 和名字，不给时用角色名或 agent 种类），背后是 A 的一个角色（ID 或名字），没有角色就是一种 agent（`claude`、`codex`…）。不是某个会话：B 的频道成员要比 A 的任何一个会话活得久。
- 列表里每项带连接是否在线、每个登录在 B 的状态（`ok`、`pending` 等 B 的人批准），和已有的镜像频道。删掉一条：断开、连同 TOKEN 忘掉；A 上建的频道和 B 的应用留着。

## B 那边

- B 上先建一个应用给 A（管理 → Link → 新建，或配对），把 TOKEN 给 A。A 连上后用每个登录说一次话（`login.get`），B 那边第一次是新登录：`login_pending`，B 的人在“需要”里批准一次。
- 把登录写进 B 的频道的人里（`应用/登录`，或 `应用/*`），它才听得见那个频道（B 的固定规则：应用只在写了它的频道里读、说、听）。B 上按登录的名字点它（`@helper`）：手工建的应用自己带一个以应用名命名的登录，连接的登录是另一个，显示成 `应用名·登录名`（测试实例实跑，2026-12-04）。

## 对应

- 连接：`/v1/events`，带 TOKEN，IDENTIFY 带存下的上一个 `sn`（重启、重连接着补），每 10 秒 PING，断了退避重连，跟守护进程一起停。
- 镜像频道：A 每听到一个（B 的频道 C，提供的登录 L）就有一个 A 自己的频道 M：由 A 以主机身份建（应用不能建频道），名字同 C，无 agent，人里是默认的加上 B 的应用（`B应用/*`），成员是 L 背后角色或 agent 的一个会话，唤醒是 `[]`（只有被 @）。
- B 在 A 上是一个应用（类型 `iridium`，TOKEN 不给任何人）。B 那边说话的人成了它的登录（ID 同 B 的用户 ID，`/` 换成 `:`；名字同 B）。
- B → A：C 里的 `message-created`（人说的、B 的 agent 说的）写进 M，作者是 `B应用/那个人`。`<at id="L"/>` 换成 `@成员的称呼`，照 A 自己的规则叫起它；别的 `<at>`、文字里的 `@称呼`、`@全体成员`、`@全体Agent` 写成全角 `＠`，不叫任何人：没点 L 的话只是上下文。附件只写名字。
- A → B：M 里 agent 说的话（`progress`、`reply`）以 L 的名义 `message.create` 发进 C；去掉 A 自己的元素（`<iridium:…>`）和引用。提问、审批、报错、Iridium 自己的行不发。A 听 M 是进程内的（`satori.Service.Follow`，同应用的事件流，不经自己的 socket）。
- 不回声：B 来的事件里作者是 A 的应用自己的登录的，不收；M 里 B 来的话不发回去。去重：每个镜像记着写进来的 B 的最后编号、发出去的 M 的最后编号，只往上涨；重连、重启补发的不会写两遍。
- 从 B 开始的回合在 A 上就是应用开始的回合：它的 agent 的 `ir` 同访客的 agent（不能建频道等），用量记在 `B应用/那个人`（经 B 应用）。

## 还没做

- 正在写的字和工作步骤（只在说完后发一次）。
- 提问和审批（不转到 B）、停止、查看会话（B 看不到 A 的记录）。
- 配对（B 的 TOKEN 现在手填）和界面（只有接口）。
- 附件、表情、撤回、编辑不过去。
