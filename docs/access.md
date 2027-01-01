# 名单与单向 Link

## 成员（kumo #733、#736、#766、#810、#897、#930、#935，2026-12-18）

设置「成员」下分本机、每条 Link 各一页（Bot 与脚本在设置中另有独立入口，Bot 权限随创建者，不占 `host` 行），一个成员一张卡（`web/src/members.tsx`），存在它的那一行里（本机的人、脚本在 `host`，对面的人在 `link:<ID>`），不再单独设 Bash 开关：

| 项 | 列 | 说明 |
|---|---|---|
| 管理成员 | `admin` | 改别人的卡。自带本机/Link 的 `bash`，不锁死全部群组（群组仍可单独挑） |
| ShareLink | `share_link` | 后端保留字段；网页成员卡已将转授能力并入管理员（只本机的人有） |
| Harness | `harness` | 能新建、叫起的种类，JSON 数组，`["*"]` 为全部（含以后的）。群组只控制频道可见范围，不隔离本机目录；本机行只要有管理成员或任一 Harness，就能使用本机终端和文件（`bash=1`，凭据另按各自名单授权，agent 免审批）；未授予管理成员且 Harness 为 `[]` 时为纯聊天访客（`bash=0`）。Link 行借用本机 Harness 只跑会话，只有管理成员才带 `bash=1` |
| 群组 | `all_groups`、`guilds` | 看得到哪些群组 |

- 组在某人自己的电脑上时，这个人不是管理成员也能给它改名、换颜色、换头像、删除（`ownsGuild`）；换目录、排序、放进别的组仍归管理成员。没有“全部群组”的人自己建的组，加进这一行的 `guilds`。
- Master 戴王冠，什么都有，别人改不了；只有 Master 和管理成员能改卡，不能改自己。
- 拒绝的话里，管理成员写 `Admin`；本机只有 Harness 的写 `Member`，Link 上只有管理成员带 `bash`，拒绝同样写 `Admin`，位置在 `Settings › 成员 › 来自 <对方> 的成员`（`internal/server/denied.go`）。网页只向管理成员要额度总表、安装和升级、存储、Bot 授权（`web/src/data.ts` `adminBash`）。
- **默认配置**（kumo，2026-12-24）：每条 Link 的成员列表最上面一张卡，存在 `link:<ID>` 的 `<对面节点>/*` 行里，只有 Harness 和群组，不能设管理员。没有自己那一行的对端账号用它，卡上标「默认」，它改了一起变；没有设过就什么都不给。有自己那一行的只看自己那行，可以比默认多，也可以比默认少；「恢复默认」删掉自己那行。对端账号在对面是什么身份都一样；经对端转来的第三台机器的人不用它，只看写明的那一行。成员页、成员卡的权限页、桌面应用的「权限配置」相同。
- 本机没有默认配置，邀请时写入各自的一行。`local` 占位登录不进成员列表。
- Link 名单的写入只给写明的：没写群组就没有群组，没写 Harness 就没有 Harness；已有的行没写的保持原样（kumo，2026-12-23）。本机名单照旧。
- Link 不再设机器级「总范围」上限与「超上限」标记；对端可见的可用 Harness 自动等于本机已安装的 Harness，每个对端成员的权限由其在 `link:<ID>` 中自己的那一行决定，没有时由默认配置决定。
- Link 页和成员页「添加成员」通过 `GET internal/nodes/{node}/logins`（经对端 `GET internal/link/logins`）拉取对端登录列表供挑选，离线时回退本地缓存。
- 脚本、定时唤醒只有 Harness、群组（Bot 权限随创建者 `owner`，不占 `host` 行，见下方升级第 5 条）。没有行的应用照旧放行。
- 「我的账号」收起时只写已绑定的节点（如「已绑定 otae」；一个未绑时写「未绑定」），不写未绑定计数。「已绑定 N」：同色是绑在一起的一组账号，N 是本机看得到的个数。
- 迁移 106 把原来的 `agent:<kind>` 名单并进每人一行：本机行用到哪些种类就记哪些（全部就记 `*`），在任一种类上有 `Link` 档的记 ShareLink，然后删掉 `agent:*` 行。

### 访客（无主机 `bash`）与频道内操作

以下规则适用于没有主机 `bash` 权限的登录（含其发起回合里的 agent；外部应用不享 `guestcan.go` 频道内放行规则）：

- **可见范围**：仅见已授予的群组与频道（及同频道成员和 agent 头像 `GET channels/<会话>/avatar`）；不可直接读 agent 会话记录或宿主机文件。
- **频道内可做**（`internal/server/guestcan.go`）：
  - 停与队列：对频道内 agent 执行 `interrupt`、`stop`、`tasks/{task}/stop`、`continue`、`queue/{input}/steer` 及命令（`@nick /compact`）。
  - 管理 agent：加本节点新 agent（不可指定 `cwd` 或已有会话，可选模板与外观）；对方节点若经 Link 显式授予本人该 agent 种类、对端提供该种类且本人可读其共享组时，也可添加该对端的新 agent（指定 `cwd` 仍需该 Link 授予 `bash`，见 `guestMember`）。可移出（`archive=1` 仅限所属频道就是当前频道、且不在其他未归档频道里的；共享了该频道的 Link 上的管理成员视为该频道非访客，也可归档仍在其他未归档频道里的 agent）、从归档恢复、改 agent 称呼与唤醒规则（不能改人）。在 `PATCH members/{who}` 中只传 `color` 可改同频道 Agent 的颜色，不能顺带修改资料；挑时可读 `agents/{agent}/choices`、`templates`、`appearances`、`personas`（不带 `node`）。
  - agent 设置：可改 `model`、`effort`、`preset`、`ultracode` 与名称（`PATCH sessions/{id}` 仅限 `name`，见 `guestPatch`），读 `presets`、`quota`、`injections`（仅限所在频道）；`mode` 仅限会询问或更严的模式，`bypassPermissions`、`dontAsk`、`danger-full-access` 及默认即为此类的空值回 `403 bypass_mode`（已在这些模式的 agent 不动；新加 agent 默认若是此类则落到首个询问模式）。
  - 频道与脚本：`channel.update` 可改名、置顶、颜色、顺序（不能改 `_data.workspace`）；`PATCH channels/{id}` 改名与头像；`channel.delete`（归档）在频道内有非访客（主机或带 `bash` 登录）时受阻，但有 `admin` 的本人操作除外（agent 代理仍受阻，见 `guestPatch`）；`channel.create` 须指定已授权的本机群组（不能写 `people`）；脚本与运行记录仅只读（密钥打码）；`GET sessions/<agent>` 与 `session:<agent>` 仅返回删减版（无记录、提问、任务、文件夹与上下文）。
- **仍然禁止**：终端 / `terms/run` / `ir sh`、浏览文件 / `files/copy` / 他人电脑、增改跑脚本、工具与计划审批、`PUT channels/{id}/people`、改分组 / 邀请 / 应用 / Link / 设置。其回合内 agent 新开的会话只能进它所在频道；用凭据每次均须非访客本人允许（无本会话免确认）；GitHub 仅用自己绑定的身份。
- **自己的电脑**：可批准新电脑配对（`app_join` 且带 `os`）、放开命令行与文件夹（`grant`）、浏览和新建目录、改名与头像、按名单共享、转让给本机其他登录、删除；其回合内 agent 可使用其自己的电脑。
- **重启后回合归属与提问回答人保留**（`internal/server/origin.go`、`docs/may.md`）：进行中回合与未答提问的归属登录持久化在 `meta`（`origin:<session>`、`askorigin:<session>:<request>`），跨重启保持不变（用于归属、用量、显示与谁能答提问）。**判权**不冻结在原触发人：运行时按 `liveTurnHolders` 实时取未撤销活跃持有人（`Member`/`Master` 插话加入持有人，无权限账号插话不增加权限）。

## 词

- **机器**按接入记录区分，本机、单向 Link、个人电脑（Computer）和凭据共用一套名单（kumo，2026-12-15）。本机有唯一的 Master 和名单（本机 Harness 安装/升级/卸载、`idleReap`、`modes` 与订阅额度上限 `quotaLimits` / `quotaLimit` 仅本机 Master 本人可配，非 Master 及经 Link 转发的请求均回 403）；每条单向 Link 不设 Master，由提供方管理员直接维护名单；每台 Computer 的 Master 是配对它的登录，每个凭据的 Master 是第一个存它的登录，二者都按名单共享。
- **单向 Link** 由 A 把本机的部分能力给 B。记录和名单保存在 A，由 A 判权。拨号方向取决于哪一方有公网地址。
- **轻量 Bash 连接（Lite Bash）**是原生轻量连接脚本（Linux/macOS 由服务端下发 `/connect.sh` + `/connect.py`，Windows 下发 `/connect.ps1`；连接时自动停止同机遗留的 `iridium computer` 进程/服务）。不运行 Agent，给 Master 和名单上的登录提供交互式终端（PTY/ConPTY）、shell 和文件访问。
- **凭据**（`secret:<NAME>`）的名单决定谁能看见和使用它。
- **Agent 种类**不再有自己的名单，看各成员行的 Harness（见上「成员」）。
- **Master** 是本机最高权限，其他管理员不能移除、降级或修改它；单向 Link 不设独立 Master，由提供方管理员维护。
- 现行权限按上方「成员」表的独立轴（`admin`、`harness`、`all_groups`/`guilds`，以及电脑 `icu`）组合；界面仍保留英文身份标签（kumo #530，`web/src/i18n/zh.ts`）：`Master` 为本机最高权限，`Member` 指有 `admin` 的人，`Restricted` 指没有 `admin`、但有群组或 `bash` 的人。Link 另受开关 `on`、对端拒绝群组 `declined` 与三节点路由规则约束。

> **群组与权限分离**：共享文件夹组（`groups` / `guilds`）仅决定频道与侧栏可见范围，不再提供 `files only` 磁盘访问，也不再限制管理成员（`admin`）启动远端 Agent 的工作目录。

## 数据

| 机器 | `machine` | Master | 能力范围 |
|---|---|---|---|
| 本机 | `host` | `meta` 的 `master` | 本机全部能力 |
| 单向 Link | `link:<ID>` | 无（提供方管理员直管） | 本机已安装 Harness 与未拒绝群组（权限全在各成员行） |
| Computer | 原 `apps.id` | `apps.owner` 对应的本机登录 | 电脑已开放的 shell 和目录 |
| 凭据 | `secret:<NAME>` | `secrets.master` | 这一个凭据 |
| 手机 | `phone:<ID>` | 对应电脑的 Master（实时同步，不单独存） | 这台手机 |

`link:<ID>` 使用 Link 记录的 ID。Computer 直接使用原电脑应用 ID。凭据用名字，名字全局唯一，不支持改名。同一设备同时接入两者时，分别授权和撤权，主人或名称相同也不合并。

新表 `access`（迁移 85）只存 user，主键为 `(machine, who)`。Master 不重复写入名单。

| 列 | 取值 |
|---|---|
| `machine` | 上表的机器键 |
| `who` | `<节点>/<登录>`。`host` 名单同时接纳频道脚本（`<本机>/script:<频道>:<名>`）和定时唤醒（`<本机>/script:cron:<频道>:<会话>:<短哈希>`）。Link 还可以选 `<对面节点>/*`（通配行仅含 Harness 与群组，不可设 `admin`），并可直接填入三节点远端 `<节点>/<登录>`（无须账号绑定，不享通配行）。Computer 和凭据（`secret:*`）均可直接填入远端 `<节点>/<登录>`（不享 `<本机>/*` 通配行）。Computer 和凭据的 `<本机>/*` 仅覆盖本机全部成员登录（不含 Bot、应用与未绑定远端登录），只能使用。远端登录绑定了本机账号的，按那个账号的行算（`GET internal/apps`、`internal/nodes/{node}/logins` 的 `Login.bound` 是那个账号） |
| `admin`、`bash`、`all_groups` | 0 或 1（现行规则见上方「成员」表：本机有 `admin=1` 或任一 `harness` 即自动带 `bash=1`，群组范围仍独立勾选；Link 上仅 `admin=1` 带 `bash=1`）。Computer 和凭据的每行都是使用（写入 `bash=1`），`admin=1` 还能管理名单 |
| `icu` | 仅 Computer 的行：可用 Computer Use，同时有终端与文件；0 时只有终端与文件。本机和 Link 上 Computer Use 随 `bash`，不看这一列（kumo，2026-12-22；迁移 113，原有的行两样都保留） |
| `guilds` | 组 ID 的 JSON 数组。写入 `all_groups=1` 时清空 |

Link 的 `on` 关闭时保留记录，停止提供全部能力；不再保存 Link 级总范围（`all`、`groups`、`offered`）。收回某个成员的权限直接修改或删除其成员行即可。

## 判断

运行中回合的活跃持有人并集、插话提权与中途撤权判权规则统一以 `docs/may.md` 为准；本节只说明静态名单边界。Agent 本身没有独立权限；授权和撤权须由有权成员亲自操作。

1. 先检查开关与机器实际开放的能力，名单不能扩大这个范围。
2. Master 在范围内直接通过；其余登录按目标机器的名单轴（管理成员、Harness、群组、电脑 `icu`）逐项判断。
3. 本机允许按频道单独点名，由此取得的组权限只在该频道生效；“全体成员”和“本机所有人”不算点名。
4. 看不见的会话对外视作不存在：列表、`hub` 状态流（`list`、`session:`、`context:`、`reads:`、`viewers:`）全部过滤，按 ID 访问回 404 / 不存在，ID 前缀也不匹配；agent 仅在其所在频道说话，有权的发起者在可见频道内可加入、改名与归档。

- 本机入口对 `host` 保留原权限，也管理所有凭据。指定本机 Master、初始化与本机登录、直接设置公网地址和原本机专属操作仍限本机入口。全新实例通过本机 `setup-token` 注册首个账号且本机尚无 Master 时，自动成为本机 Master；老实例升级若尚无 Master，自动将最早注册的非访客管理员设为默认机主（仍可由本机入口修改）。公网地址的查看、开启、换方式向本机 Master 和 `Admin` 开放，经公网地址来的也行；关闭不能经公网地址本身（网页按钮置灰，`Me.viaPublic`），这台 Iridium 自己网页里的终端只能看（kumo #60、#73）。
- `admin` 管成员与设备、邀请、公网向导、连接列表和 Link 配置。邀请、登录与非电脑应用配对请求由管理员本人审批。
- `bash` 允许查看全部用量和 Agent、管理应用与凭据、操作 GitHub、设置、更新和本机对外接入。机器、应用、凭据及工具与计划请求由有 `bash` 的人审批。只有 `admin` 时只看自己的用量、管理自己邀请的 Agent。
- 无主 Computer 认领后才能用。单向 Link 不设 Master，按提供方维护的 `link:<ID>` 名单提供服务。
- Link 的“对面所有人”只包含对面有 `bash` 的登录。只有组权限的登录须单独点名。
- 本机入口、Master 和本机 `admin` 能在连接列表里查看、断开连接或认领无主 Computer。电脑只能由它的 Master 本人转让给本机另一个登录（`PUT machines/{m}/master`），转让后清空名单，不能清空归属。删除登录时一并撤销它是 Master 的电脑。其他登录只看得见自己能用的电脑。
- Agent 回合的可用电脑、终端、文件和文件夹统一查目标 Computer 的名单。只有该机 Master、名单上的登录和 `<本机>/*` 覆盖的登录能用；Computer Use 另看 `icu`。其余登录看不到私人目录，直接访问返回 403。同设备的 Link 不自动获得使用权。
- 在 Computer 上新建文件夹组、批准开放 shell 或目录仍由 Master 本人操作。名单上的登录可以在已开放目录内操作文件和文件夹，名单上的 `admin` 还能管理名单。
- **手机**（`phone:<ID>`）：挂在本机或某台个人电脑下的手机设备，权限每次实时与对应电脑的终端权限求交（有对应电脑终端权限 **且** 是 Master 或在手机名单里）。只有对应电脑的 Master 或对应电脑名单管理员能添加、改名、改 `adb` 位置、重选序列号、移除或管理手机名单（均须本人操作，agent 一律 403）；手机名单不设通配行（`<本机>/*`）、只能勾选有对应电脑终端权限的成员（逐人给「使用」，不设手机级「管理」档）。对应电脑的名单管理员未勾选时不能自用，也不能修改自己那一行。电脑转让时手机跟着走、Master 同步变更并清空手机名单；手机不单独转让（`PUT machines/phone:<ID>/master` 回 400）；移除电脑时一并删除下属手机和名单。
- 凭据：谁存了新名字，谁就是它的 Master（网页、聊天里的“存凭据”、输入框的“存”、回答 `secret_set` 的人、批准 Bot TOKEN 入库的人；本机入口存的，Master 是本机 Master）。本机的任一登录本人（访客也是；不是 Bot、应用或 agent）都能存新名字。名单上的行可以看见和使用；Master、`admin` 行和本机入口还能替换值、改说明与范围、改名单和删除。凭据的 Master 同电脑的一样，只能由它本人转让给本机另一个登录（`PUT machines/secret:<名>/master`），转让后清空名单；Master 的登录删除后凭据没有 Master。Master 回合里的 `ir run` 同名单上的行（访客回合和 `always` 的确认照旧）。
- Harness 拦本机新建会话和人唤醒这种 agent（@ 点名被拒，默认触发的不唤醒；agent 之间的唤醒不拦）；ShareLink 只拦新建 Link、改 Link 新勾的种类和配对时回给的种类，已勾的照旧。
- `ir run` 先查范围，再查回合代表的登录在不在名单上。不在名单上不直接拒绝，而是发出 `secret_use` 请求，只有该凭据的 Master 或 `admin` 行能批，且没有“本会话一直允许”。本机终端里的人照旧直接用。Bot TOKEN 的凭据名已被别人的凭据占用且批准人管不了它时，回 409 `name_taken`，不覆盖。
- 在本机和出站 Link 名单中，本机 Master（含本机入口）与管理成员（`admin`）均可授予、调整或移除其他管理成员、普通成员、脚本与定时任务的权限，并移除非 Master 登录；任何人均不能在网页修改自己，也不能修改或移除 Master。邀请新成员与配对初始名单（`users`）同样适用。

## 拒绝

权限拒绝仍是 403 和原错误码，消息按同一格式写出：被拒的操作、缺的权限和规则、调用者在本机的身份（本机登录及其身份、经某 Link 来的某人及其在该 Link 的身份、某人回合里的 Agent），以及谁能在哪里授予（如 `Settings › 成员`、`Settings › 成员 › 来自 <对方> 的成员`、本机这台机器）。Agent 的回合若本人已有该身份，消息说明需本人亲自操作。别的 Iridium 代本机自己的人来访时照旧拒绝，消息说明须本人直接在本机操作。检查处只写 `access.Denied` 的 What、Need、Rule，其余由 `Server.deny` 按调用者统一填写；HTTP、Satori 与 `ir` 显示同一句，网页原样显示。Agent 收到拒绝时，用一句话告诉本人需要什么权限、找谁授予，并以等待标签结束，不绕路（kumo，2026-12-15）。

## 同一台机器（kumo，2026-12-23）

- 一台机器既是自己的 Computer、又是 Link 过来的 Iridium 时，设置的切换列表里只列一项：`GET internal/apps` 里 Computer 的 `node` 是那个 Iridium 的应用 ID。
- 依据是机器标识的哈希（`internal/machineid`）：Computer 在 hello 里报，Iridium 每次连上会话连接时在 `X-Iridium-Machine` 里报，存在 `machine-of:<应用>`。同一个哈希有几个 Iridium 报时，都不算。
- 只影响网页把两条连接画成一项。两份名单各自独立，判权不看它。
- 选中后，“成员”页上面是“终端与 Computer Use”（Computer 的名单，本机回答），下面是“Agent 与群组”（那台自己的成员页）。Link 断开、只有对方连过来（应用的 `inOnly`），或自己在那边不是管理成员时，这一项是 Computer 的。
- Computer 名单里别的节点的 `<节点>/*` 行不给任何权限，也不能再写入，只能移除。

## 接口

- `GET /v1/internal/machines/{m}/access` 读取名单。Master 和 `admin` 可读全部，其他成员只读自己的一行。
- `PUT /v1/internal/machines/{m}/access/{who} {admin?, bash?, all?, harness?, shareLink?, icu?, guilds?}` 修改权限（参数详单见 `ir api help access`），`DELETE …/{who}` 撤权。
- `PUT /v1/internal/machines/{m}/master {who}` 指定 `host` 的 Master，或由 Computer、凭据的 Master 本人转让给本机另一个登录，名单清空（对 `link:*` 返回 400）。Computer 沿用原主人身份，原 `PUT internal/apps/{id}/users` 的共享操作改走机器名单。
- 邀请和成员是同一行权限（`admin`、`all`、`guilds`、`harness`），另可由管理员本人附跨节点待生效授权 `peers`（`[]PeerGrant`，Agent 请求一律拒收）：`POST internal/invites` 指定（只传 `admin` 会给全部 Harness 和全部群组，传非空 `guilds` 则只给所选组，显式传 `harness:[]` 不再推断全部，单传 `bash` 给全部 Harness 且不自动给群组，其余没写的不给）；接受前用 `PATCH internal/invites/{id}` 修改（网页按对端默认配置起步增量编辑），接受时原样写入 `host` 名单，并以邀请人身份自动下发各 `peers` 的对端 Link 入站名单；对端离线时落盘 `pending-peer-grants` 队列并在 `GET internal/apps`（`pendingPeerGrants`）及成员卡中可见，可经 `DELETE internal/peer-grants/{node}/{login}` 取消/忽略；账号删除自动作废，补发前若对端已存在手改个人行则跳过不覆盖，永久失败记为 `failed` 并展示失败原因，之后用 `PUT …/access/{who}` 修改。网页都用 `Rights` 组件，新邀请默认不设管理员、不选群组，Harness 为这台设备上次邀请所选。移除 `PUT …/logins/{login}/guest`。`GET internal/me` 的 `guest` 换成 `admin`、`bash`。
- `GET /v1/internal/actors[?node=<节点>]` 严格只读列出已批准的 Bot、频道脚本和定时唤醒（不含令牌与脚本源码）；支持跨节点查看，不提供跨节点写操作。
- `DELETE /v1/internal/sessions/{id}/turn/permission` 由本人（含已绑定登录；Agent 与 Bot 返回 403）从当前运行回合撤销**自己的**权限，不停止回合；仅剩 0 个持有方时标记 `turnRevoked=true`，后续 `ir` 机器调用立即 403。

## 单向 Link

### 谁管

- 给的一方 A 的本机机主或 `admin` 直接负责创建、删除、开关 Link，以及维护 `link:<ID>` 成员名单。
- 收的一方 B 仅读取推送过来的只读授权摘要。B 的本机 `admin` 可查看摘要、管理同步更新或断开连接。

### 新配对与双向连接

配对方向、默认权限与谁获得管理权限以 `docs/link.md`“方向与 Member”为准（两边默认均为 0 权限，各自卡片打开“给予管理权限”开关才授管理权限且不带群组和 Harness）。

1. A 的管理成员（`admin`）填 B 的地址发起创建（`name`、`as` 均可选，默认使用双方节点名），向 B 发 `POST internal/pair`（`v: 2`，带发起人 `by`）；可选 `back` 字段见 `docs/link.md`“方向与 Member”。
2. B 返回配对码和确认地址 `<B>/_ir/link?code=…`（`confirm`），打开后跳转至 B 的 Iridium 确认弹窗。A 仅向发起账号展示确认链接；同时 B 管理员的「设置 › 请求」也会显示一条不含配对码的待批条目。
3. 发起人在 B 登录确认连接。B 用 A 的节点 ID 建立应用（已有的沿用），并回传本节点名与确认登录。
4. A 轮询 `GET internal/pair/{request}`，拿到 TOKEN、B 的节点 ID、B 的节点名和确认登录信息后开通；两条方向共用连接，开关和名单各自独立。
5. 桌面应用同时持有两边登录时自动完成第 3 步。CLI 打印确认地址。

### 使用权限

A 仅按 `link:<ID>` 名单中成员自己的那一行判权（受开关 `on` 与已安装 Harness 约束），`admin`、`bash`、`harness`、`groups` 四轴各自独立。

| B 请求的操作 | 所需权限 |
|---|---|
| `Choices` / `Open` / `PeerSessions` / `PeerQuota`、HTTP `GET internal/agents/{agent}/choices` | 个人 `Harness`（限本机已安装种类；不要求 `all_groups` 或指定群组；未授种类返回 403） |
| `Close`（释放 B 持有的会话） | 任一有效授权（`admin`、`bash`、`all`、任一群组或任一已安装 `Harness`） |
| `Decline`（拒绝共享群组） | `all`（全部群组） |
| 将 A 的 Agent 加入 B 的频道 | 个人 `Harness` |
| 将 A 的 Agent 移出 B 的频道、归档、修改模式和模型、读取会话记录 | `bash`（Link 上的 `Admin`） |
| 叫起已在 B 频道的 A 的 Agent、回答自己回合的提问 | 按频道权限，免查 Link 名单 |
| 在 A 的共享组查看频道、发言、新建频道 | `all` 或获该群组授权（且未被 `declined`） |
| 在 A 的共享频道添加 A 的新 Agent | 对应共享组授权与个人 `Harness`；非 `admin` 须使用频道目录并保留审批，`admin` 可指定任意本机目录 |
| 运行命令、使用终端或文件 | `bash`；共享组不授予磁盘文件访问 |

A 通过 `GET internal/link/access` 将开关、本机已安装 Harness、各成员实际授权及成员可见群组推给 B（私有群组不下发）。B 的 `receivedView` 直接按成员行展示 `Far`、`Shares`、`Offered` 和可见群组；实际请求仍由 A 判权。

### 回程

A 给 B 后，A 上对该 Link 有 `Admin` 的登录可以进入 B 上有 A 的 Agent 在场的频道，读消息、发言和 @，无需审批或新增记录。回程不允许添加 Agent、执行命令、使用终端或查看其他频道。B 要共享整个组时，另建给 A 的 Link。

### 第三节点的人使用电脑

B 转来 C 的人要用 A 上的个人电脑时，由电脑主人决定是否认可 B 的说法：主人在 B 绑定了账号即认可；否则主人收到一张卡，允许一次后不再问。本来就无权的人直接拒绝（`docs/may.md`“谁替人说话”）。主机、频道、群组不变。

### 三节点中转与跳数上限

- 支持最多 3 台 Iridium 节点经中枢中转（`A → B → C`，两段 Link，与任务发起节点无关），通过 `Iridium-Link-Hops` 请求头记录已途经节点（`len(hops) < 2` 或回到已途经节点放行）。来访回合（A 的人在 B 频道叫起 B 的 agent）经 B 访问 C 时：已绑定账号按绑定的 B 登录身份，未绑定账号保留 `<A>/<登录>` 身份由 C 按显式名单实时判权（不吃通配符）；未绑定回访原节点 A 与基线一致：A 给了"B 的主机"权限就通过，没给才拒绝并提示先绑定账号。
- C 下挂的轻量 Bash 电脑属于 C 自身设备，不计为第 4 跳。
- 第 4 台 Iridium 节点（`D`）硬性拦截，返回 `403 fourth_hop_refused`，须经公网认证另建直连。
- 新旧混跑：旧版节点省略 `Iridium-Link-Hops` 时，接收方按第 1 跳计；三节点中转需要目标节点 C 也升至支持本版本后生效（旧版 C 仍拒绝第三跳）。
- 回合权限并集与中途撤权：见 `docs/may.md`（界面操作与自撤销提示见 `docs/前端设计规范.md`）。

## 设置与撤权

- 打开设置，同一对端节点合并为单页 Link：上方“我共享给 `<对端>`”只管理连接开关，下方“`<对端>` 共享给本机”展示只读授权摘要与同步更新；具体成员授权统一在「成员」页对应 Link 分组下配置。
- 接入电脑与 Link 各自独立授权和撤权，名称相同也不合并。
- 撤权时中断失去权限的回合，关闭相应终端及连接，清除该登录留下的命令和定时唤醒。保留 Agent、其他人的配置和仍有授权的范围。旧定时唤醒未记录设置人时，不猜归属。

## 新旧并存

- 不做版本握手。A 升级后立即按名单判权。旧版 B 可能仍显示无权使用的入口，请求会被 A 拒绝。B 升级后隐藏这些入口。
- 新配对要求 B 支持 `v: 2`。旧版 B 沿用原配对流程，在“请求”里批准；不再自动写入 `<B节点>/*` 通配行（已有升级产生的通配行保持不变），随后由 A 的管理成员（`admin`）按需在成员页为具体登录授权。
- 旧版 B 批准配对时勾选“提供给对方的 Agent”建立的回连，仍作为 B 给 A 的独立 Link 接收。

## 升级

按原库版本备份为 `iridium.db.v<版本号>.bak`。只追加升级步骤，按顺序执行未完成的步骤。将每个登录、每条 Link、每台 Computer 的归属和授权结果写入 `iridium.access.txt`。从正式版直升和经过 Beta 升级应得到相同结果。

1. 本机（`0.3.0-access`）
   - `guest=0` 的本机登录获得 `host` 的 `admin=1, bash=1`。`guest=1` 的组权限取自 `login_guilds`。
   - 逐条核对 `login_channels`，缺少本人时补入频道成员。升级后仍能进入这些频道，权限只在相应频道生效。
   - 迁移后删除 `logins.guest`、`login_guilds`、`login_channels` 和旧访客缓存。本机 Master 留空，仅限本机终端用 `ir master <登录>` 指定。
2. 单向 Link（`0.3.0-link-access`、`0.3.0-drop-link-master`、`0.3.0-drop-link-ceiling`）
   - `0.3.0-link-access`：每条原记录设置 `on=true`，并在 `link:<ID>` 名单为空时给 `<对面节点>/*` 写入 `all=1`（`User`；早于迁移 91 的旧 `bash=1` 通配行已由迁移 91 降回 `all=1, bash=0`）。原有双向连接按两个方向分别迁移，未完成的回连继续交付。
   - `0.3.0-drop-link-master`：将 `links.json` 中残余的非空 `master` 写入 `access`（`machine='link:<ID>'`、`who=<master>`、`bash=1`），随后重写 `links.json` 清除 `master` / `masterName` 字段。
   - `0.3.0-drop-link-ceiling`：读取旧 `links.json` 中每条 Link 的 `all`、`groups`、`offered`，将其与 `link:<ID>` 下每条现有成员行取交集并写回成员行（保证升级前后每个登录的实际权限完全一致，无人因去掉总范围而多出权限），随后重写 `links.json` 去掉 `all`、`groups`、`offered`。
3. Computer（`0.3.0-personal-computers`）
   - 个人电脑收归设置「轻量 Bash 连接」独立页，通过服务端下发的原生脚本（`/connect.sh`、`/connect.ps1`）连接并自动停掉同机遗留的 `iridium computer`。
   - `0.3.0-personal-computers`：删除所有无主或归属登录已失效的个人电脑，清空其余有主个人电脑在 `access` 表中的旧共享记录，保留原文件夹组、历史会话和用量记录。之后由 Master 重新按名单共享。
4. 凭据（迁移 98、`0.3.0-secret-access`）：`secrets` 加 `master` 列。已有凭据的 `by` 是本机的登录时，它就是 Master；`by` 不是本机的登录（终端、Bot 等）时，Master 取本机 Master，本机没有 Master 则空；本机 Master 和本机有 `bash` 的登录逐个写进每个凭据的名单（使用），照旧可用。
5. Bot（kumo，2026-12-20）：没有自己的 `host` 权限行，权限跟着创建者（`info.Owner`）：它叫起的 agent 回合就是创建者的，机器、凭据同创建者本人叫起时一样，跨 Link 时在对端按 `_data.for` 的创建者算。程序拿 TOKEN 直接调接口，仍只能在所在频道读写，并能读频道里 agent 的完整记录（创建者能读时，`docs/satori.md`“Bot 读工具记录”）；回答审批、请求仍要人本人。只在频道 `people` 显式列出它（`<节点>/bot:<ID>`，`*` 不匹配）且创建者看得到的频道里读写、收事件。创建者被降权、撤组或删除后立即跟着变；没有创建者的 Bot 进不了频道，谁给它生成 TOKEN 或接入程序，创建者就是谁。`bot-work` 照旧。
6. 权限合并与自动化名单（迁移 104、`0.3.0-actor-access`）：迁移 104 为 `workspaces` 新增 `master_only` 列（迁移 105 去掉，kumo 2026-12-18：没有仅 Master 可见的群组），并将 `host` 与 `link:*` 上所有非通配行（`who NOT LIKE '%/*'`）的 `admin=1` 或 `bash=1` 统一升为 `admin=1, bash=1, all_groups=1`（通配行保持非 `Admin`）。`0.3.0-actor-access` 在升级时为已有频道脚本和定时唤醒写入 `host` 名单种子行，保证升级后照常运行；新增脚本/定时唤醒自动建行，改名/删除同步更新，触发唤醒 Agent 时携带其自身 `actorIdentity`（删除名单行即彻底撤权，不再回退到创建者）。
