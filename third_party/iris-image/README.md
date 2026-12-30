# Iris Image 复用记录

- 上游：<https://github.com/VitomDev/Iris-Image>
- 固定版本：v1.0.2，提交 `f8a074e990093799ecb3434e7cc5c563f2771957`
- 许可：MIT，Copyright (c) 2026 VitomDev；保留 [LICENSE](LICENSE)
- 原始文件及 SHA-256：[upstream.json](upstream.json)，记录的是修改前字节
- libwebp：v1.6.0，由构建脚本下载并校验，上游固定归档 SHA-256 为 `93a852c2b3efafee3723efd4636de855b46f9fe1efddd607e1f42f60fc8f2136`，许可与专利授权见 [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md)

## FreeView 修改

保留 `src/core` 的 WIC/libwebp 转换、临时输出与重名保护，保留菜单枚举、选择文件列表与启动子进程、通知实现及上游行为测试。

- 使用 FreeView 自有图标、产品名和独立 COM CLSID；不使用上游品牌素材
- 菜单标题与通知根据 Windows 显示语言提供简体中文或英文；文案不使用句末句号
- 转换进程名改为 `FreeViewConvert.exe`，菜单 DLL 改为 `FreeViewConvertShell.dll`，最多两个低优先级转换线程
- 可选压缩，默认关闭：菜单 DLL 读取 `HKCU\Software\FreeView\ImageConversion\Compress`，打开时给转换程序加 `--compress`；关闭时保留上游编码器和同格式隐藏/跳过
- 压缩打开时，JPG 用 jpegli（距离 1.0，4:4:4，渐进式），WebP 用 libwebp 质量 90、method 6，少色图片另试无损 WebP 取较小者
- PNG 同格式压缩、其他格式转 PNG 和 ICO 图层共用 [FinPNG v0.2.0](../README.md#iris-image-图片转换组件)。`src/core/png_compress.cpp` 只调用与转换程序同目录的 `finpng.exe`，使用 `-o2 --verify --quiet`。压缩 PNG 时保留完整文件作为输入，支持 `.png` 和 `.apng`，保留动画。转为 PNG 和生成 ICO 时先用 WIC 编码。仅采用更小且符合位深和图标格式要求的结果
- 压缩打开且 PNG、JPG、WebP 选同格式时，菜单显示“压缩 PNG”等并排在第一位（首层菜单在 `GetState` 时记下选择），生成更小的新文件；结果不比原图小时不写文件并通知；BMP、GIF、TIFF、ICO 同格式仍隐藏/跳过
- 调色板带透明的 PNG/GIF 按透明图处理（上游按不透明处理）
- 自包含 MSIX 拥有组件二进制，避免主程序升级时锁定 DLL；不注册传统菜单、不修改开发者模式、不导入证书
- `AppxManifest.xml` 的 Identity Version 由构建脚本按组件源码摘要生成（`1.0.<摘要>`），源码变化即换版本，FreeView 据此发现并更新旧注册
- 测试更新产品标识、语言断言与相对夹具路径；由私有桌面运行，真实调用 DLL 和转换进程
- `src/version.h` 保留上游组件版本；FreeView 应用版本仍只由 `cmd/freeview/nsgo.yaml` 管理

构建与测试：根目录运行 `python tools/prepare_image_conversion.py --test`。本地编译器路径缓存于忽略的 `.local/image-conversion/toolchain.json`；源码、锁定依赖归档、产物与测试日志分别管理，不提交生成二进制。

45 项原生测试覆盖转换、压缩、损坏输入、透明度、16 位无损、方向、长路径、并发重名、批量继续、菜单枚举与执行。另用三帧 APNG 与官方程序逐字节对照，并验证缺少引擎时报告失败。它们不证明 Windows 已完成包注册或资源管理器实际显示了首层菜单；后两项需要系统安装验收。

详见[功能边界与验证](../../docs/image-conversion.md)。
