#include "converter.h"

#include <objbase.h>
#include <wincodec.h>
#include <wrl/client.h>

#include <algorithm>
#include <atomic>
#include <thread>

#include "image.h"
#include "output_file.h"
#include "png_compress.h"

using Microsoft::WRL::ComPtr;

namespace iris {
namespace {

// Image codecs are CPU and memory heavy; a few threads saturate the disk and
// keep peak memory predictable on large batches.
// FreeView keeps conversion work at two low-priority workers.
constexpr unsigned kMaxThreads = 2;

FileResult Failure(HRESULT hr) {
    FileResult result;
    result.error = hr;
    return result;
}

HRESULT IsSmallerThanSource(IStream* compressed, const std::wstring& sourcePath, bool& smaller) {
    STATSTG stat{};
    const HRESULT hr = compressed->Stat(&stat, STATFLAG_NONAME);
    if (FAILED(hr)) return hr;
    WIN32_FILE_ATTRIBUTE_DATA source{};
    if (!GetFileAttributesExW(ToApiPath(sourcePath).c_str(), GetFileExInfoStandard, &source)) {
        return HRESULT_FROM_WIN32(GetLastError());
    }
    const ULONGLONG sourceSize = (static_cast<ULONGLONG>(source.nFileSizeHigh) << 32) | source.nFileSizeLow;
    smaller = stat.cbSize.QuadPart < sourceSize;
    return S_OK;
}

FileResult ConvertWithFactory(IWICImagingFactory* factory, const std::wstring& sourcePath, Format target,
                              bool compress) {
    Image image;
    HRESULT hr = DecodeImage(factory, sourcePath, image);
    if (FAILED(hr)) return Failure(hr);
    // With compression on, PNG, JPG and WebP are also compressed into their own
    // format. Everything else already in the target format is skipped.
    const bool sameFormat = IsInFormat(image, target);
    if (sameFormat && !(compress && SupportsCompression(target))) {
        FileResult result;
        result.outcome = Outcome::AlreadyInFormat;
        return result;
    }

    OutputFile output;
    {
        ComPtr<IStream> stream;
        hr = output.Create(sourcePath, stream);
        if (SUCCEEDED(hr)) {
            hr = sameFormat && target == Format::Png ? CompressPngFile(sourcePath, stream.Get())
                                                     : EncodeImage(factory, image, target, compress, stream.Get());
        }
        if (SUCCEEDED(hr)) hr = stream->Commit(STGC_DEFAULT);
        if (SUCCEEDED(hr) && sameFormat) {
            bool smaller = false;
            hr = IsSmallerThanSource(stream.Get(), sourcePath, smaller);
            if (SUCCEEDED(hr) && !smaller) {
                FileResult result;  // The temporary file is deleted by OutputFile.
                result.outcome = Outcome::NotSmaller;
                return result;
            }
        }
        if (FAILED(hr)) return Failure(hr);  // The temporary file is deleted by OutputFile.
    }
    image = Image{};  // Close the source file before the rename.

    FileResult result;
    hr = output.Commit(sourcePath, FormatExtension(target), result.outputPath);
    if (FAILED(hr)) return Failure(hr);
    result.outcome = Outcome::Converted;
    return result;
}

HRESULT CreateFactory(ComPtr<IWICImagingFactory>& factory) {
    return CoCreateInstance(CLSID_WICImagingFactory2, nullptr, CLSCTX_INPROC_SERVER, IID_PPV_ARGS(&factory));
}

}  // namespace

FileResult ConvertFile(const std::wstring& sourcePath, Format target, bool compress) {
    ComPtr<IWICImagingFactory> factory;
    const HRESULT hr = CreateFactory(factory);
    if (FAILED(hr)) return Failure(hr);
    return ConvertWithFactory(factory.Get(), sourcePath, target, compress);
}

std::vector<FileResult> ConvertFiles(const std::vector<std::wstring>& sourcePaths, Format target, bool compress) {
    std::vector<FileResult> results(sourcePaths.size());
    std::atomic<size_t> next{0};

    auto work = [&]() {
        const HRESULT init = CoInitializeEx(nullptr, COINIT_MULTITHREADED | COINIT_DISABLE_OLE1DDE);
        ComPtr<IWICImagingFactory> factory;
        // RPC_E_CHANGED_MODE: the caller's thread already has COM in another mode.
        const HRESULT hr = FAILED(init) && init != RPC_E_CHANGED_MODE ? init : CreateFactory(factory);
        for (size_t i = next++; i < sourcePaths.size(); i = next++) {
            results[i] = SUCCEEDED(hr) ? ConvertWithFactory(factory.Get(), sourcePaths[i], target, compress) : Failure(hr);
        }
        factory.Reset();
        if (SUCCEEDED(init)) CoUninitialize();
    };

    const unsigned hardware = std::max(1u, std::thread::hardware_concurrency());
    const size_t threadCount = std::min<size_t>({sourcePaths.size(), hardware, kMaxThreads});
    std::vector<std::thread> threads;
    for (size_t i = 1; i < threadCount; ++i) threads.emplace_back(work);
    if (!sourcePaths.empty()) work();  // The calling thread works too.
    for (std::thread& thread : threads) thread.join();
    return results;
}

}  // namespace iris
