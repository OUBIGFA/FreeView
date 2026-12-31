# FreeView 架构与改动边界

FreeView 是一个 Go/nsgo Windows 应用。界面线程持有可变状态，后台任务只计算结果，再通过 `Scope.Post` 回传。模块按实际职责组织，不增加插件框架、服务容器或通用任务平台。

## 文件职责

| 改动主题 | 主要入口 | 边界与验证 |
| --- | --- | --- |
| 应用与窗口 | `cmd/freeview/main.go`、`windows.go`、`viewer.go` | 启动、窗口状态、主界面组合；窗口验收必须使用私有桌面 |
| 界面规范与看图操作 | `cmd/freeview/design.go`、`lightbox.go`、`docs/ui-design.md` | 共享配色、悬停动效与浮层避让；操作条持有悬停、焦点与过渡状态，复用现有动作，不创建图片读取任务 |
| 加载与缓存 | `cmd/freeview/launch.go`、`loading.go`、`raster.go` | 打开目录、合并读取、缓存淘汰、六个显示层交接与方向预读；所有静态位图复用系统/已有库按显示需求准备，动图首帧与播放分离；`launch_test.go`、`loading_test.go`、`raster_test.go`、`lifecycle_test.go` |
| 输入与命令 | `commands.go`、`actions.go`、`menus.go` | 快捷键、动作分派、菜单共用同一动作定义；`menus_test.go` |
| 几何与画质 | `geometry.go`、`quality.go` | 缩放、坐标、色彩转换、平滑显示；像素运算交给内部模块 |
| 动图 | `animation.go`、`internal/anim/` | 界面负责播放时钟；内部模块负责解码、合成、内存预算 |
| 鸟瞰图与缩略图 | `navigator.go`、`filmstrip.go`、`internal/thumbs/` | 鸟瞰图随显示图片失效，缩略图请求随目录失效 |
| 信息 | `details.go`、`internal/meta/`、`internal/livephoto/` | 打开信息层后才读取 EXIF、PNG 文本和 XMP。仅在用户点击时用已校验的坐标打开 OpenStreetMap。LIVP 看图只取静态图，导出时才取视频 |
| 编辑、批量导出和打印 | `imagework.go`、`editor.go`、`export.go`、`print*.go`、`internal/imageedit/` | 独立窗口绑定打开时的目录和文件。编辑器保留原始字节，保存时按原尺寸解码。批量导出逐张写入新文件。两者另存 PNG 时由 `internal/imageedit` 将像素写入临时 PNG，再调用主程序自带的 FinPNG 无损压缩并自检，无需启用右键组件。打印预览单独缩放，实际打印逐页读取原图，在同一 Windows 打印任务内切换方向 |
| 默认应用 | `preferences.go`、`defaultapps.go`、`internal/associations/`、`tools/build_installer.py` | 安装器按格式组固定 ProgID。升级时只移除指向同一安装目录的旧版打开方式推荐项，保留旧 ProgID 的打开命令供已有默认选择使用。首次进入分类或搜索时在后台查询关联，按应用分组。设置窗口按扩展名保留勾选。后台逐项核对 Windows 的有效 ProgID，跳过已关联 FreeView 的格式。每次只打开一个系统选择框，确认生效后才继续。取消、选择其他应用或出错时停止并刷新，关闭设置窗口后不再发起下一项。不写入 UserChoice |
| 文件操作 | `fileactions.go`、`internal/fileops/` | 操作绑定发起时的文件和目录；结束后不改变另一个目录；不覆盖已有目标 |
| 设置 | `preferences.go`、`internal/settings/` | 界面按事件顺序保存快照；存储层串行替换并使用独立临时文件 |
| 设计文件预览 | `designpreview.go`、`internal/designpreview/`、`internal/thumbs/provider_windows.go` | 应用预览和资源管理器扩展均内置，分别启用，默认关闭。预览子进程受两线程后台队列与取消控制。`handlers_windows.go` 按当前用户选择登记或恢复格式。`tools/design_shell.c` 提供独立类标识。`tools/design_stream.cpp` 为资源管理器和应用缩略图按需读取本地 PSD/PSB 的预览数据，交给原版 DLL 解码。仅 Ghostscript 另行下载安装 |
| 3D 场景预览 | `view3d.go`、`view3d_three.go`、`internal/scene3d/` | 默认开启；主流 3D 场景、网格、体素、CAD/BIM（STEP/IGES/BREP/FreeCAD、IFC、DXF、CityGML、OFF）、3D 高斯泼溅（`.splat`/`.spz`/`.ksplat`/3DGS `.ply`/glTF `KHR_gaussian_splatting`）、激光雷达与点云（PCD/XYZ/PTS/PTX/LAS/LAZ）以及体数据/科学医学格式（OpenVDB `.vdb`、VTK/VTK XML、NRRD/NHDR、MetaIO `.mhd`/`.mha`、DICOM `.dcm`、NetCDF `.nc`/`.cdf`/`.ncdf`）由按需挂载的 `core.WebView`（DirectComposition WebView2 + 本地隔离 `freeview3d://` 协议，阻断一切外部网络访问）加载固定官方 Three.js r188（WebGPU 优先、自动回退 WebGL2）及轻量离线解析/路径追踪/OIDN 降噪组件（`occt-import-js`、`web-ifc`、`dxf-parser`、`openvdb`、`dicom-parser`、`netcdfjs`、`laz-perf`、`three-gpu-pathtracer`、`three-mesh-bvh`、`oidn-webgpu`）渲染，默认显示材质并支持材质（线条）、白模、白模（线条）、纯线框、无光照、法线、MatCap、UV 网格；提供 WebGPU 路径追踪、Intel OIDN AI 降噪、TSL 三维体数据光线步进与等值面提取、GTAO 实时环境光遮蔽、AgX/中性/ACES 色调映射、程序化 HDR 棚拍/高对比/柔和/自然光环境与 `Shift + 右键` 环境光旋转、模糊环境背景、快捷视角、网格/坐标轴/阴影/正交/隐藏背面/自动旋转、场景层级显隐与多轨动画播放；Blender（`.blend`/`.blend1`）、ZBrush 11 种格式、Substance 3D Painter 6 种格式与 Cinema 4D（`.c4d`）使用原生解析与 `nsgo/gpu` 专属视图（内嵌预览、资产画廊、雕刻层滑块、通道独显与 `tex/` 引用排查）。原生与 Three.js 视口共享按材质合批、静态阴影缓存、交互期 DPR 降载与侧栏分页挂载，超过 32 MiB 的本地 3D 文件不参与后台方向预读；视口拖拽/双击后屏蔽桌面划词工具合成的 `Ctrl+C`，显式「复制图片」导出当前 3D 视口画面。`Scene.finishNative` 按模型、内嵌图、画廊的顺序选择首屏。仅材质和预设可主动生成材质球。普通 2D 看图零挂载 WebView2 |
| 资源管理器状态与角标 | `designshell.go`、`internal/designpreview/shell_windows.go`、`overlay_windows.go` | 后台只读实际关联；角标按扩展名显式修改并保存原值，恢复保留外部更改；`shellSeq` 丢弃过期查询，不参与图片加载 |
| 右键图片转换 | `imageconversion.go`、`internal/imageconversion/`、`third_party/iris-image/` | 默认不注册；设置读取 Windows 包状态并与安装目录中 MSIX 的版本比较，显式开关或更新按钮执行安装/更新/移除；可选压缩开关写 HKCU，由菜单 DLL 读取；独立 C++ 工作进程转换原图，PNG 和 ICO 图层压缩只调用 MSIX 内的 FinPNG，不参与看图缓存和缩略图队列 |
| 更新与安装器 | `updates.go`、`internal/update/`、`tools/build_installer.py` | 复用 `creativeprojects/go-selfupdate` 检测 GitHub Release 与 SHA-256 校验，使用固定 Inno Setup 6.7.4 编译单文件安装包；卸载与升级分离启动并支持 Windows 目录联接（junction）环境与旧版 `/S /RELAUNCH` 参数兼容 |
| Windows 适配 | `internal/winmouse/`、各 `*_windows.go` | 原生接口和临时兼容代码留在适配边界；窗口首次显示前按 `NativeHandle` 挂接，在 `WM_SHOWWINDOW` 后于窗口线程完成一次性前台激活与焦点恢复，临时启动源关闭仍允许激活，用户已切到其他正常应用时丢弃请求 |

表中未带目录的 Go 文件均位于 `cmd/freeview/`。`extras.go` 只持有增强功能的公共状态、生命周期和后台入口。

## 依赖方向

- `cmd/freeview` 组合内部模块；内部模块不反向引用应用入口
- `catalog` 依赖 `picture` 提供的格式列表，`picture` 依赖 `livephoto` 读取 LIVP，并在系统缩放不可用时复用 `resample`；`thumbs` 也依赖 `resample`
- `picture` 使用 nsgo 的 SVG 解析器，因此 `internal` 不等同于完全独立于 nsgo；不为消除这一必要依赖复制解析器
- `settings`、`update`、`fileops`、`anim`、`meta` 和 `colorprofile` 各自拥有数据规则；界面负责本地化、确认和结果展示

## 首图与快速翻页

- `tools/prepare_nsgo.py` 将[Windows 补丁](../third_party/nsgo-windows.patch)应用到固定版本的项目私有副本。DirectWrite 分开查找应用字体与系统字体，按字体链顺序回退。安装版通过 `nsgo.Fonts` 一次加载程序目录内的 12 个字体文件。开发版按需从内嵌资源和 `.local/fonts/` 读取字节并调用 `RegisterFont`，不将上级目录传给资源接口。取得实例锁后，在后台创建设备，窗口线程并行注册字体和创建窗口。首次绘图复用该设备，硬件不可用时仍走 WARP
- `launch.go` 在窗口初始化期间用同一套 `picture.Prepare` 和 `DecodeDisplay` 处理命令行图片。预先解码仅限无需显示器转换、预计显示边长不超过 2048 像素的静态位图。首图复用原始字节和已准备的像素，实际窗口或缩放比例不同再修正。动图、需颜色转换的图片和更大显示尺寸交由正常显示流程处理
- 打开指定文件时，`catalog.Begin` 先返回目标项，目录扫描与读图并行。扫描结果只补齐当前目录的列表和位置，保留读取与显示层。扫描期间的翻页按输入顺序执行，首张和末张命令会重置之前的相对步数。打开文件夹或压缩包仍先确定排序
- 两次翻页相隔不足 40 ms，且上一张仍未完成或目标已有缩略图时，暂缓新的大图解码与邻图预解码，文件预读继续。已有显示缓存立即复用。方向匹配的静态图可暂借缩略图，停稳后显示目标尺寸的像素。缩略图不算已解码命中，复制和导出仍取原图

## 异步状态约定

1. `openSeq` 决定哪次目录打开可以提交结果；较早请求不能覆盖较晚请求
2. `loadSeq` 决定当前图片选择；同一路径的预读与显示请求共用一个读取任务，同时最多读取两个文件
3. `shown.cat` 记录屏幕上图片的真实目录；新目录加载期间，旧图片的文件操作仍指向旧文件
4. `ready` 区分已完成解码与仅持有源字节。`slotSource` 保留文件身份，`slots` 持有显示结果，色彩转换不破坏命中。六个显示层按预算保留，预读后续两张及反向一张；所有位图最多两个显示解码，预解码最多一个低优先级任务。跳转清除范围外未完成显示任务，旧结果按显示层序号失效
5. 所有静态位图缓存原始文件及尺寸；`Prepare` 不展开像素，`DecodeDisplay` 按需调用 WIC 或已有格式库。缩放、旋转或窗口变化停稳 250 ms 后更新，100% 恢复完整尺寸。预算计入保留的 RGBA/BGRA 副本和动图帧，上限为文件预算与 768 MiB 的较小值；当前和选中图可暂时超出，不含 GPU 和系统临时缓冲。SVG 保留矢量路径，设计预览继续受显式开关控制
6. `extras.work` 随图片更新而取消；`thumbWork` 随目录更新而取消；取消队列中未开始的工作，已运行的系统解码完成后丢弃过期结果
7. 增强功能共用最多两个低优先级工作线程；内部重采样不得另开全机线程。手动复制图片的编码保留用户发起时的源图
8. GIF/APNG/动态 WebP 先解码首帧，显示后由同一应用播放器准备后续帧；暂停、逐帧和变速复用同一帧组。离开取消播放任务与计时，返回复用预算内帧组，隐藏层不运行原生播放器。缩略图与鸟瞰图复用已准备像素或按小尺寸请求，不为此保留第二份完整图
9. 缓存、进行中的读取和缩略图失效由 `loading.go` 的 `forget` 统一处理；不要在功能文件里单独删除缓存键
10. 图片信息只观察选图、读取和显示层的状态。窗口累计命中计选图时复用文件缓存的次数；读取计实际开始的文件读取任务（含预读），排队时取消或合并的请求不另计；淘汰只计因条数或字节预算移除的文件条目。切换目录、删除或改名不计入淘汰。文件缓存大小按仍保留的条目求和，另行显示正在执行读取和文件准备的任务数

## 并行改动的约定

任务应按上表划分文件所有权。只有涉及公共状态或生命周期时才修改 `viewer`、`extras` 和 `loading.go`，这类修改由一个集成者合并。不要为了并行而各自复制动作表、配置规范化或缓存逻辑。

新增行为先补相邻的行为测试。迭代中只运行受影响用例；收敛后按 [AGENTS.md](../AGENTS.md) 执行全部检查、私有桌面验收、提交推送和测试安装器构建。更换显示路径需要用预编译的新旧程序交替测量。
