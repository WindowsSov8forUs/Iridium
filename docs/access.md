# 名单与单向 Link（0.3.0 设计）

## 词

- **机器**按接入记录区分。本机有唯一的 Master（界面称“机主”）和名单；每条单向 Link 不设 Master，由提供方管理员直接维护名单；每台个人电脑（Computer）严格锁定到配对时的单个登录，不设共享名单，也不可转让或解绑归属。
- **单向 Link** 由 A 把本机的部分能力给 B。记录和名单保存在 A，由 A 判权。拨号方向取决于哪一方有公网地址。
- **Computer** 是绑定到单个用户的原生轻量连接脚本（Linux/macOS 由服务端下发 `/connect.sh` + `/connect.py`，Windows 下发 `/connect.ps1`；连接时自动停止同机遗留的 `iridium computer` 进程/服务）。不运行 Agent，仅提供该用户本人的交互式终端（PTY/ConPTY）、shell 和文件访问。
- **Master** 是机器唯一的主人，拥有该机器范围内的全部权限。其余成员是 user。
- **权限**分三种。`admin` 管成员、邀请和连接列表，`bash` 使用机器开放的全部能力，`guild[x]` 在指定组内沿用原访客权限。

## 数据

| 机器 | `machine` | Master | 能力范围 |
|---|---|---|---|
| 本机 | `host` | `meta` 的 `master` | 本机全部能力 |
| 单向 Link | `link:<ID>` | 无（提供方管理员直管） | `offered` 和 `groups` |
| Computer | 原 `apps.id` | `apps.owner` 对应的本机登录 | 电脑已开放的 shell 和目录 |

`link:<ID>` 使用 Link 记录的 ID。Computer 直接使用原电脑应用 ID。同一设备同时接入两者时，分别授权和撤权，主人或名称相同也不合并。

新表 `access`（迁移 85）只存 user，主键为 `(machine, who)`。Master 不重复写入名单。

| 列 | 取值 |
|---|---|
| `machine` | 上表的机器键 |
| `who` | `<节点>/<登录>`。Link 还可以选 `<对面节点>/*` |
| `admin`、`bash` | 0 或 1 |
| `guilds` | 组 ID 的 JSON 数组。写入 `bash=1` 时清空 |

Link 的 `on` 关闭时保留记录，停止提供全部能力。给出的 Agent 和组只在 Link 记录里设置一次。“整台”用 `all: true` 表示，包含以后新建的组，写入时清空 `groups`。收回一个组时无需改名单。

## 判断

按目标机器和调用者的完整登录 ID 判权。同一人在不同节点的登录分开计算。Agent 的 `ir` 使用当前回合所代表的登录。授权和撤权须由有权的成员亲自操作。

1. 先检查开关与机器实际开放的能力。名单不能扩大这个范围。
2. Master 在范围内直接通过。其余登录按这台机器的名单判断，`bash` 包含范围内所有组的权限。单有 `admin` 不能使用 shell，单有 `bash` 不能管理名单。
3. 本机允许按频道单独点名。由此取得的组权限只在该频道生效。“全体成员”和“本机所有人”不算点名。

- 本机入口对 `host` 保留原权限。指定本机 Master、初始化与本机登录、直接设置公网地址、删凭据和原本机专属操作仍限本机入口。全新实例通过本机 `setup-token` 注册首个账号且本机尚无 Master 时，自动成为本机 Master；老实例升级若尚无 Master，自动将最早注册的非访客管理员设为默认机主（仍可由本机入口修改）。网页的公网向导与关闭按钮也向本机 Master 和 `admin` 开放。
- `admin` 管成员与设备、邀请、公网向导、连接列表和 Link 配置。邀请、登录与非电脑应用配对请求由管理员本人审批。
- `bash` 允许查看全部用量和 Agent、管理应用与凭据、操作 GitHub、设置、更新和本机对外接入。机器、应用、凭据及工具与计划请求由有 `bash` 的人审批。只有 `admin` 时只看自己的用量、管理自己邀请的 Agent。
- 无主 Computer 认领后才能用。单向 Link 不设 Master，按提供方维护的 `link:<ID>` 名单提供服务。
- Link 的“对面所有人”只包含对面有 `bash` 的登录。只有组权限的登录须单独点名。
- 本机入口、Master 和本机 `admin` 能在连接列表里查看、断开连接或认领无主 Computer。已有主人的电脑只能由现任主人本人转让或清空归属。其他登录只看得见自己能用的电脑。
- Agent 回合的可用电脑、终端、文件和文件夹统一查目标 Computer 的名单。只有该机 Master 和获该机 `bash` 的登录能用。其余登录看不到私人目录，直接访问返回 403。同设备的 Link 不自动获得使用权。
- 在 Computer 上新建文件夹组、批准开放 shell 或目录仍由 Master 本人操作。获共享的登录可以在已开放目录内操作文件和文件夹。
- Master 可任免 `admin`、移走任一 user。`admin` 只能增改或移走非 `admin` 成员，授予的权限不能超过自己。升级后尚无 Master 时，`admin` 照旧管理普通成员和发邀请，任免或移走 `admin` 要等指定 Master。

## 接口

- `GET /v1/internal/machines/{m}/access` 读取名单。Master 和 `admin` 可读全部，其他成员只读自己的一行。
- `PUT /v1/internal/machines/{m}/access/{who} {admin?, bash?, guilds?}` 修改权限，`DELETE …/{who}` 撤权。
- `PUT /v1/internal/machines/{m}/master {who}` 指定 `host` 或 Computer 的 Master（对 `link:*` 返回 400 拒绝）。Computer 沿用原主人身份，原 `PUT internal/apps/{id}/users` 的共享操作改走机器名单。
- `POST internal/invites` 用 `{bash | guilds, admin}` 指定权限。移除 `PUT …/logins/{login}/guest`。`GET internal/me` 的 `guest` 换成 `admin`、`bash`。
- 提供方 A 的管理员直接用 `link:<ID>` 管理发出 Link 的名单，不提供跨节点 `<节点>/link` 写转发。

## 单向 Link

### 谁管

- 给的一方 A 的本机机主或 `admin` 直接负责创建、删除、开关、选择给出的 Agent 和组，以及维护 `link:<ID>` 成员名单（非机主 `admin` 不可授予超出自身范围的权限）。
- 收的一方 B 仅读取推送过来的只读授权摘要。B 的本机 `admin` 可查看摘要、管理同步更新或断开连接。

### 新配对

1. A 的 `admin` 填 B 的地址发起创建（`name`、`as` 均可选，默认使用双方节点名），向 B 发 `POST internal/pair`，带 `v: 2` 和发起人的 `by`（`<A>/<登录>` 和名字）。
2. B 返回配对码和确认地址 `<B>/_ir/link?code=…`（`confirm`）。A 只给发起人看，B 的“请求”里不显示。
3. 发起人在 B 登录确认。B 用 A 的节点 ID 建立应用（已有的沿用），并回传本节点名与确认登录。
4. A 轮询 `GET internal/pair/{request}`，拿到 TOKEN、B 的节点 ID、B 的节点名和确认登录信息后直接开通，并立即将该确认登录写入 A 侧 `link:<ID>` 名单（`bash=1`）。
5. 桌面应用同时持有两边登录时自动完成第 3 步。CLI 打印确认地址。

### 一次建两条

- 第 1 步可带 `back {all | groups, offered}` 申请双向连接，请求 B 也给 A。
- 在 B 确认的登录有本机 `admin` 时，可在同一页调整回程范围并确认。B 创建给 A 的 Link，并将发起人 `by` 写入该回程 Link 的名单（`bash=1`）。
- 确认者没有本机 `admin` 时，先开通 A 给 B 的 Link。回程进入 B 的“请求”，待 B 的 `admin` 批准后开通并将 `by` 写入名单（`bash=1`）。
- 两条记录共用连接，开关和名单各自独立。

### 使用权限

A 按给 B 的 Link 范围和名单判断。

| B 请求的操作 | 所需权限 |
|---|---|
| 将 A 的 Agent 加入或移出 B 的频道、归档、修改模式和模型、读取会话记录 | `bash` |
| 叫起已在 B 频道的 A 的 Agent、回答自己回合的提问 | 按频道权限，免查 Link 名单 |
| 列出、读取 A 的共享组频道，在其中发言 | `guild[g]` 或 `bash` |
| 在共享组建频道、加 Agent、运行命令、使用终端或文件 | `bash` |

A 通过 `GET internal/link/access` 将名单里的 `who` 和三项权限给 B，名单变更时推送。B 据此显示机器和添加入口，实际请求仍由 A 判权。

### 回程

A 给 B 后，A 上对该 Link 有 `bash` 的登录可以进入 B 上有 A 的 Agent 在场的频道，读消息、发言和 @，无需审批或新增记录。回程不允许添加 Agent、执行命令、使用终端或查看其他频道。B 要共享整个组时，另建给 A 的 Link。跨节点请求只走一跳。

## 设置与撤权

- 打开设置，同一对端节点合并为单页 Link：上方“我共享给 `<对端>`”由提供方直接管理开关、Agent、共享范围与 `link:<ID>` 名单，下方“`<对端>` 共享给本机”展示只读授权摘要与同步更新。
- 接入电脑与 Link 各自独立授权和撤权，名称相同也不合并。
- 撤权时中断失去权限的回合，关闭相应终端及连接，清除该登录留下的命令和定时唤醒。保留 Agent、其他人的配置和仍有授权的范围。旧定时唤醒未记录设置人时，不猜归属。

## 新旧并存

- 不做版本握手。A 升级后立即按名单判权。旧版 B 可能仍显示无权使用的入口，请求会被 A 拒绝。B 升级后隐藏这些入口。
- 新配对要求 B 支持 `v: 2`。旧版 B 沿用原配对流程，在“请求”里批准；A 在名单为空时默认写入 `<B节点>/*`（`bash=1`），随后由 A 的 `admin` 按需收紧名单。
- 旧版 B 批准配对时勾选“提供给对方的 Agent”建立的回连，仍作为 B 给 A 的独立 Link 接收。

## 升级

按原库版本备份为 `iridium.db.v<版本号>.bak`。只追加升级步骤，按顺序执行未完成的步骤。将每个登录、每条 Link、每台 Computer 的归属和授权结果写入 `iridium.access.txt`。从正式版直升和经过 Beta 升级应得到相同结果。

1. 本机（`0.3.0-access`）
   - `guest=0` 的本机登录获得 `host` 的 `admin=1, bash=1`。`guest=1` 的组权限取自 `login_guilds`。
   - 逐条核对 `login_channels`，缺少本人时补入频道成员。升级后仍能进入这些频道，权限只在相应频道生效。
   - 迁移后删除 `logins.guest`、`login_guilds`、`login_channels` 和旧访客缓存。本机 Master 留空，由本机入口用 `ir master <登录>` 或在本机窗口指定。
2. 单向 Link（`0.3.0-link-access`、`0.3.0-drop-link-master`）
   - `0.3.0-link-access`：每条原记录保留 `offered` 和 `groups`，设置 `on=true`，并在 `link:<ID>` 名单中给 `<对面节点>/*` 写入 `bash=1`。原有双向连接按两个方向分别迁移，未完成的回连继续交付。
   - `0.3.0-drop-link-master`：将 `links.json` 中残余的非空 `master` 写入 `access`（`machine='link:<ID>'`、`who=<master>`、`bash=1`），随后重写 `links.json` 清除 `master` / `masterName` 字段。
3. Computer（`0.3.0-personal-computers`）
   - 个人电脑不再在设置左侧保留独立“接入电脑”分组，全部收归至用户个人页（设置 → 「你」），通过服务端下发的原生脚本（`/connect.sh`、`/connect.ps1`）连接并自动停掉同机遗留的 `iridium computer`。
   - 个人电脑严格锁定到配对时的单个本机登录，不可转让、不可清空归属、不可共享给其他成员，仅归属人本人及其发起的回合可用且可见；删除登录时一并撤销其名下个人电脑。
   - `0.3.0-personal-computers`：删除所有无主或归属登录已失效的个人电脑，清空其余有主个人电脑在 `access` 表中的旧共享记录，保留原文件夹组、历史会话和用量记录。
4. Bot 仍只进点名允许它的频道。

## 提交顺序

1. 先在 `access_table_test.go` 按路由、目标机器和身份列出允许与拒绝结果。覆盖本机入口、Master、仅 `admin`、仅 `bash`、仅 `guild`、Bot、Link 和 Computer，含私人电脑单独接入及与 Link 并存。
2. 建 `access` 表，迁移本机和 Computer，统一机器判权。核对原共享、私人目录、历史记录和用量，移除旧访客和电脑共享数据源。
3. 接入名单和邀请，电脑共享改用同一套名单接口。
4. 迁移 Link 的开关、Master 和范围。给的一方按名单判权，提供 `GET internal/link/access`。
5. 接入新版配对、确认页和一次建两条。
6. 开通回程频道的读、说、@。
7. 撤权时停掉该登录发起的回合，关掉它的终端，删除它留下的定时唤醒和命令。已开的 Agent 保留。
8. 设置左栏合为“机器”，提供详情和添加页。私人 Computer 与同设备的 Link 分行显示，分别管理。

## 本版暂不处理

- 只有组权限的成员仍可能通过免审批 Agent 使用机器。
- 网页终端里的 `ir` 仍按本机入口处理。
