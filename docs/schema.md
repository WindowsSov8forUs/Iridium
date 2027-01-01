# 数据库结构与升级约定

Iridium 的持久化元数据保存在单个 SQLite 数据库中。对话原文仍归各 Agent 在磁盘上的自有记录，审批提问现场产生、不落库；SQLite 只存叠加在会话之上的归属、频道、身份、权限名单、用量与加密凭据。

## 库文件与运行约定

- **位置与权限**：默认位于状态目录 `~/.local/state/iridium/iridium.db`（连同 `-wal` 与 `-shm`），打开前强制收敛为 `0600`（库内含应用 TOKEN 哈希、通行密钥、验证器密文与加密凭据）。
- **驱动与参数**：使用纯 Go SQLite 驱动（无 cgo），打开时启用 `WAL`、`foreign_keys=1`、`busy_timeout=5000`、`synchronous=NORMAL`、单连接页缓存 `8 MiB`、检查点后 WAL 上限 `16 MiB`；写事务统一使用 `BEGIN IMMEDIATE`。
- **升级前自动备份与保留策略**：打开已有库时检查 `PRAGMA user_version`；若大于 `0` 且小于当前 `len(schema)`（见 `internal/store/store.go`），先通过 `VACUUM INTO` 写入同目录临时文件再原子改名为 `iridium.db.v<原版本号>.bak`（`0600`），已存在同名备份则保留不覆盖，全新库（版本 `0`）不生成。迁移成功后自动清理仅留最近 **2 份**常规备份（`maxBackups = 2`）；后台定期维护最多保留 **3 份**常规备份，并清理过期临时备份、单元日志、堆栈与冷日志（详见 `internal/server/storage.go`）。

## 核心表结构

当前架构迁移列表以 `internal/store/store.go` 的 `schema`（`len(schema)`）为准，不在文档中手抄固定版本号与表总数；全文索引虚表为 `channel_fts`。核心表按领域划分如下：

### 1. 身份与权限名单

- **`access`**（主键 `(machine, who)`；含 `admin`、`bash`、`all_groups`、`guilds`、`harness`、`share_link`、`icu` 等列）：按机器授权名单，仅存**使用者**。
  - `machine`：`host`（本机）、`link:<ID>`（单向 Link）、Computer 对应的 `apps.id`、`phone:<ID>` 或 `secret:<NAME>`。
  - `who`：统一写 `<节点>/<登录>`；仅 Link 名单允许通配 `<对面节点>/*`。
  - 权限语义、默认值与群组/Harness/桌面控制组合规则统一见 `docs/access.md`。
  - **Master 不写入 `access`**：本机 Master 存于 `meta` 的 `master` 键，Computer 的 Master 存于 `apps.owner`；将某登录设为 Master 时移除其 `access` 使用者行。
- **`apps`**（主键 `id`）：本机节点、已接入 Computer 与已配对 Link 的应用记录，含 `type`、`token_hash`、`owner`、`agents_off` 与别名。
- **`logins`**（主键 `(app, id)`）：本机（成员与 Bot，Bot 的 `id` 以 `bot:` 开头、`owner` 是创建者）与各应用的登录身份、头像、通行密钥（`passkeys`）、远端 Agent 种类与运行身份（`agent`、`runs`）。迁移 85 已移除旧 `guest` 列，迁移 109 已移除 `totp*` 列。
- **`bot_tokens`**（主键 `bot`）：Bot 的 TOKEN 哈希，没有行就是还没接入。
- **`web_sessions`**（主键 `hash`）：网页、桌面端与 CLI 设备登录会话、设备公钥（`pub_key`）、短期 Cookie 截止时间（`cookie_until`）与桌面接入机器（`machine`）。
- **`invites`**（主键 `id`）：待接受的邀请与已有登录签发链接；权限槽位存在 `perms`（JSON，已由 `0.3.0-access-invites` 统一为 `admin`、`bash`、`guilds`、`harness`、`channels`）。
- **`secrets`** / **`secret_uses`**：AES-256-GCM 加密凭据（主密钥在同目录 `secrets.key`）及注入审计日志。

### 2. 频道、消息与检索

- **`channels`**（主键 `id`）：频道名、工作目录、所在机器与创建者。
- **`channel_members`**（主键 `(channel, member)`）：成员关系、Agent 唤醒规则（`triggers` JSON 数组）、已读位点（`seen`）、频道称呼（`nick`）与审批转发名单（`approvers` JSON 数组）。
- **`channel_messages`**（主键 `(channel, seq)`）：频道消息流水、来源（`origin`）、跨节点跳数（`hop`）、撤回标记（`gone`）、引用（`ref`）与改写标记。
- **`channel_fts`**：FTS5 虚表（`unicode61`），为 `POST /v1/internal/recall` 提供跨频道消息全文检索。
- **`channel_kinds`**（主键 `(channel, seq)`）：“聊天记录”的索引，每条消息是什么、带什么（位）与作者；由消息算出，消息一改触发器就删掉它那行，用时补算（`docs/channels.md`“聊天记录”）。
- **`channel_reads`** / **`channel_ats`** / **`channel_reactions`** / **`channel_recalls`** / **`channel_marks`**：成员已读位点、未读 `@` 提醒、表情回应、撤回记录与各人的书签。
- **`channel_scripts`** / **`script_runs`**：频道脚本定义、触发器、色标与历史执行输出。

### 3. 会话、工作区与执行追踪

- 迁移 86 起群组可以不绑目录（`workspaces.path` 为空表示未绑定）；迁移 101 已将非空路径索引改为普通非唯一索引，允许同目录多个群组。头像沿用 `avatars`，键为 `guild:<组 ID>`。迁移和解绑保留原组 ID 和 `assignments` 中的频道归属，`manual=1` 表示手动分组。
- **`shown`**（主键 `(agent, session)`）：显示/归档标记与静默时间。
- **`session_settings`** / **`names`** / **`agent_names`** / **`allow_rules`** / **`openers`** / **`session_before`** / **`ungrouped`** / **`gone_folders`**：单会话覆盖配置（空闲回收、模型、模式、思考深度、预设）、会话改名、工具放行规则（`allow_rules`）、创建打开者（`openers`）与消失目录追踪。
- **`inputs`** / **`calls`** / **`injections`** / **`ledgers`**：发往 Agent 的输入队列与扣费方（`payer`）、回合调用状态、上下文注入与提示词账本。（`cli_cursor` 仅保留存量记录读取，不再自动采集。）
- **`usage`**（主键 `id`）：按回合与模型记录 token、费用、发起终端（`terminal`）、经由应用（`via`）、执行机器（`machine`）与所属频道（`channel`），进行中就记：`open` 是还没结束的回合的行，`turns` 是这行算几个回合。
- **`quota_readings`**：各账号额度窗口的变动，一行一次读数：时间（`at`）、agent、`provider`、账号（`account`）和登录标记（`login`）、套餐（`plan`）、窗口（`span`、`model`）、已用百分比（`percent`，照读到的记，倒退也记）、重置时间（`resets_at`）。和上一行一样就不记；保留 90 天。

### 4. 资料、角色、偏好与系统键值

- **`profiles`** / **`avatars`** / **`profile_told`**：成员简介、角色人设（`persona`）、背景、头像缓存与已下发快照。
- **`templates`**、**`appearances`** 分别存系统设定和外观信息。按登录查最近使用时分别关联 `template_uses` 和 `appearance_uses`。迁移 125 按相同 ID 与创建时间识别迁移 124 拆出的卡片，把仍有的外观头像复制给模板。两份头像此后独立，分别用 `t:<ID>` 和 `a:<ID>` 读写。
- **`favorites`** / **`favorite_colors`** / **`favorite_names`** / **`pins`** / **`session_colors`** / **`session_order`** / **`folder_colors`** / **`folder_order`** / **`folder_pins`** / **`group_order`**：个人收藏夹、置顶、色标与列表排序。
- **`machines`** / **`devices`** / **`outbox`**：执行器最近心跳信息、终端设备标识与外部插件 24 小时事件队列。（`permissions` 为历史遗留占位表，现行权限统一在 `access`。）
- **`meta`**（主键 `key`）：通用键值表，存放本节点 ID、本机 Master（`master`）、已完成的一次性升级步骤标记（`upgrade:<步骤名>`）以及远端会话状态前缀等。

### 已退出的历史表

随版本演进已彻底删除的表不再存在也不应被读取：`notes`、`note_folders`（迁移 42 删除）；`push_subscriptions`、`push_rules`、`public_links`（迁移 63 删除）；`login_guilds`、`login_channels`（迁移 85 删除）；`channel_sync`（`0.2.111-no-own-channel` 删除）；`agent_nicks`（`0.3.0-active-names` 迁入 `agent_names` 后删除）；`memories`（`0.3.0-drop-memories` 删除，记忆系统已移除，仅保留角色人设 `persona` 与跨频道消息搜索 `recall`）。

## 架构迁移与升级阶段机制

Iridium 把结构变更与数据迁移明确分为两层：

1. **架构迁移（`PRAGMA user_version`，按 `internal/store/store.go` 的 `schema` 顺序执行）**
   - 打开数据库时按顺序在单个事务内执行，负责建表、删改列、建索引及同事务内的纯 SQLite 数据改写。
   - **前提**：此时服务、鉴权门、磁盘会话与配置文件尚未加载，不能依赖登录名单或节点上下文。
2. **一次性升级步骤（写入 `meta` 的 `upgrade:<版本>-<名称>`）**
   - 每步成功后写入 UTC 时间戳标记，后续启动跳过；若返回错误则不写标记，下次启动自动重试。
   - 按守护进程启动顺序严格分为四个阶段：

| 阶段 | 执行时机 | 适用范围 | 代表步骤 |
|---|---|---|---|
| **1. 加载会话前** | 建库完成、尚未扫描磁盘会话 | 磁盘遗留状态清理、节点全称 ID 归一 | `0.2.109-link-sessions`、`0.2.126-node-ids`、`0.2.127-rename-leftovers` |
| **2. 加载会话后、建服务前** | 会话清单已读出、尚无外部请求并发读写 | 调整会话归属与自有频道结构 | `0.2.109-own-channels`、`0.2.111-no-own-channel` |
| **3. 鉴权门开启前** | 服务对象就绪、鉴权门未打开 | 仅需库与本地配置的离线数据转换 | `0.2.109-file-refs` … `0.2.124-wake-gone` |
| **4. 鉴权门开启后** | 鉴权门已打开，可读取本机登录与端点列表 | 依赖登录身份、端点类型、权限名单与收口清理 | `0.2.113-names` … `0.3.0-drop-memories`、`0.3.0-access`、`0.3.0-access-invites`、`0.3.0-link-access` |
| **5. 网页层就绪后** | `webapp` 已创建，可读写通行密钥与设备列表 | 依赖 Passkey 或浏览器设备状态的升级 | 如 `0.3.0-wake-people`（见 `internal/server/server.go`） |

其中 `0.3.0-access`（迁移 Computer 共享并移除 `meta` 中的旧 `computerUsers:<应用 ID>` 键）与 `0.3.0-link-access`（迁移 Link 开关与 `<对面节点>/*` 名单）完成后，会将所有本机登录、Computer 与 Link 的归属及权限清点写入状态目录 `iridium.access.txt`（`0600`，不含任何凭据或 TOKEN），供运维核对。

## 开发约定与易错点

- **零运行时兜底**：旧数据格式、废弃列与旧别名必须由架构迁移或一次性升级步骤一次转换完毕；运行时代码只认当前唯一形态，禁止残留兼容读取或双轨分支。
- **迁移号与升级步骤只追加、不插队、不改旧**：
  - 新建表或改列只追加在架构迁移列表末尾，严禁修改已发布迁移或在中间插号；并行分支开发前必须先确认最新版本号，避免冲突占用同一编号。
  - 已发布的一次性升级步骤同样只往末尾追加、不编辑旧步骤逻辑（`0.3.0-drop-memories` 移除已无目标表的 `0.2.121-memory-channels` 属于整表废弃的唯一特例，后续不得援引）。
- **勿过早访问登录或网页层状态**：需查询登录列表、端点类型或人名冲突的升级放在第 4 阶段（鉴权门开启后）；需读写通行密钥或设备列表的升级放在第 5 阶段（网页层就绪后）。
- **步骤必须幂等且不得吞错**：失败步骤会在下次启动重跑，需保证中途中断后重复执行结果一致；遇到读写错误必须原样返回，避免写入误导性的完成标记。
- **正式版直升与 Beta 渐进升级等价**：从上一正式版一步升级到新版，与按序经过所有 Beta 升级，最终库表状态与 `iridium.access.txt` 清点结果必须完全一致。
- **测试不逆序清空全量升级标记**：编写升级测试时，只清除被测步骤自身的 `upgrade:<名称>` 标记；若批量清空早于删表步骤的旧标记，会违背真实执行顺序并触发对已删表的查询失败。

## Agent 归属表与同步键（迁移 128）

- 架构迁移 128 新增 `session_ownership` 表（列：`session`、`for_channel`、`home`、`created_by`、`remote_runs_in`、`remote_recoverable_in`、`rev`），升级前仅留自动生成的 `<db>.v127.bak`（不再另存 `.pre-agent-id.bak`）。
- 频道节点 `meta` 中保留的按会话同步键：`far-seq:<sid>`（单调递增序号）、`far-dirty:<peer>`（待确认会话集合）、`far-ownership:<sid>`（裁剪后的对端归属快照与版本基准）。
- 运行节点 `meta` 中的 `arch-released:<sid>/<peer>` 键记录本节点已自行归档该会话（仅对支持归属同步的对端写入，不删 `held:`）：迟到的 `Close` 消费该标记后仅放手而不再次归档（重启不丢）；会话被重新 `Open` 成功、或对端报告仍有活跃频道且运行节点当前未归档时清除。
- 频道的 `archived:<ch>/<member>` 名单长期保留（存储昵称与唤醒规则，用于带回），不属于旧版兼容记录。
