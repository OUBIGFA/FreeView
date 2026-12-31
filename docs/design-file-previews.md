# 设计文件预览接入

FreeView 内置设计文件预览引擎和资源管理器扩展。两项功能默认关闭，可在“设置 → 文件”中分别开启，无需另行安装。

## 方案与边界

- 固定复用 ai-psd-thumbnails v0.4.2（`b90dbb0901ee51daebdbefaf8fd2302028d1718a`）的原版 DLL，不重写其解码器，不复制上游的强制重启 Explorer 脚本
- 应用预览使用独立子进程调用原版 COM 缩略图接口；无需注册系统扩展。开关默认关闭，旧配置缺少该项也关闭
- 开启后目录、压缩包和打开对话框增加 AI、EPS、PDF；SVG 使用上游 resvg 显示文字等内容。保留 PSD/PSB 现有显示路径，解码失败时才尝试上游预览；六种格式的缩略图可直接复用上游
- PDF 与 PDF 型 AI 显示首页，AI 未保存 PDF 兼容内容且含内嵌缩略图时显示作品预览；PSD/PSB 可使用内嵌缩略图或受上游限制的合成图；EPS/旧 AI 依次复用内嵌预览和可选 Ghostscript。不是图层编辑器或多页 PDF 阅读器
- 资源管理器扩展可提前勾选 AI、PSD、PSB、EPS、PDF 和 SVG。首次预选全部格式，打开开关才生效。开启后更改立即生效，取消最后一种格式时关闭扩展。PDF 只登记缩略图
- `tools/design_shell.c` 为 FreeView 提供独立的 COM 类标识，按绝对路径加载同目录中的上游 DLL。已单独安装的 ai-psd-thumbnails 仍由用户管理，不会被 FreeView 升级或卸载
- `internal/designpreview/handlers_windows.go` 只写当前用户的 `Software\Classes\CLSID`、`Software\Classes\SystemFileAssociations` 和 `PreviewHandlers` 对应项。预览窗格使用系统的 prevhost，不改共享 AppID、默认打开方式、系统级关联或角标
- 格式选择和被替换的值保存在 `HKCU\Software\FreeView` 的 `DesignHandlers` 中，与扩展登记在同一 Windows 事务中提交。取消格式、关闭扩展和卸载 FreeView 时，只恢复仍属于 FreeView 的值。关闭保留格式选择，卸载清除记录。其他程序后续修改的值不覆盖。资源管理器最终使用的提供程序可在设置中刷新查看
- Ghostscript 使用官方 x64 安装器，用户点击后下载并验证固定 SHA-256，再打开安装向导；不自动下载，不随 FreeView 捆绑，不自动卸载
- 扩展缺失、下载失败、用户取消或安装失败必须反映真实状态。普通图片关闭开关时不触发额外进程、DLL 加载或网络访问

## 资源管理器状态与角标

- 在“设置 → 文件”中勾选格式并开启扩展后，可刷新“当前提供程序”，查看 Windows 为每种格式选用的缩略图和预览窗格提供方。其他程序的关联可能优先。列表会标出文件缺失和被系统阻止的组件，实际显示效果需打开文件核对
- PSD、PSB、SVG 各有角标开关，使用各自的关联图标。点击开关时，FreeView 按 [Windows 的关联查找顺序](https://learn.microsoft.com/windows/win32/shell/fa-associationarray)选择当前用户的设置位置。已识别关联程序时写入 `HKCU\Software\Classes\SystemFileAssociations\.<格式>` 下的 `TypeOverlay`。没有有效关联时使用扩展名项。写入后重新查询实际生效的值，不改共享程序项、通用规则、默认打开程序和处理程序注册
- 第一次修改前在 `HKCU\Software\FreeView\ThumbnailOverlays` 按位置保存原值及类型。“恢复”同时处理该格式的新旧备份。若其他程序随后改过同一值，保留外部更改并报告冲突。仅关闭 FreeView 或恢复应用默认设置不会修改系统角标
- Windows 的“在缩略图上显示文件图标”总开关关闭时显示操作提示，不擅自打开。图标缺失时报告错误；应用不写入机器固定路径，应用/文件关联更新后可关闭再开启角标以重新读取图标位置
- 状态查询只在打开设置或刷新时执行，系统操作结束后重新查询；不进入首图加载路径。测试使用临时格式或独立注册表区域，实窗验收不操作真实格式的角标开关

## 构建和验证

1. 运行 `python tools/prepare_design_preview.py --output <程序目录>`。构建时按 `internal/designpreview/components.json` 校验上游 MSI，只读提取原版 DLL，再用现有 MSVC 工具链构建扩展入口。安装目录的 `design-preview` 中只分发 `thumb_viewer.dll`、`pdfium.dll` 和 `FreeViewDesign.dll`。安装器单独包含第三方声明。
2. 将编译后的 FreeView 放入该程序目录。设置 `FREEVIEW_DESIGN_EXE` 为程序路径，`FREEVIEW_DESIGN_RUNTIME` 为其 `design-preview` 子目录，运行内部包测试。Ghostscript 回退另设 `GS_PROG` 为实际程序路径。缺少这些条件时，相应集成用例会跳过。
3. 用私有注册表测试子树核对格式选择、恢复、外部更改、事务回滚和卸载。私有桌面验证扩展绘制和设置窗口。使用干净的 Windows 测试环境另验系统集成，不在开发机登记实际文件格式。

## 来源

- [上游版本](https://github.com/teexiii/ai-psd-thumbnails/releases/tag/v0.4.2)
- [上游格式与限制](https://github.com/teexiii/ai-psd-thumbnails/blob/v0.4.2/README.md)
- [原版注册范围](https://github.com/teexiii/ai-psd-thumbnails/blob/v0.4.2/installer/registry-shellex.wxs)
- [Windows 预览处理程序登记](https://learn.microsoft.com/windows/win32/shell/how-to-register-a-preview-handler)

## 实测发现的上游限制

- 原版 COM 接口把 PostScript 型 AI 分派给 EPS，未调用已有的 `%AI_Thumbnail` 分支。FreeView 在独立子进程中按上游固定版本移植该分支，损坏时继续原来的 XMP/Ghostscript 路径。资源管理器使用原版扩展，仍需 Ghostscript 处理只有此类预览的旧 AI
- 上游缩略图接口输出正方形透明留白画布，FreeView 保留该画布以免误裁掉文件自身透明内容；图像比例不变。信息面板明确标为预览图尺寸
- 预览最长边 2048 像素，PDF 只显示首页。PSD 合成图回退遵守上游 RAW/RLE、4096 像素边长限制；常规 PSD/PSB 原图解码仍使用现有路径

## 大型 PSD 和 PSB

- 上游 [v0.4.2 的流读取入口](https://github.com/teexiii/ai-psd-thumbnails/blob/v0.4.2/crates/shell/src/stream_util.rs) 会读完整文件，超过 2 GiB 即失败。资源管理器缩略图、预览窗格和本地文件缩略图带共用 `tools/design_stream.cpp`。开启设计预览时，大型 PSD/PSB 在主画面读取原图，缩略图按需访问；关闭设计预览时，本地缩略图仍可按需读取。对大于 8 MiB 且能定位的文件，先查找内嵌 JPEG，优先用资源 1036，其次用旧版 1033。单个缩略图资源上限为 16 MiB
- 没有内嵌预览时，跳过图层后读取合成图。合成数据上限为 128 MiB，仍需满足上游 8 位 RAW 或 RLE、宽高各不超过 4096 的条件。没有可用预览或合成图时，组件无法生成缩略图。压缩包内的条目和主动打开原图仍使用原读取方式
- 相邻 PSD/PSB 超过文件缓存预算的一半时，跳过原图预读。缩略图带独立请求预览，避免为一个缩略图加载整份大文件

## 2026-12-30 内置组件验证

- 临时文件关联复现已登记程序时扩展名角标被忽略的情况。Windows 实际查询确认新位置可开关角标。隔离注册表验证新旧备份恢复和保留外部更改
- 使用稀疏文件测试两种内嵌资源、奇数长度填充、越界长度和超过 4 GiB 的图层偏移。私有桌面同时显示含 3 GiB 图层的 PSB、含 5 GiB 图层且无内嵌预览的 PSB 和小型 PSB，分别核对缩略图像素。预览窗格也通过 3 GiB 样本绘制与释放检查。未修改本机真实 PSB 关联

- v0.4.1 预览子进程通过六种格式的像素检查，包括未保存 PDF 兼容内容但有内嵌缩略图的 AI。私有桌面验证了预览窗格的绘制和释放，扩展缩略图与应用内 SVG 预览的透明度和像素一致
- 六种格式的 64 种勾选组合均通过登记规则检查。隔离注册表测试覆盖预选、启用、改选、关闭、卸载、失败回滚、原值类型恢复和保留其他程序的后续更改
- 中文浅色与英文深色的 820 × 560 设置窗口均能容纳六个格式选项。应用内预览和资源管理器扩展开关可独立操作。未在开发机注册实际文件格式，资源管理器实际使用的提供程序以及安装和卸载后的状态仍需在干净的 Windows 环境中验证

## 2026-12-31 ai-psd-thumbnails v0.4.2 跟进

- 更新固定 MSI、`thumb_viewer.dll`、源码提交和许可记录。上游改动只涉及独立 MSI 在 Windows 功能更新后的注册恢复任务，FreeView 不运行该 MSI
- 打包后的预览子进程通过六种格式的像素检查、大型 PSB 按需读取、预览窗格绘制与释放检查；应用内预览和资源管理器扩展继续独立开关，格式选择与恢复用例通过

## 2026-11-29 验证

- 仓库检查与 25 项仓库行为测试、全部内部包、nsgo 检查及 60 项应用行为测试通过
- 真实预览子进程核对 PDF/AI 首页、旧 AI 十六进制内嵌 JPEG、PSD/PSB 内嵌缩略图及合成图、EPS TIFF/XMP、SVG、损坏输入和取消；Ghostscript 10.08.0 实际输出像素通过，未安装到系统
- 上游预览窗格在 Windows 私有桌面完成 COM 创建、SVG 红色像素绘制、Unload 销毁；上游 MSI 原始回归脚本的 64 种格式组合、默认选择及删除/迁移计划检查通过，未执行安装事务
- 私有桌面核对中文浅色和英文深色设置、820 × 560 最小窗口、默认关闭提示、开启后显示 PDF 首页及预览尺寸标识
- 首图热缓存对照：预编译程序、同一张 1600 × 1000 PNG、开关关闭，各预热一次后交替五次；旧版 428/368/380/428/1144 ms，新版 381/372/372/513/498 ms，中位数 428/381 ms。旧版最后一次系统抖动明显，差异不作为提速结论
- 系统级安装、升级、卸载和真实 Explorer 的提供程序覆盖/恢复仍需干净 Windows 测试环境；本轮未修改当前用户的系统注册，不能把只读 MSI 计划检查视为完整安装验收
- 远程复验发现设置异步保存与测试目录清理竞争，测试收尾现等待保存队列完成；另发现共享缩略图入口使用辅助函数把指针提前转成整数，违反 Go 系统调用的保活约定，已改为调用表达式内转换并标注 COM 包装边界，编译器验证位图输出缓冲区不再留在可移动栈上
