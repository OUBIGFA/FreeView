# 第三方来源与许可

FreeView 没有复制或翻译 qView 源码，只参考它的功能和交互。Go 依赖固定在 `go.mod` 和 `go.sum`；独立图片转换组件复用下述 Iris Image 原生源码。

## 参考来源与开发工具

| 来源 | 用途 | 固定依据 | 许可 |
| --- | --- | --- | --- |
| [qView](https://github.com/jurplel/qView) | 功能与交互参考；没有导入代码 | `b8b993a5e0433ba7fa066e68d2346cc7dd1a7a8c` | GPL-3.0 |
| [Gwenview](https://github.com/KDE/gwenview) | 按解码器能力请求缩小图、原始尺寸与显示像素分开、按文档复用缓存及区分动图/静态图的规则参考；未复制源码或引入 Qt | `50f97b158bd64d620903017826b86d8735d3d8fe`；`lib/document/loadingdocumentimpl.cpp`、`documentfactory.cpp` | GPL-2.0-or-later，源文件署名 Aurélien Gâteau |
| [JPEGView](https://github.com/sylikc/jpegview) | 后台准备显示结果、按目标尺寸缓存及复用请求的行为参考；没有复制或翻译 C++ 源码，没有引入其 libjpeg-turbo 二进制 | `efd55a1a0b922bd7274c1d44717dac4104bb0fa3`；`src/JPEGView/JPEGProvider.cpp`、`ImageLoadThread.cpp` | GPL-2.0-or-later，见上游 LICENSE.txt |
| [QuickView](https://github.com/justnullname/QuickView) | 解码结果缓存、浏览方向预读、数量与字节预算的行为参考；没有复制或翻译 C++ 源码，没有引入其库或二进制 | v6.59.2.1，`400c1965da957fadc7bb367df8a6749ba1c6cd5c`；`QuickView/ImageEngine.h`、`QuickView/ImageEngine.cpp`、`QuickView/ImageLoader.cpp` | GPL-3.0，见上游 LICENSE |
| [Pillow](https://github.com/python-pillow/Pillow) | 开发时生成图标；不随应用分发 | [固定依赖文件](../tools/requirements-icons.txt) | MIT-CMU |
| [NSIS](https://nsis.sourceforge.io) 3.13 | 旧版安装器使用；已不再使用 | SourceForge `nsis-3.13.zip`，SHA-1 `db14f8af2ea346b786c6ae19343f61aaf5e09b8e` | zlib/libpng 等，见其 COPYING |
| [Inno Setup](https://jrsoftware.org/isinfo.php) 6.7.4 | Windows 安装器构建与静默覆盖升级（含 Restart Manager、目录联接兼容与中文语言包 `ChineseSimplified.isl`）；开发时按固定 SHA-256 便携提取到 `.local/inno-setup/` | GitHub `jrsoftware/issrc` `is-6_7_4`，`innosetup-6.7.4.exe` SHA-256 `a549929319f9120716677c685535ca4671e4b937b5fdc87e2585f32d8eb30e8c`；`ChineseSimplified.isl` SHA-256 `7d544b9bb1d142cfa11f2e5d3cc8abe2e55f8e066c5124e3772675aa236e1278` | Inno Setup License（修改版 BSD/zlib 风格，Copyright (C) 1997-2026 Jordan Russell） |
| [Three.js](https://github.com/mrdoob/three.js) 0.188.0（r188） | 主流 3D 模型、场景、3D 高斯泼溅（`GaussianSplat`）、体素、医学体数据（`NRRDLoader` + TSL 光线步进）与点云的离线 WebGPU/WebGL2 交互预览引擎（含 TSL GTAO、FXAA）；由按需挂载的 `core.WebView` 通过本地 `freeview3d://` 协议加载，打包到安装目录 `three/` | npm `three@0.188.0`，`three-0.188.0.tgz`（4490394 字节，SHA-256 `6a831e501974e52888e996ef7f02dd6e4d964e469717f3171249a14049d8b8d9`），清单见 [internal/scene3d/three_components.json](../internal/scene3d/three_components.json) | MIT（[正文](licenses/three-MIT.txt)；随 `three/` 分发 Draco、Basis/KTX2、OpenUSD 等扩展解码器与原始 `LICENSE`） |
| [F3D](https://github.com/f3d-app/f3d) | 3D 预览渲染能力参考（光线追踪、AI 降噪、环境光遮蔽、HDRI 旋转与模糊背景、色调映射与抗锯齿交互）；未引入 VTK/F3D 二进制 | 上游文档与渲染管线设计参考 | BSD-3-Clause |
| [three-gpu-pathtracer](https://github.com/gkjohnson/three-gpu-pathtracer) 0.0.31、[three-mesh-bvh](https://github.com/gkjohnson/three-mesh-bvh) 0.10.1、[oidn-webgpu](https://github.com/pissang/oidn-webgpu) 0.7.1 | WebGPU 计算着色器路径追踪（BVH 加速、PBR/透射/发光/阴影捕捉地面）与 GPU 端 Intel OIDN AI 降噪；打包到 `three/addons/` | npm 固定版本与 SHA-256 登记于 [internal/scene3d/three_components.json](../internal/scene3d/three_components.json) | MIT（[正文](licenses/three-pathtracer-MIT.txt)） |
| [RenderKit/oidn-weights](https://github.com/RenderKit/oidn-weights) | Intel Open Image Denoise 预训练引导降噪权重 `rt_hdr_alb_nrm_small.tza`（641480 字节，HDR 颜色 + 反照率 + 法线引导）；打包到 `three/addons/oidn-weights/` | `rt_hdr_alb_nrm_small.tza` SHA-256 `980ea307e7825cae23ed8b1addf8de62ece84b61094795a5631ebf1c91b2e1a7` | Apache-2.0（[正文](licenses/oidn-weights-Apache-2.0.txt)） |
| [occt-import-js](https://github.com/kovacsv/occt-import-js) 0.0.23、[web-ifc](https://github.com/ThatOpen/engine_web-ifc) 0.0.81、[dxf-parser](https://github.com/gdsestimating/dxf-parser) 1.1.2、[openvdb](https://github.com/mjurczyk/openvdb) 0.32.0、[dicom-parser](https://github.com/cornerstonejs/dicomParser) 1.8.21、[netcdfjs](https://github.com/cheminfo/netcdfjs) 4.0.0、[iobuffer](https://github.com/image-js/iobuffer) 6.0.2、[laz-perf](https://github.com/hobuinc/laz-perf) 0.0.7 | 轻量离线 CAD/BIM（STEP/IGES/BREP/FreeCAD、IFC、DXF）、LiDAR 压缩点云（LAZ）、OpenVDB 体数据与 DICOM/NetCDF 科学数据解析组件；打包到 `three/addons/`，不引入体积庞大的 VTK/F3D C++ 原生运行时 | npm 固定版本、字节数与 SHA-256 登记于 [internal/scene3d/three_components.json](../internal/scene3d/three_components.json) | LGPL-2.1（occt-import-js / OCCT）、MPL-2.0（web-ifc）、Apache-2.0（laz-perf）、MIT（其余组件及内嵌编解码声明见[汇总正文](licenses/three-cad-scientific-notices.txt)） |
| [Blender](https://github.com/blender/blender) | `.blend` 12/17 字节头、`SmallBHead8`/`LargeBHead8`、SDNA 与 `TEST` 缩略图格式规范参考；未复制源码 | `BLO_core_blend_header.hh`、`BLO_core_bhead.hh`、`blendthumb_extract.cc`、[v5.0.0 属性存储](https://github.com/blender/blender/blob/v5.0.0/source/blender/makesdna/DNA_attribute_types.h) | GPL-2.0-or-later |
| Cinema 4D | 核对对象类型、坐标轴和基本体参数编号。按工程内保存的多边形、层级、变换和模拟缓存读取场景 | Cinema 4D 2027 SDK 的 `ge_prepass.h`、`description/oprimitiveaxis.h`、`ocube.h`、`osphere.h`、`otorus.h`、`oplane.h`、`ocylinder.h` | Maxon 专有 SDK，仅作格式参考 |
| [SubCraft](https://github.com/Aalzard/subcraft)、[spp-to-pawpaint](https://github.com/zayphir/spp-to-pawpaint)、[spp-zu-tcraft](https://github.com/LucyWolf/spp-zu-tcraft) | Substance Painter `.spp` HDF5 内 `paint/scene.assbin`、`paint/document.bin`（HBO v0/v1）、QVariantMap+LZ4 `texture-cache` 与 UDIM 哈希键规范参考；纯 Go 独立实现 | [SubCraft 模型记录说明](https://github.com/Aalzard/subcraft/blob/8ca924dcd2c66f62d6c1dd7595aa3c22ccc5d427/crates/mesh/src/spp/assbin.rs)与各项目格式文档 | MIT |
| [zbrformat](https://github.com/JensRestemeier/zbrformat)、[OxyBrush](https://github.com/crisprintsstuff/OxyBrush) | ZBrush ZFile 块头（`0x00018003`/`0x00008803`）、平面 PackBits RLE 缩略图与 zlib 容器结构参考；纯 Go 独立实现 | 开源仓库说明与格式文档 | MIT / Apache-2.0 |
| [Solar Icons](https://github.com/saoudi-h/solar-icons)（Linear） | 界面图标：右键菜单、设置分类、搜索框和控件箭头；复制到 `assets/icons/solar/`，内容不改 | `ab241e1bf578dcfe45b0197aee59bd9a08b5fe68`（[来源与文件登记](../assets/icons/solar/README.md)） | 代码 MIT（Copyright (c) 2024 Hakim Saoudi）；图标 CC BY 4.0，作者 480 Design |
| [Google Sans](https://fonts.google.com/specimen/Google+Sans)、[Google Sans Code](https://github.com/googlefonts/googlesans-code)、[Noto Sans SC](https://fonts.google.com/noto/specimen/Noto+Sans+SC) | 应用进程私有默认界面字体（数字、英文、中文按字符范围子集化并对齐 `OS/2.usWeightClass` 与 `STAT.wght` 静态字重 400/500/600/700，不安装到系统） | 清单与源校验见 [third_party/fonts/manifest.json](fonts/manifest.json)，二进制登记见 [references/repository-exceptions.json](../references/repository-exceptions.json) | SIL Open Font License 1.1（[正文](licenses/fonts-OFL-1.1.txt)） |
| FreeView logo | 品牌源图 | [精确二进制登记](../references/repository-exceptions.json) | GPL-3.0-only；不另行授予商标权 |

图片信息面板沿用 [qView 打开文件时的缓存查询](https://github.com/jurplel/qView/blob/b8b993a5e0433ba7fa066e68d2346cc7dd1a7a8c/src/qvimagecore.cpp#L91-L100) 和 [QuickView 按容器实际大小取数的做法](https://github.com/justnullname/QuickView/blob/400c1965da957fadc7bb367df8a6749ba1c6cd5c/QuickView/ImageEngine.cpp#L1479-L1482)。FreeView 直接使用已有文件缓存的查询结果、条目数和图片显示完成事件。命中表示本次打开省去了文件读取，图片仍可能需要解码。

前后图片的实时状态参考 [QuickView 对相邻图片区分缓存和待处理任务的实现](https://github.com/justnullname/QuickView/blob/400c1965da957fadc7bb367df8a6749ba1c6cd5c/QuickView/ImageEngine.cpp#L1145-L1157)。FreeView 复用自身的翻页顺序、文件读取任务和显示层就绪判断。“文件已缓存”表示已持有文件数据，“已就绪”表示翻到该图时可以直接显示。

## 编译进应用的 Go 模块

清单来自 `go version -m FreeView.exe`。2026-12-30 已核对 nsgo v0.8.0，仓库保存的 LICENSE 和 NOTICE 与该版本逐字节一致。

[FreeView 的 Windows 补丁](nsgo-windows.patch) 基于 [nsgo v0.8.0](https://github.com/nsgo-dev/nsgo/tree/v0.8.0/internal/platform/windows)，沿用其 Apache-2.0 许可与 NOTICE。修改 `fonts.go`、`systemfonts.go`、`text.go`、`fonts_test.go` 的应用私有字体集、系统字体查找与回退，修改 `windows.go`、`gfx.go` 的 Direct3D 设备创建时机。`tools/prepare_nsgo.py` 从 Go 校验过的模块包创建私有副本，不修改共享模块缓存。升级时须复核补丁。安装包的补充声明列出这些修改。

nsgo v0.4.0 曾在私有桌面触发 Windows 绘制层崩溃，复现与原因见[界面设计规范](../docs/ui-design.md#2026-11-28-验证与依赖记录)。v0.5.0 已修复，2026-12-09 升级后私有桌面验收通过。

| 模块 | 版本 | 许可 | 引入原因 |
| --- | --- | --- | --- |
| github.com/nsgo-dev/nsgo | v0.8.0 | Apache-2.0（[正文](licenses/nsgo-Apache-2.0.txt)、[NOTICE](notices/nsgo-NOTICE.txt)） | 原生界面引擎 |
| github.com/mholt/archives | v0.1.5 | MIT | 读取压缩包 |
| github.com/gen2brain/heic | v0.7.2 | MIT；内嵌的 HEIC 解码器（Rust crate `heic` 0.1.6）为 AGPL-3.0-only，其余 Rust 依赖为 MIT/Apache-2.0/Zlib（[清单与正文](licenses/heic-wasm-notices.txt)） | Windows 缺少 HEIF/HEVC 扩展时解码 HEIC |
| github.com/gen2brain/jpegxl | v0.6.0 | MIT；内嵌 libjxl v0.11.2（BSD-3-Clause 及专利授权）和 Highway（Apache-2.0 或 BSD-3-Clause）（[正文](licenses/jpegxl-wasm-notices.txt)） | Windows 缺少 JPEG XL 扩展时解码 JPEG XL |
| github.com/tetratelabs/wazero | v1.12.0 | Apache-2.0 | 运行上面两个 WebAssembly 解码器 |
| github.com/Masterminds/semver/v3 | v3.5.0 | MIT | 比较版本号，检查更新 |
| github.com/creativeprojects/go-selfupdate | v1.7.2 | MIT（含 Apache-2.0 `update/LICENSE`） | GitHub Release 更新检测与版本筛选 |
| github.com/google/go-github/v93 | v93.0.0 | BSD-3-Clause | go-selfupdate v1.7.2 [直接导入 v93](https://github.com/creativeprojects/go-selfupdate/blob/v1.7.2/github_source.go)，v94 为独立模块路径，跟随上游迁移 |
| github.com/42wim/httpsig、github.com/cloudflare/circl、github.com/davidmz/go-pageant | v1.3.0、v1.6.5、v1.1.0 | BSD-3-Clause、BSD-3-Clause、MIT | go-selfupdate 的签名、加密和 Gitea 认证依赖 |
| github.com/scigolib/hdf5 | v0.16.2 | MIT | 纯 Go 读取 Substance 3D Painter HDF5 容器 |
| github.com/rwcarlsen/goexif | v0.0.0-20190401172101-9e8deecbddbd | BSD-2-Clause | 读取 EXIF 方向和信息面板的拍摄参数 |
| github.com/oov/psd | v0.0.0-20260818185439-a5d50ec0acac | MIT | PSD/PSB 合成图 |
| github.com/xfmoulet/qoi | v0.2.0 | MIT | QOI |
| github.com/blezek/tga | v0.0.0-20150626111426-80720cbc1017 | MIT（Copyright © 2012 Serge Zirukin，ftrvxmtrx/tga 的分支） | TGA；格式早已定型，库多年未更新 |
| github.com/mdouchement/hdr | v0.2.5 | MIT | Radiance HDR |
| [github.com/lucasb-eyer/go-colorful](https://github.com/lucasb-eyer/go-colorful/releases/tag/v1.5.0) | v1.5.0 | MIT | 将 Radiance XYZE 的颜色转换为线性 RGB |
| github.com/mrjoshuak/go-openexr | v1.4.40 | Apache-2.0，带 NOTICE | OpenEXR |
| github.com/mrjoshuak/go-jpeg2000 | v1.5.12 | Apache-2.0 | go-openexr 依赖 |
| golang.org/x/image | v0.49.0 | BSD-3-Clause | BMP/TIFF 解码；nsgo 也使用 |
| golang.org/x/sys | v0.51.0 | BSD-3-Clause | Windows 后台打开默认浏览器；nsgo 也使用 |
| go.yaml.in/yaml/v3 | v3.0.6 | MIT 与 Apache-2.0 | 设置文件；nsgo 也使用 |
| github.com/nwaples/rardecode/v2 | v2.4.7 | BSD-2-Clause | archives：RAR |
| github.com/bodgit/sevenzip | v1.6.8 | BSD-3-Clause | archives：7z |
| github.com/bodgit/plumbing、github.com/bodgit/windows | v1.3.0、v1.0.1 | BSD-3-Clause | sevenzip 依赖 |
| github.com/STARRY-S/zip | v0.2.3 | BSD-3-Clause | archives：ZIP |
| github.com/klauspost/compress、github.com/klauspost/pgzip | v1.21.0、v1.3.1 | BSD-3-Clause、MIT | 压缩算法 |
| github.com/ulikunitz/xz | v0.5.18 | BSD-3-Clause | 压缩算法 |
| github.com/mikelolasagasti/xz | v1.0.1 | 0BSD | 压缩算法 |
| github.com/dsnet/compress | v0.0.2-0.20230904184137-39efe44ab707 | BSD-3-Clause | 压缩算法 |
| github.com/pierrec/lz4/v4 | v4.2.0 | BSD-3-Clause | 压缩算法 |
| github.com/andybalholm/brotli | v1.3.0 | MIT | 压缩算法；nsgo 也使用 |
| github.com/minio/minlz | v1.3.3 | Apache-2.0 | 压缩算法 |
| github.com/stangelandcl/ppmd | v0.1.1 | MIT | 7z 的 PPMd 解码 |
| github.com/klauspost/cpuid/v2 | v2.4.2 | MIT | 压缩库选择处理器指令集 |
| github.com/zeebo/xxh3 | v1.2.1 | BSD-2-Clause | minlz 依赖 |
| github.com/sorairolake/lzip-go | v0.3.8 | MIT 或 Apache-2.0 | 压缩算法 |
| github.com/hashicorp/golang-lru/v2 | v2.0.7 | MPL-2.0 | archives 依赖 |
| github.com/spf13/afero | v1.16.1 | Apache-2.0 | archives 依赖 |
| go4.org | v0.0.0-20261028031214-ed6929a230fe | Apache-2.0 | sevenzip 依赖 |
| github.com/makiuchi-d/gozxing | v0.1.1 | MIT | nsgo 依赖（读取条码） |
| golang.org/x/xerrors | v0.0.0-20240903120638-7835f813f4da | BSD-3-Clause | gozxing 依赖 |
| golang.org/x/crypto、golang.org/x/net、golang.org/x/text | v0.62.0、v0.65.0、v0.45.0 | BSD-3-Clause | nsgo 与更新依赖 |

以上许可都可以与 GPL-3.0 组合使用。`heic` crate 的 AGPL-3.0-only 按 GPL-3.0 第 13 条与 FreeView 组合发布（2026-11-22 用户确认），这部分按 AGPL-3.0 的条款提供，源码见 [imazen/heic](https://github.com/imazen/heic)。

两个 WebAssembly 解码器的许可正文整理自 crates.io 上对应版本的 crate 包、gen2brain/jpegxl 自带的 `lib/LICENSE.libjxl`、libjxl v0.11.2 的 `PATENTS` 和 google/highway 的 `LICENSE`。升级这两个模块时，按它们 `lib/` 中的 `Cargo.lock` 和 `Makefile` 重新核对。构建时启用 `nodynamic` 标签（`nsgo.yaml`），它们不加载系统中的 libheif 或 libjxl DLL。

## 使用的系统组件

JPEG、PNG、BMP、TIFF、静态 GIF、ICO、DDS、JPEG XR、HEIF/HEIC、AVIF、JPEG XL 和相机 RAW 由 Windows 映像组件（WIC）及已安装的扩展解码。静态位图直接复用系统解码与 `IWICBitmapScaler` 的 Fant 缩放，色彩转换仅在需要时使用 `IWICColorTransform` 和显示器 ICC。参考 qView `QVImageCore::readFile` 将颜色转换纳入后台准备的做法，缓存保留准备后的像素。PSD/PSB、QOI、TGA、HDR/EXR 使用已固定的格式库，完整解码后的缩放也优先调用 WIC；TGA 尺寸准备只读取固定头部尺寸，完整校验仍由原库负责。缩略图带和鸟瞰图用 `IShellItemImageFactory`，文件属性用 Shell 的“属性”命令。FreeView 只调用系统接口，不分发这些组件。

[JarkViewer](https://github.com/jark006/JarkViewer)（GPL-3.0，参考提交 `625273890ea9cf36221d7ae954540c11b7fcbffe`）只作为功能与规则参考：停稳后重采样、缓存预算、动图计时、按失败类型提示等。没有复制或翻译它的代码。

## 随安装包分发

### Iris Image 图片转换组件

固定 v1.0.2（`f8a074e990093799ecb3434e7cc5c563f2771957`），MIT，Copyright (c) 2026 VitomDev。复用 C++ 菜单、WIC/libwebp 转换引擎和原有测试，保留原始文件摘要、[许可与修改清单](iris-image/README.md)。libwebp v1.6.0 采用 BSD-3-Clause 及上游专利授权；两项许可同时随主安装包和独立 MSIX 分发。上游品牌图标没有移植。

主程序的 `FreeViewWebP.dll` 复用同一份 [libwebp v1.6.0](https://github.com/webmproject/libwebp/tree/v1.6.0) 静态库，源码摘要见 [构建脚本](../tools/prepare_image_conversion.py)，许可与专利授权见 [组件声明](iris-image/THIRD-PARTY-NOTICES.md)。[显示入口](../tools/display_webp.c) 直接输出指定尺寸的预乘 RGBA，不依赖右键转换组件注册。缺少该 DLL 或解码失败时沿用 WIC 和 Go 后备路径。动态 WebP 和需要 ICC 转换的图片沿用专用流程。

转换组件的可选压缩默认关闭。jpegli 和 Highway 静态链接，FinPNG 作为单独的命令行程序随包提供。见[组件声明](iris-image/THIRD-PARTY-NOTICES.md)。

| 来源 | 用途 | 固定依据 | 许可 |
| --- | --- | --- | --- |
| [jpegli](https://github.com/google/jpegli) | JPG 编码 | 无正式发布版，固定提交 `c7d342c25d3587ac0110c915989ad94f414b6c8d`，归档 SHA-256 `ba9ffab3d55b75c853c385b01ec1b1537845263267ca3094f3ecc8e86c5d0c32` | BSD-3-Clause 及 Google 专利授权 |
| [Highway](https://github.com/google/highway) | jpegli 的 SIMD 库 | 按 jpegli `deps.sh` 固定提交 `271a9a0ed9de1232d9117f1572c3fe28f8542ec1`，归档 SHA-256 `c42bcfe44d100223ea0043acb3da6de703103ca44bfb1d46b577c90939177f5f` | Apache-2.0 或 BSD-3-Clause |
| [libjpeg-turbo](https://github.com/libjpeg-turbo/libjpeg-turbo) 头文件 | jpegli 使用的 libjpeg 结构定义 | 2.1.5.1，提交 `8ecba3647edb6dd940463fedf38ca33a8e2a73d1`，归档 SHA-256 `ed729127097af5000bfeddc6b3e679c4363bb1618ebfc07efb6b47f576471b4b` | IJG、BSD-3-Clause、zlib |
| [FinPNG](https://github.com/Moonvy/FinPNG/releases/tag/v0.2.0) | PNG 压缩和 ICO 内的 PNG 图层 | 官方 `finpng-0.2.0-windows-x64.zip`，SHA-256 `42fe940090611423abc8d9a00b406d3edbb37e967080afcd85a25e67a5051ec2` | AGPL-3.0-only，原始许可随 `finpng.exe` 保存为 `FinPNG-LICENSE.txt` |

主程序的编辑器和批量导出使用 `image-conversion/finpng.exe`。独立 MSIX 携带同一归档中的程序和许可。两份程序均未修改，构建时校验归档及打包内容。

**正式分发前待核实**　2026-12-31 检查 [FinPNG v0.2.0 对应提交](https://github.com/Moonvy/FinPNG/tree/3b21659d1acfb28c94c0cd87ef78c82ebae45f6e)、仓库全部提交与 npm `finpng@0.2.1`：仓库只有文档和 WebAssembly 产物，npm 包只有 Wasm 与 JavaScript 包装，没有找到可构建该程序的 Zig 源码。发布含该二进制的安装器前，需确认对应源码的获取和提供方式。

`tools/prepare_image_conversion.py` 准备 FinPNG 并构建独立 MSIX，不在开发机注册；用户在设置中启用后，Windows 管理组件本体及卸载。转换独立于看图进程，默认关闭，最多两个低优先级线程。当前组件未签名，启用需要管理员确认。

### ai-psd-thumbnails

- 固定 [v0.4.2](https://github.com/teexiii/ai-psd-thumbnails/releases/tag/v0.4.2)，提交 `b90dbb0901ee51daebdbefaf8fd2302028d1718a`，MIT，Copyright (c) 2026 Tam L (teexiii)
- 按[组件清单](../internal/designpreview/components.json)校验原版 MSI，再只读提取原版 `thumb_viewer.dll` 和 PDFium 148.0.7763.0；下载、提取、缓存和二进制均不入库。`tools/prepare_design_preview.py` 可复现提取，不执行系统安装
- DLL 不修改；FreeView 子进程直接调用其 COM 接口。`internal/designpreview/legacy_ai.go` 从 [v0.4.0 的 `extract_ai_thumbnail`](https://github.com/teexiii/ai-psd-thumbnails/blob/v0.4.0/crates/core/src/ai.rs) 移植，用于补齐发布版 COM 未分派到的旧 AI 内嵌预览路径；改为 Go JPEG 解码并限制像素预算
- [FreeView 扩展入口](../tools/design_shell.c) 使用独立类标识，转发到原版 DLL 的缩略图与预览接口。当前用户登记范围参照上游 [registry-shellex.wxs](https://github.com/teexiii/ai-psd-thumbnails/blob/v0.4.2/installer/registry-shellex.wxs)，PDF 只登记缩略图。保留原版独立安装
- [大文件读取](../tools/design_stream.cpp) 从 [v0.4.2 的 psd.rs](https://github.com/teexiii/ai-psd-thumbnails/blob/b90dbb0901ee51daebdbefaf8fd2302028d1718a/crates/core/src/psd.rs) 移植资源选择与分段定位逻辑。改用 Windows IStream 的 64 位偏移，限制读取量，跳过无关资源和图层。像素解码和绘制仍由原版 DLL 完成
- [上游与 PDFium 许可](licenses/ai-psd-thumbnails-pdfium.txt)、[Rust 依赖许可](licenses/ai-psd-thumbnails-rust.txt)由 `tools/design_preview_notices.py` 从固定来源汇总，保留原始署名。Rust 包按上游 Cargo.lock 校验，清单包含跨平台及开发依赖的超集；缺少许可正文的包从其固定源码提交补取，simd_helpers 使用作者明确追溯到 0.1.0 的 MIT 声明
- 这些许可随 `EMBEDDED_COMPONENT_NOTICES.txt` 分发；安装器只携带原版 DLL 和 FreeView 扩展入口。应用内预览与资源管理器扩展均默认关闭，开启时无需另行安装
- Ghostscript 10.08.0（AGPL-3.0）只提供官方下载与安装入口，不随 FreeView 分发；下载后按清单中的官方 Release SHA-256 验证。测试仅从官方安装器提取可执行文件到临时目录，没有在开发机安装

- 安装器会在程序目录写入 `LICENSE.txt`、`THIRD_PARTY_NOTICES.txt` 和 `EMBEDDED_COMPONENT_NOTICES.txt`
- `THIRD_PARTY_NOTICES.txt` 由 nsgo 的正式构建流程根据实际链接的 Go 包生成，包含 FreeView、Solar 图标（MIT 正文与 CC BY 4.0 署名）、Go 运行时与标准库、依赖模块的许可正文和署名
- `EMBEDDED_COMPONENT_NOTICES.txt` 由 `tools/generate_notices.py` 汇总已登记的 HEIC / JPEG XL 内嵌 WASM 代码许可，补足 Go 模块许可不能覆盖的 Rust / C++ 组件
- 这些产物不入库；`python tools/build_installer.py` 将 GPL 和补充声明临时放入 nsgo 标准资源目录，构建 Windows 应用后清理源目录，核对资源内容、许可与署名，再用 Inno Setup 编译并校验 `FreeView-<版本>.exe`
- 更新依赖时同步本表、`go.mod`、`go.sum` 和受影响的测试，再重新构建并核对许可文件
- 引入新的库、移植代码或外部素材时，登记名称、用途、版本、许可、署名和修改。
