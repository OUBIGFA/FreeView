# FreeView 开发路线

2026-11-29 按七类宣传功能完成[核查与修复](feature-audit-2026-11-29.md)，包括 APNG 入口、TIFF 色彩管理、PNG/WebP EXIF、完整提示词复制及动画 WebP 缩略图。

本文区分已实现、已知限制和后续计划。功能目标是用实际测试数据达到甚至超过 Honeyview；没有测量依据时，不承诺速度、内存或体积指标。

2026-11-28 完成一次系统审核：加载去重、异步失效、设置保存、文件操作和格式预算的修复见[审核记录](audit-2026-11-28.md)，职责边界见[架构说明](architecture.md)。增强功能按画质、动图、鸟瞰图、缩略图和信息拆分；`extras.go` 保留公共状态与后台入口。

看图界面采用[沉浸灯箱](ui-design.md)：底部工具条在「设置 → 浏览」中开启，默认关闭；开启后在底边短暂停留或用键盘焦点打开。工具条与已开启的缩略图同步淡入淡出，图片信息按需显示。后续 UI 改动复用同一规范和 `cmd/freeview/design.go`；控件用深灰强调，品牌和图片保留原色。

## 产品边界

- 应用使用 Go + nsgo 原生窗口、菜单和输入，不使用 Qt、Electron 或 WebView 界面。
- 功能对照 qView 的交互。Honeyview 只作为体验标杆，不复制它的私有代码或素材。
- 平台：第一版只支持 Windows。macOS 和 Linux 需要另行授权后再做。
- 原则：先显示图片；操作不阻塞界面；缓存有上限；错误显示给用户；界面元素尽量少。

## 已实现

功能清单见 [README](../README.md#可以用来做什么)。实现方式：

| 主题 | 实现 | 验证 |
| --- | --- | --- |
| 设计文件预览 | 默认关闭的 AI/EPS/SVG/PDF 首页预览，目录与压缩包共用；PSD/PSB 原图失败时回退上游预览；资源管理器与 Ghostscript 提供独立安装按钮；显示实际缩略图/预览提供方，PSD/PSB/SVG 角标可独立设置与恢复 | 固定引擎真实像素、取消、下载校验、开关与私有桌面；[接入范围与限制](design-file-previews.md) |
| 列出、排序、导航 | `internal/catalog`：文件夹用 `os.ReadDir`，名称排序用 Windows 的 `StrCmpLogicalW`（与资源管理器一致） | 单元测试；在私有桌面中实测 |
| 压缩包 | 用 `github.com/mholt/archives` 把压缩包当作 `io/fs` 文件系统读取 | ZIP：单元测试和界面测试；7z：私有桌面实测；RAR/TAR：2026-11-29 使用真实容器验证列出、读取与实窗切图，见[核心功能核查](feature-audit-2026-11-29.md) |
| 解码 | JPEG 由 `raster.go` 复用 WIC 按显示分辨率解码，保留原文件供放大与复制；PNG/GIF/WebP（含动图）和 SVG 由 nsgo 解码（SVG 尺寸用 `core.ParseSVG` 读取）。BMP/TIFF 由 `golang.org/x/image` 解码成像素。ICO、HEIF/HEIC、AVIF、JPEG XL 和 RAW 由 Windows WIC 解码成像素（`internal/picture/wic_windows.go`）：HEIF/AVIF、JPEG XL、RAW 按容器 GUID 指定解码器，缺少扩展时报出要安装的 Microsoft Store 扩展。HEIC 和 JPEG XL 在 WIC 失败时改用 gen2brain/heic、gen2brain/jpegxl（WebAssembly，wazero，`nodynamic` 标签）；RAW 有全尺寸内嵌预览时显示预览。EXIF 方向用 `rwcarlsen/goexif` 读取，RAW 用 WIC 的 `System.Photo.Orientation` | 单元测试（ICO、SVG、损坏文件）；本机（26H2）用样本实测：AVIF（含 irot 旋转，WIC 已转正）、HEIC、ICO、SVG、DNG/NEF/CR3 正常显示，JPEG XL 未装扩展时由 gen2brain/jpegxl 解码（单元测试编码再解码），HEIC 兜底解码与 WIC 结果的红色通道平均差 2.9/255；HEIC 兜底第二次解码 222 ms，WIC 39 ms；私有桌面截图核对 |
| 缩放、平移、旋转 | 按图片像素和屏幕像素比计算位置；用 nsgo Transform 处理旋转和镜像 | 无界面测试检查缩放百分比；私有桌面检查平移 |
| 输入绑定 | `internal/settings` 定义动作、鼠标操作和快捷键，存为 YAML。键盘用 `Scope.OnKey`；滚轮、拖动、双击、右键用 nsgo 事件；中键和侧键由 `internal/winmouse` 子类化窗口接收 | 单元测试；私有桌面实测改过的中键和滚轮绑定 |
| 窗口 | 置顶用 nsgo `SetWindowLevel`。隐藏标题栏用 `SetTitleBar` 和 `SetWindowControls`，顶部拖动条用 `WindowDrag`（HTCAPTION）；`hover_title`（默认开启）在隐藏标题栏时通过 `internal/winmouse` 监听顶部非客户区 `WM_NCMOUSEMOVE`/`WM_NCMOUSELEAVE` 与客户区 `WM_MOUSEMOVE`，在顶部显示完整标题浮层，并支持用 `hover_title_place` 选择左侧、居中或右侧（默认右上角）。在看图区域拖动时（图片超出窗口时在图片上拖动除外，那时平移图片），`internal/winmouse` 让窗口线程执行 `WM_SYSCOMMAND SC_DRAGMOVE`，由 Windows 移动窗口 | 单元测试检查顶部悬停状态转换与配置默认/回退值；无界面测试检查拖动条与未悬停时不显示标题；私有桌面用 `deskrun`（`tests/desktop/hover-title.txt` 及 `state`/`hit`）检查置顶、标题栏、拖动条命中、顶部悬停显示与离开隐藏，以及默认右上、左侧、居中和关闭时的截图 |
| 强调色 | `grayTheme`（`cmd/freeview/main.go`）在应用根部给 nsgo 默认主题换上深灰强调色：浅色外观 `#3c3c3c`，深色外观 `#7a7a7a`（深灰在深色页面上看不清，所以略浅） | 私有桌面截图核对浅色外观；深色外观未验证 |
| 记住窗口 | 用 nsgo `desktop.Frame` 跟踪窗口位置和外框尺寸，停止变化 0.5 秒后写入 `%APPDATA%\FreeView\windows.yaml`（与设置分开，“恢复默认”不影响窗口）。最大化或全屏时不保存位置：nsgo 在 Windows 上此时报告的是整屏矩形，保存后下次打开会铺满屏幕。最大化时只在原位置旁记下 `maximized: true`，下次打开在显示前最大化，还原后回到最大化前的位置。打开时用 `nsgo.WindowFrame` 和 `WindowOptions.Frame` 恢复；看图窗口由设置项 `remember_window` 控制，默认开启。设置项 `open_maximized`（默认关闭）在窗口显示前最大化 | 单元测试检查读写、最大化时只记标记、还原后清除标记；私有桌面中旧版本最大化后保存了 `-8,-8 3456×1408`，新版本保持最大化前的 `200,150 900×640`；`open_maximized` 打开后窗口以最大化显示 |
| 多窗口 | 设置项 `multiple_windows`（默认关闭）在启动时读取。关闭时沿用 nsgo 的单实例：再次打开图片，文件交给已打开的窗口。开启时用 `nsgo.InstanceKey(进程号)` 给本次运行独立的单实例锁，每次打开图片都启动新窗口。设置改动在下次打开图片时生效 | 私有桌面用 `deskrun launch` 再次打开第二张图：关闭时第二次运行立即退出，原窗口换成第二张图；开启时第二次运行继续存在，原窗口保持第一张图 |
| 手形指针 | Windows 没有张开/握拳手形系统指针（nsgo 的 `CursorGrab` 映射为食指手形 `IDC_HAND`），`internal/winmouse/cursor.go` 自绘 16×16 像素图，按系统指针尺寸放大，用 `CreateIconIndirect` 生成，在 `WM_SETCURSOR` 中显示；拖动中由窗口线程直接 `SetCursor` | 私有桌面中用临时插桩确认放大、拖动、松开时依次为张开、握拳、张开；指针外观只渲染像素图核对过 |
| 设置窗口 | 默认 1040×700，最小 820×560，分常规、显示、浏览、文件、鼠标、键盘、关于七页。`preferences.categories` 是侧栏、搜索和页面的同一份模型；使用 nsgo `ui.Sidebar`、`ui.FormSection`、`ui.FormRow` 和原生输入控件。页面标题 22 点，说明 13 点，设置行最少 56 点；页面两侧各留 32 点，最宽 760 点，只有一个滚动区域。路径放在独立行，快捷键按用途分组。改动即保存并保留滚动位置，侧栏底部的恢复默认需确认。关于页保留版本、更新、反馈和开源许可；浏览器交接仍在后台执行。Solar Linear 图标来源及逐文件摘要见 `assets/icons/solar/README.md` | 无界面测试覆盖全部设置、13 种鼠标手势、全部动作的快捷键入口、浅深外观下的 820×560 布局、搜索、滚动、重置取消及确认、关于链接；`tests/desktop/ui.txt` 在私有桌面逐页截图并检查修改设置、关闭及重新打开；`tests/desktop/about-links.txt` 确认浏览器请求等待时两窗口仍响应，日志中记录了 LICENSE 与第三方组件链接 |
| 菜单与主界面 | 主窗口、空窗口、图片信息、鸟瞰图和缩略图带保留原版式。右键菜单使用 nsgo `base.Menu`、`ui.MenuItem`、`ui.Submenu` 的原生菜单行为及深色主题；全屏、幻灯片、图片信息、置顶、标题栏、鸟瞰图、缩略图带七个开关直接列在一级，缩放、旋转和翻转、动图与文件操作分组。Alt 菜单栏分文件、图像、浏览、动图、显示。菜单按打开时的状态显示可用性和勾选；打开时暂停看图快捷键，关闭后恢复。重命名面板使用原生输入框，并提供确定、取消按钮 | 无界面测试检查空窗口禁用、一级开关、勾选状态、键盘导航、Esc、点外部关闭、复制路径及自定义右键/快捷键；`tests/desktop/ui-image.txt` 在私有桌面截图核对一级开关、Info 勾选和重命名取消。同一张 6000×4000 噪点 JPEG，新旧 exe 预先编译后交替各跑 3 次：启动到显示的中位数 1198 ms → 1149 ms，范围 1168–1681 ms → 1149–1381 ms；样本少，不据此宣称性能提升 |
| 预读 | 按浏览方向提前读取后续两张与反向一张，JPEG 最多一个低优先级预解码，其他格式同时最多两个；最多六个原生显示层保留最近已解码图片，命中后复用其位图。文件缓存最多 6 张，字节上限为物理内存的 1/8（256 MiB 到 2 GiB）；解码像素另按不超过 768 MiB 的预算保留。预读不挤掉仍在等待显示的图片，未看过的预读优先淘汰；当前图片超过文件预算一半时不预读。信息浮层明确显示文件缓存计数 | `loading_test.go`；私有桌面按键到实际像素变化计时，见[JPEG 显示解码核查](jpeg-display-performance-2026-12-01.md) |
| 快速路径与增强功能 | 读文件与尺寸后，JPEG 由 WIC 按显示尺寸解码，其余格式沿用 nsgo 或已有解码器。增强功能（`cmd/freeview/extras.go`）都在图片显示之后、在最多 2 个低优先级（`THREAD_PRIORITY_BELOW_NORMAL`）后台线程上运行，用户切到别的图片后结果作废；快速翻图时 250 ms 的停稳计时不断重启，不会开始重活 | 私有桌面 `deskrun`：10 张 6000×4000 噪点 JPEG（每张约 17 MB），旧版 0.1.3 与新版交替各 5 次，启动到窗口显示 630–746 ms 对 608–864 ms（无明显差别）；首图后私有内存 354–360 MB 对 372–395 MB（平滑显示约 +15 MB）；连续浏览后多出约 40–50 MB，主要来自缓存从 4 张增至 6 张（关闭平滑显示后仍多 35 MB）；`inittrace` 中新增包初始化均在 1 ms 以内；程序体积 36.6 MB → 38.9 MB |
| 平滑缩小 | 缩放比例低于 95% 且画面停稳 250 ms 后重新采样整张图：PNG/WebP 由 WIC 在解码时用 Fant 缩放到显示尺寸，已有像素的格式用 `internal/resample` 的面积平均。结果作为一层叠在原图上，缩放一变就隐藏，不重新解码。JPEG 的一次显示解码已包含 Fant 缩放，不再添加第二层；放大停稳后重新取得对应分辨率，100% 取得完整像素。动图和 SVG 不处理；超过原始大小时用 Direct2D 线性插值 | 单元测试（重采样、WIC 缩放）；私有桌面截图核对细线 |
| 色彩管理 | 图片内嵌非 sRGB 的 ICC 配置（JPEG APP2、PNG iCCP、WebP ICCP、TIFF）时，后台用 WIC `IWICColorTransform` 转到显示器的 ICC 配置（取不到时转到 sRGB），JPEG 在显示解码中完成转换，其他格式再替换显示图片；缓存身份与转换后的像素分离 | 单元测试（P3 → sRGB、sRGB 恒等、损坏配置） |
| 鸟瞰图、缩略图带 | 设置项 `navigator`、`filmstrip`，默认关闭，快捷键 N、T。鸟瞰图在图片超出窗口时显示于右下角，可点击或拖动定位；缩略图带在鼠标进入底部触发高度（`bottom_trigger`，4–160 点，默认 16）时显示；开启后即使未显示，也在图片停留 600 ms 后按离当前图由近到远预取可见范围的缩略图。设计文件（PSD、PSB、AI、EPS、PDF、SVG）的缩略图右下角显示系统文件类型图标（`SHGetFileInfoW`），与资源管理器 `TypeOverlay` 默认使用关联程序图标的做法一致。缩略图来自资源管理器的缩略图缓存（`IShellItemImageFactory`），压缩包中的图片在后台解码后缩小，最多保留 400 张 | 无界面测试（开关、显示条件、点击切图）；私有桌面截图核对鸟瞰图。缩略图带的悬停在私有桌面无法模拟（投递的鼠标消息不移动真实指针），未做界面截图 |
| 动图控制 | 按 K、J、L、[、] 时（或 APNG、速度不为 1 时）在后台解出所有帧（`internal/anim`：GIF、APNG、动画 WebP 的处置与混合规则），之后由 FreeView 自己播放：按微秒累计时间，延迟 ≤10 ms 按 100 ms 播放。所有帧超过缓存上限一半时提示无法逐帧控制 | 单元测试（三种格式的合成、计时、循环次数）；无界面测试（逐帧、非动图提示） |
| 信息、文件操作 | 信息浮层打开时才在后台读取 EXIF（相机、镜头、拍摄参数、时间、位置）、PNG 文本块里的 AI 提示词和实况照片标记（`internal/meta`、`internal/livephoto`）。重命名（F2）、复制/移动到文件夹（F7/F8）、外部编辑器、文件属性、导出实况照片视频（`internal/fileops`）。设置项 `edge_clicks` 打开点击边缘切图。加载失败按“文件不存在”“格式不支持”“解码失败”分别提示 | 单元测试；无界面测试（重命名、Esc 取消、边缘点击、提示词）；私有桌面截图核对重命名框 |
| 更多格式 | DDS、JPEG XR 由 WIC 解码；PSD/PSB 合成图、QOI、TGA、Radiance HDR、OpenEXR 由纯 Go 模块解码（`internal/picture/formats.go`，HDR/EXR 用 Reinhard 色调映射）；iOS 实况照片 `.livp` 显示其中的静态图 | 单元测试 |
| 内存 | 垃圾回收比例设为 50%（默认 100%）；切图停下 1 秒后调用 `debug.FreeOSMemory` 把解码留下的内存还给系统 | 私有桌面 `deskrun mem`，10 张 6000×4000 JPEG 逐张浏览：静止后私有内存 997 MB → 606 MB，工作集 769 MB → 378 MB，浏览中工作集峰值 776 MB → 650 MB；CPU 时间 6.6 s → 7.0 s（单次测量） |
| 自动更新 | `internal/update` 读 `api.github.com` 的最新 Release（不含草稿和预发布），要求 tag 为 `v<版本>`，且有 `FreeView-<版本>.exe` 附件和 GitHub 给出的 SHA-256；用 `Masterminds/semver` 比较版本。「设置 → 关于 → 自动更新」默认关闭（旧配置缺少 `auto_update` 时也关闭），开启后在启动时每天最多检查一次（上次时间记在 `%APPDATA%\FreeView\update-check`），发现新版本时询问；确认后下载到 `%LOCALAPPDATA%\FreeView\updates`，校验后以 `/S /RELAUNCH` 运行安装器，安装器关闭 FreeView、安装并重新打开。“关于”页的“立即检查”随时检查。Release 里只有安装器，没有更新源 | 单元测试用本地假服务器检查版本比较、摘要不符、无摘要和检查间隔；尚未用真实 Release 走完更新 |

## 已知限制

- **nsgo v0.2.0 在 Windows 窗口线程同步打开网页（当前 nsgo v0.3.4，尚未重新评估）。** 默认浏览器交接如果阻塞，会冻结所有窗口。“关于”页通过 `cmd/freeview/browser_windows.go` 在后台调用系统的 `ShellExecuteExW`，并用 `Scope.Post` 返回失败提示；不修改依赖缓存。nsgo 正式版修复后可重新评估这个临时方案。
- **nsgo v0.2.0 在 Windows 上不把中键和侧键交给应用（当前 nsgo v0.3.4，尚未重新评估）。** `internal/winmouse` 子类化主窗口作为临时方案。nsgo 支持后删除这个包。
- **在 App 模式下 `CloseWindow` 只隐藏主窗口，进程不退出。** 因此“关闭”动作直接调用 `Scope.Quit`。点击窗口的关闭按钮可以正常退出。
- **nsgo v0.3.4 的 `ui.MenuItem.Checked` 只画勾选标记，未传给 `base.MenuItem`。** `menus.go` 复用控件的渲染结果并补传该状态，使读屏软件也能识别开关；升级 nsgo 后应复查此兼容代码
- **放大显示的质量**：放大时仍是 Direct2D 线性插值，没有做 Lanczos 或 Catmull-Rom。
- **超出解码缓存仍需要解码。** 已看过的图片在数量或字节预算内直接复用；大图、动图、远距离跳转或连续翻页快于解码速度时仍可能等待，不保证所有格式和设备都能实时切图。
- 动态 AVIF/HEIC/JPEG XL 只显示第一帧。
- AVIF、RAW 依赖用户安装的 Windows 扩展，没有扩展时只能显示安装提示。HEIC、JPEG XL 没有扩展时走 WebAssembly 兜底，较慢、占内存较多。
- 默认 SVG 由 nsgo 按每点 4 像素、最长边 2048 像素栅格化，放得很大会变模糊；nsgo 的 SVG 不绘制 `<text>`。开启设计文件预览后使用上游 resvg，可绘制文字，仍是最长边 2048 像素的预览
- 0.1.0 没有自动更新，0.1.2 用的是 WinSparkle（读 Release 里的 appcast）。这两个版本的用户需要手动安装最新正式版，之后才用新的更新方式。校验值来自同一个 GitHub 接口，没有独立签名：它能发现下载损坏，但防不了发布账号被入侵。
- 默认只有一个实例：再次启动时，文件交给已经运行的窗口打开；可开启“允许同时打开多张图片”在新窗口打开。

## 后续计划

1. **测量性能。** 在同一台机器、同一组有公开许可的测试文件上，对比 qView、Honeyview 和 FreeView。记录启动到首帧、切图延迟、缩放和平移的延迟、内存和体积。报告中位数和尾部数据，区分冷缓存和热缓存。
2. **提升显示质量和速度。** 根据测量结果决定是否预先缩小、是否预先解码。
3. **补齐 Honeyview 对标功能。** 包括更多格式（先核对解码库的许可和体积）、双页阅读、压缩包之间跳转，以及扩大现有 EXIF 与 ICC 功能的兼容范围。动图控制、常用 EXIF 详情和 ICC 色彩管理已实现，不再列为待实现功能。
4. **发布后维护。** 代码签名、更新渠道，以及随新版本同步安装包中的第三方许可。

每项实现前先对照 qView 的行为。复制或翻译 qView 源码时，登记文件、提交、许可、署名和修改。
