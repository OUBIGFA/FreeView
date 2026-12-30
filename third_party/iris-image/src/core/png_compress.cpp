#include "png_compress.h"

#include <shlwapi.h>
#include <wrl/client.h>

#include <cstring>

#include "errors.h"
#include "output_file.h"

using Microsoft::WRL::ComPtr;

namespace iris {
namespace {

struct Scratch {
    std::wstring folder;
    std::wstring input;
    std::wstring result;

    HRESULT Create() {
        std::wstring temp(32768, L'\0');
        const DWORD count = GetTempPathW(static_cast<DWORD>(temp.size()), temp.data());
        if (!count || count >= temp.size()) return HRESULT_FROM_WIN32(ERROR_BAD_PATHNAME);
        temp.resize(count);
        GUID id{};
        const HRESULT hr = CoCreateGuid(&id);
        if (FAILED(hr)) return hr;
        wchar_t token[40];
        StringFromGUID2(id, token, 40);
        const std::wstring path = temp + L"FreeView-" + token;
        if (!CreateDirectoryW(path.c_str(), nullptr)) return HRESULT_FROM_WIN32(GetLastError());
        folder = path;
        input = folder + L"\\input.png";
        result = folder + L"\\result.png";
        return S_OK;
    }

    ~Scratch() {
        if (folder.empty()) return;
        DeleteFileW(result.c_str());
        DeleteFileW(input.c_str());
        RemoveDirectoryW(folder.c_str());
    }
};

HRESULT RunFinPng(const Scratch& files) {
    // Only the CLI installed next to the worker. Neither PATH nor an image's
    // directory participates in executable lookup or argument expansion.
    std::wstring exe(32768, L'\0');
    const DWORD count = GetModuleFileNameW(nullptr, exe.data(), static_cast<DWORD>(exe.size()));
    if (!count || count >= exe.size()) return kErrorFinPng;
    exe.resize(count);
    exe.resize(exe.find_last_of(L'\\') + 1);
    exe += L"finpng.exe";
    std::wstring command = L"finpng.exe -o2 --verify --quiet input.png --out result.png";
    STARTUPINFOW start{sizeof(start)};
    PROCESS_INFORMATION process{};
    if (!CreateProcessW(exe.c_str(), command.data(), nullptr, nullptr, FALSE,
                        CREATE_NO_WINDOW | BELOW_NORMAL_PRIORITY_CLASS, nullptr, files.folder.c_str(), &start, &process)) {
        return kErrorFinPng;
    }
    CloseHandle(process.hThread);
    DWORD code = 0;
    const bool ok = WaitForSingleObject(process.hProcess, INFINITE) == WAIT_OBJECT_0 &&
                    GetExitCodeProcess(process.hProcess, &code) && code == 0;
    CloseHandle(process.hProcess);
    return ok ? S_OK : kErrorFinPng;
}

HRESULT CopyStream(IStream* source, IStream* output) {
    STATSTG stat{};
    HRESULT hr = source->Stat(&stat, STATFLAG_NONAME);
    if (FAILED(hr)) return hr;
    ULARGE_INTEGER written{};
    hr = source->CopyTo(output, stat.cbSize, nullptr, &written);
    if (FAILED(hr)) return hr;
    return written.QuadPart == stat.cbSize.QuadPart ? S_OK : STG_E_WRITEFAULT;
}

HRESULT OpenPng(const std::wstring& path, ComPtr<IStream>& stream, BYTE (&header)[26]) {
    HRESULT hr = SHCreateStreamOnFileEx(path.c_str(), STGM_READ | STGM_SHARE_DENY_WRITE,
                                        FILE_ATTRIBUTE_NORMAL, FALSE, nullptr, &stream);
    ULONG count = 0;
    if (SUCCEEDED(hr)) hr = stream->Read(header, sizeof(header), &count);
    if (FAILED(hr)) return hr;
    if (count != sizeof(header) || std::memcmp(header, "\x89PNG\r\n\x1a\n", 8) != 0) return kErrorFinPng;
    return stream->Seek({}, STREAM_SEEK_SET, nullptr);
}

}  // namespace

HRESULT CompressPng(IStream* output, bool icon, const std::function<HRESULT(IStream*)>& writeSource) {
    Scratch files;
    HRESULT hr = files.Create();
    if (FAILED(hr)) return hr;
    ComPtr<IStream> input;
    hr = SHCreateStreamOnFileEx(files.input.c_str(), STGM_WRITE | STGM_SHARE_EXCLUSIVE | STGM_FAILIFTHERE,
                               FILE_ATTRIBUTE_TEMPORARY, TRUE, nullptr, &input);
    if (SUCCEEDED(hr)) hr = writeSource(input.Get());
    if (SUCCEEDED(hr)) hr = input->Commit(STGC_DEFAULT);
    input.Reset();
    if (SUCCEEDED(hr)) hr = RunFinPng(files);
    if (FAILED(hr)) return hr;

    ComPtr<IStream> result;
    BYTE before[26], after[26];
    hr = OpenPng(files.input, input, before);
    if (SUCCEEDED(hr)) hr = OpenPng(files.result, result, after);
    if (FAILED(hr)) return hr;
    if (std::memcmp(before + 16, after + 16, 8) != 0) return kErrorFinPng;
    // Even lossless color reduction can violate the Windows icon format or
    // remove the precision declared by a 16-bit source. Keep those bytes intact.
    const bool incompatible = (icon && (after[24] != 8 || after[25] != 6)) ||
                              (before[24] == 16 && after[24] != 16);
    STATSTG original{}, optimized{};
    hr = input->Stat(&original, STATFLAG_NONAME);
    if (SUCCEEDED(hr)) hr = result->Stat(&optimized, STATFLAG_NONAME);
    if (FAILED(hr)) return hr;
    const bool smaller = optimized.cbSize.QuadPart < original.cbSize.QuadPart;
    return CopyStream(smaller && !incompatible ? result.Get() : input.Get(), output);
}

HRESULT CompressPngFile(const std::wstring& path, IStream* output) {
    // Preserve APNG frames and ancillary chunks instead of re-encoding frame 0.
    return CompressPng(output, false, [&](IStream* input) {
        ComPtr<IStream> source;
        const HRESULT hr = SHCreateStreamOnFileEx(ToApiPath(path).c_str(), STGM_READ | STGM_SHARE_DENY_WRITE,
                                                 FILE_ATTRIBUTE_NORMAL, FALSE, nullptr, &source);
        return FAILED(hr) ? hr : CopyStream(source.Get(), input);
    });
}

}  // namespace iris
