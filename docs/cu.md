# ICU（Iridium Computer Use）

纯 Go、无 cgo、可脱离 Iridium 独立引用的视觉桌面操控模块（公开包 `github.com/kumoSleeping/iridium/icu`，独立命令行与 MCP 入口 `cmd/icu`）。

核心红线：**永远不抢用户的真实鼠标、键盘和前台窗口**；不做进程 DLL 注入（ProtoInput 路线），不装内核/虚拟显示器驱动，不绕过系统提权隔离（UAC/UIPI）。

---

## 一、模型侧契约（查看与点击边界）

模型只看截图与极简状态回报，只发统一目标与动作；底层通道全部由后端自动路由，不把三端差异暴露给模型。

### 查看方式
- **只做**：
  - 窗口级优先（`windows` → `shot --window <id|app>`），辅以整屏/虚拟屏 `shot`；每次调用最后一张是窗口的最新画面（WebP/JPEG，默认宽 ≤1600，支持 `image: false`）；只有长图和连点才在它前面多回几张，每张都有标题。
  - 纯 Go 轻量视觉色标 `icu/uimark`（6 分区 `A–F` 或 `--no-zones` 平铺编号）+ 缓存原图 1:1 局部放大 `zoom` + 外置 `0..1000` 标尺（`icu/ruler.go`，画在图外四边、零遮挡，对应 `%x,y` 目标，缩放后不失准）。`shot --clean` / `zoom --clean` 仅保留外置标尺、隐藏内部检测框，用于画布或任意层点选，直到下一次普通 `shot`/`zoom` 恢复。
  - 何时回图由 ICU 自己判断（`icu/settle.go`），没有等待指令（kumo，2026-12-25）；多行 `script` 连续执行完只回终态一帧。结果写在 `changed=…(原因)` 里：
    - `settled`：画面已静止（点击 0.4 秒，回车 0.8 秒，键入与滚动 0.25 秒）。`no_change`：1.5 秒内没有反应（键入、滚动、聚焦输入框 0.5 秒）。
    - 加载中的页面继续等，最多 6 秒：变化处空白或只有灰条、出现转圈、回车后窗口仍近乎空白。到时仍未完成回 `still_loading`，下一次 `shot` 接着等。
    - `still_moving`：2.5 秒仍在动（视频、动画）。一直在动的区域记在会话里，之后的操作不再为它等待。
  - **长图**（`icu/pages.go`，2026-12-29）：`scroll E --all`，或一次滚 8 格以上且经过的内容超过两屏时，另回一张图，把滚过的内容拼起来分栏排好，标记为 `S1`、`S2`……；`--all` 看完后回到原来的位置。点 `S40` 时 ICU 自己分几步滚过去，按画面找到并核对那一行的内容再点；内容换了就不点，报错。最多看 16 屏或 25 秒、出 3 张图，没看完会写明。固定的表头和侧栏不进长图。
  - **变化框**（`icu/changed.go`）：和模型上次看到的图相比，变了的部分用红色粗角框出，画在区域外侧，不盖内容；最多 3 处，变化超过画面四成时不框。
  - 键入、勾选、下拉之后附一句控件自己的状态（`field=`、`check=`、`choice=`），只在无障碍支持时有。键入后读回与所打不符，或字进了别的框，会写明。
  - 返回 `changed`、`settled_reason`、`input_method` 和明确失败原因；操作触发同进程新弹窗/独立窗口时在 `note` 中直接给出新窗口 `id`、标题与尺寸。窗口不在屏幕上（别的 Space、最小化、隐藏）时返回 `onscreen=false`，被别的窗口完全盖住时返回 `covered=true`：画面都可能是旧的，此时 `changed=false` 不等于操作没有生效。
- **不做**：
  - 不向模型倾倒全量 AX / UIA / AT-SPI / DOM 节点树（无障碍树仅在后端按坐标反查使用）。
  - 不依赖外部视觉检测/OCR 模型（YOLO / OmniParser / PaddleOCR）。
  - 不向模型回传视频流或同一画面的连续多帧（录屏只交文件；没有变化的一步不出图）；不为了看清而把后台窗口拉到前台。

### 实时画面预览
- **刷新节奏与低占用**：高帧档（`high`）从取图开始计时，活跃间隔 105 ms（实际约 8–10 fps），连续静止 4 次后每 220 ms 轮询且不发静态图像字节；复用缩小缓冲并跳过未变化的原图，静止 `2560×1600` 画面 CPU 占单核不超过 10%。中档（`large`）与小窗档（`mini`）间隔不变。
- **跨节点中转与轻量 Bash 慢网适配**：两条路径共用同一套惰性合成缓冲。所有观看者都跟得上时只原样转发、不做 JPEG 解码与重编码；连续小增量超过 32 个或 1 MB 时在内存折叠而不重连上游，中途加入的首次补发不计入拥堵判断。慢网观看者按写出耗时独立降画质（44 / 26）并覆盖未取走的旧帧，不拖慢快网观看者；停下或恢复畅通约 0.5–1 秒后补发清晰完整帧，轻量 Bash 不再静默丢弃变化块（无残留旧块），并按观看者身份分别登记。
- **页面收帧回执**：电脑画面的高帧档与中档在响应头返回随机流标识 `X-Iridium-Stream`（小窗与手机画面不返回，数据包格式不变）；浏览器拿到响应头即发 `bytes: 0` 探针，之后按累计处理字节数（含保活包）经 `POST /v1/internal/cu/stream/ack` 回执（同时最多一个在途、间隔至少 200 ms、停下补尾数；遇任意 `4xx` 即停发，`5xx` 或网络错误按指数退避并在同一字节数连续失败 3 次后暂歇直至有新数据）。离页面最近的节点限制未确认在途字节窗口（初始 160 KB、范围 48 KB–2 MB，无在途帧时总允许发出一帧，静止 ≥1 秒且无在途帧时上限回落至 160 KB 以匹配 TCP 慢启动），仅按回执扣除最短往返时间与 200 ms 间隔后的迟到量伸缩窗口与画质（首次迟到只暂缓不降画质，该水位之后新发出的帧再次迟到才减半上限并降画质，约 1.1 秒无回执仍试发 1 帧最低画质），数据少（如打字）与画面静止时间均不计入慢网或断流超时，中转与轻量 Bash 暂缓时逐包保留尾部变化块以免停手丢字；无回执时退回写出耗时与 32 KB 低水位判断，在途帧确实断回执时仍按最早未确认帧起算放行并回退。
- **高帧视频传输（VP8）**：电脑画面展开且开启「高帧」或处于操控（`high` 档）时，若浏览器支持 `VideoDecoder` 解码 `vp8` 则优先请求 `video=vp8`（使用纯 Go 帧间编码，窗口切换直接发关键帧，停下约 0.4–1 秒后补清低画质块，单画面最多两路编码并共用递增帧序号；中转 1 对 1 转发、轻量 Bash 走 `cu.stream.ack` 序号回执）。小窗、关掉高帧、手机默认、不支持解码、任一端旧版或可见状态下解码出错时均自动回退图片模式且与手机视频失败记录分开；后台标签页解码器被回收时不算失败，切回后重连以新关键帧恢复视频。
- **「高帧」开关**：按浏览器记住；桌面展开默认开启（并加宽画面），手机竖屏布局只显示图标并默认关闭；切换频道、收起再展开或改看手机画面时不重置。三档（`high`、`large`、`mini`）切走频道后均保持 60 秒并保留最后一帧画面（返回无空白闪烁）；隐藏浏览器标签页后 3 秒断开。
- **活跃捕捉查看与单路断开**：桌面端合并展示本机服务与后台运行时正在进行的屏幕捕捉（实时预览、脚本、录屏），列出调用者身份、来源节点、会话与频道以及目标窗口/屏幕，在控制台 Computer Use 页（Windows 托盘面板、Linux 托盘菜单同步展示）均可按路断开或全部断开。单路断开预览流只断该观看者并下发 `cu_stopped` 终态，中转与页面不再自动重连，须观看端手动恢复；断开录屏立即停采并保留已录片段，后续 `record stop` 仍交回视频并附停止说明；断开脚本中止整段脚本。

### 点击与操作方式
- **只做**：
  - 统一目标语法：色标 `E12` / 锚点 `E12:top-right` / 插值 `E12-E13[:0.3]` / 偏移 `E12+20,-5`（带漂移重定位）、分区中心 `A..F`、输出像素 `@x,y` 或 `x,y`、归一化 `%x,y`（0..1000）、续接 `here`。
  - 多步脚本里的标记指上一次返回的那张图（或脚本内 `shot`/`zoom` 那张）上的标记，按画面追踪到当前位置（`icu/track.go`）：像素一致的地方只有一处才认，挪了位置时回复写明挪了多少；找不到或认不准（如列表里只差一个数字的几行）时脚本中断（`target_scrolled_away`）并返回新图。
  - 一行点多个（`icu/several.go`）：`click E3 E5 B2` 按顺序点，每点一次有变化就出一张图，只变了一小块时只回那一块，最多 8 个。后一个被前一个打开的东西盖住时（坐标给的位置：画面上已是别的东西，只换了高亮、选中样式的不算），按一次 Esc 再找；找不到就跳过，其余照点。回复写明点到几个，每一下自己的提示保留。第 1 张图上的标记写作 `1E12`；那张图里的菜单已关上时不点，提示先点开它的目标。
  - 下拉框按名字选：`select E4 "Deny"`。先找名字完全相同的，再找开头相同、包含的，不止一个时报错。原生下拉不打开菜单，用按键切换并读回；网页自制的先点开，只在新出现的区域里找。
  - macOS 原生菜单（右键菜单、菜单按钮，`icu/menu.go`）开着时占用用户键盘、把窗口抬到前面，所以只在一次操作里开着：那次回图带着菜单，随即关掉。之后点或悬停图里菜单上的位置，ICU 原样重开（子菜单逐级），核对那里没变才按。`key esc` 只把它从图里去掉，其他操作直接丢弃。
  - 动作原语：`click`（左/右/中/双击/`--mods`/`--hold`）、`select`、`hover`、`drag`（多点）、`draw`（`icu/draw.go`，无停顿连续画线、`--smooth` 曲线、`--close` 闭合、`rect`/`oval`/`circle`）、`down`/`move`/`up`、`scroll`（`--all`、`--to 文字`）、`pinch`、`type [--paste]`、`key`（可连按：`Tab*3 down enter`）、`display`。
  - 录屏（`icu/record.go`）：`shot` 之后 `record start`，`record stop` 交回 WebM 视频和各步命令的时间表。只录会话当前操作的窗口（会话操作整屏时录整屏），会话转到别的窗口时跟过去；画面里有该会话的虚拟光标，按下时有一圈波纹。跨脚本持续，最长 10 分钟，关闭 Computer Use 时一并结束。画面不变时不占体积；一段最多约 5 MB，一直在动的窗口逐渐降低帧率。视频写在 Agent 所在电脑的临时目录，回复里给出路径。
  - 多个会话同时操作：不同应用并行，同一应用（按进程；同一应用的窗口共用一个键盘焦点）按先后轮流，脚本从首个动作占用到结束或转到别的应用。等满 30 秒报错并写明占用者。截图不占用。同一会话一次一个脚本（`cu_busy`）。用户在实时画面里的操作只被同一应用里正在执行的脚本挡住。粘贴经过系统剪贴板，逐个进行。Wayland 只有一支指针，所有脚本轮流。
  - 全程置顶、不抢焦点、不进截图的虚拟光标可视化反馈，鼠标穿透。每个会话一支，用 Agent 的颜色，旁边标名字（`icu/pointer_art.go`、`icu/pointer_label.go`）。所在窗口被遮挡时，鼠标悬停在虚拟光标上，以光标尖端为中心显示该窗口的一块实时画面（大小固定，边缘淡化，移开淡出）；按住虚拟光标，整屏显示从该窗口往下的实时画面（Dock/菜单栏、任务栏、面板不变），松开立即还原；只显示画面，不抬窗、不切焦点。Windows 与 Linux 上，Agent 操作期间虚拟光标始终穿透。
- **不做**：
  - 不做按角色/CSS/XPath 选择器点击。按文字只用于下拉选项和滚动定位（`select`、`scroll --to`），不用于点击。
  - 不向模型暴露底层输入开关（如 `--input system`）。
  - 不让被操作的窗口留在用户窗口前面：应用自己抬窗时（前台应用不变，只是窗口次序变了），macOS 上每次取图前比对次序并把被盖住的窗口放回前面，最多 3 次；X11 上真实按键会让窗口管理器激活目标窗口，每次取图前把前台还给原来的窗口（目标应用开着菜单时等它关上）；目标应用成为前台时视为用户自己切换，不干预。
  - 不做「后台失败就自动激活窗口/抢真鼠标」的降级；不做后端盲目重试。

---

## 二、三平台能力与路由矩阵

不再追求三端机制强行统一，各平台走最原生通道，并在 `input_method` 中如实回报。

| 能力 | macOS | Windows | Linux（X11 / Wayland） |
|---|---|---|---|
| 单窗后台截图 | CoreGraphics `CGWindowListCreateImage` 纯内存 RGBA 直出（无符号时降级 `screencapture`）；开启调试端口透明走 `cdp` | **WGC（`Windows.Graphics.Capture`）优先**，`PrintWindow(PW_RENDERFULLCONTENT)` 兜底（叠加从属弹出窗口/`#32768` 右键菜单，超出窗口右边、下边时画面扩到那么大）；开启调试端口可走 `cdp` | X11：`XComposite`（叠加同客户端 `override-redirect` 弹出菜单，超出窗口右边、下边时画面扩到那么大，补 XRandR 多屏）；Wayland：`grim`（wlroots/Hyprland）；开启调试端口可走 `cdp` |
| 语义无障碍点击 | `AXPress`（先 `AXScrollToVisible`，同时唤醒 `AXManualAccessibility` + `AXEnhancedUserInterface`） | **原生 UIA3（`IUIAutomation`）优先**（`Invoke`/`Toggle`/`SelectionItem`/`ExpandCollapse` + `ScrollIntoView`，遮挡时自动回退 `ElementFromHandle` 子树几何命中，`WM_GETOBJECT` 唤醒树），MSAA 兜底 | **AT-SPI2 over D-Bus**（`Action.DoAction`，X11 与 Wayland 共用，自动唤醒树） |
| 右键菜单 | 前台应用支持 `AXShowMenu` 时走 `ax_menu`；后台窗口不用 `AXShowMenu`，走定向窗口 `CGEvent`。原生菜单与窗口一起合成进回图后即关闭，菜单项在重开后走 `AXPress`（`ax_menu`） | 后台右键 `PostMessage` | X11 未遮挡走免 root MPX，遮挡走 `XSendEvent`；Wayland wlroots 走独立 Seat |
| 后台输入文本 | 后台窗口点击可编辑控件走 `AXFocused`（`ax_focus`），占位文字盖在输入框上时聚焦其下的输入框（Gecko 例外，见第三节），非控件元素先聚焦再 `AXPress`；系统 WebKit 网页中 200 字以内的单行文本以按键事件送达（`cg_event`，完全被盖住也有效），其余写 `AXValue`；其他应用应用报告选区时写 `AXSelectedText`，不报告时把新文本接在末尾、整段写 `AXValue`，写后读回（`ax_value`；读回未变为 `ax_unverified`，如只读控件）；回退 `CGEvent` 时携带真实 ANSI `CGKeyCode` + Unicode（修复 Gecko 忽略 `keycode=0` 全打成 `a`） | 现代框架（Chromium/Electron/UWP/WinUI3/WPF）走 **UIA3 `ValuePattern`**（`uia_value`，写后读回，未变为 `uia_unverified`；`ctrl+a` 之后整段替换）；经典 Win32 走 `WM_CHAR` / `WM_PASTE` | 优先 **AT-SPI2 `EditableText`**（`atspi_text`，解决 GTK/Wayland 打字；写后读回，没写进去就改用按键）；否则 X11 键盘事件 |
| 后台鼠标/拖动/滚轮 | `CGEventPostToPid` + AppKit `subtype 1/2` 激活（不抬窗；Gecko 送窗外预点击，其余后台窗口送 1px 左下边框预点击使窗口在进程内成为 key window，修复 `WKWebView`/Qt/`NSOutlineView` 吞首击），`CGEventSetWindowLocation` 一律写窗口内坐标（写屏幕坐标时，macOS 26.5 与 27.2 都偏移一个窗口原点，实测 2026-12-23）；大步长滚轮自动拆分为连续多帧滚轮事件；悬停与按住 `_pointer` 浮标的画面取自 `CGWindowListCreateImage`（`OnScreenBelowWindow` + `IncludingWindow`） | 所有 Chromium 窗口（含 Edge、VS Code 等 Electron 程序与 WebView2）的滚轮和捏合缩放都走窗口消息（保留 JS `wheel` 与 `Ctrl+wheel`），仅目标点被挡住时才用 1×1 瞬时小窗；UWP / WinUI3 / WPF 仍可走 UIA3 `ScrollPattern`；其余走 `PostMessage`（遇 UAC/UIPI 直接报错）；悬停浮标的局部画面取自 `PrintWindow`，按住的整屏画面为 DWM 缩略图（`DwmRegisterThumbnail`） | X11 未遮挡走 **免 root MPX + `XTestFakeDevice*`**（`mpx_xtest`，不碰主光标），遮挡走 `XSendEvent`（多数工具包丢弃，回复写明）；遮挡时的滚轮先走无障碍（GTK 滚动条数值、Firefox 网页 `ScrollToPoint`，`atspi_scroll`）；`pinch` 在未遮挡处是 Ctrl+滚轮，其余按 Ctrl+=/−（缩放整个应用，回复写明；macOS 为 Cmd+=/−）；悬停与按住浮标的画面由 `XCompositeNameWindowPixmap` + XRender 合成（需合成器，无合成器时只有 24-bit 浮标）；Wayland wlroots 走 **`ext-transient-seat-v1` + `zwlr_virtual_pointer_v1`**（`wayland_seat`） |
| 快捷键 | 后台可编辑控件 `cmd+v` / `cmd+a` 优先直走无障碍 `AXSelectedText` / `AXValue` / `AXSelectedTextRange`（`ax_value`；读不回选区的全选由会话记住，下一次输入、粘贴或退格按全选处理）；其余走 `subtype 1/2` + 定向窗口 `CGEventPostToPid` | `PostMessage`；带修饰键时临时接入目标线程的输入队列（`AttachThreadInput` + `SetKeyboardState`），等它取走按键再放开（读实时 `GetAsyncKeyState` 的程序受限） | X11 键盘事件；Wayland Hyprland 走 `hyprctl dispatch sendshortcut`（`hyprland_shortcut`） |
| 虚拟屏（`display up`） | `CGVirtualDisplay`（右下对角 1px 顶点拼接防真鼠标误滑入；未传宽高默认匹配主屏模式与 HiDPI）+ 无边框圆角可缩放非抢焦 PiP 浮窗（`IRCuNonKeyPanel` 零 `keyThief` 抢焦点、拖拽边缘/滚轮捏合/双击三档缩放、内存直出渲染） | 无 | 无 |
| 跨平台浏览器特化（可选） | 目标进程自带 `--remote-debugging-port` 或显式设置 `ICU_CDP_PORT`/`ICU_CDP_URL`（仅限回环）时，透明走 **CDP**（支持后台 CSS `:hover`、自定义 DOM 菜单、遮挡截屏与快捷键） | 同左 | 同左 |

---

## 三、主流应用框架特化说明

- **AppKit / SwiftUI（macOS）**：优先 `AXPress` / `AXShowMenu` / `AXSelectedText`，拖动与光标落点走 `CGEventPostToPid`。
- **Flutter（macOS）**：按应用包内有无 `FlutterMacOS.framework` 识别（`icu/flutter_darwin.go`）。
  - 窗口全被盖住后引擎停止出帧，收到激活才恢复；所以点击、滚动、悬停、键入之前都先发后台激活，不只是按下鼠标时。
  - 输入框由引擎自绘，无障碍里的输入框只是替身：写入能读回，应用收不到。文字与 `cmd+a`、`cmd+v` 一律走按键。
  - 按钮套列表项时，同一位置有两层控件：外层按钮没有名字，接受 `AXPress` 却不响应，点击在里层。两层大小相同、外层没有名字、里层也接受 `AXPress` 时，按里层（FlClash，2026-12-23）。
  - 引擎只认修饰键的左右设备位，按键事件都带左键位；撤销激活前等 100 ms，让最后一个键处理完。
- **Chromium / Edge / Electron（三端）**：
  - macOS：设 `AXManualAccessibility` + `AXEnhancedUserInterface`；被遮挡节流时挪进 `CGVirtualDisplay`。
  - Windows：利用 Chromium 138+ 原生 Windows UIA3 处理点击/填字。所有 Chromium 窗口（含 Edge、VS Code 等 Electron 程序）的滚轮和捏合缩放跳过 UIA `ScrollPattern`、改走窗口消息（保留 JS `wheel` 与 `Ctrl+wheel`）；仅目标点被挡住时才用 1×1 瞬时小窗。截图由 WGC 处理 GPU 合成帧。
  - Linux：唤醒 AT-SPI2（兼容 `at-spi2-core 2.62+` 属性变更）；未遮挡时 X11 走免 root MPX。
  - 若目标进程开启了本地调试端口，三端均可透明升级到 **CDP**，完整解决后台 `:hover` 与遮挡节流。
- **Firefox / Gecko**：macOS 保持窗口作用域 hit-test + `AXEnhancedUserInterface`；Windows/Linux 走 UIA3 / AT-SPI2 + MPX。
  - macOS（按可执行文件旁有无 `XUL` 识别，Zen 1.28b 实测 2026-12-29）：后台窗口把真实点击当作「第一下」吞掉，每次都吞；先往窗口外送一次空点击就收得到，窗口次序不变。这个空点击在“地图”里会抬窗，所以只给 Gecko。
  - macOS 输入框用真实点击（日期框之类由网页自己响应），200 字以内的单行文本以按键送达：后台 Gecko 不报告光标和选区，Tab 之后报告的焦点也是旧的。
  - Linux：对原生下拉框做 AT-SPI 动作会让页面进程崩溃（Firefox 153.6 ESR），所以下拉框只用指针和按键；`InsertText` 会答成功而不写入，靠读回发现。
  - Linux 没有安装 `at-spi2-core` 时，被完全盖住的 Firefox 收不到点击，结果里会写明。
- **WPF / UWP / WinUI3（Windows）**：原生 UIA3 + WGC 双栈完整覆盖，不再受 MSAA 限制。
- **GTK3/4、Qt5/6（Linux）**：点击与填字走 AT-SPI2；未遮挡的拖动/右键/组合键走 X11 免 root MPX 或 Wayland `ext-transient-seat-v1`。
  - X11 上开着 Qt 6 程序时不建 MPX：用完删除它会让 Qt 6 段错误退出（Qt 5 不会，实测 2027-01-02）。输入改走 `XSendEvent`，回复写明。
- **经典 Win32 / 传统 X11 / 终端**：保持 `PostMessage` + MSAA / `XSendEvent`（遮挡下仍可用）。

---

## 四、明确边界（不支持的场景）

1. **Windows 管理员提权窗口（UAC/UIPI）**：普通权限进程向高完整性窗口投递消息会被系统拒绝，直接报错提示。
2. **Windows 读取实时硬件键盘状态的后台组合键**：不做 DLL Hook（ProtoInput），需真实 `SendInput` 时在本机 RDP 会话中运行。
3. **GNOME / KDE 原生 Wayland 的非无障碍任意像素拖动**：不在非 headless 桌面下调用 `libei`（会抢占用户主 `seat0` 光标），遇到直接返回清晰错误，建议使用 AT-SPI2 可达控件。
4. **早于 2026-08 的 Flutter 引擎（macOS）**：被完全盖住时，后台激活不能让它恢复出帧（flutter/flutter#188772 之前）。操作会送达，画面不更新，回报 `covered=true`；要看到画面，需露出窗口或移到虚拟屏。
5. **纯后台 CSS `:hover` 与系统实时光标弹窗**（未开 CDP 时）：受单系统光标限制不强行模拟。

### 隔离

ICU 只操作给它的屏幕，不负责造隔离环境（2026-12-22）。

| 方式 | macOS | Windows | Linux | 隔开什么 |
|---|---|---|---|---|
| 单窗口操作（`shot --window`，默认） | 有 | 有 | 有 | 不占用用户的鼠标、键盘和前台；程序和文件共用 |
| 虚拟屏（`display up`） | 有 | 无 | 无 | 另加：窗口移到另一块屏；程序和文件仍共用 |
| 容器、虚拟机 | ICU 不管 | ICU 不管 | ICU 不管 | 屏幕、程序、文件都隔开；里面有 X11 桌面时，作为一台 Linux 电脑接入再操作 |

---

## 五、模块结构与独立复用

- `icu/`：核心纯 Go 引擎与三端原生后端，单测 `TestModuleIsolation` 强制保证零依赖 `internal/*`。
- `internal/cuhost/`：按需加载与自动休眠宿主（`Server` 与轻量执行器 `CapCU` 共用；10 分钟无调用自动释放 128 MB 帧缓存，支持仅开启 `Computer Use` 的零 SQLite 轻量连接 `<name>@<node>`；提供 `mini`/`large`/`high` 脏块增量预览流与绕过视觉打标的低延迟真人直控/剪贴板快车道 `Host.Input`；在 Windows 上复用 WGC 的 D3D11 设备直至空闲休眠，并在存在 `high` 档预览观看者期间临时关闭进程后台降速 `ProcessPowerThrottling`，最后一个 `high` 观看者离开即恢复系统默认）。
- `icu/prompt.go`：工具说明的唯一文本，独立 MCP 与 Iridium 的 `icu` 工具共用；完整命令表在 `icu/cli` 的 `usage`（脚本里写 `help` 或 `ir cu --help`）。
- `icu/uimark/`：纯 Go 视觉色标检测库，可单独引用。标记以可点的东西为单位：框内的标签页、菜单行、按钮、文字中的链接各有标记；无边框的表格每行标首格及行内的图标、链接。
- `icu/webm/`：纯 Go 的 VP8/WebM 编码器，为屏幕画面而写：没变的 16×16 块直接沿用上一帧。
- `icu/turns.go`：应用的轮流（`Turns`），一台主机一份。
- `icu/cli/`：命令行与多步脚本运行器（`ir cu` 与独立 `icu` 共用）。
- `icu/mcp/`：零外部依赖的 stdio MCP Server。
- `cmd/icu/`：独立命令行与 `icu mcp` 入口。
