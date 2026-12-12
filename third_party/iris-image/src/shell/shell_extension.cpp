// IrisShell.dll: the "Iris Image — Convert to..." Explorer command.
//
// This code runs inside explorer.exe, so it does as little as possible: it
// reads the selected paths and starts Iris.exe, which does the actual work in
// its own process. No image is ever opened here.
//
// The same COM class serves both menus:
//  - Windows 11 modern menu: declared in the sparse package manifest.
//  - Classic menu (Windows 10, and Windows 11 "Show more options" when the
//    package is not registered): an ExplorerCommandHandler registry verb.

#include <windows.h>
#include <shlobj.h>
#include <shlwapi.h>
#include <shobjidl.h>
#include <wrl/implements.h>
#include <wrl/module.h>

#include <string>
#include <vector>

#include "../core/formats.h"

using namespace Microsoft::WRL;

extern "C" IMAGE_DOS_HEADER __ImageBase;

namespace {

// The shell follows Windows' display language and has no dependency on the viewer.
const wchar_t* MenuTitle() {
    return PRIMARYLANGID(GetUserDefaultUILanguage()) == LANG_CHINESE
        ? L"FreeView 格式转换" : L"FreeView Convert image";
}
// Above this many selected items, skip the same-format check to keep the menu fast.
constexpr DWORD kMaxItemsToInspect = 512;
// CreateProcess accepts 32767 characters; longer selections go through a file.
constexpr size_t kMaxCommandLine = 30000;
// FreeView's "compress images when converting" switch (internal/imageconversion).
// Off or missing means the menu and conversions behave as before compression
// existed. HKCU reads from the packaged surrogate see the real user hive.
constexpr wchar_t kSettingsKey[] = L"Software\\FreeView\\ImageConversion";

bool CompressionEnabled() {
    DWORD value = 0;
    DWORD size = sizeof(value);
    return RegGetValueW(HKEY_CURRENT_USER, kSettingsKey, L"Compress", RRF_RT_REG_DWORD, nullptr, &value, &size) ==
               ERROR_SUCCESS &&
           value != 0;
}

std::wstring ModuleDirectory() {
    std::wstring path(MAX_PATH, L'\0');
    for (;;) {
        const DWORD length = GetModuleFileNameW(reinterpret_cast<HMODULE>(&__ImageBase), path.data(),
                                                static_cast<DWORD>(path.size()));
        if (length == 0) return {};
        if (length < path.size()) {
            path.resize(length);
            break;
        }
        path.resize(path.size() * 2);
    }
    return path.substr(0, path.find_last_of(L'\\'));
}

std::wstring WorkerPath() { return ModuleDirectory() + L"\\FreeViewConvert.exe"; }

HRESULT SelectedPaths(IShellItemArray* items, std::vector<std::wstring>& paths) {
    DWORD count = 0;
    HRESULT hr = items ? items->GetCount(&count) : E_INVALIDARG;
    for (DWORD i = 0; SUCCEEDED(hr) && i < count; ++i) {
        ComPtr<IShellItem> item;
        PWSTR path = nullptr;
        if (SUCCEEDED(items->GetItemAt(i, &item)) && SUCCEEDED(item->GetDisplayName(SIGDN_FILESYSPATH, &path))) {
            paths.emplace_back(path);
            CoTaskMemFree(path);
        }
    }
    return hr;
}

// Writes the paths to a temporary UTF-16 file that Iris.exe deletes after reading.
HRESULT WriteListFile(const std::vector<std::wstring>& paths, std::wstring& listPath) {
    wchar_t directory[MAX_PATH + 1];
    if (!GetTempPathW(ARRAYSIZE(directory), directory)) return HRESULT_FROM_WIN32(GetLastError());
    GUID guid{};
    CoCreateGuid(&guid);
    wchar_t name[64];
    wsprintfW(name, L"Iris-%08lx%04x%04x.txt", guid.Data1, guid.Data2, guid.Data3);
    listPath = std::wstring(directory) + name;

    std::wstring content;
    for (const std::wstring& path : paths) content += path + L'\n';

    const HANDLE file = CreateFileW(listPath.c_str(), GENERIC_WRITE, 0, nullptr, CREATE_NEW,
                                    FILE_ATTRIBUTE_TEMPORARY, nullptr);
    if (file == INVALID_HANDLE_VALUE) return HRESULT_FROM_WIN32(GetLastError());
    DWORD written = 0;
    const DWORD size = static_cast<DWORD>(content.size() * sizeof(wchar_t));
    const bool ok = WriteFile(file, content.data(), size, &written, nullptr) && written == size;
    CloseHandle(file);
    if (!ok) {
        DeleteFileW(listPath.c_str());
        return E_FAIL;
    }
    return S_OK;
}

HRESULT LaunchWorker(iris::Format format, bool compress, const std::vector<std::wstring>& paths) {
    // Windows paths cannot contain quotes, so quoting each argument is enough.
    const std::wstring worker = WorkerPath();
    const std::wstring command =
        L"\"" + worker + L"\" convert " + iris::FormatId(format) + (compress ? L" --compress" : L"");
    std::wstring commandLine = command;
    for (const std::wstring& path : paths) commandLine += L" \"" + path + L"\"";

    std::wstring listPath;
    if (commandLine.size() > kMaxCommandLine) {
        const HRESULT hr = WriteListFile(paths, listPath);
        if (FAILED(hr)) return hr;
        commandLine = command + L" --list \"" + listPath + L"\"";
    }

    STARTUPINFOW startup{sizeof(startup)};
    PROCESS_INFORMATION process{};
    if (!CreateProcessW(worker.c_str(), commandLine.data(), nullptr, nullptr, FALSE,
                        CREATE_NO_WINDOW | CREATE_DEFAULT_ERROR_MODE, nullptr, nullptr, &startup, &process)) {
        const DWORD error = GetLastError();
        if (!listPath.empty()) DeleteFileW(listPath.c_str());
        return HRESULT_FROM_WIN32(error);
    }
    CloseHandle(process.hThread);
    CloseHandle(process.hProcess);
    return S_OK;
}

// True when every selected file already has the extension of the format.
bool AllItemsInFormat(IShellItemArray* items, iris::Format format) {
    DWORD count = 0;
    if (!items || FAILED(items->GetCount(&count)) || count == 0 || count > kMaxItemsToInspect) return false;
    for (DWORD i = 0; i < count; ++i) {
        ComPtr<IShellItem> item;
        PWSTR name = nullptr;
        if (FAILED(items->GetItemAt(i, &item)) ||
            FAILED(item->GetDisplayName(SIGDN_PARENTRELATIVEPARSING, &name))) {
            return false;
        }
        iris::Format itemFormat{};
        const bool same = iris::FormatFromExtension(iris::PathExtension(name), itemFormat) && itemFormat == format;
        CoTaskMemFree(name);
        if (!same) return false;
    }
    return true;
}

// True when every selected file is in one format that can be compressed into
// itself (PNG, JPG, WebP); `format` is then that format.
bool CompressibleSelection(IShellItemArray* items, iris::Format& format) {
    ComPtr<IShellItem> item;
    PWSTR name = nullptr;
    if (!items || FAILED(items->GetItemAt(0, &item)) || FAILED(item->GetDisplayName(SIGDN_PARENTRELATIVEPARSING, &name))) {
        return false;
    }
    const bool known = iris::FormatFromExtension(iris::PathExtension(name), format);
    CoTaskMemFree(name);
    return known && iris::SupportsCompression(format) && AllItemsInFormat(items, format);
}

HRESULT ReturnString(const wchar_t* text, LPWSTR* result) { return SHStrDupW(text, result); }

class FormatCommand final : public RuntimeClass<RuntimeClassFlags<ClassicCom>, IExplorerCommand> {
public:
    // `compress` is read once when the menu is built, so the titles, the
    // visible entries and the started conversion always agree.
    FormatCommand(iris::Format format, bool compress) : format_(format), compress_(compress) {}

    IFACEMETHODIMP GetTitle(IShellItemArray* items, LPWSTR* title) override {
        // With compression on, a selection already in PNG, JPG or WebP gets a
        // compress entry for its own format.
        if (OffersCompression() && AllItemsInFormat(items, format_)) {
            const bool zh = PRIMARYLANGID(GetUserDefaultUILanguage()) == LANG_CHINESE;
            const std::wstring text = (zh ? L"压缩 " : L"Compress ") + std::wstring(iris::FormatLabel(format_));
            return ReturnString(text.c_str(), title);
        }
        return ReturnString(iris::FormatLabel(format_), title);
    }
    IFACEMETHODIMP GetIcon(IShellItemArray*, LPWSTR* icon) override {
        *icon = nullptr;
        return E_NOTIMPL;
    }
    IFACEMETHODIMP GetToolTip(IShellItemArray*, LPWSTR* tip) override {
        *tip = nullptr;
        return E_NOTIMPL;
    }
    IFACEMETHODIMP GetCanonicalName(GUID* name) override {
        *name = GUID_NULL;
        return E_NOTIMPL;
    }
    IFACEMETHODIMP GetState(IShellItemArray* items, BOOL, EXPCMDSTATE* state) override {
        // With compression on, PNG, JPG and WebP also compress files already in
        // that format. Otherwise an entry is hidden when the whole selection
        // already uses its format; for mixed selections FreeViewConvert.exe
        // skips those files instead.
        *state = !OffersCompression() && AllItemsInFormat(items, format_) ? ECS_HIDDEN : ECS_ENABLED;
        return S_OK;
    }
    IFACEMETHODIMP Invoke(IShellItemArray* items, IBindCtx*) override try {
        std::vector<std::wstring> paths;
        HRESULT hr = SelectedPaths(items, paths);
        if (SUCCEEDED(hr) && !paths.empty()) hr = LaunchWorker(format_, compress_, paths);
        return hr;
    } catch (...) {
        return E_UNEXPECTED;
    }
    IFACEMETHODIMP GetFlags(EXPCMDFLAGS* flags) override {
        *flags = ECF_DEFAULT;
        return S_OK;
    }
    IFACEMETHODIMP EnumSubCommands(IEnumExplorerCommand** commands) override {
        *commands = nullptr;
        return E_NOTIMPL;
    }

private:
    bool OffersCompression() const { return compress_ && iris::SupportsCompression(format_); }

    iris::Format format_;
    bool compress_;
};

class CommandEnumerator final : public RuntimeClass<RuntimeClassFlags<ClassicCom>, IEnumExplorerCommand> {
public:
    // `first`, when set, is the format the selection is compressed into; it
    // leads the list so compressing is always the first entry.
    HRESULT RuntimeClassInitialize(bool compress, const iris::Format* first) {
        std::vector<iris::Format> order;
        if (first) order.push_back(*first);
        for (iris::Format format : iris::kAllFormats) {
            if (!first || format != *first) order.push_back(format);
        }
        for (iris::Format format : order) {
            ComPtr<FormatCommand> command = Make<FormatCommand>(format, compress);
            if (!command) return E_OUTOFMEMORY;
            commands_.push_back(command);
        }
        return S_OK;
    }

    IFACEMETHODIMP Next(ULONG count, IExplorerCommand** result, ULONG* fetched) override {
        ULONG produced = 0;
        for (; produced < count && next_ < commands_.size(); ++produced, ++next_) {
            commands_[next_].CopyTo(&result[produced]);
        }
        if (fetched) *fetched = produced;
        return produced == count ? S_OK : S_FALSE;
    }
    IFACEMETHODIMP Skip(ULONG count) override {
        next_ = (std::min)(next_ + count, commands_.size());
        return next_ < commands_.size() ? S_OK : S_FALSE;
    }
    IFACEMETHODIMP Reset() override {
        next_ = 0;
        return S_OK;
    }
    IFACEMETHODIMP Clone(IEnumExplorerCommand** result) override {
        *result = nullptr;
        return E_NOTIMPL;
    }

private:
    std::vector<ComPtr<IExplorerCommand>> commands_;
    size_t next_ = 0;
};

class __declspec(uuid("74A1A8F3-92CD-4788-A05E-5DA8DF5F5610")) RootCommand final
    : public RuntimeClass<RuntimeClassFlags<ClassicCom>, IExplorerCommand> {
public:
    IFACEMETHODIMP GetTitle(IShellItemArray*, LPWSTR* title) override { return ReturnString(MenuTitle(), title); }
    IFACEMETHODIMP GetIcon(IShellItemArray*, LPWSTR* icon) override try {
        return ReturnString((WorkerPath() + L",0").c_str(), icon);
    } catch (...) {
        return E_OUTOFMEMORY;
    }
    IFACEMETHODIMP GetToolTip(IShellItemArray*, LPWSTR* tip) override {
        *tip = nullptr;
        return E_NOTIMPL;
    }
    IFACEMETHODIMP GetCanonicalName(GUID* name) override {
        *name = __uuidof(RootCommand);
        return S_OK;
    }
    // EnumSubCommands gets no selection, so the root remembers what Explorer
    // asked about here, just before it expands the menu: the switch and, when
    // the whole selection is one compressible format, that format.
    IFACEMETHODIMP GetState(IShellItemArray* items, BOOL, EXPCMDSTATE* state) override {
        asked_ = true;
        compress_ = CompressionEnabled();
        hasFirst_ = compress_ && CompressibleSelection(items, first_);
        *state = ECS_ENABLED;
        return S_OK;
    }
    IFACEMETHODIMP Invoke(IShellItemArray*, IBindCtx*) override { return E_NOTIMPL; }
    IFACEMETHODIMP GetFlags(EXPCMDFLAGS* flags) override {
        *flags = ECF_HASSUBCOMMANDS;
        return S_OK;
    }
    IFACEMETHODIMP EnumSubCommands(IEnumExplorerCommand** commands) override {
        // Without a GetState first the order and switch are the plain ones.
        const bool compress = asked_ ? compress_ : CompressionEnabled();
        return MakeAndInitialize<CommandEnumerator>(commands, compress, hasFirst_ ? &first_ : nullptr);
    }

private:
    bool asked_ = false;
    bool compress_ = false;
    bool hasFirst_ = false;
    iris::Format first_{};
};

CoCreatableClass(RootCommand);

}  // namespace

STDAPI DllGetClassObject(REFCLSID clsid, REFIID iid, void** object) {
    return Module<InProc>::GetModule().GetClassObject(clsid, iid, object);
}

STDAPI DllCanUnloadNow() {
    return Module<InProc>::GetModule().GetObjectCount() == 0 ? S_OK : S_FALSE;
}

BOOL APIENTRY DllMain(HMODULE module, DWORD reason, LPVOID) {
    if (reason == DLL_PROCESS_ATTACH) DisableThreadLibraryCalls(module);
    return TRUE;
}
