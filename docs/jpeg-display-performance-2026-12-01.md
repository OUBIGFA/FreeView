# JPEG 按显示尺寸解码

## 问题与证据

用户截图显示 3887 × 5830 JPEG、约 8.7 MB、17% 显示比例，进程私有内存约 1.2 GB。截图是静态证据，不能单凭曲线确定哪次停顿来自解码、显存上传或磁盘。

旧版 `8b7f0eb` 的 JPEG 仍由 nsgo 全尺寸解码，再在停稳后通过 WIC 缩小，保留六个完整原生显示层。文件缓存命中只省掉文件读取。`withBase` 的颜色转换替换显示层数据后，原来按源字节匹配的缓存也可能失配。之前的[缓存扩充记录](browsing-performance-2026-12-01.md)是历史方案，本次改变的是 JPEG 显示解码路径。

同机合成 3887 × 5830 JPEG 的独立探针：Go 完整解码加 RGBA 转换 331–367 ms，Go 分配约 119 MiB；WIC 缩放到 1100 × 1649 为 114–122 ms，Go 分配约 6.9 MiB。探针未计入 nsgo 显示、GPU 副本和 WIC 内部分配，不能代替下面的实窗结果。

## 成熟项目对照与复用

| 来源 | 核查结果 | FreeView 采用范围 |
| --- | --- | --- |
| [JPEGView](https://github.com/sylikc/jpegview/tree/efd55a1a0b922bd7274c1d44717dac4104bb0fa3)，GPL-2.0-or-later | `JPEGProvider.cpp` 合并已有请求并按浏览方向预读；`ImageLoadThread.cpp::ProcessImageAfterLoad` 按目标尺寸准备并缓存显示位图；JPEG 解码使用 libjpeg-turbo | 采用“后台准备可显示结果，缓存结果和原始身份分开”的规则；没有复制 C++ 或引入另一套二进制解码器 |
| [qView](https://github.com/jurplel/qView/blob/b8b993a5e0433ba7fa066e68d2346cc7dd1a7a8c/src/qvimagecore.cpp)，GPL-3.0 | `readFile` 将解码、预乘像素与必要颜色转换放在后台，缓存键包括目标色彩空间；其普通位图路径没有调用 `setScaledSize` | 颜色策略进入 JPEG 请求身份；关闭或开启色彩管理使旧策略缓存失效，不把 qView 描述成已有缩小解码实现 |
| [QuickView](https://github.com/justnullname/QuickView/blob/400c1965da957fadc7bb367df8a6749ba1c6cd5c/QuickView/ImageEngine.cpp)，GPL-3.0 | 区分缩小底图与完整图，按图片 ID 丢弃过期结果；特殊大图路径另外分块 | 借鉴分辨率状态与过期结果处理，不引入分块引擎 |
| [Windows WIC](https://learn.microsoft.com/en-us/windows/win32/api/wincodec/nf-wincodec-iwicbitmapsourcetransform-getclosestsize) | 系统 JPEG 解码器支持 1/2、1/4、1/8 原生缩小；`IWICBitmapScaler` 可连接解码帧并以 Fant 完成目标尺寸缩放 | 直接复用系统实现和已有 `internal/colorprofile` 调用；没有自写 JPEG 解码器，没有增加依赖 |

## 实际改变

- JPEG 只做一次显示解码：适合窗口时按显示像素数准备，必要的 ICC 转换在同一后台请求完成。无须转换时跳过颜色引擎；损坏的可选 ICC 不阻止有效 JPEG 像素显示
- 原始文件、分辨率和 EXIF 方向保留。100% 放大重新取得完整像素；缩放或窗口变化停稳 250 ms 后更新，期间沿用已有画面。关闭平滑缩小或选择原始大小时直接准备完整像素
- 六个显示层数量不增加。`slotSource` 保存不可变文件身份，显示层保存加工后像素，回看可以直接复用。JPEG 预算计入 RGBA 源与 nsgo 的 BGRA 副本，GPU 副本仍不属于这个预算
- 最多两个 JPEG 解码同时运行，预解码最多一个且为低优先级，留出新选择的位置。显示层序号使已过期的系统解码结果失效；离开图片取消未开始的放大任务
- 复制、压缩包、旋转、色彩设置沿用原有入口。其他图片格式继续原路径

补测曾发现 `internal/colorprofile` 的 COM 输出地址经 `ptr` 返回为整数，Go 编译器无法保持它在扩展栈时稳定，一次冷启动在 `IWICStream::InitializeFromMemory` 前得到空接口。按 [Go 编译器约定](https://go.dev/src/cmd/compile/doc.go)将转换放到调用参数并标记 `//go:uintptrescapes`，核对输出参数已移到堆；没有用吞错或重试绕开崩溃。新增 fresh-worker 解码回归并重新执行实窗测量。

## 复现与范围

Windows 11、本机 Go 1.27.4、nsgo v0.3.4，新旧程序和 `deskrun` 预先编译。使用独立配置、默认画质与私有桌面，不操作用户桌面。测试生成十张固定种子的 3887 × 5830 JPEG，质量 75，中心纯色区用于检测真实画面变化。这是同尺寸合成数据，不是截图中的原始照片。

```powershell
python tests/desktop/browsing-performance.py --driver <deskrun.exe> --before <旧版.exe> --after <新版.exe> --output <被忽略的目录> --size 3887 5830 --quality 75 --runs 3
```

四个场景：连续前进，每张显示后等 180 ms；看过前三张后返回；连续按键跨四张，越过预读窗口；每张停留 1200 ms 后继续。每场景新旧交替各三轮。`keypixel` 从最后一个导航键到窗口截图命中目标颜色计时，包括截图和调度开销；“未缓存”指未命中应用解码缓存，不表示清空 Windows 文件缓存。

最终新旧各三轮、共 24 次独立窗口运行全部完成：

| 测量项 | 修改前 | 修改后 |
| --- | ---: | ---: |
| 连续切图 27 次，中位数 / 最大值 | 70 / 90 ms | 20 / 53 ms |
| 返回已看图片 9 次，中位数 / 最大值 | 48 / 53 ms | 18 / 53 ms |
| 越过预读范围 6 次，中位数 / 最大值 | 539 / 674 ms | 152 / 171 ms |
| 停留后切图 18 次，中位数 / 最大值 | 84 / 136 ms | 18 / 50 ms |
| 连续浏览结束，工作集中位数 | 1421 MiB | 172 MiB |
| 连续浏览结束，私有内存中位数 | 1459 MiB | 218 MiB |
| 启动到首图，12 次中位数 / 最大值 | 670 / 1146 ms | 340 / 588 ms |

`deskrun mem` 的旧标签写作 MB，除数实际是 2^20，上表统一使用 MiB。启动数据来自这些交替场景，包含系统调度波动，没有清空文件系统缓存。

独立细线、渐变和文字图案已在私有桌面检查适合窗口与 100% 画面，放大后细节恢复。该图案停稳后的适合窗口截图与旧版逐像素相同，不能据此扩展为全部 JPEG 的逐像素等价。原有滚轮、侧键、信息面板及关闭冒烟通过。原始记录、截图、构建校验与测量环境保存在被忽略的 `.local/audits/2026-12-01-jpeg-display/`。

新增行为回归覆盖适合窗口的像素预算、100% 完整尺寸、EXIF 旋转与窗口变化、P3 色彩和设置失效、缓存直接复用、过期放大结果、损坏可选 ICC、压缩包与复制原始分辨率。系统接口另有新工作线程并发解码检查。

最终仓库检查与 27 项检查器测试通过，全部 13 个内部包测试通过，nsgo 检查通过，81 项应用测试通过。

这是本机合成 JPEG 的验证，不是用户原始照片复现，也不是与 JPEGView 的同机竞速。未缓存图片仍有读取和解码延迟；新路径针对 JPEG，其他格式没有据此宣称提速。原生解码调用开始后无法中途终止，但已过期结果不会提交。

2026-12-01 已联网核对 Go 最新稳定版为 1.27.4、nsgo 为 0.4.0；沿用项目已记录的 nsgo 0.4.0 Windows 绘制崩溃例外，保留 0.3.4。未变更应用版本，未创建正式发布。
