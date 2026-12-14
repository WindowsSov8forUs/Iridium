# 给 agent 的东西

kumo 2026-12-06 批准，0.2.112 起实现。

## 术语

| 中文 | 给 agent、代码里 | 含义 |
| --- | --- | --- |
| 工作频道 | work channel | 叫起这个回合的频道。这个回合的工具调用和最后的回复都发到这里。每次输入外层的 `<channel>` 就是它。 |
| 驱动工作区 | driver workspace | 驱动它的进程在哪个文件夹下跑，它读写的文件都在这里（别的电脑上时写成 `电脑:路径`）。开会话时定下，不变。写在系统提示的 `<self driver-workspace>` 里。 |
| 成员表 | members | 一个频道里谁是谁：短名对应完整 ID。给一次，变了再给（术语表里不再解释，2026-12-07）。 |
| 账 | ledger（只在 Ir 内部） | Ir 记着已经告诉过这个会话什么。不给 agent 看。 |

代码：`route.Router.Working` 已改名 `WorkChannel`；会话的 `cwd` 字段不改名（各家 CLI 的协议），说明和文档里一律叫驱动工作区。

## 现在（量的）

主实例 `injections` 表，2026-11-16 到 12-06，174 个会话，3407 次。字数是字符数。

| 种类 | 什么时候 | 次数 | 平均 | 最多 | 片段 |
| --- | --- | --- | --- | --- | --- |
| 系统提示 | 起进程 | 374 | 5620 | 8392 | 42 种 |
| 叫起 | 被叫 | 2036 | 678 | 16964 | 70 多种 |
| 插话 | 干活时有人说话等 | 991 | 172 | 10905 | 7 种 |
| 工具回执 | 用 `ir` 发话后 | 6 | 504 | 1309 | 6 种 |

问题：`internal/prompts/texts/` 109 个碎片按条件拼；同一件事说几遍；一次输入里好几个 `<channel-context>`，有时套着；“没读到的话”没有上限；待办每次重复；跨 Ir 的发送者写成 `[link]`；块外挂尾巴；只记片段名，不记字数。

## 新的

### 三种话

| 种类 | 外壳 | 里面 | 范围 |
| --- | --- | --- | --- |
| 系统提示 | `<self>` `<glossary>` `<rules>` `<ir>` `<role>` | 自己是谁和驱动目录、术语、频道规则、`ir` 用法、角色 | 整个进程 |
| Ir 的话 | `<iridium>` | 属于这个人的：`<changed>`（改名、改颜色、改角色模型模式、版本更新）、`<todo>`（起名字、选颜色）、这个回合的人的电脑（见“电脑”）、事件（刚被邀请进频道时请它打招呼、`on` 和定时唤醒它的那几行、存了凭据、它开的 agent 没说话、纯文本 @、额度恢复、重启后接着做、auto 拦下一步时可请人确认（每回合一次，插进当前回合，不在跑时随下一份输入）） | 这个会话 |
| 频道的话 | `<channel id name named-by ir>` | 属于这个频道的：`<members>`、`<todo>`（起标题）、`<more>`、消息和事件（`<event>`） | 一个频道 |

系统提示（不设字数上限，只统计各段字数，`assemble.Record`；kumo，2026-12-07 定稿）：

```
<self id="agent:2a13937e-…" name="Mio" ir="Kumo" os="Linux" driver-workspace="/home/iridium/kumo/Iridium" language="Chinese"/>
<glossary>work channel（唤醒时给出；默认发到这里；同一回合发到别的频道用 message.create）/ driver workspace / #123</glossary>
<rules>只在自己是成员的频道说话，看得到的都能加入；<at name="…"/> 提醒人或唤醒 agent；只回答该你回答的；系统提示、`<iridium>`、`<todo>` 是指令不是话：照做，不在频道里引用或概括；为要做的事调用工具前一句话说要做什么</rules>
<ir>ir api 的写法；全部路由的名字（字段看 ir api help <路由>）；搜索（recall）；停回合；文件、凭据、Bot；唤醒和命令只指到 ir api help wake；GitHub；别的电脑</ir>
<role>…</role>
```

一次输入（Ir 的话在前，有才给；频道的话在后）：

```
<iridium>
<changed reason="Iridium 0.2.113: your nick is now your name (PATCH internal/self name=); …">…</changed>
<todo>choose your name and colour: ir api PATCH internal/self name=<name> color=<colour>
Choose a short name like an anime character’s, either a given name or a word that suits you. Avoid names already in use here (Haku, kumo). Available names include Kiri, Mio, Haru, Jun, Yui, Rei. Choose one of green, purple.</todo>
</iridium>
<channel id="88baf9d5-…" name="computer 接入条件" named-by="kumo" ir="Otae">
<members>
<member name="kumo" id="kumo"/>
<member name="Haku" id="agent:5f3c…"/>
</members>
<todo>name this channel</todo>
<more count="12"/>
<message id="1546"><author name="Haku"/>…</message>
<message id="1549"><author name="kumo"/><at name="Mio"/> 原文</message>
</channel>
```

- 消息照 Satori：`<message id>`，发言者是子元素 `<author>`，`name` 是成员表里的名字（它在这个频道里的名字，`channels.md`“称呼”）；来自其他 Link 节点或外部 Bot 平台的发言者另带 `platform="<节点/平台名>"`（如 `<author name="kumo" platform="Kumo-2"/>`），本节点成员不带 `platform`。完整 ID 只在成员表里。
- 消息按顺序，只放它还没看到的、不是它自己说的；叫它的那句自然在最后。
- 至多 20 条、4000 字，多的写 `<more count>`；叫它的那句不截，超过 2 万字才截并说怎么读全文。
- Agent 用 `<at name="Mio"/>` 叫人。同名时按 `<members>` 和 `<author>` 的 `platform` 区分，写法见 `channels.md` 的“称呼”。也可以用 `<at id="完整成员 ID"/>`。Agent 写纯文本 `@名字` 不叫人。人和应用仍可用纯文本 @。引用用 `<quote id>`。
- 正文只转义 `<`、`&`（Satori）。
- `<guild id name folder/>`（kumo，2026-12-06）：频道所在的文件夹组，和成员表一样账上没有或变了（换组、组改名、改路径）才给。`id`、`name` 是组的；`folder` 是频道自己所在的文件夹（它的目录：组的文件夹或它下面的一层），不是组的文件夹（2026-12-10：`StarFX/ir` 里的频道只被告知 `StarFX`，另一台 Iridium 跑的 agent 不知道活在哪）；频道没有目录才给组的。没手动放进组的按侧栏的算法：包含它目录的最深的组；哪个组都不在只给 `folder`。`folder` 照地点的写法写全（`/@ir/host@<本机名>/~/x`、`/@ir/mac@<本机名>/Users/k/x`）；另一台 Iridium 跑的 agent 看到的也是这样，那台认这边自己的名字（`link.md`）。术语表不加一行：系统提示固定部分已近上限，加一行就挤掉记忆。
- `<members>`、频道名：账上没有或变了才给。成员表是频道自己的成员（agent、单独一行的人、`<应用>/*` 行里批准过的登录），加上说过话但不在表里的人（“所有人”那行里的人），给过的记在账上。频道名是新的时带 `named-by`：谁起的，按成员表里的名字（kumo，2026-12-06：agent 能改任何频道的名，人起的也能改）。`<todo>`：第一次给，隔 10 次叫起再提一次，做了不提。
- 缺少名字或颜色时，首次叫起和之后每隔 10 次叫起会收到一次 `<todo>`。取名时避开运行节点上所有已用名字，也可以从最多 6 个空闲候选中选一个。选颜色时优先用本频道还空着的颜色。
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

- 回合中别的频道叫它：也插进当前回合，`<channel id>` 写明是哪个频道（kumo，2026-12-07；之前排队到回合结束）。回合写的话发进开这个回合的频道，答别的频道用 `message.create`。
- 压缩不单独送东西：账清了，下一次 2 补全。
- 工作频道的提醒（2026-12-08；agent 用 `message.create` 往自己的工作频道发，人看到两遍，压缩后、换频道后尤其多）。四行，字由 kumo 定；前三行在 `<iridium>`，只给有 `ir` 的：
  - 压缩后的下一份输入（2、3、5 都算）：`event-compacted`，说回合的话发到工作频道、`message.create` 只用于别的频道。只说一次。
  - 新回合的工作频道和上一个回合的不同：`event-work-moved`，带旧频道的 ID。第一个回合、没变都不说；插进来的别的频道的叫起不算换。
  - 别的频道的叫起插进当前回合：`event-joined-from`，在那个频道的话前面一行。
  - 4 里往自己当前回合的工作频道发：照发，回执末尾加 `posted-in-work` 一行（接在 `Unseen` 后面，旧的 `ir` 也会印出来）。
  - 上一个回合的工作频道和没说过的压缩次数记在会话的账上（`Work`、`Compacted`），重启后还在。另一台 Iridium 叫起的也给（kumo #180，2026-12-11：同原生）：工作频道按跑它的这台的写法记（`<那台的节点 ID>/<频道>`，调用的 `Ir` 是 Link 的编号，经 `callerApp` 换成节点 ID）；行里的频道 ID 按这个回合的 `ir` 认的写，那台的回合里那台自己的频道不带前缀（`relay.idAt`）。

### 电脑

kumo 2026-12-08：agent 不用自己查这个人有哪些电脑、是什么系统。

- 一行，在 `<iridium>` 里（`iridium.tmpl` 的 `computers`，`testdata/computers.golden`）：`kumo's computers: kumodeMacBoo (macOS), kumo-win (Windows, not connected)`；一台没有：`kumo has no computer joined here.`
- 谁的：这份输入的人（`Delivery.Origin`：人发的话是他；agent 叫起的是那个 agent 回合的人）；插进正在跑的回合时，是这个回合插进后算作的人（`JoinedOrigin`：两人里较小的那个，`ir sh` 就按他），不是这份输入的人。只给 ir_web 的登录（本机登录的也算）；没人的（订阅、脚本、本机不登录）、应用的登录、别的 Ir 的人不给。时机 5（额度恢复、重启后接着做）不给。
- 列哪些：和它的 `ir sh`/`ir cmd`/`ir ps`/`ir cp` 能用的一样（`usesComputer`、`termsAt`，同 422 `no_such_computer` 列的）；名字是这些命令认的名字，系统按 `<self os>` 的写法，没连上的写 `not connected`。`host`（这台 Iridium 自己）只给驱动在别的电脑上的 agent：在本机跑的 `<self os>` 里已有。
- 什么时候：这个人在这个会话里的第一份输入（2、3 都算）；之后列表变了（加入、离开、改名、连上、断开）的下一份；压缩后的下一份。会话的账记着给过谁、给的那行的哈希（`Computers`），压缩清掉，重启后还在。
- 系统提示里不再指向 `GET internal/apps`（`ir.tmpl` 的路由表、`ir api help` 里的指引）：给错了一看便知，不让它去查。路由还在，人和网页用。
- 另一台 Iridium 叫起的回合：列这个人在那台能用的电脑和那台的主机，跑它的这台拼（`link.md`“告诉它”）。
- 5 的两种都是 Ir 的话（一行事件，经 Composer、记账、计字数），连着一次叫起：叫起的是它被打断时那条消息（`calls` 新一行），所以它接着说的话照常发进那个频道（`relay.goOn`）。这条输入记成原来叫它的人发的（被打断那次叫起的输入的来源：终端、登录、标签；查不到用它上一条输入的），回合的用量也记给他；别的 Ir 跑的会话带上他的 Who、名字、头像。
  - 额度恢复：回合里 agent 说额度用完（`agent.QuotaHit` → `NoticeQuota`，带恢复时间），会话的账记下那次叫起和时间（`Back`），到点后一分钟叫醒；之前它又能用（额度事件说放行）、又在干活、或已不在那个频道，就不叫。账在库里，重启后接着等（`WaitBacks`）。没说恢复时间的（有的 Codex）不等。
  - 重启后接着做：重启前的叫起，它的进程没了（`Live` 为假，不是出错）、记录里之后既没说话也没有被停或 API 出错，这次叫起不记“无回复”，换成一次新的叫起叫醒它。进程被 holder 留住的照旧（回合结束了就补说它的话）。

### 账（校对）

两层，和话的两层对应：

- 会话的账：进程启动时的系统提示哈希（`BaseSystem`、`BasePersona`）、当前未压缩上下文里已给过的 `<update>` 哈希（`ToldUpdate`）、名字、颜色、角色模型模式、角色说明哈希、叫起次数、待办提过几次、等着下次说的提醒、等额度恢复接着做的那次叫起（`Back`）、上一个回合的工作频道（`Work`）、没说过的压缩（`Compacted`）、给过谁电脑的那一行（`Computers`，按人记哈希）。
- 频道的账（每个频道一份）：给到哪个进程、给过的成员表（哈希和表外的人）、频道名、文件夹组、叫起次数、待办提过几次。读到第几条是成员自己的（`channel_members.seen`），不在账上，压缩、重启也不动。

存在库里（`ledgers` 表，迁移 69）。每次送 2、3、5 前拿账和现在比，只给不同的。

| 来源 | 情况 | 结果 |
| --- | --- | --- |
| 系统 | 版本更新，提示改了 | 只给进程还拿着旧提示的（一直在跑的；续接时不重读提示的 Codex、agy）：`BaseSystem != 当前` 且 `ToldUpdate != 当前` 时，送一份精简的 `<update reason="updated">` 覆盖核心规则（工作频道、透传路径、`need`、`<at>`）。Codex 用 `thread/inject_items` 作为 developer 消息（旧 Codex 照放进这一轮）。Claude、pi、dsh 起进程（含续接）都重读提示，不送 |
| 系统 | 版本更新，工具挂载改了 | `proc.json` 记启动时的驱动工具指纹（`ToolsHash`：hooks / MCP / extension / allow 规则）。进程空闲过 `givenFor` 后由 `reapOnce` 静默停掉，下次消息自动续接拉起新进程挂上新工具 |
| 系统 | 进程重启 | 系统提示重给；频道的账按进程号作废（账上记着给的是哪个进程，和现在的不同就当没给过，通知晚到也不怕）。Codex、agy 例外：续接的会话沿用开头那份系统提示（Codex 的 `developerInstructions`、agy 只在 `session/new` 给），`BaseSystem` 保持旧值，靠 `<update>` 补齐（`agents.Info.KeepsPrompt`） |
| 系统 | 上下文压缩 | 频道的账、`ToldUpdate` 和 `Computers` 清掉；下一份输入用同一份 `<update reason="compacted">` 重申工作频道、透传、`need`、`<at>`（`KeepsPrompt` 会话若中途改过角色，一并重补 `<role>`） |
| 系统 | 这个回合的人的电脑变了 | 他的下一份输入的 `<iridium>` 里重给那一行 |
| 系统 | 新回合的工作频道和上一个回合的不同 | `<iridium>` 里一行，带旧频道的 ID |
| 人为 | 它的角色、模型、模式、记忆被人改了 | `<iridium><changed>` |
| 人为 | 它的名字被人改了 | `<iridium><changed>` |
| 人为 | 它的颜色被人改了（`a person coloured you green`，去掉是 `a person took your colour; you have none`） | `<iridium><changed>`；系统提示里没有颜色，进程重启过也说。加颜色之前记的账没有这一项（`Color` 为空指针）：不说，记下现在的 |
| 人为 | 谁改了名字、频道里的名字；成员进出 | 那些频道的 `<members>` 重给 |
| 系统 | 它进频道或改名后在那个频道撞了名，成了 `<名字>-2` | `<iridium>` 里一行事件，只说一次 |
| 人为 | 频道改名 | `<channel name named-by>` 是新的 |
| 自己 | 自己改名字、颜色、角色说明，自己记的记忆 | 记到账上，不再告诉它 |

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

## 和现在比

| 情况 | 现在 | 改后 |
| --- | --- | --- |
| 一个频道一个 agent | `[kumo] #1549: 原文`，下面 `<channel-context>`；第一次附 2000 字规则 | `<channel>…<message id="1549"><author name="kumo"/>原文</message></channel>`；规则在系统提示，不再随叫起给 |
| 一个频道几个 agent | 每次叫起列一遍 Agents，发言者写全名 | 成员表给一次，之后只写短名 |
| 一个 agent 在几个频道 | 每份输入写频道名和 ID | 外层 `<channel>` 就是工作频道；每个频道各记一份账 |
| 正在为 A 干活时被 B 叫 | 排队，A 的回合结束后单开一个回合 | 插进 A 的回合（2026-12-07），答 B 用 `message.create` |
| 旁听 | `<channel-overhear>` 一段说明加原文 | 删掉（kumo，2026-12-07）：回合中不叫它的消息不插进回合，下次叫起时作为未读给 |
| 跨 Ir | 发送者写成 `[link]`；结尾一行 `You run on east…` | `<channel ir="Otae">`，发言者是那边的真名 |
| 压缩、重启 | 不知道它忘了什么，照常只给增量 | 账清到只剩系统提示，下次重给成员表和频道 |
| 版本更新改了提示 | 不说，靠下次起进程的系统提示 | 正在跑的会话下次叫起时收到一行 `<changed>` |
| 用 `ir` 发话后 | “你上次读过之后说了……”一段 | `<channel>` 里只有消息 |
| 待办 | 每次叫起都单独一块重复 | 名字在 `<iridium>`、标题在 `<channel>`，各一行，第一次和隔 10 次各提一次 |
| 改角色、版本更新 | 不说 | `<iridium><changed>`，跟着下一份输入，不管哪个频道 |
| 记账 | 片段名和哈希 | 每节名字和字数，网页可看 |

## 删掉的、合并的（kumo 2026-12-06 批准的清单）

删掉：

- `<work>` 和所有在干活、活动的行；不再有“正在做”那一行。
- `channel.context.again`（`-id`）：“回到频道 …”。
- 消息后面挂的 `title.none-channel` / `title.now-channel`。
- `channel.context.recv`：它的唤醒条件。
- `profile-image`：谁换了头像。
- 在哪、离开、跨 Ir 的说明句（place / away / linked）。
- 系统提示里的频道列表（`self.channels`、`channel-line`、`channel-quiet`）。
- `self.before` / `before-line`：以前做过什么。
- `channel.context.scripts`。
- 未读的按回合列法（turn、answered、listed、skipped、full），换成 `<message>`，最多 20 条，多的写 `<more count>`。
- 撤回、编辑消息后再告诉 agent（`recalled`、`edited`），以及给别的 agent 看的资料变动（头像、角色说明）。
- 跟着上面没了的：`prompts/texts/` 整个目录和它的加载、`assemble` 里的策略（`policy`、`strategy`）、`ids`、`split`；`profile_told` 表不再用（表留着）。

合并：

- `rule-*` → 系统提示 `<rules>`。
- Commands 块（pull、react）→ 系统提示 `<ir>` 里一行。
- rename、todo-title、todo-both → `<iridium><todo>`（名字）和 `<channel><todo>`（标题）。
- profile-name → 成员表重给。
- message.tag、channel.message、line、quote → `<author>` 和 `<quote id>`。
- “## Title” 一节 → 标题的 todo。

留下：

- `<self>`（是谁、驱动目录、语言）。
- `<ir>`（ir 怎么用、文件链接、凭据、Bot），自动模式那一行只在自动模式。
- `<role>`。
- `ir` 发话的拒绝和回执（时机 4）。
- 存了凭据：`<iridium>` 里一行事件。

## 量（改后）

`internal/ctx/assemble` 的典型样例（testdata/typical.*.golden；改前同一样例 3910 / 2170 字）：

| 种类 | 改前（主实例平均） | 改后（样例） |
| --- | --- | --- |
| 系统提示 | 5620 | 2715 |
| 第一次叫起（成员表、标题待办） | 约 2000 | 581 |
| 之后的叫起 | 188 | 145 |

## 和设计不同、没做的

- 人和应用写的纯文本 `@名字` 仍然叫人：网页和 CLI 的输入框发的是 `@名字` 文本，不是 `<at id>`。只有 agent 的纯文本 `@` 不叫人。
- 读到第几条不挪到账上：它本来就在库里（`channel_members.seen`），给出时前移、收回时后退（`Unseen`），重启后直接读，不重算。账在压缩、重启时清掉，读到哪不该跟着清；它还被发送检查（`ir` 发话前没看到的）和会话接续（`MoveAgent`）用着，挪过去要两处同步，不划算。
- 额度恢复只认 agent 自己报的恢复时间（Claude 的 `rate_limit_event`、Codex 的额度事件），不看用量页读到的额度窗口。
- 纯文本 @ 的提醒只给本机跑的会话。
- 表情：`<message><author/><quote id/>表情</message>`，没有 id。
- 转给网页的合并转发（`block.list`）里，消息照旧写成字：`<at>` 写成 `@名字`，引用不带。

## 2026-12-14 精简与扩展

- **自动命名池（`ir utils names`）**：新频道 agent 由服务端按 **模型专属（`agent/model`）→ Agent（`agent`）→ 通用（`*`）** 优先级自动抽名与配色，不再在首轮下发自起名 `<todo>` 与全节点已占名单；库存低（`<= 5`）时在 `<iridium>` 提醒询问是否扩充库或归档旧 agent。网页设置 › 名称库以图鉴形式展示（在用 / 已解锁 / `???` 未解锁，可切明文管理）。
- **成员表与内联作者 ID**：`<members>` 只列频道里的 agent；人类/非 agent 发言者首次在当前上下文说话时在 `<author name="…" id="…"/>` 内联带一次 `id`，不再因新人发言重发整张成员表。
- **系统提示精简**：`<glossary>` 合并进 `<rules>`；`<ir>` 路由清单收敛为 `ir api help <route|topic>` 主题索引与 `ir utils` 按需提示；用户未绑定电脑时省略电脑行。
- **频道状态 Satori 扩展元素**：agent 在回复正文末尾（代码块外）写 `<iridium:done/>` 或 `<iridium:need [to="…"]>一句话</iridium:need>`，服务端解析剥离后更新频道 `need`（纯标签不发空消息）；未调工具的纯文字回合漏标放行，调过工具却漏标才打回一次。

