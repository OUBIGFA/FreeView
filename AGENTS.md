# FreeView 项目工作约定

## 方向与阶段

- 产品名称固定为 FreeView。应用使用 Go + nsgo 原生界面，全面参考 qView，以 Honeyview 为体验和功能标杆。
- 第一版只支持 Windows，包含日常看图、自定义鼠标/键盘绑定、压缩包浏览和动图（2026-11-22 用户授权开始实现）。正式发布版本（tag/Release）或扩大平台范围需要对应任务授权。
- 功能能直接复用成熟开源项目或系统能力时直接复用，不自写近似实现；新依赖登记许可。
- 仓库采用独立历史、公开 main 分支和 GPL-3.0-only。移植 qView 源码前登记固定提交、文件、许可、署名与修改；nsgo 的 Apache-2.0 许可和 NOTICE 另行保留。

## 持续跟进稳定版本

- 每次开始开发、更新依赖及准备构建或发布前，联网核对下列项目和类别的官方最新稳定版。发现新稳定版后及时升级并固定已验证版本。排除草稿、预发布版、RC、nightly 和浮动分支。没有正式版本的依赖保留可核查的固定提交，跟进首个正式版。
- 核对 [Go 官方下载列表](https://go.dev/dl/)、[nsgo](https://github.com/nsgo-dev/nsgo/releases)、[Three.js](https://github.com/mrdoob/three.js/releases) 与 npm `three`、[FinPNG](https://github.com/Moonvy/FinPNG/releases) 和 [ai-psd-thumbnails](https://github.com/teexiii/ai-psd-thumbnails/releases) 的正式发布。
- 按 `go.mod`、构建脚本和 `third_party/README.md` 核对以下类别的直接依赖和实际参与处理的间接依赖，新增同类依赖一并跟进。Go 模块用 `go list -m -u` 配合上游正式标签核实。更新时同步锁文件、构建清单、校验值、许可与第三方登记，按受影响的功能复验。
  - 图片格式解码，包括静图、动图、设计文件和内嵌解码器，如 `x/image`、HEIC、JPEG XL、OpenEXR、PSD、libwebp。复验格式样本、透明度、动画、首图、切图与内存。
  - 图片压缩、通用压缩与压缩包浏览，包括 FinPNG、jpegli、libwebp、`compress`、LZ4、`archives` 及 ZIP、RAR、7z、TAR 相关库。复验受影响的压缩输出、压缩包列表、排序与读取。
  - 自动更新，包括 `go-selfupdate`、`semver` 和 GitHub 客户端。复验正式版本筛选、附件匹配、下载校验和交接安装器的参数，不执行生产更新。
- ai-psd-thumbnails 固定正式版对应的源码提交、Windows x64 MSI 及 DLL 的大小和 SHA-256，更新 `internal/designpreview/components.json`、许可和接入文档。运行 `python tools/prepare_design_preview.py`，复验六种格式、独立开关、格式选择、原设置恢复、卸载清理、私有桌面预览窗格和安装包内容。
- Go 更新先核对当前安装方式和实际命令路径；下载后校验官方 SHA-256，安装后验证 go version、命令解析及最小编译测试。保留用户已有配置，不误改其他项目环境。
- nsgo 更新使用最新非 draft、非 prerelease 的正式版本。建立应用模块后，同步 go.mod、go.sum、工具版本、第三方登记与受影响测试；固定已验证版本，禁止以浮动 main 代替可复现依赖。
- Three.js 更新使用 `mrdoob/three.js` 最新正式版本（npm `three-<版本>.tgz`）。更新时同步 `internal/scene3d/three_components.json`（版本号、release、URL、字节数、SHA-256 与运行时文件清单）、`third_party/licenses/three-MIT.txt`、`third_party/README.md`、`docs/architecture.md` 以及新增支持格式；运行 `python tools/prepare_three.py` 校验并提取到 `.local/three/<版本>/runtime/`，再复验 `internal/scene3d` 测试、私有桌面渲染验收与安装器构建。
- FinPNG 使用 `Moonvy/FinPNG` 最新非 draft、非 prerelease 的 Windows x64 正式版。更新时核对发布包 SHA-256、许可与对应源码，同步构建脚本、第三方登记和转换文档。运行 `python tools/prepare_image_conversion.py --test`，复验编辑器另存、批量导出、同格式压缩、转为 PNG、APNG、16 位、透明度、ICO 图层、画质与体积、关闭压缩时的输出和安装器。
- 最新稳定版出现兼容故障时，记录准确版本、失败证据和暂时保留旧版的原因；不得静默降级或宣称已升级成功。恢复兼容后重新更新并验证。
- 稳定版跟进是开发工作约定，不等于授权创建定时任务、自动发布或修改生产环境。

## 每次代码任务的收尾

每次完成代码任务后，按顺序执行：

1. 检查与测试：在根目录用 PowerShell 设置本次进程的 `$env:GOFLAGS = python tools/prepare_nsgo.py`，确认成功后再运行 Go 命令，以使用与安装包相同的 nsgo Windows 补丁。根目录 `python tools/check.py` 和 `go test -tags nodynamic ./internal/...`；在 `cmd/freeview/` 中运行 `go tool nsgo check` 和 `go tool nsgo test`。改动界面或输入时，用 `go run ./tools/deskrun` 在私有桌面中做界面验收（示例 `tests/desktop/smoke.txt`）。不在用户当前桌面上做界面测试。
2. 提交并推送到 origin/main。
3. 每次代码改动后都重新构建测试安装器：根目录运行 `python tools/build_installer.py`，生成 `dist/releases/FreeView-<版本>.exe`（目录被忽略）。测试安装器只供本地试用，不等于正式发布。

## 版本号

- 版本号只写在 `cmd/freeview/nsgo.yaml` 的 `version`。日常改代码、加功能都不改版本号，测试安装器沿用当前版本号命名。
- 仅在用户授权准备正式发布时更新版本号，tag 必须为 `v<版本>`，与 `version` 一致。创建 tag 或 Release 需要用户另行授权。
- 中英文 README 不写死 FreeView 的当前版本号或具体版本的安装包文件名，下载链接指向最新正式版，版本徽章自动读取 GitHub Release；发布时不再同步 README 版本号。第三方依赖版本与历史验证记录保留准确版本，供来源追溯。

## 发布说明

- 正文只列相对上一正式版的重要用户可见变化，采用简短列表，每条使用 `- **标题：** 变化说明` 格式，不再分组。加粗结束符后必须保留一个空格，避免中文冒号紧贴正文时无法解析；发布前核对 GitHub 实际渲染结果，不只核对 Markdown 原文。
- 不附安装步骤、升级指南或许可尾注；不列细微的 UI 调整。自动更新等功能变化可正常列入。

## 开发注意

- 应用改动语言文件后运行 `go tool nsgo i18n .` 重新生成 `locales/catalog_gen.go`，并提交生成结果。
- 在 bash 中给测试进程指定设置目录时，要设置 `APPDATA`（大写）；设置 `AppData` 不会生效。
- 仓库文本文件用 LF。用 Python 改文件时以 `newline=''` 读写，否则会改成 CRLF；改完用 `git ls-files --eol` 核对。
- Release 只上传安装器 `FreeView-<版本>.exe`，不上传 `.sha256`、appcast 或其他文件。自动更新复用 `github.com/creativeprojects/go-selfupdate` 读 GitHub 最新 Release 的 tag 和安装器附件，用 GitHub 接口给出的 SHA-256（`digest`）校验下载，再由 Inno Setup 6.7.4 安装器以 `/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /CLOSEAPPLICATIONS /FORCECLOSEAPPLICATIONS /RESTARTAPPLICATIONS /RELAUNCH`（并兼容旧版 `/S /RELAUNCH`）静默覆盖安装，启动安装器后主进程立即退出释放锁。因此 tag 必须是 `v<版本>`，附件必须叫 `FreeView-<版本>.exe`；换名或换格式会让已安装的用户检查不到更新。
- Release 安装器附件不设置额外显示标签，不在文件名后显示源码提交号；来源提交与校验值留在本地交付记录
- ai-psd-thumbnails 预览引擎和资源管理器扩展必须直接内置，两个开关相互独立，默认关闭。上游 MSI 仅供构建时校验和提取 DLL。运行时不下载、不启动独立安装器，也不静默安装。构建和测试不在开发机注册真实格式。
- 用户开启扩展时，仅为当前用户登记勾选的格式，PDF 仅提供缩略图。取消勾选、关闭或卸载 FreeView 时恢复原设置，保留其他程序后续的更改。不改默认打开方式，不接管或卸载独立版。Ghostscript 仍仅在用户点击其安装按钮后下载并打开官方向导。
- 3D 预览默认开启，主流 3D 格式由按需挂载的 `core.WebView`（DirectComposition WebView2 + 本地自定义 `freeview3d://` 离线协议）加载固定官方 Three.js WebGPU/WebGL2 运行时与离线路径追踪/OIDN AI 降噪组件渲染，默认显示材质并支持材质（线条）、白模、白模（线条）、纯线框、无光照、法线、MatCap、UV 网格、WebGPU 光线追踪、OIDN 降噪、GTAO 环境光遮蔽、AgX/中性/ACES 色调映射与 HDRI 环境旋转；开发与测试前可运行 `python tools/prepare_three.py` 将运行时提取到 `.local/three/<版本>/runtime/`，`tools/build_installer.py` 自动将其打包到安装目录 `three/`
- 编辑器另存和批量导出 PNG 使用主程序自带的 FinPNG，不依赖右键组件注册。开发和测试前如缺少 `.local/image-conversion/build/finpng.exe`，先运行 `python tools/prepare_image_conversion.py`。
- 右键图片转换独立启用，默认不注册；复用 `third_party/iris-image/`，原生测试用 `python tools/prepare_image_conversion.py --test` 在私有桌面运行。组件由 Windows 单独管理，关闭开关或从已安装的应用移除；测试 MSIX 未签名，需要管理员确认，禁止自动退回旧菜单
- 转换组件的 MSIX 版本由组件源码摘要生成，升级 FreeView 不会替换已注册的旧组件，要在设置中点“更新”（UAC）。验证系统实际注册的组件时，给原生测试加 `--packaged`（`python tools/run_private.py .local/image-conversion/build/ConversionTests.exe .local/image-conversion/build/FreeViewConvert.exe --packaged`），不要只测开发目录的 DLL
- 压缩参数以“画质不低于关闭压缩时的输出”为底线：改参数前后用 SSIMULACRA2 对照片、截图、线稿样本比较体积与分数，并确认关闭压缩时输出与旧转换程序逐字节一致
- 设置页英文深色截图：临时在 `preferences.Render` 开头加 `cx.SetAppearance(core.AppearanceDark); cx.SetLocale("en")`，构建到 `_temp/` 后立即还原源码，再用 deskrun 截图；不要提交这行。
- `tools/deskrun` 的 `mem` 打印进程内存和 CPU 时间，`omouse`、`oshot` 操作和截图设置窗口等第二个窗口。
- `tools/deskrun` 启动后打印 `visible after <ms>`：FreeView 在打开的图片显示后才显示窗口，所以这个值就是启动到首图的时间。对比速度时先 `go build` 出 deskrun 和新旧两个 exe（旧版用 `git worktree` 放在 `_temp/` 下构建），交替各跑几次；不要用 `go run ./tools/deskrun` 计时。
- 投递的鼠标移动消息不移动真实指针，Windows 马上发出离开消息，所以缩略图带等悬停界面在私有桌面里只能停留几十毫秒，基本无法截图；这类行为用 nsgotest 的 `HoverAt` 验证。
- 速度底线：所有静态位图共用 `picture.Prepare` → `raster.go` → `picture.DecodeDisplay`，文件缓存只存原始字节与尺寸，显示层按需要保留像素。安装包的静态 WebP 优先复用转换组件构建的 libwebp，动态 WebP 仍由播放器处理。复用 WIC 和已有格式库，不支持缩小解码的格式只能在后台完整解码后缩放，不能长期保留多份完整副本。最多两个显示解码、一个低优先级预解码；100% 恢复完整尺寸。动图先显示首帧，再由唯一播放器解码和播放，已解码帧计入缓存预算。增强功能共用 `extras.go` 最多两个低优先级线程；图片与目录缩略图生命周期分开。改动后比较多格式首图、切图和内存，不能以单一格式代替通用验收。
- 从按键或菜单处理函数中打开窗口时，要通过 `Scope.Post` 在根作用域打开。否则窗口属于按键绑定的作用域，设置一变就会被关闭。

## 界面文案

- 所有 UI 改动以[沉浸灯箱设计规范](docs/ui-design.md)为准，并复用 `cmd/freeview/design.go`。自绘控件只用灰阶，强调填充固定深灰；品牌 Logo、应用图标和图片保留原色。新增规则须同步更新文档，并在私有桌面核对真实窗口。

- 界面文案（`locales/*.yaml` 和代码里显示给用户的文字）不使用句号，中文“。”和英文句末的“.”都不用。一句话结束时不加标点；需要停顿时用逗号或分号，需要分句时拆成两条文案。省略号“…”不受限制。

## 文件职责与检查

- [架构与改动边界](docs/architecture.md)记录职责、依赖和异步状态归属；修改加载、缓存或后台工作前先核对，保持图片任务与目录缩略图任务的生命周期分离
- [仓库规划](docs/repository-plan.md)记录跟踪边界；[开发路线](docs/roadmap.md)区分计划与已实现能力。随实际实现更新，不保留陈旧阶段说明。
- 品牌源图放在 assets/branding/FreeView_logo.png。保留用户原有 dist/FreeView_logo.png；派生图标由 tools/generate_icons.py 写入被忽略的 dist/icons/。
- Git 只跟踪可发布输入、可复现测试、依赖锁文件、构建/CI、许可和长期文档。不跟踪下载、工具链、缓存、日志、测试截图、安装包和生成物。README 预览图放在 assets/screenshots/，按二进制登记来源、许可和 SHA-256。
- 临时工作集中在 _temp/<任务>/；可复用本地资料放在 .local/。仅创建确有内容的目录。
- **/_temp/ 必须是 .gitignore 最后一条有效规则，置于所有反忽略规则之后。公开二进制按 references/repository-exceptions.json 精确登记来源、许可、字节数和 SHA-256。
- 统一仓库检查入口为 python tools/check.py；CI 执行同一入口。仓库检查读取 Git index/blob，不能用干净工作区掩盖暂存内容。
- Python 与 Pillow 只用于开发检查和图标生成，不属于 FreeView 应用运行时。
- 源码移植、依赖升级和真实功能验收各自保留来源与证据。仓库卫生、构建成功和图标生成均不能替代应用功能或性能验收。
