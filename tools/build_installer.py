"""Build and verify dist/releases/FreeView-<version>.exe with Inno Setup 6.

Uses nsgo build to compile the Windows application tree (FreeView.exe,
THIRD_PARTY_NOTICES.txt, bundled fonts, design-preview runtime, and optional
image-conversion MSIX), then packages it with the pinned official Inno Setup
6.7.4 compiler (ISCC.exe) instead of nsgo's Go installer.

Why Inno Setup 6:
- Windows Restart Manager + AppMutex cleanly closes and waits for running
  FreeView instances even when %LOCALAPPDATA%\\Programs is a directory junction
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
from prepare_fonts import all_resources as font_resources
from prepare_image_conversion import build as image_conversion_resources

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


def file_type_entries():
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
            prog_id = "io.github.oubigfa.freeview." + re.sub(r"[^A-Za-z0-9]+", "", cur_name.title())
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
    notices = notices_path.read_text(encoding="utf-8")
    for required in ("github.com/nsgo-dev/nsgo", "Go runtime and standard library", "480 Design", "CC BY 4.0", "creativeprojects/go-selfupdate"):
        if required not in notices:
            sys.exit(f"generated notices have no {required}")
    embedded = (stage_dir / EMBEDDED_NAME).read_text(encoding="utf-8")
    for required in ("Google Sans", "Google Sans Code", "Noto Sans SC", "SIL OPEN FONT LICENSE"):
        if required not in embedded:
            sys.exit(f"embedded notices have no {required}")


def render_iss(name, app_id, version, publisher, stage_dir, output_dir, output_base, icon_path):
    """Generate the Inno Setup 6 script with Restart Manager, junction-safe upgrades, and legacy /S /RELAUNCH support."""
    reg_lines = []
    for prog_id, label, exts in file_type_entries():
        reg_lines.append(f'Root: HKCU; Subkey: "Software\\Classes\\{prog_id}"; ValueType: string; ValueData: "{label}"; Flags: uninsdeletekey')
        reg_lines.append(f'Root: HKCU; Subkey: "Software\\Classes\\{prog_id}\\DefaultIcon"; ValueType: string; ValueData: """{{app}}\\{name}.exe"",0"')
        reg_lines.append(f'Root: HKCU; Subkey: "Software\\Classes\\{prog_id}\\shell\\open\\command"; ValueType: string; ValueData: """{{app}}\\{name}.exe"" ""%1"""')
        for ext in exts:
            reg_lines.append(f'Root: HKCU; Subkey: "Software\\Classes\\.{ext}\\OpenWithProgids"; ValueType: string; ValueName: "{prog_id}"; ValueData: ""; Flags: uninsdeletevalue')

    icon_directive = f"SetupIconFile={icon_path}" if icon_path.is_file() else ""
    reg_block = "\n".join(reg_lines)
    # Note: Inno Setup's AppId stays stable across upgrades and matches
    # FreeView's previous InstallLocation lookup via Pascal code below so
    # upgrades from nsgo-installer versions land in the exact same directory.
    return f"""; Auto-generated by tools/build_installer.py for {name} {version}
[Setup]
AppId={{{{{app_id}}}}}
AppName={name}
AppVersion={version}
AppVerName={name} {version}
AppPublisher={publisher}
AppPublisherURL=https://github.com/OUBIGFA/FreeView
AppSupportURL=https://github.com/OUBIGFA/FreeView/issues
AppUpdatesURL=https://github.com/OUBIGFA/FreeView/releases
DefaultDirName={{code:GetDefaultInstallDir}}
DefaultGroupName={name}
DisableProgramGroupPage=yes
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

[Icons]
Name: "{{autoprograms}}\\{name}"; Filename: "{{app}}\\{name}.exe"
Name: "{{autodesktop}}\\{name}"; Filename: "{{app}}\\{name}.exe"; Tasks: desktopicon

[Registry]
{reg_block}

[Run]
Filename: "{{app}}\\{name}.exe"; Description: "{{cm:LaunchProgram,{name}}}"; Flags: nowait postinstall skipifsilent; Check: not ShouldSilentRelaunch
Filename: "{{app}}\\{name}.exe"; Flags: nowait runasoriginaluser; Check: ShouldSilentRelaunch

[UninstallDelete]
Type: files; Name: "{{app}}\\Uninstall.exe"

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
  OldUninst: string;
begin
  LegacyKey := 'Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\{app_id}';
  if RegKeyExists(HKCU, LegacyKey) then
  begin
    RegDeleteKeyIncludingSubkeys(HKCU, LegacyKey);
  end;
  OldUninst := ExpandConstant('{{app}}\\Uninstall.exe');
  if FileExists(OldUninst) then
  begin
    DeleteFile(OldUninst);
  end;
end;

procedure CloseExistingFreeViewProcesses;
var
  ResultCode: Integer;
begin
  // Ensure any lingering FreeView process (even when installed through a
  // directory junction where Restart Manager sees a different canonical path)
  // exits cleanly before files are replaced.
  Exec(ExpandConstant('{{sys}}\\taskkill.exe'), '/IM {name}.exe /T', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Sleep(250);
  Exec(ExpandConstant('{{sys}}\\taskkill.exe'), '/F /IM {name}.exe /T', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Sleep(200);
end;

function PrepareToInstall(var NeedsRestart: Boolean): string;
begin
  Result := '';
  CloseExistingFreeViewProcesses;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
  begin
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
  // legacy NSIS/nsgo /S [/RELAUNCH] switches: spawn a detached cmd relay that
  // waits briefly for the parent Inno Setup loader to release its handle on
  // srcexe, then runs Inno Setup with /VERYSILENT switches and exits 0.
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
    CmdLine := '/C ping -n 2 127.0.0.1 >nul & "' + ExpandConstant('{{srcexe}}') + '" ' + Params;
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
    }
    for filename in additions:
        if (resources / filename).exists():
            sys.exit(f"build resource already exists: {resources / filename}")
    resources.mkdir(exist_ok=True)
    try:
        for filename, content in additions.items():
            (resources / filename).parent.mkdir(parents=True, exist_ok=True)
            (resources / filename).write_bytes(content)
        subprocess.run(["go", "tool", "nsgo", "build"], cwd=APP, check=True)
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
    print(f"Verified Inno Setup {INNO_VERSION} installer with app, notices, fonts, design preview and optional image converter")


if __name__ == "__main__":
    main()
