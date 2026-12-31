"""Build and verify dist/releases/FreeView-<version>.exe with Inno Setup 6.

Uses nsgo build to compile the Windows application tree (FreeView.exe,
THIRD_PARTY_NOTICES.txt, bundled fonts, design-preview runtime, and optional
image-conversion MSIX), then packages it with the pinned official Inno Setup
6.7.4 compiler (ISCC.exe) instead of nsgo's Go installer.

Why Inno Setup 6:
- Windows Restart Manager closes applications using files in the install tree,
  even when %LOCALAPPDATA%\\Programs is a directory junction
  to another drive (where nsgo's Go installer failed with renameat Access Denied).
- Supports silent in-place upgrades (/VERYSILENT /SUPPRESSMSGBOXES /NORESTART
  /CLOSEAPPLICATIONS /FORCECLOSEAPPLICATIONS /RESTARTAPPLICATIONS /RELAUNCH)
  as well as legacy /S /RELAUNCH arguments from older FreeView 0.3.x builds.
- Per-user installation (PrivilegesRequired=lowest) into {autopf}\\FreeView
  (which resolves to %LOCALAPPDATA%\\Programs\\FreeView without UAC), preserving
  existing installation directory on upgrade.
"""

import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import urllib.request

from generate_notices import embedded_notices
from prepare_design_preview import prepare as design_preview_resources
from prepare_display import display_resources
from prepare_image_conversion import build as image_conversion_resources
from prepare_nsgo import build_flags
from prepare_three import stage_into as stage_three_runtime

ROOT = Path(__file__).resolve().parents[1]
APP = ROOT / "cmd" / "freeview"
DIST = ROOT / "dist"
RELEASES = DIST / "releases"
INNO_DIR = ROOT / ".local" / "inno-setup"
LICENSE_NAME = "LICENSE.txt"
NOTICES_NAME = "THIRD_PARTY_NOTICES.txt"
EMBEDDED_NAME = "EMBEDDED_COMPONENT_NOTICES.txt"

INNO_VERSION = "6.7.4"
INNO_URL = f"https://github.com/jrsoftware/issrc/releases/download/is-6_7_4/innosetup-{INNO_VERSION}.exe"
INNO_SHA256 = "a549929319f9120716677c685535ca4671e4b937b5fdc87e2585f32d8eb30e8c"
INNO_ZH_URL = "https://raw.githubusercontent.com/jrsoftware/issrc/is-6_7_4/Files/Languages/Unofficial/ChineseSimplified.isl"
INNO_ZH_SHA256 = "7d544b9bb1d142cfa11f2e5d3cc8abe2e55f8e066c5124e3772675aa236e1278"


def setting(name):
    match = re.search(rf"^\s*{name}:\s*(.+?)\s*$", (APP / "nsgo.yaml").read_text(encoding="utf-8"), re.M)
    if not match:
        sys.exit(f"nsgo.yaml has no {name}")
    return match.group(1).strip()


# Keep the shipped nsgo hash seeds independent of extension order. The second
# value is the short-lived, label-based ProgID suffix from the first Inno build.
FILE_TYPE_IDS = {
    "Image": ("jpg", "Image"),
    "Comic archive": ("zip", "ComicArchive"),
    "Design preview": ("ai", "DesignPreview"),
    "3D scene": ("glb", "3DScene"),
}


def nsgo_prog_id(app_id, seed):
    digest = hashlib.sha256(f"{app_id}.{seed}".encode("utf-8")).hexdigest()
    return f"{app_id}.File.{digest[:16]}"


def file_type_entries(app_id):
    """Parse file_types blocks from cmd/freeview/nsgo.yaml."""
    text = (APP / "nsgo.yaml").read_text(encoding="utf-8")
    section = text.split("file_types:", 1)
    if len(section) < 2:
        return []
    body = section[1].split("\nrelease:", 1)[0]
    entries = []
    cur_name = None
    for line in body.splitlines():
        m_name = re.match(r"^\s*-\s*name:\s*(.+?)\s*$", line)
        if m_name:
            cur_name = m_name.group(1).strip()
            continue
        m_ext = re.match(r"^\s*extensions:\s*\[([^\]]+)\]", line)
        if m_ext and cur_name:
            exts = [e.strip().strip("'\"") for e in m_ext.group(1).split(",") if e.strip()]
            prog_id = nsgo_prog_id(app_id, FILE_TYPE_IDS[cur_name][0])
            entries.append((prog_id, cur_name, exts))
    return entries


def download_verified(url, dest, expected_sha256):
    if dest.is_file() and hashlib.sha256(dest.read_bytes()).hexdigest().lower() == expected_sha256:
        return
    dest.parent.mkdir(parents=True, exist_ok=True)
    req = urllib.request.Request(url, headers={"User-Agent": "FreeView-Build"})
    with urllib.request.urlopen(req, timeout=120) as resp:
        data = resp.read()
    got = hashlib.sha256(data).hexdigest().lower()
    if got != expected_sha256:
        sys.exit(f"{dest.name} SHA-256 mismatch: {got} != {expected_sha256}")
    dest.write_bytes(data)


def ensure_iscc():
    """Locate or portable-extract pinned Inno Setup 6.7.4 into .local/inno-setup."""
    env_iscc = os.environ.get("FREEVIEW_ISCC")
    if env_iscc and Path(env_iscc).is_file():
        return Path(env_iscc)
    app_dir = INNO_DIR / "app"
    iscc = app_dir / "ISCC.exe"
    if not iscc.is_file():
        setup_exe = INNO_DIR / f"innosetup-{INNO_VERSION}.exe"
        download_verified(INNO_URL, setup_exe, INNO_SHA256)
        app_dir.mkdir(parents=True, exist_ok=True)
        subprocess.run(
            [str(setup_exe), "/PORTABLE=1", "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/NOICONS", f"/DIR={app_dir}"],
            check=True,
        )
    if not iscc.is_file():
        sys.exit(f"ISCC.exe not found after portable extraction: {iscc}")
    zh_isl = app_dir / "Languages" / "ChineseSimplified.isl"
    download_verified(INNO_ZH_URL, zh_isl, INNO_ZH_SHA256)
    return iscc


def verify_stage(stage_dir, name, additions):
    """Verify the built app tree before compiling the Inno Setup installer."""
    exe = stage_dir / f"{name}.exe"
    notices_path = stage_dir / NOTICES_NAME
    if not exe.is_file():
        sys.exit(f"built app missing: {exe}")
    if not notices_path.is_file():
        sys.exit(f"built notices missing: {notices_path}")
    for filename, content in additions.items():
        p = stage_dir / filename
        if not p.is_file() or p.read_bytes() != content:
            sys.exit(f"built app did not include the current {filename}")
    design_files = {f.name for f in (stage_dir / "design-preview").iterdir()}
    if design_files != {"thumb_viewer.dll", "pdfium.dll", "FreeViewDesign.dll"}:
        sys.exit(f"unexpected design preview payload: {design_files}")
    notices = notices_path.read_text(encoding="utf-8")
    for required in ("github.com/nsgo-dev/nsgo", "Go runtime and standard library", "480 Design", "CC BY 4.0", "creativeprojects/go-selfupdate"):
        if required not in notices:
            sys.exit(f"generated notices have no {required}")
    embedded = (stage_dir / EMBEDDED_NAME).read_text(encoding="utf-8")
    for required in ("ai-psd-thumbnails", "FinPNG", "Three.js", "three-gpu-pathtracer", "oidn-webgpu", "occt-import-js", "web-ifc", "openvdb", "dicom-parser", "Apache License", "The MIT License", "Google Sans", "Google Sans Code", "Noto Sans SC", "SIL OPEN FONT LICENSE"):
        if required not in embedded:
            sys.exit(f"embedded notices have no {required}")
    for required in (
        "three/build/three.module.js",
        "three/build/three.core.js",
        "three/build/three.nodes.js",
        "three/build/three.tsl.js",
        "three/build/three.webgpu.js",
        "three/examples/jsm/controls/OrbitControls.js",
        "three/examples/jsm/environments/RoomEnvironment.js",
        "three/examples/jsm/objects/GaussianSplat.js",
        "three/examples/jsm/objects/MarchingCubes.js",
        "three/examples/jsm/tsl/display/GTAONode.js",
        "three/examples/jsm/tsl/display/FXAANode.js",
        "three/examples/jsm/tsl/utils/Raymarching.js",
        "three/examples/jsm/loaders/GLTFLoader.js",
        "three/examples/jsm/loaders/FBXLoader.js",
        "three/examples/jsm/loaders/OBJLoader.js",
        "three/examples/jsm/loaders/USDLoader.js",
        "three/examples/jsm/loaders/SPLATLoader.js",
        "three/examples/jsm/loaders/SPZLoader.js",
        "three/examples/jsm/loaders/GaussianSplatPLYLoader.js",
        "three/examples/jsm/loaders/NRRDLoader.js",
        "three/examples/jsm/libs/draco/draco_decoder.wasm",
        "three/examples/jsm/libs/basis/basis_transcoder.wasm",
        "three/addons/three-mesh-bvh/src/index.js",
        "three/addons/three-gpu-pathtracer/src/webgpu/index.js",
        "three/addons/oidn-webgpu/dist/oidn.js",
        "three/addons/oidn-weights/rt_hdr_alb_nrm_small.tza",
        "three/addons/occt-import-js/dist/occt-import-js.wasm",
        "three/addons/web-ifc/web-ifc.wasm",
        "three/addons/dxf-parser/dist/dxf-parser.js",
        "three/addons/openvdb/index.js",
        "three/addons/dicom-parser/dist/dicomParser.min.js",
        "three/addons/netcdfjs/lib/index.js",
        "three/addons/iobuffer/lib/iobuffer.js",
        "three/addons/laz-perf/lib/web/laz-perf.wasm",
        "three/LICENSE",
    ):
        if not (stage_dir / required).is_file():
            sys.exit(f"built app missing Three.js runtime file: {required}")


def render_iss(name, app_id, version, publisher, stage_dir, output_dir, output_base, icon_path):
    """Generate the Inno Setup 6 script with Restart Manager, junction-safe upgrades, and legacy /S /RELAUNCH support."""
    # Advertise the existing Open With handlers to Windows Default Apps.
    # Only the user can choose a default. Never write FileExts or UserChoice.
    capabilities = rf"Software\{app_id}\Capabilities"
    reg_lines = [
        f'Root: HKCU; Subkey: "{capabilities}"; ValueType: string; ValueName: "ApplicationName"; ValueData: "{name}"; Flags: uninsdeletekey',
        f'Root: HKCU; Subkey: "{capabilities}"; ValueType: string; ValueName: "ApplicationDescription"; ValueData: "{{cm:ViewerDescription}}"',
        f'Root: HKCU; Subkey: "{capabilities}"; ValueType: string; ValueName: "ApplicationIcon"; ValueData: """{{app}}\\{name}.exe"",0"',
        f'Root: HKCU; Subkey: "Software\\RegisteredApplications"; ValueType: string; ValueName: "{name}"; ValueData: "{capabilities}"; Flags: uninsdeletevalue',
    ]
    migrations = []
    for prog_id, label, exts in file_type_entries(app_id):
        legacy_ids = [f"{app_id}.{FILE_TYPE_IDS[label][1]}"]
        if label == "3D scene":
            legacy_ids.append(nsgo_prog_id(app_id, "blend"))
        extensions = ", ".join(f"'.{ext}'" for ext in exts)
        for old_id in legacy_ids:
            migrations.append(f"    RetireOpenWith('{old_id}', '{prog_id}', [{extensions}]);")
        reg_lines.append(f'Root: HKCU; Subkey: "Software\\Classes\\{prog_id}"; ValueType: string; ValueData: "{label}"; Flags: uninsdeletekey')
        reg_lines.append(f'Root: HKCU; Subkey: "Software\\Classes\\{prog_id}\\DefaultIcon"; ValueType: string; ValueData: """{{app}}\\{name}.exe"",0"')
        reg_lines.append(f'Root: HKCU; Subkey: "Software\\Classes\\{prog_id}\\shell\\open\\command"; ValueType: string; ValueData: """{{app}}\\{name}.exe"" ""%1"""')
        for ext in exts:
            reg_lines.append(f'Root: HKCU; Subkey: "{capabilities}\\FileAssociations"; ValueType: string; ValueName: ".{ext}"; ValueData: "{prog_id}"')
            reg_lines.append(f'Root: HKCU; Subkey: "Software\\Classes\\.{ext}\\OpenWithProgids"; ValueType: string; ValueName: "{prog_id}"; ValueData: ""; Flags: uninsdeletevalue')

    icon_directive = f"SetupIconFile={icon_path}" if icon_path.is_file() else ""
    reg_block = "\n".join(reg_lines)
    migration_block = "\n".join(migrations)
    # Note: Inno Setup's AppId stays stable across upgrades and matches
    # FreeView's previous InstallLocation lookup via Pascal code below so
    # upgrades from nsgo-installer versions land in the exact same directory.
    return f"""; Auto-generated by tools/build_installer.py for {name} {version}
[Setup]
AppId={{{{{app_id}}}}}
AppName={name}
AppVersion={version}
VersionInfoVersion={version}.0
AppVerName={name} {version}
AppPublisher={publisher}
AppPublisherURL=https://github.com/OUBIGFA/FreeView
AppSupportURL=https://github.com/OUBIGFA/FreeView/issues
AppUpdatesURL=https://github.com/OUBIGFA/FreeView/releases
DefaultDirName={{code:GetDefaultInstallDir}}
DefaultGroupName={name}
DisableProgramGroupPage=yes
; Legacy /S is translated by InitializeSetup, after language selection.
ShowLanguageDialog=no
LanguageDetectionMethod=uilanguage
PrivilegesRequired=lowest
RedirectionGuard=no
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir={output_dir}
OutputBaseFilename={output_base}
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern dynamic
CloseApplications=force
CloseApplicationsFilter=*.exe,*.dll
RestartApplications=yes
ChangesAssociations=yes
UninstallDisplayIcon={{app}}\\{name}.exe
UninstallDisplayName={name}
{icon_directive}

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"
Name: "chinesesimplified"; MessagesFile: "compiler:Languages\\ChineseSimplified.isl"

[Tasks]
Name: "desktopicon"; Description: "{{cm:CreateDesktopIcon}}"; GroupDescription: "{{cm:AdditionalIcons}}"; Flags: unchecked

[Files]
Source: "{stage_dir}\\*"; DestDir: "{{app}}"; Flags: ignoreversion recursesubdirs createallsubdirs restartreplace

[UninstallRun]
Filename: "{{app}}\\{name}.exe"; Parameters: "--remove-design-shell"; Flags: runhidden waituntilterminated skipifdoesntexist; RunOnceId: "FreeViewDesignShell"

[Icons]
Name: "{{autoprograms}}\\{name}"; Filename: "{{app}}\\{name}.exe"
Name: "{{autodesktop}}\\{name}"; Filename: "{{app}}\\{name}.exe"; Tasks: desktopicon

[CustomMessages]
english.ViewerDescription=View images, comic archives, design files and 3D models
chinesesimplified.ViewerDescription=查看图片、漫画压缩包、设计文件和 3D 模型

[Registry]
{reg_block}

[Run]
Filename: "{{app}}\\{name}.exe"; Description: "{{cm:LaunchProgram,{name}}}"; Flags: nowait postinstall skipifsilent; Check: not ShouldSilentRelaunch
Filename: "{{app}}\\{name}.exe"; Flags: nowait runasoriginaluser; Check: ShouldSilentRelaunch

[Code]
const
  FILE_FLAG_BACKUP_SEMANTICS = $02000000;
  FILE_SHARE_READ = $00000001;
  FILE_SHARE_WRITE = $00000002;
  FILE_SHARE_DELETE = $00000004;
  OPEN_EXISTING = 3;
  INVALID_HANDLE_VALUE = -1;
  VOLUME_NAME_DOS = 0;

function CreateFileW(lpFileName: string; dwDesiredAccess, dwShareMode: Cardinal; lpSecurityAttributes: LongInt; dwCreationDisposition, dwFlagsAndAttributes: Cardinal; hTemplateFile: THandle): THandle;
  external 'CreateFileW@kernel32.dll stdcall';
function GetFinalPathNameByHandleW(hFile: THandle; lpszFilePath: string; cchFilePath, dwFlags: Cardinal): Cardinal;
  external 'GetFinalPathNameByHandleW@kernel32.dll stdcall';
function CloseHandle(hObject: THandle): BOOL;
  external 'CloseHandle@kernel32.dll stdcall';
function FindWindowExW(Parent, AfterWindow: HWND; ClassName: string; Title: LongInt): HWND;
  external 'FindWindowExW@user32.dll stdcall';
function GetWindowThreadProcessId(Wnd: HWND; var PID: Cardinal): Cardinal;
  external 'GetWindowThreadProcessId@user32.dll stdcall';
function OpenProcess(Access: Cardinal; InheritHandle: BOOL; PID: Cardinal): THandle;
  external 'OpenProcess@kernel32.dll stdcall';
function QueryFullProcessImageNameW(Process: THandle; Flags: Cardinal; FileName: string; var Size: Cardinal): BOOL;
  external 'QueryFullProcessImageNameW@kernel32.dll stdcall';

function ResolveFinalDir(const Dir: string): string;
var
  Probe: string;
  Suffix: string;
  H: THandle;
  Buf: string;
  Len: Cardinal;
  FinalPath: string;
begin
  Result := Dir;
  Probe := RemoveBackslashUnlessRoot(Dir);
  Suffix := '';
  while (Probe <> '') and not DirExists(Probe) do
  begin
    if Suffix = '' then
      Suffix := ExtractFileName(Probe)
    else
      Suffix := ExtractFileName(Probe) + '\\' + Suffix;
    if ExtractFileDir(Probe) = Probe then
      Exit;
    Probe := ExtractFileDir(Probe);
  end;
  if not DirExists(Probe) then
    Exit;
  H := CreateFileW(Probe, 0, FILE_SHARE_READ or FILE_SHARE_WRITE or FILE_SHARE_DELETE, 0, OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS, 0);
  if H = INVALID_HANDLE_VALUE then
    Exit;
  try
    SetLength(Buf, 32768);
    Len := GetFinalPathNameByHandleW(H, Buf, Length(Buf), VOLUME_NAME_DOS);
    if (Len > 0) and (Len < Length(Buf)) then
    begin
      FinalPath := Copy(Buf, 1, Len);
      if Pos('\\\\?\\UNC\\', FinalPath) = 1 then
        FinalPath := '\\\\' + Copy(FinalPath, 9, MaxInt)
      else if Pos('\\\\?\\', FinalPath) = 1 then
        FinalPath := Copy(FinalPath, 5, MaxInt);
      if Suffix <> '' then
        Result := AddBackslash(FinalPath) + Suffix
      else
        Result := FinalPath;
    end;
  finally
    CloseHandle(H);
  end;
end;

// Restart Manager can decline shutdown if it also detects a system service.
// Ask only windows backed by this installation's executable to close.
function PrepareToInstall(var NeedsRestart: Boolean): string;
var
  Target, ImagePath: string;
  Wnd: HWND;
  PID, Size: Cardinal;
  Process: THandle;
begin
  Result := '';
  Target := ExpandConstant('{{app}}\\{name}.exe');
  if not FileExists(Target) then
    Exit;
  Target := ResolveFinalDir(Target);
  Wnd := FindWindowExW(0, 0, 'NsgoWindow', 0);
  while Wnd <> 0 do
  begin
    PID := 0;
    GetWindowThreadProcessId(Wnd, PID);
    Process := OpenProcess($1000, False, PID);
    if Process <> 0 then
    begin
      try
        Size := 32768;
        SetLength(ImagePath, Size);
        if QueryFullProcessImageNameW(Process, 0, ImagePath, Size) then
        begin
          SetLength(ImagePath, Size);
          if CompareText(ResolveFinalDir(ImagePath), Target) = 0 then
            PostMessage(Wnd, $0010, 0, 0);
        end;
      finally
        CloseHandle(Process);
      end;
    end;
    Wnd := FindWindowExW(0, Wnd, 'NsgoWindow', 0);
  end;
end;

function HasSwitch(const SwitchName: string): Boolean;
var
  I: Integer;
begin
  Result := False;
  for I := 1 to ParamCount do
  begin
    if CompareText(ParamStr(I), SwitchName) = 0 then
    begin
      Result := True;
      Exit;
    end;
  end;
end;

function ShouldSilentRelaunch: Boolean;
begin
  Result := WizardSilent and (HasSwitch('/RELAUNCH') or HasSwitch('/RESTARTAPPLICATIONS'));
end;

function GetDefaultInstallDir(Param: string): string;
var
  PrevDir: string;
begin
  if RegQueryStringValue(HKCU, 'Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\{app_id}', 'InstallLocation', PrevDir) and (PrevDir <> '') then
  begin
    Result := ResolveFinalDir(PrevDir);
    Exit;
  end;
  Result := ResolveFinalDir(ExpandConstant('{{autopf}}\\{name}'));
end;

procedure CleanupLegacyNsgoUninstall;
var
  LegacyKey: string;
  PrevDir: string;
  OldUninst: string;
begin
  LegacyKey := 'Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\{app_id}';
  if not RegQueryStringValue(HKCU, LegacyKey, 'InstallLocation', PrevDir) or (PrevDir = '') then
    Exit;
  if CompareText(ResolveFinalDir(PrevDir), ResolveFinalDir(ExpandConstant('{{app}}'))) <> 0 then
    Exit;
  RegDeleteKeyIncludingSubkeys(HKCU, LegacyKey);
  OldUninst := ExpandConstant('{{app}}\\Uninstall.exe');
  if FileExists(OldUninst) then
  begin
    DeleteFile(OldUninst);
  end;
end;

// Existing defaults and Explorer history may still refer to the old class.
// Keep it callable using the same path spelling as the current installation.
procedure RetireOpenWith(const OldID, CurrentID: string; const Extensions: TArrayOfString);
var
  CommandKey, Command, OldExe, Target, NewCommand, Key, Data: string;
  I: Integer;
begin
  CommandKey := 'Software\\Classes\\' + OldID + '\\shell\\open\\command';
  if not RegQueryStringValue(HKCU, CommandKey, '', Command) then
    Exit;
  OldExe := RemoveQuotes(Copy(Command, 1, Length(Command) - Length(' "%1"')));
  if (OldExe = '') or (Command <> '"' + OldExe + '" "%1"') then
    Exit;
  Target := ExpandConstant('{{app}}\\{name}.exe');
  if CompareText(ResolveFinalDir(OldExe), ResolveFinalDir(Target)) <> 0 then
    Exit;
  NewCommand := '"' + Target + '" "%1"';
  if (Command <> NewCommand) and not RegWriteStringValue(HKCU, CommandKey, '', NewCommand) then
    RaiseException('Cannot update ' + CommandKey);

  for I := 0 to GetArrayLength(Extensions) - 1 do
  begin
    Key := 'Software\\Classes\\' + Extensions[I] + '\\OpenWithProgids';
    if RegValueExists(HKCU, Key, CurrentID) and
       RegQueryStringValue(HKCU, Key, OldID, Data) and (Data = '') then
      if not RegDeleteValue(HKCU, Key, OldID) then
        RaiseException('Cannot remove ' + OldID + ' from ' + Key);
  end;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
  begin
{migration_block}
    CleanupLegacyNsgoUninstall;
  end;
end;

procedure ExitProcess(uExitCode: UINT);
  external 'ExitProcess@kernel32.dll stdcall';

function InitializeSetup(): Boolean;
var
  Params, CmdLine: string;
  ResultCode: Integer;
  I: Integer;
begin
  // Compatibility shim for FreeView <= 0.3.9 that launched the installer with
  // legacy /S [/RELAUNCH]. Let the first loader release the installer
  // before reopening it. /D disables shell AutoRun commands.
  if HasSwitch('/S') and not WizardSilent then
  begin
    Params := '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /CLOSEAPPLICATIONS /FORCECLOSEAPPLICATIONS';
    if HasSwitch('/RELAUNCH') then
      Params := Params + ' /RESTARTAPPLICATIONS /RELAUNCH';
    for I := 1 to ParamCount do
    begin
      if Pos('/D=', UpperCase(ParamStr(I))) = 1 then
        Params := Params + ' /DIR="' + Copy(ParamStr(I), 4, MaxInt) + '"';
    end;
    CmdLine := '/D /V:OFF /C ""' + ExpandConstant('{{sys}}\\ping.exe') + '" -n 2 127.0.0.1 >nul & "' + ExpandConstant('{{srcexe}}') + '" ' + Params + '"';
    if Exec(ExpandConstant('{{cmd}}'), CmdLine, '', SW_HIDE, ewNoWait, ResultCode) then
      ExitProcess(0)
    else
      ExitProcess(1);
    Result := False;
    Exit;
  end;
  Result := True;
end;
"""


def main():
    from prepare_fonts import all_resources as font_resources

    version = setting("version")
    name = setting("name")
    app_id = setting("id")
    publisher = setting("publisher")
    iscc = ensure_iscc()

    resources = APP / "resources"
    additions = {
        LICENSE_NAME: (ROOT / "LICENSE").read_bytes(),
        EMBEDDED_NAME: embedded_notices(),
        **font_resources(),
        **design_preview_resources(),
        **image_conversion_resources(),
        **display_resources(),
    }
    for filename in additions:
        if (resources / filename).exists():
            sys.exit(f"build resource already exists: {resources / filename}")
    resources.mkdir(exist_ok=True)
    try:
        for filename, content in additions.items():
            (resources / filename).parent.mkdir(parents=True, exist_ok=True)
            (resources / filename).write_bytes(content)
        stage_dir = DIST / f"{name}-{version}-windows_x64"
        if stage_dir.exists():
            shutil.rmtree(stage_dir)
        subprocess.run(["go", "tool", "nsgo", "build"], cwd=APP, check=True,
                       env=dict(os.environ, GOWORK="off", GOFLAGS=build_flags()))
    finally:
        for filename in additions:
            (resources / filename).unlink(missing_ok=True)
        for sub in [
            resources / "image-conversion",
            resources / "design-preview",
            resources / "fonts" / "noto-sans-sc",
            resources / "fonts",
        ]:
            if sub.exists() and not any(sub.iterdir()):
                sub.rmdir()
        if resources.exists() and not any(resources.iterdir()):
            resources.rmdir()

    stage_dir = DIST / f"{name}-{version}-windows_x64"
    stage_three_runtime(stage_dir)
    verify_stage(stage_dir, name, additions)

    # Remove stale nsgo setup binary so only the verified Inno Setup installer lives in dist/releases.
    slug = name.lower()
    nsgo_built = RELEASES / f"{slug}-{version}-windows-x64-setup.exe"
    nsgo_built.unlink(missing_ok=True)
    nsgo_built.with_name(nsgo_built.name + ".sha256").unlink(missing_ok=True)

    RELEASES.mkdir(parents=True, exist_ok=True)
    icon_path = DIST / "icons" / f"{name}.ico"
    if not icon_path.is_file():
        subprocess.run([sys.executable, str(ROOT / "tools" / "generate_icons.py")], cwd=ROOT, check=True)

    with tempfile.TemporaryDirectory(prefix="freeview-inno-") as tmp:
        iss_path = Path(tmp) / f"{name}.iss"
        iss_text = render_iss(name, app_id, version, publisher, stage_dir, RELEASES, f"{name}-{version}", icon_path)
        iss_path.write_text(iss_text, encoding="utf-8-sig", newline="\r\n")
        subprocess.run([str(iscc), "/Q", str(iss_path)], check=True)

    target = RELEASES / f"{name}-{version}.exe"
    if not target.is_file():
        sys.exit(f"Inno Setup did not create {target}")
    # Verify Inno Setup PE signature marker exists inside the generated installer.
    raw = target.read_bytes()
    if b"Inno Setup" not in raw:
        sys.exit("generated installer is not a valid Inno Setup executable")

    digest = hashlib.sha256(raw).hexdigest()
    target.with_name(target.name + ".sha256").write_text(f"{digest}  {target.name}\n", encoding="utf-8")
    print(f"{target.relative_to(ROOT)}  {target.stat().st_size} bytes  sha256 {digest}")
    print(f"Verified Inno Setup {INNO_VERSION} installer with app, notices, fonts, Three.js 3D engine, design preview and optional image converter")


if __name__ == "__main__":
    main()
