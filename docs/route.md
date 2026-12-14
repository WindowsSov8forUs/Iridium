# 话往哪去

会话不是频道（kumo，2026-12-06：没有 ID 等于会话 ID 的频道，一个字都不留）。agent 不知道频道，Iridium 只记三样：

1. 成员：`channel_members`，谁在哪个频道。
2. 叫起：表 `calls`，每次叫醒一行：哪个会话、哪个回合收下的、哪个频道的哪条消息、哪个 Iridium。取代 `meta` 的 `calls:<会话>`（迁移 65 搬过来）和旧的孪生消息、读记录的位置（见“升级”）。
3. 话往哪去：驱动的每个通知带着它的回合；`route.Of(回合)` 给出频道，话直接写在那里。没有叫起的回合，话只在 agent 的记录里。

老的数据：会话 ID 下的旧消息由升级 `0.2.111-no-own-channel` 清掉（见“升级”）。

## 两样东西

- 频道：说出来的话，一条一个编号（`channel_messages`）。
- 记录：agent 程序自己的 transcript，它真正的上下文。Iridium 只能做两件事：起进程时给系统提示，之后当成一条用户消息送进去。Iridium 看不到 agent 程序自己加的东西：它自带的系统提示、工具定义、压缩后的摘要。

## 进：频道 → agent

1. 一句话说进频道（人、agent、脚本、定时、表情）。
2. 选给谁：话里 @ 到的；没 @ 时订阅命中的（`deliver.Route`）。@ 是 `<at id>` 或 `<at name>`（`relay.named`）；`<at name>` 按它在这个频道里的名字找，频道里不重（`channels.md`“称呼”）。人和应用写的纯文本 `@称呼` 也算，agent 的不算（`inputs.md`“@”）。
3. 拼成一条输入（`relay` 按账选，`assemble` 拼）：有要说的才有 `<iridium>`，再加 `<channel>`（成员表、标题待办、`<more>`、它没看过的消息，叫它的那条在最后），见 `inputs.md`。驱动不知道这些。
4. 存注入单（`injections`，每个会话留最近 200 份）：每段每节的字数、全文、来自哪个频道、哪条消息、输入的 ID。
5. 开叫起（`route.Router.Add`），交给 agent（`SendAs`）。

只有 `relay.Deliver` 开叫起。回合中工作频道叫它的新消息（时机 3）也经 `Deliver`，插进那个回合；不叫它的不给（不旁听）。`ir` 发话的回执（时机 4）只存注入单，不开叫起。在为别的频道干活时被叫：同样插进那个回合（kumo，2026-12-07；之前排队等回合结束），消息上写着它的频道；这个回合写的话仍发进开这个回合的频道（`route.Of` 取那个频道最近的叫起），答这边用 `message.create`。只有 `/compact` 这类命令排队。agent 只在它是成员的频道发话，不在的回 403 并写明怎么加入；看得见的频道它能自己加入、改名、归档（访客的回合里不行，`channels.md`“发话”）。带 agent 的 `channel.create` 是“建频道＋加成员”（`createWith`）。

## 出：agent → 频道

一条路：驱动通知 → `sessions.Watch`（`session.Notice`，会话层盖上回合）→ `relay.Notice`：先 `route.Router.Watch`（收下的输入绑到回合），再进队列 → `routeOf(会话, 回合)` → 写进那个频道 → `satori` 的事件（`Live`、`Whole`、`Gone`）。

- 开叫起：`relay.Deliver` 先 `Add`，再交给 agent（`SendAs`）；交不上就 `Drop`。收下（`taken`）在 `Add` 之前到的，记在一边，`Add` 时补上回合。
- 边写边说：回合的第一段话在频道里开一条（`writing`），写完定稿；工具调用挂在这条上（`work`）。插话被 agent 收下（`user_recorded`）时这条在那一行收住，后面的开在插话下面。
- 写完的一段：`stretch` 给它记录里的那一段（`from`–`to`），叫起记成说过；之后 `routeSaid`：已读位置挪过它自己的话，按点名递给别人，回合的最后一段（`final`）叫醒接收集里的。
- 回合结束：`route.Ended` 关掉它收下的叫起（后台任务还在跑的留着，`held`），没说话的记一行（`silent`）。
- 重启：开着的叫起从表里读回，输入已交出的算旧的；有旧叫起的会话，等它的记录读到现在（接管时重放完、守护进程停着时写下的也读完：`session.NoticeCaught`；启动时已读完的当即）再结算，不按固定时间猜：`missed` 从记录里找它最后说的话补说，再关掉。进程没了、什么也没说的（被重启打断），换成同一条消息的一次新叫起，叫醒它接着做（`inputs.md` 时机 5）。回合在重启期间结束、后台任务还在跑的：看到它空闲而任务在跑时（记录读完时，`SettleMissed`；别的 Iridium 跑的会话，那边说的每个状态，`ObserveState`），最近的旧叫起改成 `held` 等这些任务，同听到了回合结束；那回合最后的话补说，只读到状态的 `End`。别的 Iridium 跑的、启动后看时没连上的，等连上后那边说的第一个状态。
- 在干什么（`Doing`）：读记录的尾巴，不再存。

## 接口

```go
// internal/session
type Notice struct { …; Turn string } // 新：回合 ID，会话层盖的
type Turns struct{ … }
func (t *Turns) Stamp(n *Notice)    // 收下（回合间）是下一个回合的；没开回合先来的话自开一个
func NewTurnID() string

// internal/store：表 calls（迁移 65）
type Call struct {
	ID                            int64
	Session, Turn, Input, Ir, Channel string
	Seq, Line                     int64 // Line：叫起时记录写到哪一行
	React, Spoke, Held            bool
	Tasks                         []string
	Open                          bool
	At                            int64
}
func (s *Store) AddCall(c Call) (int64, error)
func (s *Store) SetCall(c Call) error // 关了的每个会话留最近 200 行
func (s *Store) DropCall(id int64) error
func (s *Store) OpenCalls() ([]Call, error)
func (s *Store) TurnCalls(session, turn string) ([]Call, error)

// internal/route：注入 server，测试用假的 Store
type Store interface {
	AddCall(c Call) (int64, error)
	SetCall(c Call) error
	DropCall(id int64) error
	OpenCalls() ([]Call, error)
	TurnCalls(session, turn string) ([]Call, error)
	InputOf(id string) (session, state string, ok bool)
}
func New(st Store) *Router
func (r *Router) Watch(n session.Notice)
func (r *Router) Add(c Call) (Call, error)
func (r *Router) Drop(c Call)
func (r *Router) Of(session, turn string) (Call, bool)
func (r *Router) WorkChannel(session string) (Call, bool)
func (r *Router) Spoke(session, turn, channel string, to int64) (from *int64)
func (r *Router) Ended(session, turn string, running []string, background bool) (over []Call, wait bool)
func (r *Router) Close(session string, closes func(Call) bool) []Call
// 还有 CloseOld、CloseAnswered、Lapsed、Sweep、Stale、Missed、HasOld、HoldOld、Recovered、Olds、Holds、Queued、Current、In、Open

// internal/session：叫起随输入一起交给会话
type Call struct {
	Ir      string // 叫起来自哪个 Iridium（""：本机；替别人跑的会话上，是到那个 Iridium 的连接 ID）
	Channel string
	Seq     int64
	From    string // 话的来源标签（session.From）
}
func FromTag(from string) Call
func (m *Manager) SendAs(ctx, id, want, text string, call Call, steer bool, images ...agent.Image) (string, bool, error)

// internal/satori：中间层叫它说出去（relay.Events）
func (s *Service) Said(ch, session, text, origin string, d channel.Data) (channel.Message, bool)
func (s *Service) Live(typ string, m channel.Message, passing bool, origin string)
func (s *Service) Whole(m channel.Message, kind, origin string)
func (s *Service) Gone(m channel.Message, origin string)

// internal/channel
func (s *Service) Begin(ch, session, text string, writing bool, pre int64) (Message, error)
func (s *Service) BeginWork(ch, session string, w Work) (Message, error)
func (s *Service) Doing(session string) activity.Activity // 读记录
```

`agent.Driver` 不变。

`Of` 的顺序：这个回合收下的最近一个叫起（开着或关了）；这个进程之前就在跑的回合，取旧叫起里最近的；agent 自己开的回合（没收下输入：后台任务结束、它定的闹钟），取它在汇报的 `held` 叫起，没有就是为它开的那个频道（`Home`）。都没有：话只在记录里。`Of` 根据运行中的任务列表判断哪些任务已结束，这份列表由 `NoticeTasks` 实时更新、由 `NoticeCaught` 在回放结束时提供，只有订阅较晚且尚未收到这两种通知时才用启动状态补齐。

`WorkChannel` 取 `Of` 选定的叫起，`calledAt` 据此把 agent 的 `ir` 转回叫它的 Iridium。收下叫起的回合有工作频道。重启后接着跑的旧回合，即使回合 ID 变了，或还没收到第一条通知，也沿用它收下的叫起。agent 自己开启汇报回合时，工作频道来自它汇报的 `held` 叫起。空闲时，或 agent 自己开启回合却没有 `held` 叫起时，即使有 `Home` 也没有工作频道。

## 接缝

### 会话：`sessions.Sessions.SendAs`

```go
// 之前
SendAs(ctx, id, want, text, from string, steer bool, images ...agent.Image) (string, bool, error)
// 现在
SendAs(ctx, id, want, text string, call session.Call, steer bool, images ...agent.Image) (string, bool, error)
```

- 本机：`deliverAs` 先 `route.Add`（`Ir` 空），再 `SendAs(Call{Channel, Seq, From})`。
- 连接：B 的 `Remote.SendAs` 把 `Call` 原样发给 A（`Ir` 清空）；A 的 `Serve` 自己填 `From`（`Peer.From()`）和 `Ir`（`Peer.Ir()`，连接 ID）。A 的 `localSessions.SendAs` 看到 `Ir` 非空，在自己的 `route` 里也记一条（`Ir` 是 B），话还是 B 写；A 这边 `routeOf`、`closeCalls`、`missed` 都跳过 `Ir` 非空的叫起。
- 兼容：`Call` 的 JSON 也收一个字符串（0.2.109 及以前发的 `from`）；老的 A 收到对象时照旧用自己的 `from` 盖掉这个参数。

### agent 的 `ir` 去叫起它的 Iridium

```go
// internal/sessions：B 在 Sub 之后发一个 Hello，说它收什么；A 也发，说它给什么。Wire 低于 WireNow 的当版本过旧（ErrPeerOld）
type Hello struct { Node string; Methods []string; Takes, Gives []string; Wire int }
const TakesIr = "ir"
type Peer interface { …; Ir() string; Greeted(h Hello) }
type Remote struct { …; Takes []string }
func (r *Remote) Gives(what string) bool // A 说过 Gives

// internal/server：注入，测试可换
type irAt interface {
	Serve(w http.ResponseWriter, r *http.Request, ir, session string) bool // false：在本机答
}
func callerSelf(r *http.Request) bool // GET internal/self、POST internal/sessions/<id>/interrupt（PATCH internal/self 不转：名字在跑它的那台）

// internal/link
const HeaderSession = "X-Iridium-Session"
func (m *Manager) Forward(w http.ResponseWriter, r *http.Request, id, session string) bool
```

- A：agent 的 Satori 调用（`/v1/` 下，`/v1/internal/` 除外，`callerSelf` 的那几个也转；2026-12-09 起电脑和终端的也转：`callerPlace`，见 `link.md`“用叫它的人的电脑”），回合的叫起（`route.Router.WorkChannel`）`Ir` 非空、B 说过 `TakesIr`：带 A 给 B 的 TOKEN 和 `X-Iridium-Session: <B 的会话 ID>` 转给 B，只带 `Content-Type`、`Accept`、`Accept-Encoding`、`Satori-Platform`、`Satori-User-ID`。
- B：`withAgent` 里，连接 Iridium 的 TOKEN 加这个头，且 `farOf(会话).App` 是这个 app：当成这个会话的 agent，能做什么看它在哪些频道里。身份同本机 agent（2026-12-09，`actsAs`，同一个 `originOf`）：这一轮是 B 的人叫的，就是那个人；不是（A 自己起的），才是那个 app（`farSelf`）。经 app 来的 `ir`（执行端的会话 TOKEN，或这样转来的）记在 `caller.via`。
- B 的提示词：A 说过 `Gives: ir` 的远端 agent 也有 `ir`（`relayHost.HasIR`），作用在叫它的这个 Iridium。
- 老 B 不发 `Takes`：A 不转，照旧在本机答；老 A 不发 `Gives`：B 照旧告诉 agent 它没有 `ir`。

### 三层（第 3 步，已拆）

kumo（2026-12-06）：中间拆成三层，各自注入，服务端只接线。

```go
// 1. Satori 层：对外的协议
package satori
type Backend interface { Identity; Channels; Records; …（文件夹分组、Watch、Mask、Fault 等） }
type Identity interface {
	Who(r *http.Request) (Caller, bool)
	AppByToken(r *http.Request, tok string) (Caller, bool)
	Logins(app string) []LoginInfo
	Track(r *http.Request, app string, closeFn func()) (untrack func())
	User(id string) (User, bool)
}
type Channels interface { // 对频道做的事
	Post(ctx, c Caller, ch, text string, refs []string, o SendOpts) (SendResult, error) // 原 Send
	Create(ctx, c Caller, req api.NewSession) (string, error)
	Patch(ctx, c Caller, ch string, p api.SessionPatch) error
	Upload(c Caller, ch, name string, size int64, body io.Reader) (string, error)
	File(c Caller, ch, ref string) (string, error)
	EditGiven(c Caller, ch string, seq int64, old string, text *string) (int, error)
	Unqueue(c Caller, ch, input string) (bool, error) // 频道里说的命令还在队列里：撤下（message.delete）
	Settled(wait time.Duration) // message.list/get 前等中间层写完
}
type Records interface { // 读会话：block.*、卡片、队列、列表的行
	Sessions(ctx) ([]api.Session, error); Session(id string) (*api.SessionState, error)
	Sees(c Caller, id string) bool; SeesListed(c Caller, ss api.Session) bool
	Messages(id string, before, after int64) (api.MessagePage, error); Full(id, at string) (string, error)
	Answer(ctx, c Caller, a api.CardAnswer) error
	Press(ctx, c Caller, sid, from, id string) (app string, err error)
}
// 频道的消息、成员：Service.Channels(*channel.Service) 直接读日志。
// Service 的事件方法（中间层调）：Input、Said、Note、Live、Whole、Gone、Asked、AskOver、Failed。

// 2. 中间层：叫起、拼输入、回合写进频道
package relay
type Deps struct {
	Log      Log               // *channel.Service：成员、消息、边写边说
	Sessions sessions.Sessions // SendAs、State、Messages、Running
	Route    *route.Router
	Store    Store             // 注入记录、脚本、角色
	Events   Events            // *satori.Service：说出去
	Host     Host              // 服务端其余的：HasIR、标题、名字、条款、脚本触发……
	Logf     func(string, ...any)
}
func New(d Deps) *Relay
func (r *Relay) Post(ctx, p Post) (api.SendReply, error)      // 写下、点名、叫醒（Deliver）
func (r *Relay) Deliver(ctx, d Delivery) (bool, error)        // route.Add → assemble → SendAs(Call)
func (r *Relay) Notice(n session.Notice)                      // 回来的路：route.Watch → 队列 → 写进频道
func (r *Relay) Settled(wait time.Duration)
func (r *Relay) Missed(ctx)                                   // 重启后补说、叫醒被打断的；之后等额度的接着等（WaitBacks）
func (r *Relay) ObserveState(st api.SessionState)             // 看到的状态：空闲而任务在跑，旧叫起改成 held（见“重启”）
func (r *Relay) GoOn(ch string, seq int64, by, name string) error
func (r *Relay) EditGiven(ch string, seq int64, old string, text *string, may func(string) error) (int, error)
func (r *Relay) Command(ch, text string, person bool) (to, cmd string, ok bool) // "@<叫它的> /compact"
func (r *Relay) Unqueue(ch, input string, may func(string) error) (string, error) // 撤下排着的命令
// 还有 Agents、Wakes、Stopped、Counts、RelayOf、Lock、MarkStopped、Chain（接力计数）

// 3. 驱动层：sessions.Sessions → agent.Driver，不变。
```

之前 → 之后：

| 之前 | 之后 |
| --- | --- |
| `satori.Backend`（约 35 个方法，会话和频道混在一起） | `Identity` + `Channels` + `Records` |
| `satori.Service.Routes`、`Stretch`、`OnSaid`、`OnAsk`、`OnTurnStart`、`OnTurnEnd`，`Service.Notice` 和它的队列 | 没有：`relay.Notice` 收通知，调 `Events` 说出去 |
| `satori.Settler`（可选） | `Channels.Settled` |
| `satoriBackend.Send` → `sendChannel` → `deliverAs` | `Channels.Post` → `sendChannel`（权限、文件）→ `relay.Post` → `relay.Deliver` |
| `server/channels.go`（3294 行）、`missed.go`、`halts.go`、`satori/live.go` 的回合部分 | `internal/relay`；`channels.go` 剩 1884 行 |
| `route.New` 读开着的叫起 | 同；另有 `Router.Reopen()`（测试模拟重启） |

Satori 只收频道（2026-12-06）：`message.*`、`upload.create`、`channel.get`、`channel.update`、`channel.delete` 对会话 ID 422 `no_such_channel`。给 agent 的命令在频道里说：`@<叫它的> /compact`（它在频道里的名字或 `agent:<会话>`，`channels.md`“称呼”；`relay.Command` 认出，`command` 交给那个 agent，不说进频道；`channels.md`“叫起谁”）。排队的输入跟着频道里那条改、撤（`relay.EditGiven`）。仍按会话 ID 的只有：`internal/block.*`（会话的记录）、提问的卡片和按钮、agent 用户（`agent:<会话>`）。网页传给会话走 `POST internal/sessions/{id}/uploads`。`Records` 的行里频道是 `api.Session.Channel`。

## 网页

- 只有频道是聊天页。会话的地址（`#/s/<会话>`）画它的记录，只读，不跳到哪个频道。
- 侧栏只列频道，会话没有行（kumo，2026-12-06）。不在任何频道里的会话：搜索里点它在窗口里看它的记录，菜单里“在新频道里继续”建一个频道，会话是成员。
- 上下文：记录窗口（`web/src/chat/recordwindow.tsx`，取数在 `recordopen.ts`）盖在页面上，不换页：注入单的全文加记录里它写的、调的，按顺序，只读，回合进行中跟着更新；顶上一行写明没有的（agent 自带的系统提示、工具定义、压缩摘要）。入口：agent 资料卡和菜单的“上下文”、工作键里子代理那一行、不在频道里的会话那一行（搜索、收藏、归档里）。数据在入口画出时（空闲）、指到、按下时预取，到了才开窗。
- agent 的资料卡：提及、编辑资料、上下文；没有“发消息”。
- 头像和资料卡只有两种：agent 的（按会话 ID）、频道的（按频道 ID，`c:<频道>`）。频道没有自己的头像时不借 agent 的。
- 改会话（名字、置顶、归档、文件夹、颜色、位置、拖出来）走 `PATCH /v1/internal/sessions/{id}`；`channel.update`、`channel.delete` 只收频道，对会话 ID 422。

## 升级

`0.2.111-no-own-channel`（`store.NoOwn`，`internal/store/noown.go`；启动时、`0.2.109-own-channels` 之后，那一步没做完不做）：

- 先备份到 `<库>.v0.2.111.bak`，报告写在状态目录的 `iridium.noown.txt`；一个事务，出错整个回滚，下次启动再试。
- 哪些：不在 `channels` 表里、是会话 ID 的“频道”。
- 删掉：它们的消息（连同搜索索引）、成员、已读、@、表情、撤回、`profile_told`、`calls`、`meta` 的 `archived:<会话>`；所有 `own:` 标记。用量、注入单、记忆里指着它们的频道改成空。
- 人在那里说过的话（人说的、没撤掉的）：连同整段记录搬进一个新频道（同 0.2.109 的搬法），不删。
- 脚本和运行记录：`own:<会话>` 指着的频道里没有同名的，搬过去；否则删掉，报告里列出。
- 0.2.109 为没有自己一行的会话建的频道：归档。
- 资料卡：`g:<频道>`（`channels` 表里有这一行的）在 `c:<频道>` 空着时改成 `c:`，其余的 `g:` 删掉。
- 库：去掉 `channel_messages.said_in`（连同索引）和表 `channel_sync`。
- 不动的，报告里数一下：不是会话也不在 `channels` 里的 ID（多是删掉的频道）；收藏、登录看得见的频道里指着会话 ID 的行。

更早的 `0.2.109-own-channels`（`store.MoveOwn`，`internal/store/own.go`）把有人说过话的会话自己的频道搬成了真的频道，备份 `iridium.db.own.bak`，报告 `iridium.own.txt`。

## 第 2、3 步

- 第 2 步（已做）：权限就是成员关系；成员不再造假行；Satori 和 `ir` 里会话 ID 不当频道（`channel.list` 只列频道，`message.*` 对会话 ID 给 422 `no_such_channel`，会话列表改用 `GET internal/sessions`）；提示词不再说会话有频道；`SendAs` 带 `Call`；agent 的 `ir` 去叫起它的 Iridium；Satori 的 `Identity` 拆出。
- 第 3 步：三层拆完（待做）；已做（2026-12-06）：`TurnFor` 只给叫起的频道（没有就是空）；资料卡、头像只按频道 ID 或会话 ID；`/clear` 只搬会话的成员关系、称呼和资料、`spawned`；网页（见“网页”）；升级（见“升级”）。
