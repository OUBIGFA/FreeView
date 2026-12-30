<div align="center">

<img src="assets/branding/FreeView_logo.png" width="112" alt="FreeView 标志">

# FreeView

**看照片、读漫画，预览设计稿和 3D 模型**

<a href="https://github.com/OUBIGFA/FreeView/releases/latest"><img src="https://img.shields.io/github/v/release/OUBIGFA/FreeView?color=2E7D32" alt="最新正式版"></a>
<a href="https://github.com/OUBIGFA/FreeView/releases"><img src="https://img.shields.io/badge/platform-Windows%2010%20%7C%2011-2E7D32?logo=windows&amp;logoColor=white" alt="Windows 10 和 11"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0--only-2E7D32" alt="GPL-3.0-only 许可证"></a>

**[下载 Windows 版](https://github.com/OUBIGFA/FreeView/releases/latest)** · [常用操作](#常用操作) · [English](README.en.md)

</div>

## 界面预览

<table>
  <tr>
    <td width="50%" align="center" valign="top">
      <strong>主窗口</strong><br>
      <a href="assets/screenshots/FreeView-main.png"><img src="assets/screenshots/FreeView-main.png" width="100%" alt="主窗口提示可拖入图片、3D 文件、文件夹或压缩包"></a>
    </td>
    <td width="50%" align="center" valign="top">
      <strong>图片信息</strong><br>
      <a href="assets/screenshots/FreeView-lightbox.png"><img src="assets/screenshots/FreeView-lightbox.png" width="100%" alt="风景图右上角显示图片信息，底部显示缩略图、翻页和缩放按钮"></a>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center" valign="top">
      <strong>3D 场景</strong><br>
      <a href="assets/screenshots/FreeView-3d-scene.png"><img src="assets/screenshots/FreeView-3d-scene.png" width="100%" alt="ZBrush 彩色三叶结模型，左侧显示雕刻层强度和 SubTool 开关"></a>
    </td>
    <td width="50%" align="center" valign="top">
      <strong>资产画廊</strong><br>
      <a href="assets/screenshots/FreeView-3d-gallery.png"><img src="assets/screenshots/FreeView-3d-gallery.png" width="100%" alt="Cinema 4D 资产画廊并排展示场景缩略图和不同颜色的材质球"></a>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center" valign="top">
      <strong>底部缩略图带</strong><br>
      <a href="assets/screenshots/FreeView-filmstrip.png"><img src="assets/screenshots/FreeView-filmstrip.png" width="100%" alt="帆布袋样机下方显示同一文件夹中的其他设计稿缩略图"></a>
    </td>
    <td width="50%" align="center" valign="top">
      <strong>浏览设置</strong><br>
      <a href="assets/screenshots/FreeView-preferences.png"><img src="assets/screenshots/FreeView-preferences.png" width="100%" alt="浏览设置中的排序方式、循环翻页、缩略图带和底部工具条选项"></a>
    </td>
  </tr>
</table>

## 项目说明

FreeView 是一款开源的 Windows 看图软件。打开一张照片，就能用滚轮翻看同一文件夹里的其他照片。把漫画压缩包拖进窗口，无需解压就能逐页阅读。

整理素材时，可以[预览设计文件](#预览设计文件)核对版面，也可以[预览 3D 文件](#预览-3d-文件)查看模型和材质。

默认隐藏标题栏和底部工具条。把鼠标移到窗口顶部可查看完整文件名，右键单击图片可打开菜单。

## 可以用来做什么

- **挑选照片**　按名称、修改日期或文件大小排序。查看相机、镜头和曝光参数，把选中的照片复制或移动到指定文件夹。
- **阅读漫画**　直接打开 ZIP、RAR、7z、TAR 压缩包，以及 CBZ、CBR、CB7、CBT 漫画文件。
- **检查图片细节**　按原始大小查看图片，或旋转、翻转图片。放大后可拖动图片查看其他区域。
- **播放动图**　GIF、WebP 和 APNG 动图会自动播放。可以暂停、逐帧查看或调整速度。
- **导出实况视频**　打开 iPhone 实况照片（.livp）或支持的安卓动态照片。按 <kbd>Alt</kbd>，选择“文件 → 导出实况照片视频”。
- **查看拍摄地点**　按 <kbd>I</kbd> 查看照片信息。如果照片含有 GPS 坐标，点“在地图中打开”。只有点击后，浏览器才会将坐标发送给 OpenStreetMap。
- **查看 AI 提示词**　如果图片保存了生成提示词，按 <kbd>I</kbd> 查看。点“复制完整提示词”可获取全文。

**支持的图片格式** 包括 JPEG、PNG、WebP、GIF、BMP、TIFF、SVG、ICO、HEIC、AVIF、JPEG XL 和相机 RAW。也可打开 PSD、PSB、QOI、TGA、DDS、JPEG XR、HDR 和 EXR。部分格式需要安装扩展，详见[注意](#注意)。

### 预览设计文件

PSD、PSB 和 SVG 可以直接打开。要在文件夹或压缩包中浏览 AI、EPS 和 PDF，请按 <kbd>P</kbd> 打开设置。在“文件”页开启“在 FreeView 中预览设计文件”。此选项默认关闭。

| 文件格式 | 可以查看什么 |
| --- | --- |
| **Photoshop**<br>`.psd` `.psb` | 在 Photoshop 中保存时开启“最大兼容性”，即可查看合成图。若合成图无法读取，可开启设计文件预览，尝试查看内嵌预览图 |
| **Illustrator**<br>`.ai` | 兼容 PDF 的 AI 文件显示首页。旧版 AI 文件可显示内嵌预览图 |
| **EPS**<br>`.eps` | 查看文件中保存的预览图 |
| **SVG**<br>`.svg` | 查看矢量图。如果文字缺失，可开启设计文件预览 |
| **PDF**<br>`.pdf` | 查看文档首页 |

如果 EPS 或旧版 AI 文件没有内嵌预览图，可在“设置 → 文件”中点“安装 Ghostscript…”。查看预览图时，图片信息面板显示预览图的尺寸。

### 预览 3D 文件

3D 预览默认开启。将模型或工程文件拖入窗口，即可查看。

| 类别与扩展名 | 可以查看什么 |
| --- | --- |
| **通用 3D 场景与模型**<br>`.glb` `.gltf` `.fbx` `.obj` `.usd` `.usda` `.usdc` `.usdz` `.dae` `.kmz` `.3ds` `.wrl` `.vrml` `.lwo` `.md2` | 查看完整场景、PBR 材质与贴图；支持材质、材质（线条）、白模、白模（线条）、纯线框、无光照、法线、MatCap 与 UV 网格；支持 WebGPU 光线追踪、AI 降噪、环境光遮蔽与色调映射，可播放动画并在“3D 检查”中切换光照、快捷视角与场景层级 |
| **网格、体素与 3D 打印**<br>`.stl` `.ply` `.3mf` `.amf` `.off` `.drc` `.vox` | 实时旋转检查几何体与拓扑布线，切换网格地面、坐标轴、地面阴影、正交视图、隐藏背面与自动旋转 |
| **CAD 与建筑 BIM**<br>`.step` `.stp` `.stpnc` `.p21` `.210` `.iges` `.igs` `.dxf` `.fcstd` `.brep` `.ifc` `.gml` | 预览 SolidWorks、Fusion 360、Rhino、AutoCAD、FreeCAD、Revit 等导出的工业零件与建筑模型 |
| **3D 高斯泼溅与点云**<br>`.splat` `.spz` `.ksplat` `.ply` `.pcd` `.xyz` `.pts` `.ptx` `.las` `.laz` | 实时预览 3DGS 重建场景和激光雷达点云 |
| **体数据与科学 / 医学 3D**<br>`.vdb` `.vtk` `.vtp` `.vtu` `.vti` `.vtr` `.vts` `.vtm` `.nc` `.cdf` `.ncdf` `.dcm` `.nrrd` `.nhdr` `.mhd` `.mha` | 预览 OpenVDB 体积与等值面、VTK 网格、NetCDF 科学场以及 DICOM / NRRD / MetaIO 医学三维体数据 |
| **Blender / ZBrush / Substance / Cinema 4D 工程**<br>`.blend` `.blend1` `.ztl` `.zpr` `.zmt` `.zbp` 等 11 种 ZBrush 格式、`.spp` `.spt` `.spsm` 等 6 种 Substance 格式、`.c4d` | 打开工程时，优先显示可读取的模型。可以切换部件、调整雕刻层强度、单独查看贴图通道或检查外部贴图 |

按住左键拖动可旋转视角。按住右键或 <kbd>Shift</kbd> + 左键拖动可平移。滚动滚轮可缩放。双击或点“重置视角”可回到初始位置。

工程预览取决于文件保存的内容。部分变形器、模拟和插件效果需要工程内保存的网格。若只能读取图像，FreeView 会显示“内嵌预览”或“资产画廊”。在画廊中点选材质，可用材质球查看它的效果。

## 下载与上手

适用于 **64 位 Windows 10 和 Windows 11**。FreeView 安装在当前用户账户下，可从图片的“打开方式”菜单启动。

1. 打开 [最新正式版下载页](https://github.com/OUBIGFA/FreeView/releases/latest)，在 **Assets** 下下载以 FreeView 开头的 `.exe` 安装包。
2. 运行安装包，按提示完成安装。
3. 从开始菜单打开 FreeView，把含有多张图片的文件夹拖进窗口。
4. 看到第一张图片后，向下滚动滚轮即可查看下一张。

### 常用操作

下表列出看图时的默认操作。

| 想做什么 | 默认操作 |
| --- | --- |
| 打开文件 | <kbd>Ctrl</kbd> + <kbd>O</kbd> |
| 上一张 / 下一张 | 滚轮向上 / 向下，或按 <kbd>←</kbd> / <kbd>→</kbd> |
| 放大 / 缩小 | 按住 <kbd>Ctrl</kbd> 滚动滚轮 |
| 适应窗口 / 原始大小 | <kbd>Ctrl</kbd> + <kbd>0</kbd> / <kbd>Ctrl</kbd> + <kbd>1</kbd> |
| 切换全屏 | 双击图片或按 <kbd>F11</kbd> |
| 开始或停止幻灯片 | <kbd>S</kbd> |
| 显示或隐藏图片信息 | <kbd>I</kbd> |
| 暂停或继续播放动图 | <kbd>K</kbd> |
| 上一帧 / 下一帧 | <kbd>J</kbd> / <kbd>L</kbd> |
| 动图减速 / 加速 | <kbd>[</kbd> / <kbd>]</kbd> |
| 重命名文件 | <kbd>F2</kbd> |
| 复制 / 移动到文件夹 | <kbd>F7</kbd> / <kbd>F8</kbd> |
| 显示菜单栏 | <kbd>Alt</kbd> |

拖动图片可移动窗口。图片超出窗口时，请拖动窗口顶部或图片旁的空白处。要移动图片信息面板，请拖动面板顶部的文件名。

## 按需使用

按 <kbd>P</kbd> 打开设置。可在左上角搜索设置项和快捷键。改动会自动保存。

### 浏览和操作

- **跳到指定图片**　按 <kbd>T</kbd> 开启底部缩略图带。把鼠标移到窗口底边，点击缩略图即可切换。要同时显示翻页和缩放按钮，在“浏览”中开启“底部工具条”。
- **定位大图细节**　按 <kbd>N</kbd> 开启鸟瞰图。放大图片后，在右下角的鸟瞰图中点击或拖动。
- **并排对照照片**　默认在同一窗口切换图片。在“常规”中开启“允许同时打开多张图片”，再从资源管理器打开另一张照片。
- **调整显示效果**　在“显示”中选择缩放方式。默认开启“缩小时平滑显示”和“色彩管理”，可按显示器的色彩配置显示 Adobe RGB 或 Display P3 照片。
- **自定义按键**　在“鼠标”中更改滚轮和按键的用途。在“键盘”中找到操作，点“添加”，再按下新的快捷键。
- **整理文件**　在“文件”中设置外部编辑器和复制、移动的目标文件夹。也可以在这里调整删除确认。
- **更改默认应用**　在“设置 → 默认应用”中勾选格式，可按应用整组选取。搜索扩展名或应用名称后，“全选”只勾选匹配项。“取消选择”清空所有勾选。点“将 FreeView 设为默认应用”，在 Windows 中逐项选择 FreeView。已使用 FreeView 的格式会自动跳过。取消后可继续处理剩余格式。

### 编辑、批量导出和打印

右键单击图片，打开“文件操作”。动图只处理第一帧。

| 操作 | 用法 |
| --- | --- |
| 编辑图片 | 拖动选取裁剪区域，可锁定比例、旋转、翻转或调色。点“保存副本”另存为 PNG 或 JPEG，原图不变。 |
| 批量导出（<kbd>Ctrl</kbd> + <kbd>Shift</kbd> + <kbd>S</kbd>） | 勾选图片，选择目标文件夹、格式和最大边长。已有同名文件时，新文件会自动编号。 |
| 打印（<kbd>Ctrl</kbd> + <kbd>Shift</kbd> + <kbd>P</kbd>） | 每张图片占一页。逐页预览后，点“打印”选择打印机和份数。“完整显示”保留整张图片，“填满页面”会裁去超出边缘的部分。 |

### 资源管理器扩展

以下两项功能默认关闭，可在“设置 → 文件”中分别启用。

- **缩略图与预览组件**　先勾选需要的格式，再打开开关，无需另行安装。AI、PSD、PSB、EPS 和 SVG 支持缩略图和预览窗格。PDF 仅提供缩略图。取消勾选或关闭开关可恢复原设置。
- **图片格式转换**　在 Windows 11 中启用时需要管理员确认。右键单击图片，选择“FreeView 格式转换”，可在原目录另存为 JPG、PNG、WebP、BMP、GIF、TIFF 或 ICO。要压缩 PNG、JPG 或 WebP，另行开启“转换时压缩图片”。

### 检查更新

打开“设置 → 关于”，点“立即检查”。手动更新会在下载安装前询问你。

“自动更新”默认关闭。开启后，FreeView 每天在后台检查并下载可用更新。关闭最后一个窗口后，FreeView 会安装已下载的更新。

## 注意

- **安装**　安装包未签名，Windows 可能提示“未知发布者”。右键图片格式转换组件和 Ghostscript 需要单独卸载。
- **压缩包**　要重命名、复制到文件夹、移动或删除其中的图片，请先解压。
- **手机和相机照片**　HEIC 和 JPEG XL 可直接打开。查看 AVIF 需要“AV1 视频扩展”，查看 RAW 需要“Raw 图像扩展”。缺少扩展时，请按提示从 Microsoft Store 安装。这四种格式只显示第一帧。
- **动图与多页文件**　动图过大时无法逐帧查看。格式转换只取动图的第一帧或多页 TIFF 的第一页。

## 来源与许可

FreeView 的看图操作参考了 [qView](https://github.com/jurplel/qView) 和 Honeyview。[Three.js](https://github.com/mrdoob/three.js) 提供通用 3D 格式预览。FreeView 采用 [GPL-3.0-only](LICENSE) 许可证。

[项目主页](https://github.com/OUBIGFA/FreeView) · [第三方组件与许可](third_party/README.md)
