<div align="center">

<img src="assets/branding/FreeView_logo.png" width="112" alt="FreeView logo">

# FreeView

**Browse photos, read comics, and preview design files and 3D models**

<a href="https://github.com/OUBIGFA/FreeView/releases/latest"><img src="https://img.shields.io/github/v/release/OUBIGFA/FreeView?color=2E7D32" alt="Latest release"></a>
<a href="https://github.com/OUBIGFA/FreeView/releases"><img src="https://img.shields.io/badge/platform-Windows%2010%20%7C%2011-2E7D32?logo=windows&amp;logoColor=white" alt="Windows 10 and 11"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0--only-2E7D32" alt="GPL-3.0-only license"></a>

**[Download](https://github.com/OUBIGFA/FreeView/releases/latest)** · [Controls](#common-controls) · [简体中文](README.md)

</div>

## Preview

<table>
  <tr>
    <td width="50%" align="center" valign="top">
      <strong>Main window</strong><br>
      <a href="assets/screenshots/FreeView-main.png"><img src="assets/screenshots/FreeView-main.png" width="100%" alt="The main window invites you to drop an image, 3D file, folder, or archive"></a>
    </td>
    <td width="50%" align="center" valign="top">
      <strong>Image details</strong><br>
      <a href="assets/screenshots/FreeView-lightbox.png"><img src="assets/screenshots/FreeView-lightbox.png" width="100%" alt="A landscape with image details at the top right and thumbnails, navigation, and zoom controls below"></a>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center" valign="top">
      <strong>3D scene</strong><br>
      <a href="assets/screenshots/FreeView-3d-scene.png"><img src="assets/screenshots/FreeView-3d-scene.png" width="100%" alt="A colored ZBrush trefoil knot with a sculpt layer slider and a SubTool switch on the left"></a>
    </td>
    <td width="50%" align="center" valign="top">
      <strong>Asset gallery</strong><br>
      <a href="assets/screenshots/FreeView-3d-gallery.png"><img src="assets/screenshots/FreeView-3d-gallery.png" width="100%" alt="Cinema 4D asset gallery with a scene thumbnail and a grid of material spheres in different colors"></a>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center" valign="top">
      <strong>Thumbnail strip</strong><br>
      <a href="assets/screenshots/FreeView-filmstrip.png"><img src="assets/screenshots/FreeView-filmstrip.png" width="100%" alt="A tote bag mockup with thumbnails of other designs in the same folder"></a>
    </td>
    <td width="50%" align="center" valign="top">
      <strong>Browse settings</strong><br>
      <a href="assets/screenshots/FreeView-preferences.png"><img src="assets/screenshots/FreeView-preferences.png" width="100%" alt="Browse settings for sorting, looping, the thumbnail strip, and the bottom toolbar"></a>
    </td>
  </tr>
</table>

## About FreeView

FreeView is an open-source image viewer for Windows. Open one photo and use the mouse wheel to browse the rest of the folder. Drop a comic archive into the window to read it page by page without extracting it.

You can [preview design files](#preview-design-files) to check layouts or [preview 3D files](#preview-3d-files) to inspect models and materials.

FreeView hides the title bar and bottom toolbar by default. Move the pointer to the top of the window to see the full file name. Right-click the image to open the menu.

## What you can do

- **Sort through photos.** Sort by name, date modified, or file size. Check the camera, lens, and exposure settings. Copy or move your favorites to a folder.
- **Read comics.** Open ZIP, RAR, 7z, and TAR archives or CBZ, CBR, CB7, and CBT comic books.
- **Inspect details.** View an image at its original size, rotate it, or flip it. Zoom in and drag the image to see other areas.
- **Play animations.** Animated GIF, WebP, and APNG files play automatically. You can pause, step through frames, or change the speed.
- **Save a video clip.** Open an iPhone Live Photo (.livp) or a supported Android motion photo. Press <kbd>Alt</kbd> and select **File → Export live photo video**.
- **Find the photo location.** Press <kbd>I</kbd>. If the photo contains GPS coordinates, select **Open in map**. Only then does your browser send the coordinates to OpenStreetMap.
- **Read AI prompts.** If an image contains a prompt, press <kbd>I</kbd> to see it. For long prompts, select **Copy full prompt** to get the full text.

**Supported formats** include JPEG, PNG, WebP, GIF, BMP, TIFF, SVG, ICO, HEIC, AVIF, JPEG XL, and camera RAW. FreeView also opens PSD, PSB, QOI, TGA, DDS, JPEG XR, HDR, and EXR files. Some formats need an extension. See [Notes](#notes).

### Preview design files

You can open PSD, PSB, and SVG files directly. To browse AI, EPS, and PDF files in folders or archives, press <kbd>P</kbd> to open **Preferences**. Under **Files**, enable **Preview design files in FreeView**. This option is off by default.

| File format | What you can see |
| --- | --- |
| **Photoshop**<br>`.psd` `.psb` | Enable **Maximize Compatibility** when you save in Photoshop to include a merged image. If FreeView cannot read it, enable design file previews to try the embedded preview |
| **Illustrator**<br>`.ai` | View the first page of a PDF-compatible AI file or the embedded preview in an older AI file |
| **EPS**<br>`.eps` | View the embedded preview image |
| **SVG**<br>`.svg` | View vector artwork. If text is missing, enable design file previews |
| **PDF**<br>`.pdf` | View the first page of the document |

If an EPS or older AI file lacks an embedded preview, select **Install Ghostscript…** under **Preferences → Files**. The image information panel shows the dimensions of the preview.

### Preview 3D files

3D preview is on by default. Drag a model or project file into the window to view it.

| Category and extensions | What you can see |
| --- | --- |
| **3D scenes and interchange**<br>`.glb` `.gltf` `.fbx` `.obj` `.usd` `.usda` `.usdc` `.usdz` `.dae` `.kmz` `.3ds` `.wrl` `.vrml` `.lwo` `.md2` | Inspect full scenes, PBR materials, and textures. Switch between Material, Material + Wire, Clay, Clay + Wire, Wireframe, Unlit, Normals, MatCap, and UV Grid. Enable WebGPU ray tracing, AI denoising, ambient occlusion, and tone mapping, play or scrub animations, and toggle scene hierarchy nodes in **3D Inspector** |
| **Meshes, voxels, and 3D printing**<br>`.stl` `.ply` `.3mf` `.amf` `.off` `.drc` `.vox` | Orbit models and inspect topology. Toggle grid, axes, ground shadow, orthographic projection, backface culling, and auto rotate |
| **CAD and BIM**<br>`.step` `.stp` `.stpnc` `.p21` `.210` `.iges` `.igs` `.dxf` `.fcstd` `.brep` `.ifc` `.gml` | Preview engineering parts and building models exported from SolidWorks, Fusion 360, Rhino, AutoCAD, FreeCAD, and Revit |
| **3D Gaussian Splatting and point clouds**<br>`.splat` `.spz` `.ksplat` `.ply` `.pcd` `.xyz` `.pts` `.ptx` `.las` `.laz` | Inspect real-time 3DGS reconstructions and LiDAR point clouds |
| **Volumes and scientific / medical 3D**<br>`.vdb` `.vtk` `.vtp` `.vtu` `.vti` `.vtr` `.vts` `.vtm` `.nc` `.cdf` `.ncdf` `.dcm` `.nrrd` `.nhdr` `.mhd` `.mha` | Preview OpenVDB volumes and level sets, VTK meshes, NetCDF fields, and DICOM / NRRD / MetaIO medical volumes |
| **Blender, ZBrush, Substance, and Cinema 4D projects**<br>`.blend` `.blend1`, 11 ZBrush formats (`.ztl`, `.zpr`, `.zmt`, etc.), 6 Substance formats (`.spp`, `.spt`, `.spsm`, etc.), `.c4d` | Open the saved model when available. Toggle parts, adjust sculpt layers, isolate texture channels, or check external textures |

Drag with the left mouse button to orbit. Right-drag or hold <kbd>Shift</kbd> and drag to pan. Scroll to zoom. Double-click or select **Reset view** to recenter.

Project previews depend on the data saved in the file. Some deformers, simulations, and plug-ins require a saved mesh. If only images are available, FreeView shows **Embedded preview** or **Asset gallery**. Select a material in the gallery to inspect it on a sphere.

## Download and get started

FreeView runs on **64-bit Windows 10 and Windows 11**. The installer sets up FreeView for your account. You can select it from the **Open with** menu.

1. Open the [latest release](https://github.com/OUBIGFA/FreeView/releases/latest). Under **Assets**, download the `.exe` file whose name starts with FreeView.
2. Run the installer and follow the instructions.
3. Open FreeView from the Start menu. Drag a folder with several images into the window.
4. When the first image appears, scroll down to see the next one.

### Common controls

These controls apply when you view images.

| Action | Default control |
| --- | --- |
| Open a file | <kbd>Ctrl</kbd> + <kbd>O</kbd> |
| Previous / next image | Scroll up / down or press <kbd>←</kbd> / <kbd>→</kbd> |
| Zoom in or out | Hold <kbd>Ctrl</kbd> and scroll |
| Fit to window / original size | <kbd>Ctrl</kbd> + <kbd>0</kbd> / <kbd>Ctrl</kbd> + <kbd>1</kbd> |
| Toggle full screen | Double-click the image or press <kbd>F11</kbd> |
| Start or stop a slideshow | <kbd>S</kbd> |
| Show or hide image information | <kbd>I</kbd> |
| Pause or resume an animation | <kbd>K</kbd> |
| Previous / next frame | <kbd>J</kbd> / <kbd>L</kbd> |
| Slow down / speed up an animation | <kbd>[</kbd> / <kbd>]</kbd> |
| Rename a file | <kbd>F2</kbd> |
| Copy / move to a folder | <kbd>F7</kbd> / <kbd>F8</kbd> |
| Show the menu bar | <kbd>Alt</kbd> |

Drag the image to move the window. If the image extends beyond the window, drag the top edge or the space beside the image. To move the information panel, drag the file name at the top of the panel.

## Options

Press <kbd>P</kbd> to open **Preferences**. Use the search box at the top left to find settings and shortcuts. FreeView saves changes automatically.

### Browsing and controls

- **Jump to an image.** Press <kbd>T</kbd> to enable the thumbnail strip. Move the pointer to the bottom edge and select a thumbnail. For navigation and zoom buttons, enable **Browse → Bottom toolbar**.
- **Find a detail.** Press <kbd>N</kbd> to enable **Overview**. Zoom in, then click or drag in the overview at the bottom right.
- **Compare photos side by side.** FreeView uses one window by default. Enable **General → Allow several images open at once**. Open another photo from File Explorer.
- **Adjust the display.** Choose a zoom mode under **Display**. FreeView enables **Smooth when shrinking** and **Color management** by default. It uses your monitor's color profile to display Adobe RGB and Display P3 photos.
- **Customize the controls.** Under **Mouse**, assign actions to the wheel and buttons. Under **Keyboard**, find an action, select **Add**, and press the new shortcut.
- **Organize files.** Under **Files**, choose an external editor and a destination folder for copies and moves. You can also change the deletion prompt.
- **Change default apps.** In **Preferences → Default apps**, select file types individually or by app. Search by extension or app name. **Select all** adds only matching types. **Clear all** clears the entire selection. Select **Set as default**, then choose FreeView in each Windows dialog. FreeView skips types that already use it. If you cancel, you can resume with the remaining types.

### Edit, export, and print

Right-click an image and open **File commands**. For animations, these commands use only the first frame.

| Command | Instructions |
| --- | --- |
| Edit image | Drag to crop. You can lock the aspect ratio, rotate, flip, or adjust colors. Select **Save copy** to create a PNG or JPEG and keep the original. |
| Batch export (<kbd>Ctrl</kbd> + <kbd>Shift</kbd> + <kbd>S</kbd>) | Select images, a destination folder, a format, and the longest side. FreeView adds a number if the file name already exists. |
| Print (<kbd>Ctrl</kbd> + <kbd>Shift</kbd> + <kbd>P</kbd>) | Preview one image per page. **Fit** keeps the entire image. **Fill** crops the edges. Select **Print** to choose the printer and number of copies. |

### File Explorer extensions

Under **Preferences → Files**, you can enable each option separately. Both are off by default.

- **Thumbnail and preview component.** Select the formats you need, then turn on the switch. No separate installation is required. AI, PSD, PSB, EPS, and SVG support thumbnails and the preview pane. PDF files get thumbnails only. Clear a format or turn off the switch to restore your previous settings.
- **Image format conversion.** On Windows 11, you need administrator approval to enable this option. Right-click an image and select **FreeView Convert image**. Save a new JPG, PNG, WebP, BMP, GIF, TIFF, or ICO file beside the original. For PNG, JPG, or WebP compression, also enable **Compress images when converting**.

### Check for updates

Go to **Preferences → About** and select **Check now**. FreeView asks before it downloads and installs a manual update.

**Automatic updates** are off by default. When enabled, FreeView checks daily and downloads updates in the background. It installs a downloaded update when you close the last window.

## Notes

- **Installation.** Windows may show “Unknown publisher” because the installer is unsigned. Remove the image conversion extension and Ghostscript separately.
- **Archives.** Extract an image before you rename it, copy it to a folder, move it, or delete it.
- **Phone and camera photos.** FreeView opens HEIC and JPEG XL directly. AVIF requires the AV1 Video Extension. RAW requires the Raw Image Extension. If prompted, install the extension from the Microsoft Store. FreeView shows only the first frame of all four formats.
- **Animations and multipage files.** Frame stepping is unavailable for very large animations. Conversion uses only the first frame of an animation or the first page of a multipage TIFF.

## Sources and license

[qView](https://github.com/jurplel/qView) and Honeyview inspired FreeView’s controls. [Three.js](https://github.com/mrdoob/three.js) provides previews for common 3D formats. FreeView is available under the [GPL-3.0-only license](LICENSE).

[Project home](https://github.com/OUBIGFA/FreeView) · [Third-party components and licenses](third_party/README.md)
