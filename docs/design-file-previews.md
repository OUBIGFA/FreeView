# 设计文件预览接入

2026-11-29 用户确认：资源管理器扩展与 FreeView 内预览均完整接入，默认关闭；额外组件由用户点击安装。

## 方案与边界

- 固定复用 ai-psd-thumbnails v0.4.0（`aa6b90003f72866083442ceef07be1b8c7f0302e`）的原版 DLL 和 MSI，不重写其解码器，不复制上游的强制重启 Explorer 脚本
- 应用预览使用独立子进程调用原版 COM 缩略图接口；无需注册系统扩展。开关默认关闭，旧配置缺少该项也关闭
- 开启后目录、压缩包和打开对话框增加 AI、EPS、PDF；SVG 使用上游 resvg 显示文字等内容。保留 PSD/PSB 现有显示路径，解码失败时才尝试上游预览；六种格式的缩略图可直接复用上游
- PDF 与 PDF 型 AI 显示首页；PSD/PSB 可使用内嵌缩略图或受上游限制的合成图；EPS/旧 AI 依次复用内嵌预览和可选 Ghostscript。不是图层编辑器或多页 PDF 阅读器
- 资源管理器扩展由原版 MSI 管理；用户主动安装、修改格式或卸载，使用 Windows 安装界面与权限确认。它作为独立组件出现在 Windows 已安装的应用中，卸载 FreeView 不擅自卸载共享组件
- 原版 MSI 不备份其他提供程序的注册；界面明确提示在格式选择页取消已有提供程序的格式。安装前检测既有安装，不静默覆盖、降级或删除
- Ghostscript 使用官方 x64 安装器，用户点击后下载并验证固定 SHA-256，再打开安装向导；不自动下载，不随 FreeView 捆绑，不自动卸载
- 扩展缺失、下载失败、用户取消或安装失败必须反映真实状态。普通图片关闭开关时不触发额外进程、DLL 加载或网络访问

## 实施与验证

1. `tools/prepare_design_preview.py`、`internal/designpreview/components.json`：固定下载、校验与提取；安装器携带引擎、原版 MSI 和许可
2. `internal/designpreview/`、`internal/thumbs/`：受限大小的 COM 预览、独立子进程、安装状态、官方安装器操作；真实 DLL 验证六种格式和失败输入
3. `internal/catalog/`、`internal/settings/`、应用加载与缩略图：默认关闭、按开关列目录和压缩包、取消过期预览、保持普通图片路径；测试开关前后与切换中取消
4. `cmd/freeview/designpreview.go` 与语言文件：共享设置控件、三个独立入口、安装后刷新状态、错误提示；真实组件和私有桌面核对
5. 完整检查、性能对照、提交推送、重建并检查测试安装器。系统级安装/卸载不在当前用户环境中自动执行；通过真实 MSI 表、隔离 COM 调用和私有桌面验证可验证部分，明确剩余验收边界

## 来源

- [上游版本](https://github.com/teexiii/ai-psd-thumbnails/releases/tag/v0.4.0)
- [上游格式与限制](https://github.com/teexiii/ai-psd-thumbnails/blob/v0.4.0/README.md)
- [安装器与格式选择契约](https://github.com/teexiii/ai-psd-thumbnails/blob/v0.4.0/installer/README.md)

Go 1.27.4 为本轮核对的最新稳定版。nsgo 最新稳定版为 0.4.0，继续沿用项目已记录的 Windows 绘制崩溃例外，使用 0.3.4，见 `ui-design.md`。

## 实测发现的上游限制

- 原版 COM 接口把 PostScript 型 AI 分派给 EPS，未调用已有的 `%AI_Thumbnail` 分支。FreeView 在独立子进程中按上游固定版本移植该分支，损坏时继续原来的 XMP/Ghostscript 路径。资源管理器使用原版扩展，仍需 Ghostscript 处理只有此类预览的旧 AI
- 上游缩略图接口输出正方形透明留白画布，FreeView 保留该画布以免误裁掉文件自身透明内容；图像比例不变。信息面板明确标为预览图尺寸
- 预览最长边 2048 像素，PDF 只显示首页。PSD 合成图回退遵守上游 RAW/RLE、4096 像素边长限制；常规 PSD/PSB 原图解码仍使用现有路径

## 2026-11-29 验证

- 仓库检查与 25 项仓库行为测试、全部内部包、nsgo 检查及 60 项应用行为测试通过
- 真实预览子进程核对 PDF/AI 首页、旧 AI 十六进制内嵌 JPEG、PSD/PSB 内嵌缩略图及合成图、EPS TIFF/XMP、SVG、损坏输入和取消；Ghostscript 10.08.0 实际输出像素通过，未安装到系统
- 上游预览窗格在 Windows 私有桌面完成 COM 创建、SVG 红色像素绘制、Unload 销毁；上游 MSI 原始回归脚本的 64 种格式组合、默认选择及删除/迁移计划检查通过，未执行安装事务
- 私有桌面核对中文浅色和英文深色设置、820 × 560 最小窗口、默认关闭提示、开启后显示 PDF 首页及预览尺寸标识
- 首图热缓存对照：预编译程序、同一张 1600 × 1000 PNG、开关关闭，各预热一次后交替五次；旧版 428/368/380/428/1144 ms，新版 381/372/372/513/498 ms，中位数 428/381 ms。旧版最后一次系统抖动明显，差异不作为提速结论
- 系统级安装、升级、卸载和真实 Explorer 的提供程序覆盖/恢复仍需干净 Windows 测试环境；本轮未修改当前用户的系统注册，不能把只读 MSI 计划检查视为完整安装验收
- 远程复验发现设置异步保存与测试目录清理竞争，测试收尾现等待保存队列完成；另发现共享缩略图入口使用辅助函数把指针提前转成整数，违反 Go 系统调用的保活约定，已改为调用表达式内转换并标注 COM 包装边界，编译器验证位图输出缓冲区不再留在可移动栈上

复验真实引擎时，先运行 `python tools/prepare_design_preview.py --output <程序目录>`，把编译后的 FreeView 放在同一目录；设置 `FREEVIEW_DESIGN_EXE` 为程序路径、`FREEVIEW_DESIGN_RUNTIME` 为其 `design-preview` 子目录，再运行内部包测试。Ghostscript 回退测试另设 `GS_PROG` 为可执行程序路径。缺少这些显式测试条件时，相应系统集成用例标记跳过。
