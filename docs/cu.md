# ICU（Iridium Computer Use）

纯 Go、无 cgo、可脱离 Iridium 独立引用的视觉桌面操控模块（公开包 `github.com/kumoSleeping/iridium/icu`，独立命令行与 MCP 入口 `cmd/icu`）。

核心红线：**永远不抢用户的真实鼠标、键盘和前台窗口**；不做进程 DLL 注入（ProtoInput 路线），不装内核/虚拟显示器驱动，不绕过系统提权隔离（UAC/UIPI）。

---

## 一、模型侧契约（查看与点击边界）

模型只看截图与极简状态回报，只发统一目标与动作；底层通道全部由后端自动路由，不把三端差异暴露给模型。

### 查看方式
- **只做**：
  - 窗口级优先（`windows` → `shot --window <id|app>`），辅以整屏/虚拟屏 `shot`；每次调用只回 1 张最新压缩图（WebP/JPEG，默认宽 ≤1600，支持 `image: false`）。
  - 纯 Go 轻量视觉色标 `icu/uimark`（6 分区 `A–F` 或 `--no-zones` 平铺编号）+ 缓存原图 1:1 局部放大 `zoom`。
  - 默认 `--until change` 等画面变化稳定后再回图；多行 `script` 连续执行完只回终态一帧。
  - 返回 `changed`、`settled_reason`、`input_method` 和明确失败原因。窗口不在屏幕上（别的 Space、最小化、隐藏）时返回 `onscreen=false`：画面可能是旧的。
- **不做**：
  - 不向模型倾倒全量 AX / UIA / AT-SPI / DOM 节点树（无障碍树仅在后端按坐标反查使用）。
  - 不依赖外部视觉检测/OCR 模型（YOLO / OmniParser / PaddleOCR）。
  - 不做视频流或连续多帧回传；不为了看清而把后台窗口拉到前台。

### 点击与操作方式
- **只做**：
  - 统一目标语法：色标 `E12` / 锚点 `E12:top-right` / 插值 `E12-E13[:0.3]` / 偏移 `E12+20,-5`（带漂移重定位）、分区中心 `A..F`、输出像素 `@x,y` 或 `x,y`、归一化 `%x,y`（0..1000）、续接 `here`。
  - 多步脚本里的标记指上一次返回的那张图（或脚本内 `shot`/`zoom` 那张）上的标记，按画面追踪到当前位置；目标消失时脚本中断（`target_scrolled_away`）并返回新图。
  - 动作原语：`click`（左/右/中/双击/`--mods`/`--hold`）、`hover`、`drag`（多点）、`down`/`move`/`up`、`scroll`、`pinch`、`type [--paste]`、`key`、`wait`、`display`。
  - 全程置顶、不抢焦点、不进截图的虚拟光标可视化反馈，鼠标穿透。所在窗口被遮挡时，鼠标悬停在虚拟光标上，以光标尖端为中心显示该窗口的一块实时画面（大小固定，边缘淡化，移开淡出）；按住虚拟光标，整屏显示从该窗口往下的实时画面（Dock/菜单栏、任务栏、面板不变），松开立即还原；只显示画面，不抬窗、不切焦点。Windows 与 Linux 上，Agent 操作期间虚拟光标始终穿透。
- **不做**：
  - 不做按控件文本/角色/CSS/XPath 选择器点击。
  - 不向模型暴露底层输入开关（如 `--input system`）。
  - 不做「后台失败就自动激活窗口/抢真鼠标」的降级；不做后端盲目重试。

---

## 二、三平台能力与路由矩阵

不再追求三端机制强行统一，各平台走最原生通道，并在 `input_method` 中如实回报。

| 能力 | macOS | Windows | Linux（X11 / Wayland） |
|---|---|---|---|
| 单窗后台截图 | CoreGraphics `CGWindowListCreateImage` 纯内存 RGBA 直出（无符号时降级 `screencapture`）；开启调试端口透明走 `cdp` | **WGC（`Windows.Graphics.Capture`）优先**，`PrintWindow(PW_RENDERFULLCONTENT)` 兜底（叠加从属弹出窗口/`#32768` 右键菜单）；开启调试端口可走 `cdp` | X11：`XComposite`（叠加同客户端 `override-redirect` 弹出菜单，补 XRandR 多屏）；Wayland：`grim`（wlroots/Hyprland）；开启调试端口可走 `cdp` |
| 语义无障碍点击 | `AXPress`（先 `AXScrollToVisible`，同时唤醒 `AXManualAccessibility` + `AXEnhancedUserInterface`） | **原生 UIA3（`IUIAutomation`）优先**（`Invoke`/`Toggle`/`SelectionItem`/`ExpandCollapse` + `ScrollIntoView`，遮挡时自动回退 `ElementFromHandle` 子树几何命中，`WM_GETOBJECT` 唤醒树），MSAA 兜底 | **AT-SPI2 over D-Bus**（`Action.DoAction`，X11 与 Wayland 共用，自动唤醒树） |
| 右键菜单 | 前台应用支持 `AXShowMenu` 时走 `ax_menu`；后台窗口跳过 `AXShowMenu`（防原生模态 `NSMenu` 抢夺 `keyThief` 焦点并触发 `SETFRONT` 抬窗），改走定向窗口 `CGEvent` | 后台右键 `PostMessage` | X11 未遮挡走免 root MPX，遮挡走 `XSendEvent`；Wayland wlroots 走独立 Seat |
| 后台输入文本 | 后台窗口点击可编辑控件走 `AXFocused`（`ax_focus`），应用报告选区时写 `AXSelectedText`，不报告时（后台 Gecko）把新文本接在末尾、整段写 `AXValue`，写后读回（`ax_value`；读回未变为 `ax_unverified`，如只读控件）；回退 `CGEvent` 时携带真实 ANSI `CGKeyCode` + Unicode（修复 Gecko 忽略 `keycode=0` 全打成 `a`） | 现代框架（Chromium/Electron/UWP/WinUI3/WPF）走 **UIA3 `ValuePattern`**（`uia_value`）；经典 Win32 走 `WM_CHAR` / `WM_PASTE` | 优先 **AT-SPI2 `EditableText`**（`atspi_text`，解决 GTK/Wayland 打字）；否则 X11 键盘事件 |
| 后台鼠标/拖动/滚轮 | `CGEventPostToPid` + AppKit `subtype 1/2` 激活（不抬窗、不加 `(-1,-1)` 预点击）；悬停与按住 `_pointer` 浮标的画面取自 `CGWindowListCreateImage`（`OnScreenBelowWindow` + `IncludingWindow`） | 现代框架滚轮可走 UIA3 `ScrollPattern`；其余走 `PostMessage`（遇 UAC/UIPI 直接报错）；悬停浮标的局部画面取自 `PrintWindow`，按住的整屏画面为 DWM 缩略图（`DwmRegisterThumbnail`） | X11 未遮挡走 **免 root MPX + `XTestFakeDevice*`**（`mpx_xtest`，不碰主光标），遮挡走 `XSendEvent`；悬停与按住浮标的画面由 `XCompositeNameWindowPixmap` + XRender 合成（需合成器，无合成器时只有 24-bit 浮标）；Wayland wlroots 走 **`ext-transient-seat-v1` + `zwlr_virtual_pointer_v1`**（`wayland_seat`） |
| 快捷键 | 后台可编辑控件 `cmd+v` / `cmd+a` 优先直走无障碍 `AXSelectedText` / `AXValue` / `AXSelectedTextRange`（`ax_value`；读不回选区的全选由会话记住，下一次输入、粘贴或退格按全选处理）；其余走 `subtype 1/2` + 定向窗口 `CGEventPostToPid` | `PostMessage`；带修饰键时临时接入目标线程的输入队列（`AttachThreadInput` + `SetKeyboardState`），等它取走按键再放开（读实时 `GetAsyncKeyState` 的程序受限） | X11 键盘事件；Wayland Hyprland 走 `hyprctl dispatch sendshortcut`（`hyprland_shortcut`） |
| 虚拟屏（`display up`） | `CGVirtualDisplay`（右下对角 1px 顶点拼接防真鼠标误滑入；未传宽高默认匹配主屏模式与 HiDPI）+ 无边框圆角可缩放非抢焦 PiP 浮窗（`IRCuNonKeyPanel` 零 `keyThief` 抢焦点、拖拽边缘/滚轮捏合/双击三档缩放、内存直出渲染） | 无 | 无 |
| 跨平台浏览器特化（可选） | 目标进程自带 `--remote-debugging-port` 或显式设置 `ICU_CDP_PORT`/`ICU_CDP_URL`（仅限回环）时，透明走 **CDP**（支持后台 CSS `:hover`、自定义 DOM 菜单、遮挡截屏与快捷键） | 同左 | 同左 |

---

## 三、主流应用框架特化说明

- **AppKit / SwiftUI（macOS）**：优先 `AXPress` / `AXShowMenu` / `AXSelectedText`，拖动与光标落点走 `CGEventPostToPid`。
- **Chromium / Edge / Electron（三端）**：
  - macOS：设 `AXManualAccessibility` + `AXEnhancedUserInterface`；被遮挡节流时挪进 `CGVirtualDisplay`。
  - Windows：利用 Chromium 138+ 原生 Windows UIA3，点击/填字/滚动绕开 `PostMessage` 限制；截图由 WGC 处理 GPU 合成帧。
  - Linux：唤醒 AT-SPI2（兼容 `at-spi2-core 2.62+` 属性变更）；未遮挡时 X11 走免 root MPX。
  - 若目标进程开启了本地调试端口，三端均可透明升级到 **CDP**，完整解决后台 `:hover` 与遮挡节流。
- **Firefox / Gecko**：macOS 保持窗口作用域 hit-test + `AXEnhancedUserInterface`；Windows/Linux 走 UIA3 / AT-SPI2 + MPX。
- **Flutter（macOS）**：窗口被其他窗口完全盖住时停止绘制，截图是旧画面，点击也没有反应；露出一部分就恢复（FlClash，2026-12-23）。窗口被完全盖住时结果带 `covered=true`，画面没有变化时再加一行说明（各平台、各框架相同）。
- **WPF / UWP / WinUI3（Windows）**：原生 UIA3 + WGC 双栈完整覆盖，不再受 MSAA 限制。
- **GTK3/4、Qt5/6（Linux）**：点击与填字走 AT-SPI2；未遮挡的拖动/右键/组合键走 X11 免 root MPX 或 Wayland `ext-transient-seat-v1`。
- **经典 Win32 / 传统 X11 / 终端**：保持 `PostMessage` + MSAA / `XSendEvent`（遮挡下仍可用）。

---

## 四、明确边界（不支持的场景）

1. **Windows 管理员提权窗口（UAC/UIPI）**：普通权限进程向高完整性窗口投递消息会被系统拒绝，直接报错提示。
2. **Windows 读取实时硬件键盘状态的后台组合键**：不做 DLL Hook（ProtoInput），需真实 `SendInput` 时在本机 RDP 会话中运行。
3. **GNOME / KDE 原生 Wayland 的非无障碍任意像素拖动**：不在非 headless 桌面下调用 `libei`（会抢占用户主 `seat0` 光标），遇到直接返回清晰错误，建议使用 AT-SPI2 可达控件。
4. **纯后台 CSS `:hover` 与系统实时光标弹窗**（未开 CDP 时）：受单系统光标限制不强行模拟。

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
- `internal/cuhost/`：按需加载与自动休眠宿主（`Server` 与轻量执行器 `CapCU` 共用；10 分钟无调用自动释放 128 MB 帧缓存，支持仅开启 `Computer Use` 的零 SQLite 轻量连接 `<name>@<node>`；提供 `mini`/`large`/`high` 脏块增量预览流与绕过视觉打标的低延迟真人直控/剪贴板快车道 `Host.Input`）。
- `icu/uimark/`：纯 Go 视觉色标检测库，可单独引用。
- `icu/cli/`：命令行与多步脚本运行器（`ir cu` 与独立 `icu` 共用）。
- `icu/mcp/`：零外部依赖的 stdio MCP Server。
- `cmd/icu/`：独立命令行与 `icu mcp` 入口。
