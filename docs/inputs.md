# 给 agent 的东西

kumo 2026-12-06 批准，0.2.112 起实现。

## 术语

| 中文 | 给 agent、代码里 | 含义 |
| --- | --- | --- |
| 工作频道 | work channel | 叫起这个回合的频道。这个回合的工具调用和最后的回复都发到这里。每次输入外层的 `<channel>` 就是它。 |
| 驱动工作区 | driver workspace | 驱动它的进程在哪个文件夹下跑，它读写的文件都在这里（别的电脑上时写成 `/@ir/<电脑>@<节点>/<路径>`）。开会话时定下，不变。写在系统提示的 `<self driver-workspace>` 里。 |
| 成员表 | members | 一个频道里谁是谁：短名对应完整 ID。给一次，变了再给（术语表里不再解释，2026-12-07）。 |
| 账 | ledger（只在 Ir 内部） | Ir 记着已经告诉过这个会话什么。不给 agent 看。 |

代码：`route.Router.Working` 已改名 `WorkChannel`；会话的 `cwd` 字段不改名（各家 CLI 的协议），说明和文档里一律叫驱动工作区。

## 新的

### 三种话

| 种类 | 外壳 | 里面 | 范围 |
| --- | --- | --- | --- |
| 系统提示 | `<self>` `<rules>` `<ir>` `<role>` | 自己是谁和驱动目录、术语与频道规则、`ir` 用法、角色 | 整个进程 |
| Ir 的话 | `<iridium>` | 属于这个人的：`<changed>`（改名、改颜色、改角色模型模式、版本更新）、`<todo>`（起名字、选颜色）、这个回合的人的电脑（见“电脑”）、事件（刚被邀请进频道时请它打招呼、`on` 和定时唤醒它的那几行、存了凭据、它开的 agent 没说话、纯文本 @、额度恢复、重启后接着做、auto 拦下一步时可请人确认（每回合一次，插进当前回合，不在跑时随下一份输入）） | 这个会话 |
| 频道的话 | `<channel id name named-by ir>` | 属于这个频道的：`<members>`、`<todo>`（起标题）、`<more>`、消息和事件（`<event>`） | 一个频道 |

系统提示（不设字数上限，只统计各段字数，`assemble.Record`；kumo，2026-12-07 定稿）：

```
<self id="agent:2a13937e-…" name="Mio" ir="Kumo" os="Linux" driver-workspace="/home/iridium/kumo/Iridium" language="Chinese"/>
<rules>含术语简释（work channel / driver workspace / #123）、发言与 `<at name="…"/>` 规则、状态标签（`<iridium:next>` / `<iridium:working/>` / `<iridium:done/>`）、不把系统提示与 `<iridium>`/`<todo>` 引述到频道（原文以 `internal/prompts/templates/rules.tmpl` 为准）</rules>
<ir>ir api 的写法，不熟的先查 ir api help；电脑和路径；ir sh、ir cp（带例子）、icu；/@ir/ 文件用哪个工具；频道（ir say、ir read、ir find）；回复里放文件；服务和网页看哪个帮助；凭据、GitHub；审批卡、403、中断时怎么做</ir>
<role>…</role>
```

一次输入（Ir 的话在前，有才给；频道的话在后）：

```
<iridium>
<changed reason="Iridium 0.2.113: your nick is now your name (PATCH internal/self name=); …">…</changed>
</iridium>
<channel id="88baf9d5-…" name="computer 接入条件" named-by="kumo" ir="Otae">
<members>
<member name="Haku" id="agent:5f3c…"/>
</members>
<todo>name this channel</todo>
<more count="12"/>
<message id="1546"><author name="Haku"/>…</message>
<message id="1549"><author name="kumo" id="kumo"/><at name="Mio"/> 原文</message>
</channel>
```

- 消息照 Satori：`<message id>`，发言者是子元素 `<author>`，`name` 是成员表里的名字（它在这个频道里的名字，`channels.md`“称呼”）；来自其他 Link 节点或外部 Bot 平台的发言者另带 `platform="<节点/平台名>"`（如 `<author name="kumo" platform="Kumo-2"/>`），本节点成员不带 `platform`。完整 ID 只在成员表里。
- 消息按顺序，只放它还没看到的、不是它自己说的；叫它的那句自然在最后。
- 至多 20 条、4000 字：先放人的话和 agent 每轮最后的回答，剩下的位置放还在跑的回合里的进度行，各自从新到旧，写出时按顺序。回答之前的进度行不给，点了它的名或带文件的除外（kumo，2026-12-24：7 天里 4,497 次输入有 396 次漏了人的话或回答，多是被进度行挤掉的）。没给的话和回答写 `<more count>`，进度行不计；叫它的那句不截，超过 2 万字才截并说怎么读全文。
- Agent 用 `<at name="Mio"/>` 叫人。同名时按 `<members>` 和 `<author>` 的 `platform` 区分，写法见 `channels.md` 的“称呼”。也可以用 `<at id="完整成员 ID"/>`。Agent 写纯文本 `@名字` 不叫人，反引号里的 `<at>` 原样显示、也不叫人；只是提到谁就写名字，不带 `@`。人和应用仍可用纯文本 @。引用用 `<quote id>`。
- 正文只转义 `<`、`&`（Satori）。
- `<guild id name folder/>`（kumo，2026-12-06）：频道所在的文件夹组，和成员表一样账上没有或变了（换组、组改名、改路径）才给。`id`、`name` 是组的；`folder` 是频道自己所在的文件夹（它的目录：组的文件夹或它下面的一层），不是组的文件夹（2026-12-10：`StarFX/ir` 里的频道只被告知 `StarFX`，另一台 Iridium 跑的 agent 不知道活在哪）；频道没有目录才给组的。没手动放进组的按侧栏的算法：包含它目录的最深的组；哪个组都不在只给 `folder`。`folder` 照地点的写法写全（`/@ir/host@<本机名>/~/x`、`/@ir/mac@<本机名>/Users/k/x`）；另一台 Iridium 跑的 agent 看到的也是这样，那台认这边自己的名字（`link.md`）。（原 `<glossary>` 已合并进 `<rules>`。）
- `<members>`、频道名：账上没有或变了才给。`<members>` 只列频道里的 agent；人类/非 agent 发言者首次说话时在 `<author name="…" id="…"/>` 内联带一次 `id`，不再因新人发言重发整张成员表。频道名是新的时带 `named-by`：谁起的，按成员表里的名字（kumo，2026-12-06：agent 能改任何频道的名，人起的也能改）。`<todo>`：第一次给，隔 10 次叫起再提一次，做了不提。
- 名字由服务端名字池自动抽取（`channels.md`“名字池”）；空闲名字不多于 5 个时在 `<iridium>` 提醒询问是否添加名字或归档旧 agent。仅缺少名字或颜色且未走自动池时才发 `<todo>`，取名时避开运行节点上所有已用名字，也可以从最多 6 个空闲候选中选一个。选颜色时优先用本频道还空着的颜色。
- 自己造的元素：`<iridium>` `<changed>` `<prompt-now>` `<todo>` `<guild>` `<members>` `<member>` `<more>` `<event>`，`<channel>` 上的 `named-by`、`ir`。

### 事件

Iridium 不是频道成员，不在频道里写消息（kumo，2026-12-07）：`<channel>` 里没有作者是 Iridium 的 `<message>`，成员表里也没有它。

- 频道的事件只给三种：`join`、`leave`、`rename`，按顺序夹在消息之间，`by` 是做的人（成员表里的名字，没人做的不带）。不算“没看到的消息”，也不算点了它的名。别的事件（唤醒变了、没转交、无回复…）不给。

```
<event id="5" type="join" by="kumo"><at name="Rin"/> joined</event>
<event id="6" type="rename" by="Rin">Rin is now <at name="Rina"/></event>
<event id="7" type="leave" by="kumo">Haku left</event>
```

- 刚被邀请进频道（网页的邀请，`greet`）：不发消息叫它，`<iridium>` 里一行 `kumo invited you to this channel: greet everyone in a sentence or two, saying who you are.`（不知道谁邀请的：`You were added to this channel: …`），`<channel>` 里照常是它没看过的话，最后是它自己的 `join`。招呼不算正事：不借它起频道标题（`relay.Delivery.Greet`）。
- `on` 的事件唤醒、定时唤醒：那几行（“定时 09:00 → @Mio”和 `[woken: …] 给它的话`）放在 `<iridium>` 里，同样不发消息叫它（`relay.Delivery.Own`）。
- 模板：`channel.tmpl` 的 `event`、`event-join`、`event-leave`、`event-rename`，`iridium.tmpl` 的 `event-greet`（`testdata/greet.golden`、`events.golden`）；工作频道的几行见“五个时机”（`testdata/work.golden`、`posted.golden`）。

### 五个时机

| 时机 | 送什么 | 唤醒 |
| --- | --- | --- |
| 1. 起进程（新开、重启） | 系统提示 | 不 |
| 2. 被叫起（@，或它的唤醒条件命中） | Ir 的话（有才给）＋频道的话 | 开一个回合，这个频道是工作频道 |
| 3. 回合中，工作频道有叫它的新消息 | 频道的话，只有消息 | 插进当前回合 |
| 4. 它用 `ir` 往某个频道发话后 | 那个频道它没看到的消息，附在工具结果里 | 不 |
| 5. Ir 的事件（额度恢复、重启后接着做） | Ir 的话 | 接着原来的工作频道 |

- 回合中别的频道叫它：也插进当前回合，`<channel id>` 写明是哪个频道（kumo，2026-12-07；之前排队到回合结束）。回合写的话发进开这个回合的频道，答别的频道用 `ir say`。
- 压缩不单独送东西：账清了，下一次 2 补全。
- 工作频道的提醒（2026-12-08；agent 用 `message.create` 往自己的工作频道发，人看到两遍，压缩后、换频道后尤其多）。四行，字由 kumo 定；前三行在 `<iridium>`，只给有 `ir` 的：
  - 压缩后的下一份输入（2、3、5 都算）：`<update reason="compacted">`，说回合的话发到工作频道、`ir say` 只用于别的频道。只说一次。
  - 新回合的工作频道和上一个回合的不同：`event-work-moved`，带旧频道的 ID。第一个回合、没变都不说；插进来的别的频道的叫起不算换。
  - 别的频道的叫起插进当前回合：`event-joined-from`，在那个频道的话前面一行。
  - 4 里往自己当前回合的工作频道发：照发，回执末尾加 `posted-in-work` 一行（接在 `Unseen` 后面，旧的 `ir` 也会印出来）。
  - 上一个回合的工作频道和没说过的压缩次数记在会话的账上（`Work`、`Compacted`），重启后还在。另一台 Iridium 叫起的也给（kumo #180，2026-12-11：同原生）：工作频道按跑它的这台的写法记（`<那台的节点 ID>/<频道>`，调用的 `Ir` 是 Link 的编号，经 `callerApp` 换成节点 ID）；行里的频道 ID 按这个回合的 `ir` 认的写，那台的回合里那台自己的频道不带前缀（`relay.idAt`）。

### Link 节点与轻量 Bash 连接

kumo 2026-12-08：agent 不用自己查这个人有哪些机器、是什么系统。

- 在 `<iridium>` 里（`iridium.tmpl` 的 `computers`）：分别列出该成员有权访问的 Link 主机与轻量 Bash 连接，空项省略：
  - `kumo's links: host@otae (Linux), host@macbook (macOS, files only)`
  - `kumo's Lite Bash: kumodeMacBoo (macOS), kumo-win (Windows, not connected)`
- 谁的：这份输入的人（`Delivery.Origin`：人发的话是他；agent 叫起的是那个 agent 回合的人）；插进正在跑的回合时，是这个回合的人（`JoinedOrigin`：一轮从开始到结束都算开它的那个人，别人的话插进来、访客的也一样，照常交给 agent，不改这一轮算谁的；kumo，2026-12-15），不是这份输入的人。仅在用户有权访问 Link 主机或轻量 Bash 连接时输出（空项省略）；没人的（订阅、脚本、本机不登录）与应用的登录不给。时机 5（额度恢复、重启后接着做）不给。
- 列哪些：Link 节点列当前用户通过 `receivedGrant` 有权访问的 `host@<node>`（带对端 `LinkAccess.OS`、无 Bash 权时标 `files only`、离线标 `not connected`）；轻量 Bash 连接列和 `ir sh`/`ir cmd`/`ir ps`/`ir cp` 能用的一样（`usesComputer`、`termsAt`，同 422 `no_such_computer` 列的），系统按 `<self os>` 的写法，没连上的写 `not connected`。`host`（这台 Iridium 自己）只给驱动在别的机器上的 agent：在本机跑的 `<self os>` 里已有。
- 什么时候：这个人在这个会话里的第一份输入（2、3 都算）；之后列表变了（加入、离开、改名、连上、断开）的下一份；压缩后的下一份。会话的账记着给过谁、给的那行的哈希（`Computers`），压缩清掉，重启后还在。
- 系统提示里不再指向 `GET internal/apps`（`ir.tmpl` 的路由表、`ir api help` 里的指引）：给错了一看便知，不让它去查。路由还在，人和网页用。
- 另一台 Iridium 叫起的回合：列这个人在那台能用的电脑和那台的主机，跑它的这台拼（`link.md`“告诉它”）。
- 时机 5 的两种事件都新建一次叫起，回复仍送到被打断的频道。引用的消息可以是插话，执行身份仍取原回合保存的发起人。计费来源取开头的输入，不从会话最后一条输入猜人。
  - 额度恢复时根据 `NoticeQuota` 的恢复时间登记待续记录（Claude、Codex、pi 的 `usage_limit_reached`、agy 的整条单行额度提示）。唤醒词提醒先用 `ir read` 查看停下后的新消息，已交给别人或完成的不重复做。同一频道重复耗尽只保留最新一次等待；提前放行或同一频道后续正常完成一轮（非额度耗尽当轮、未出错、未被停止）会撤掉该频道待触发的纯额度等待，不影响其他频道及重启、审批、凭据和终端等待。没有恢复时间或跨节点会话不定时唤醒。已离开频道的不续跑。
  - 重启后，原进程已退出、没有回复也没有停止或报错的调用，先保存续跑记录再关闭旧调用。原进程仍由 holder 托管时照常补发遗漏的回复。
  - 续跑使用固定输入 ID。忙碌、等审批、离线或发送失败时保留记录，接收后清除。重启从会话账恢复。输入去重只覆盖消息投递，外部动作要另行核对执行结果。

### 在别的电脑上干活

kumo #220，2026-12-24：频道的目录在别的电脑上时，活留在那台做。之前 7 天里，Kumo-2 上的 Claude 在这类频道里跑的编译和测试，约 620 次在 Kumo-2，约 990 次在频道那台；用户写明了那台的路径，也有被拉到 Kumo-2 改的。

- `<rules>` 第一行：`<guild folder>` 是做活的地方，草稿副本、编译、测试也留在它那台电脑（`ir sh`）。之前写的是“usually where work starts”。
- 提示：Claude 在自己的电脑上跑编译或测试时，命令结果旁边附一行 `This ran on your computer; this channel's folder is on host@Otae-1.`（`channel.tmpl` 的 `ran-away`）。一轮一次，不拦命令；目录就在它自己那台时不说。
  - 只陈述事实，不写“去那边跑”：写成要求时，用户明说在 agent 那台做的活，haiku 8 次里 8 次被推回去；只写事实，8 次都留下，而已经克隆到自己这台的 8 次里 7 次回到频道那台。
  - 走 Claude 的 `PreToolUse` 钩子（`ir _claude-hook`，`internal/cli/builds.go` 认命令，heredoc 和引号里的不算），问 `POST internal/self/ran-away`（`api.md`）。别的 agent 还没有。

### 账（校对）

两层，和话的两层对应：

- 会话的账：进程启动时的系统提示哈希（`BaseSystem`、`BasePersona`）、之后用 `<update>` 给过、还在上下文里的那份提示的哈希（`ToldUpdate`）、名字、颜色、角色模型模式、角色说明哈希、叫起次数、待办提过几次、等着下次说的提醒、等额度恢复接着做的那次叫起（`Back`）、上一个回合的工作频道（`Work`）、没说过的压缩（`Compacted`）、给过谁电脑的那一行（`Computers`，按人记哈希）。
- 频道的账（每个频道一份）：给过的成员表（哈希和表外的人）、频道名、文件夹组、叫起次数、待办提过几次。读到第几条是成员自己的（`channel_members.seen`），不在账上，压缩、重启也不动。

存在库里（`ledgers` 表，迁移 69）。每次送 2、3、5 前拿账和现在比，只给不同的。

| 来源 | 情况 | 结果 |
| --- | --- | --- |
| 系统 | 版本更新，提示改了 | 只给进程还拿着旧提示的（一直在跑的；续接时不重读提示的 Codex、agy）：它手上的（`ToldUpdate`，没有就是 `BaseSystem`）不是当前这份时，在 `<update reason="updated">` 里给现在的 `<rules>`、`<ir>` 全文（`assemble.Instructions`），写明替换旧的，末尾一句说回合的话发到哪个工作频道。只给一次；规则只有系统提示这一份文字（kumo，2026-12-23）。Codex 用 `thread/inject_items` 作为 developer 消息（旧 Codex 照放进这一轮）。Claude、pi、dsh 起进程（含续接）都重读提示，不送 |
| 系统 | 版本更新，工具挂载改了 | `proc.json` 记启动时的驱动工具指纹（`ToolsHash`：hooks / MCP / extension / allow 规则）。进程空闲过 `givenFor` 后由 `reapOnce` 静默停掉，下次消息自动续接拉起新进程挂上新工具 |
| 系统 | 进程重启 | 系统提示重给；频道的账不动：续接的是原会话，给过的话还在（kumo，2026-12-24；之前按进程号作废，7 天里同一份成员表重发 744 次，约占全部输入的 3%）。Codex、agy 例外：续接的会话沿用开头那份系统提示（Codex 的 `developerInstructions`、agy 只在 `session/new` 给），`BaseSystem` 保持旧值，靠 `<update>` 补齐（`agents.Info.KeepsPrompt`） |
| 系统 | 上下文压缩 | 频道的账、`ToldUpdate` 和 `Computers` 清掉；下一份输入的 `<update reason="compacted">` 只说回合的话发到哪个工作频道、`ir say` 只用于别的频道。系统提示压缩后还在（2026-12-23 各压两次：Codex 0.178、agy、dsh 0.2.2 答得出只有系统提示里才有的事；OpenCode 1.19 的请求里原样带着；pi 1.10 把它整份存进压缩记录）；还拿着旧提示的，压缩丢掉了后来给的那份，再给一次全文（`KeepsPrompt` 会话若中途改过角色，一并重补 `<role>`） |
| 系统 | 这个回合的人的电脑变了 | 他的下一份输入的 `<iridium>` 里重给那一行 |
| 系统 | 新回合的工作频道和上一个回合的不同 | `<iridium>` 里一行，带旧频道的 ID |
| 人为 | 它的角色、模型、模式、记忆被人改了 | `<iridium><changed>` |
| 人为 | 它的名字被人改了 | `<iridium><changed>` |
| 人为 | 它的颜色被人改了（`a person coloured you green`，去掉是 `a person took your colour; you have none`） | `<iridium><changed>`；系统提示里没有颜色，进程重启过也说。加颜色之前记的账没有这一项（`Color` 为空指针）：不说，记下现在的 |
| 人为 | 谁改了名字、频道里的名字；成员进出 | 那些频道的 `<members>` 重给 |
| 系统 | 它进频道或改名后在那个频道撞了名，成了 `<名字>-2` | `<iridium>` 里一行事件，只说一次 |
| 人为 | 频道改名 | `<channel name named-by>` 是新的 |
| 自己 | 自己改名字、颜色、角色说明 | 记到账上，不再告诉它 |

压缩：五种 agent 压缩时 Ir 都收到 `NoticeCompacted`（agy 除手动 `/compact` 外，按 `usage_update` 高水位骤降识别自动压缩；Codex 兼收 `thread/compacted` 兜底）；Claude 的摘要在它的记录里读得到，只拿来统计压缩后还剩多少，不拿来判断。

### 依赖注入

```
Satori 层（Identity、Channels、Records）
   │ Facts：成员表、频道名和谁起的、会话自己的事实
中间层 relay
   ├─ route：谁叫的、工作频道（WorkChannel）
   ├─ Ledger：会话的账、频道的账（Get、Put、Reset）
   └─ Composer：Iridium(这次要说的)；Channel(这次要说的)；系统提示 assemble.System(self)
   │ 每段 {种类, 节: [{名字, 文字}]}，字数记账时算
驱动层（每种 agent 一个）
   ├─ 系统提示怎么挂：Claude、pi append-system-prompt；Codex developerInstructions；dsh 它自己的文件
   ├─ 输入怎么送：插进当前回合，或排队等回合结束
   └─ 压缩、重启：通知中间层（NoticeCompacted、NoticeStarted）→ Ledger
```

代码：`internal/relay/words.go`（Facts、Composer、账的比较）、`internal/ctx/ledger`（账的类型和接口）、`internal/store/ledger.go`（库里的账）、`internal/ctx/assemble`（拼）、`internal/prompts/templates/*.tmpl`（字）、`internal/server/inputs.go`（Facts 的实现）。只有 `assemble` 能引 `prompts`（boundary_test）。

- 跨 Ir：频道在哪台，哪台拼频道的话、记频道的账（`<channel ir="那台">`）；跑它的那台拼系统提示和 Ir 的话、记会话的账（`relay.Linked`）：频道那台不写 `<iridium>`，它的事件（邀请后的招呼等）和这是叫起还是 Ir 的话，随调用的字段带过去（`session.Call` 的 `events`、`kind`），跑它的那台只读字段，把自己的话和这些事件拼成一个 `<iridium>`，放在频道的话前面，同原生（第一次就有 `<todo>`）。压缩、重启的通知由跑它的那台转过去。
- `prompts/texts/` 109 个碎片合成 8 个模板文件：`self` `glossary` `rules` `ir` `profile`（role）、`iridium`、`channel`、`lines`（附件、拒绝的说明）。

### 记账

- 注入单按段、按节记：名字、字数，加总字数和全文（`assemble.Record`）。旧的注入单照样读得出全文。
- 网页“上下文”窗口每份标总字数，展开看每段每节（名字按界面语言）。

## 实现细节

- 人和应用写的纯文本 `@名字` 仍然叫人：网页和 CLI 的输入框发的是 `@名字` 文本，不是 `<at id>`。只有 agent 的纯文本 `@` 不叫人。
- 读到第几条不挪到账上：它本来就在库里（`channel_members.seen`），给出时前移、收回时后退（`Unseen`），重启后直接读，不重算。账在压缩、重启时清掉，读到哪不该跟着清；它还被发送检查（`ir` 发话前没看到的）和会话接续（`MoveAgent`）用着，挪过去要两处同步，不划算。
- 额度恢复只认 agent 自己报的恢复时间（Claude 的 `rate_limit_event`、Codex 的额度事件、pi 的 `usage_limit_reached` 错误 JSON、agy 结束时的整条单行额度提示），不看用量页读到的额度窗口。
- 纯文本 @ 的提醒只给本机跑的会话。
- 表情：`<message><author/><quote id/>表情</message>`，没有 id。
- 转给网页的合并转发（`block.list`）里，消息照旧写成字：`<at>` 写成 `@名字`，引用不带。

### 状态标签与回调元素

- **频道状态与回调回复 Satori 扩展元素**：agent 在回复末尾（代码块外）写 `<iridium:next name="…" [platform="…"]>一句话</iridium:next>`（兼容旧 `<at [name="…"] [platform="…"] wait="一句话"/>`）、`<iridium:working/>`（后台任务还在跑、结束后自己汇报：不通知人、不亮等待灯，消息下写“后台进行中”，kumo，2026-12-15；它的绿灯照回复中一样亮着，只亮在说这句的频道，直到它之后的回合以别的状态或不标状态结束、被停止或进程退出，`api.Session.Background`）或 `<iridium:done/>`，服务端解析（最后一行整行只有一个反引号包住的状态标签时，同样算数）并记入消息 `_data.wait`（指向本频道 agent 时自动唤醒交接且不点亮人类黄灯，触顶或投递失败回退提醒人类；指向人时点亮对应人的等待标记；省略 `name` 时若正文已用 `<at>` 仅点名本频道 agent 则归给该 agent，否则按触发者+期间发言人点亮对应人的等待标记）；未调工具的纯文字回合漏标放行，调过工具却漏标才打回一次。回复末尾还可附带最多 4 条 `<button [text="…"]>完整回复句</button>`（兼容 `type="send"`），记入 `_data.buttons`，前端以「`↳` + 完整一句话（1–2 行）下划线回调文本」纵向渲染在消息下方。等待行与 `↳` 保持常规墨色，完成入口仅在 hover/聚焦时轻显。`<button type="secret" name="NAME" [note="…"]>完整提示句</button>` 在原任务频道发出凭据审批卡，保存后续跑原任务。
