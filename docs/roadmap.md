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

编辑、导出、打印、拍摄地点和默认应用的操作参考 [ViewRS v0.2.32](https://github.com/pandaJS404/ViewRS/tree/503f478c646ab1e6694b7bacf351982f4d2e1757)。FreeView 用现有图片解码模块、nsgo 和 Windows 系统接口独立实现，未引入该项目的源码或素材。

按扩展名调用系统选择框参考 [Chromium 的 default_apps_util.cc](https://chromium.googlesource.com/chromium/src/+/refs/tags/137.0.7117.1/base/win/default_apps_util.cc#135)（BSD 三条款许可）。FreeView 用 Go 调用 Windows 的 `IOpenWithLauncher`，未引入 Chromium 源码或运行库。该接口未公开文档，系统不支持时可用[默认应用设置页](https://learn.microsoft.com/windows/apps/develop/launch/launch-default-apps-settings)。更改由用户在 [Windows 系统界面](https://learn.microsoft.com/windows/apps/develop/windows-integration/default-apps-platform)确认。

功能清单见 [README](../README.md#可以用来做什么)。实现方式：

| 主题 | 实现 | 验证 |
| --- | --- | --- |
| 设计文件预览 | 默认关闭的 AI/EPS/SVG/PDF 首页预览，目录与压缩包共用；PSD/PSB 原图失败时回退上游预览；资源管理器与 Ghostscript 提供独立安装按钮；显示实际缩略图/预览提供方，PSD/PSB/SVG 角标可独立设置与恢复 | 固定引擎真实像素、取消、下载校验、开关与私有桌面；[接入范围与限制](design-file-previews.md) |
| 启动与连续翻页 | 参考 [ViewRS v0.2.36](https://github.com/pandaJS404/ViewRS/blob/v0.2.36/src/app/mod.rs) 的首图优先与缩略图过渡。FreeView 并行准备图片、字体和绘图设备，快速连翻时复用缩略图，停稳后恢复所需清晰度 | [实现与限制](architecture.md#首图与快速翻页)、`launch_test.go`、私有桌面交替测速 |
| 列出、排序、导航 | `internal/catalog` 先打开指定文件，后台用 `File.ReadDir` 列出同目录文件，名称排序用 Windows 的 `StrCmpLogicalW` | 单元测试和私有桌面实测 |
| 压缩包 | 用 `github.com/mholt/archives` 把压缩包当作 `io/fs` 文件系统读取 | ZIP：单元测试和界面测试；7z：私有桌面实测；RAR/TAR：2026-11-29 使用真实容器验证列出、读取与实窗切图，见[核心功能核查](feature-audit-2026-11-29.md) |
| 解码 | 所有静态位图共用 `picture.Prepare` 和 `DecodeDisplay`：缓存文件与尺寸，静态 WebP 优先用 libwebp 按目标尺寸解码，其他常见位图按显示需求调用 WIC；PSD/PSB、QOI、TGA、HDR/EXR 复用已有库解码后缩放。HEIC/JXL 保留原来的 WASM 后备，RAW 保留显式容器与全尺寸内嵌预览规则。SVG 保留矢量。放大到 100% 与复制取得原始尺寸 | 多格式行为与真实窗口验证，见[通用浏览记录](general-browsing-performance-2026-12-01.md) |
| 缩放、平移、旋转 | 按图片像素和屏幕像素比计算位置；用 nsgo Transform 处理旋转和镜像 | 无界面测试检查缩放百分比；私有桌面检查平移 |
| 输入绑定 | `internal/settings` 定义动作、鼠标操作和快捷键，存为 YAML。键盘用 `Scope.OnKey`；滚轮、拖动、双击、右键用 nsgo 事件；中键和侧键由 `internal/winmouse` 子类化窗口接收 | 单元测试；私有桌面实测改过的中键和滚轮绑定 |
| 窗口 | 置顶用 nsgo `SetWindowLevel`。隐藏标题栏用 `SetTitleBar` 和 `SetWindowControls`，顶部拖动条用 `WindowDrag`（HTCAPTION）；`hover_title`（默认开启）在隐藏标题栏时通过 `internal/winmouse` 监听顶部非客户区 `WM_NCMOUSEMOVE`/`WM_NCMOUSELEAVE` 与客户区 `WM_MOUSEMOVE`，在顶部显示完整标题浮层，并支持用 `hover_title_place` 选择左侧、居中或右侧（默认右上角）。在看图区域拖动时（图片超出窗口时在图片上拖动除外，那时平移图片），`internal/winmouse` 让窗口线程执行 `WM_SYSCOMMAND SC_DRAGMOVE`，由 Windows 移动窗口 | 单元测试检查顶部悬停状态转换与配置默认/回退值；无界面测试检查拖动条与未悬停时不显示标题；私有桌面用 `deskrun`（`tests/desktop/hover-title.txt` 及 `state`/`hit`）检查置顶、标题栏、拖动条命中、顶部悬停显示与离开隐藏，以及默认右上、左侧、居中和关闭时的截图 |
| 强调色 | `grayTheme`（`cmd/freeview/main.go`）在应用根部给 nsgo 默认主题换上深灰强调色：浅色外观 `#3c3c3c`，深色外观 `#7a7a7a`（深灰在深色页面上看不清，所以略浅） | 私有桌面截图核对浅色外观；深色外观未验证 |
| 记住窗口 | 用 nsgo `desktop.Frame` 跟踪窗口位置和外框尺寸，停止变化 0.5 秒后写入 `%APPDATA%\FreeView\windows.yaml`（与设置分开，“恢复默认”不影响窗口）。最大化或全屏时不保存位置：nsgo 在 Windows 上此时报告的是整屏矩形，保存后下次打开会铺满屏幕。最大化时只在原位置旁记下 `maximized: true`，下次打开在显示前最大化，还原后回到最大化前的位置。打开时用 `nsgo.WindowFrame` 和 `WindowOptions.Frame` 恢复；看图窗口由设置项 `remember_window` 控制，默认开启。设置项 `open_maximized`（默认关闭）在窗口显示前最大化 | 单元测试检查读写、最大化时只记标记、还原后清除标记；私有桌面中旧版本最大化后保存了 `-8,-8 3456×1408`，新版本保持最大化前的 `200,150 900×640`；`open_maximized` 打开后窗口以最大化显示 |
| 多窗口 | 设置项 `multiple_windows`（默认关闭）在启动时读取。关闭时沿用 nsgo 的单实例：再次打开图片，文件交给已打开的窗口。开启时用 `nsgo.InstanceKey(进程号)` 给本次运行独立的单实例锁，每次打开图片都启动新窗口。设置改动在下次打开图片时生效 | 私有桌面用 `deskrun launch` 再次打开第二张图：关闭时第二次运行立即退出，原窗口换成第二张图；开启时第二次运行继续存在，原窗口保持第一张图 |
| 手形指针 | Windows 没有张开/握拳手形系统指针（nsgo 的 `CursorGrab` 映射为食指手形 `IDC_HAND`），`internal/winmouse/cursor.go` 自绘 16×16 像素图，按系统指针尺寸放大，用 `CreateIconIndirect` 生成，在 `WM_SETCURSOR` 中显示；拖动中由窗口线程直接 `SetCursor` | 私有桌面中用临时插桩确认放大、拖动、松开时依次为张开、握拳、张开；指针外观只渲染像素图核对过 |
| 设置窗口 | 默认 1040×700，最小 820×560，分常规、显示、浏览、文件、默认应用、鼠标、键盘、关于八页。`preferences.categories` 为侧栏、搜索和页面提供同一份数据。各页共用一个滚动区，分组和控件尺寸见[设置窗口](ui-design.md#设置窗口)。路径放在独立行，快捷键按用途分组。改动即保存并保留滚动位置，侧栏底部的恢复默认需确认。关于页保留版本、更新、反馈和开源许可；浏览器交接仍在后台执行。Solar Linear 图标来源及逐文件摘要见 `assets/icons/solar/README.md` | 无界面测试覆盖全部设置、13 种鼠标手势、全部动作的快捷键入口、浅深外观下的 820×560 布局、搜索、滚动、重置取消及确认、关于链接；`tests/desktop/ui.txt` 在私有桌面逐页截图并检查修改设置、关闭及重新打开；`tests/desktop/about-links.txt` 确认浏览器请求等待时两窗口仍响应，日志中记录了 LICENSE 与第三方组件链接 |
| 菜单与主界面 | 主窗口、空窗口、图片信息、鸟瞰图和缩略图带保留原版式。右键菜单使用 nsgo `base.Menu`、`ui.MenuItem`、`ui.Submenu` 的原生菜单行为及深色主题；全屏、幻灯片、图片信息、置顶、标题栏、鸟瞰图、缩略图带七个开关直接列在一级，缩放、旋转和翻转、动图与文件操作分组。Alt 菜单栏分文件、图像、浏览、动图、显示。菜单按打开时的状态显示可用性和勾选；打开时暂停看图快捷键，关闭后恢复。重命名面板使用原生输入框，并提供确定、取消按钮 | 无界面测试检查空窗口禁用、一级开关、勾选状态、键盘导航、Esc、点外部关闭、复制路径及自定义右键/快捷键；`tests/desktop/ui-image.txt` 在私有桌面截图核对一级开关、Info 勾选和重命名取消。同一张 6000×4000 噪点 JPEG，新旧 exe 预先编译后交替各跑 3 次：启动到显示的中位数 1198 ms → 1149 ms，范围 1168–1681 ms → 1149–1381 ms；样本少，不据此宣称性能提升 |
| 预读 | 共用六个显示层，前向两张、反向一张；显示解码最多两个、低优先级预解码最多一个。文件和显示像素分别按字节淘汰，过期选择不提交；透明度、色彩设置、原始尺寸与缓存身份分开 | 多格式快速跳转、回看和内存预算测试 |
| 快速路径与增强功能 | 显示只解码一次需要的像素，色彩转换合并进准备过程；增强功能最多两个低优先级线程。鸟瞰图直接复用已显示像素，缩略图走统一的小尺寸解码入口；图片与目录任务分别失效 | [通用浏览记录](general-browsing-performance-2026-12-01.md) |
| 平滑缩小 | 所有静态位图的显示结果已包含高质量缩放，不再先显示完整图后重复解码缩小。系统 Fant 优先，已有面积平均作兼容后备。缩放停稳 250 ms 后更新，100% 还原完整尺寸；关闭平滑缩小使用原尺寸显示 | 透明像素、细线、颜色、旋转、100% 回归与真实窗口 |
| 色彩管理 | 图片内嵌非 sRGB 的 ICC 配置（JPEG APP2、PNG iCCP、WebP ICCP、TIFF）时，后台用 WIC `IWICColorTransform` 转到显示器的 ICC 配置（取不到时转到 sRGB），JPEG/PNG/WebP/TIFF 在统一显示解码中完成转换；缓存身份与转换后的像素分离 | 单元测试（P3 → sRGB、sRGB 恒等、损坏配置） |
| 鸟瞰图、缩略图带 | 设置项 `navigator`、`filmstrip`，默认关闭，快捷键 N、T。鸟瞰图在图片超出窗口时显示于右下角，可点击或拖动定位；缩略图带在鼠标进入底部触发高度（`bottom_trigger`，4–160 点，默认 40）时显示；开启后即使未显示，也在图片停留 600 ms 后按离当前图由近到远预取可见范围的缩略图。设计文件（PSD、PSB、AI、EPS、PDF、SVG）的缩略图右下角显示系统文件类型图标（`SHGetFileInfoW`），与资源管理器 `TypeOverlay` 默认使用关联程序图标的做法一致。缩略图来自资源管理器的缩略图缓存（`IShellItemImageFactory`），压缩包中的图片在后台解码后缩小，最多保留 400 张 | 无界面测试（开关、显示条件、点击切图）；私有桌面截图核对鸟瞰图。缩略图带的悬停在私有桌面无法模拟（投递的鼠标消息不移动真实指针），未做界面截图 |
| 动图控制 | GIF、APNG、动态 WebP 先显示合成首帧，再由唯一应用播放器解码和播放。暂停、逐帧、变速共享已解码帧；缓存按像素预算保留，离开后取消计时及后续合成。超预算明确提示，损坏后续帧不伪装成正常静态图 | 三种动图播放、暂停、逐帧、变速、回看缓存、损坏帧与取消测试 |
| 编辑与导出 | 位图裁剪、锁定比例、旋转、翻转、调色，另存 PNG 或 JPEG 副本。批量导出支持限制最长边、同名编号和取消。动图只处理首帧 | 选区与像素、EXIF 方向、透明度、原图保护、同名文件、部分失败和取消测试 |
| 多页打印 | 逐页预览，A4、A3 和 Letter，自动或固定方向，页边距、完整显示和填满页面。打印机与份数由 Windows 对话框选择 | 私有桌面打开系统对话框，Microsoft Print to PDF 输出同一份三页文件，横向、纵向、横向。未测试实体打印机 |
| 拍摄地点与生成信息 | 点击有效的 GPS 坐标旁的按钮，在浏览器中打开 OpenStreetMap。读取 JPEG、WebP、PNG 的 XMP 和 InvokeAI、SwarmUI、TensorArt 等提示词 | 合成文件测试覆盖压缩文本、XML 转义、坐标边界和点击前不打开浏览器 |
| 默认应用 | 按应用分组，支持搜索、逐项勾选、整组选取、全选和取消选择。逐项打开 Windows 默认应用选择框，跳过已使用 FreeView 的格式，结束后刷新 | 私有桌面验证选择界面，实机核对选择接口和关联读取。自动测试模拟确认、取消、失败与重试，未更改实际关联 |
| 信息、文件操作 | 信息浮层打开时才在后台读取 EXIF（相机、镜头、拍摄参数、时间、位置）、AI 提示词和实况照片标记（`internal/meta`、`internal/livephoto`）。重命名（F2）、复制/移动到文件夹（F7/F8）、外部编辑器、文件属性、导出实况照片视频（`internal/fileops`）。设置项 `edge_clicks` 打开点击边缘切图。加载失败按“文件不存在”“格式不支持”“解码失败”分别提示 | 单元测试；无界面测试（重命名、Esc 取消、边缘点击、提示词）；私有桌面截图核对重命名框 |
| 更多格式 | DDS、JPEG XR 由 WIC 解码；PSD/PSB 合成图、QOI、TGA、Radiance HDR、OpenEXR 由纯 Go 模块解码（`internal/picture/formats.go`，HDR/EXR 用 Reinhard 色调映射）；iOS 实况照片 `.livp` 显示其中的静态图 | 单元测试 |
| 内存 | 垃圾回收比例设为 50%（默认 100%）；切图停下 1 秒后调用 `debug.FreeOSMemory` 把解码留下的内存还给系统 | 私有桌面 `deskrun mem`，10 张 6000×4000 JPEG 逐张浏览：静止后私有内存 997 MB → 606 MB，工作集 769 MB → 378 MB，浏览中工作集峰值 776 MB → 650 MB；CPU 时间 6.6 s → 7.0 s（单次测量） |
| 3D 场景预览 | `internal/scene3d` + `cmd/freeview/view3d.go` / `view3d_three.go`：主流 3D、CAD/BIM（STEP/IGES/BREP/FreeCAD、IFC、DXF、CityGML、OFF）、3D 高斯泼溅（`.splat`/`.spz`/`.ksplat`/3DGS `.ply`）、激光雷达点云（PCD/XYZ/PTS/PTX/LAS/LAZ）与科学/医学体数据（OpenVDB、VTK/VTK XML、NRRD/NHDR、MetaIO、DICOM、NetCDF）通过按需挂载的 `core.WebView` + 离线 Three.js r188 WebGPU/WebGL2 引擎与轻量 WASM/JS 扩展渲染，默认材质模式并支持 9 种专业显示模式、WebGPU 光线追踪 + OIDN 降噪、TSL 三维体数据光线步进、光照方案、快捷视角、层级显隐与动画播放；Blender（`.blend`/`.blend1`）、ZBrush 11 种格式、Substance 3D Painter 6 种格式与 Cinema 4D（`.c4d`）由原生解析与 `nsgo/gpu` 提供模型、内嵌预览、资产画廊、雕刻层滑块、通道独显与 `tex/` 引用排查 | 单元测试覆盖 Three.js 清单/协议安全/控件状态与四类工程格式解析，并完成私有桌面 CAD/BIM、3DGS、LiDAR、OpenVDB 与医学体数据实窗渲染验证 |
| 自动更新 | 复用 `github.com/creativeprojects/go-selfupdate` 读 `api.github.com` 最新 Release（不含草稿和预发布），要求 tag 为 `v<版本>` 且带 `FreeView-<版本>.exe` 与 GitHub SHA-256 摘要；安装包改用固定 Inno Setup 6.7.4（`PrivilegesRequired=lowest`、`RedirectionGuard=no`、`CloseApplications=force`），启动安装器后主进程立即退出释放 `FreeView.exe` 锁，兼容 Windows 目录联接（junction）及旧版 `/S /RELAUNCH` 升级参数。「设置 → 关于 → 自动更新」默认关闭，开启后每天检查并在退出后静默安装 | 单元测试、应用行为测试，以及真实目录联接（junction）上对已锁定运行的进程完成现代参数与旧版 `/S /RELAUNCH` 双路升级并自动重启到新版本 |

## 已知限制

- 右键图片格式转换已作为默认关闭的独立组件接入，支持 PNG、JPG、WebP、BMP、GIF、TIFF、ICO。可选“转换时压缩图片”默认关闭，开启后用 jpegli、libwebp 与 libimagequant + oxipng 在不降低原转换画质的前提下压缩，PNG/JPG/WebP 可压缩为同格式，压缩项排在子菜单第一位；设置页发现已注册的旧组件时提供更新。43 项原生测试、实际包注册/命令激活及设置关闭移除已验证；尚未截取资源管理器新式菜单实窗。当前组件未签名，启用需要管理员确认；动图与多页 TIFF 只转换首帧/页。见[功能与验证记录](image-conversion.md)

- **nsgo v0.2.0 在 Windows 窗口线程同步打开网页（当前 nsgo v0.7.0，尚未重新评估）。** 默认浏览器交接如果阻塞，会冻结所有窗口。“关于”页通过 `cmd/freeview/browser_windows.go` 在后台调用系统的 `ShellExecuteExW`，并用 `Scope.Post` 返回失败提示；不修改依赖缓存。nsgo 正式版修复后可重新评估这个临时方案。
- **nsgo v0.2.0 在 Windows 上不把中键和侧键交给应用（当前 nsgo v0.7.0，尚未重新评估）。** `internal/winmouse` 子类化主窗口作为临时方案。nsgo 支持后删除这个包。
- **在 App 模式下 `CloseWindow` 只隐藏主窗口，进程不退出。** 因此“关闭”动作直接调用 `Scope.Quit`。点击窗口的关闭按钮可以正常退出。
- **nsgo v0.3.4 至 v0.7.0 的 `ui.MenuItem.Checked` 只画勾选标记，未传给 `base.MenuItem`。** `menus.go` 复用控件的渲染结果并补传该状态，使读屏软件也能识别开关；2026-12-18 已在 v0.7.0 源码复查，升级 nsgo 后继续复查此兼容代码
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
