// Iris tests. A tiny self-contained runner: no test framework to download.
//
//   IrisTests.exe [path\to\Iris.exe]
//
// With the worker path, the end-to-end tests also run the real executable.

#include <windows.h>
#include <objbase.h>
#include <aclapi.h>
#include <sddl.h>
#include <shlobj.h>
#include <shlwapi.h>
#include <shobjidl.h>
#include <wincodec.h>
#include <wrl/client.h>

#include <algorithm>
#include <atomic>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <functional>
#include <string>
#include <thread>
#include <vector>

#include "core/converter.h"
#include "core/errors.h"
#include "core/image.h"
#include "core/output_file.h"

using Microsoft::WRL::ComPtr;
using iris::Format;
using iris::Outcome;

namespace {

// --- Runner ----------------------------------------------------------------

struct TestCase {
    const char* name;
    void (*body)();
};

std::vector<TestCase>& Registry() {
    static std::vector<TestCase> tests;
    return tests;
}

struct Registrar {
    Registrar(const char* name, void (*body)()) { Registry().push_back({name, body}); }
};

struct Failure {
    std::string message;
};

#define TEST(name)                                         \
    void name();                                           \
    const Registrar name##_registrar(#name, name);         \
    void name()

#define CHECK(condition)                                                                       \
    do {                                                                                       \
        if (!(condition)) throw Failure{std::string(__FILE__ ":") + std::to_string(__LINE__) + \
                                        ": CHECK(" #condition ") failed"};                     \
    } while (0)

#define CHECK_HR(expression)                                                                  \
    do {                                                                                      \
        const HRESULT check_hr_ = (expression);                                               \
        if (FAILED(check_hr_)) {                                                              \
            char check_buffer_[32];                                                           \
            std::snprintf(check_buffer_, sizeof(check_buffer_), "0x%08X", unsigned(check_hr_)); \
            throw Failure{std::string(__FILE__ ":") + std::to_string(__LINE__) + ": " #expression \
                          " returned " + check_buffer_};                                      \
        }                                                                                     \
    } while (0)

std::wstring g_worker;
bool g_packaged = false;

// --- Helpers ---------------------------------------------------------------

ComPtr<IWICImagingFactory> Factory() {
    ComPtr<IWICImagingFactory> factory;
    CHECK_HR(CoCreateInstance(CLSID_WICImagingFactory2, nullptr, CLSCTX_INPROC_SERVER, IID_PPV_ARGS(&factory)));
    return factory;
}

struct Bgra {
    BYTE b, g, r, a;
};

struct Pixels {
    UINT width = 0;
    UINT height = 0;
    GUID container{};
    std::vector<Bgra> data;
    Bgra At(UINT x, UINT y) const { return data[static_cast<size_t>(y) * width + x]; }
};

bool Near(Bgra p, Bgra q, int tolerance = 12) {
    return std::abs(p.b - q.b) <= tolerance && std::abs(p.g - q.g) <= tolerance &&
           std::abs(p.r - q.r) <= tolerance && std::abs(p.a - q.a) <= tolerance;
}

constexpr Bgra kRed{0, 0, 255, 255};
constexpr Bgra kGreen{0, 255, 0, 255};
constexpr Bgra kBlue{255, 0, 0, 255};
constexpr Bgra kYellow{0, 255, 255, 255};
constexpr Bgra kWhite{255, 255, 255, 255};
constexpr Bgra kClear{0, 0, 0, 0};

class TempDir {
public:
    TempDir() {
        wchar_t base[MAX_PATH];
        GetTempPathW(MAX_PATH, base);
        path_ = std::wstring(base) + L"IrisTests-" + std::to_wstring(GetCurrentProcessId()) + L"-" +
                std::to_wstring(counter_++);
        CreateDirectoryW(path_.c_str(), nullptr);
    }
    ~TempDir() { RemoveTree(iris::ToApiPath(path_)); }
    std::wstring operator/(const std::wstring& name) const { return path_ + L"\\" + name; }
    const std::wstring& path() const { return path_; }

    std::vector<std::wstring> Files() const {
        std::vector<std::wstring> names;
        WIN32_FIND_DATAW data;
        const HANDLE find = FindFirstFileW(iris::ToApiPath(path_ + L"\\*").c_str(), &data);
        if (find == INVALID_HANDLE_VALUE) return names;
        do {
            if (!(data.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY)) names.push_back(data.cFileName);
        } while (FindNextFileW(find, &data));
        FindClose(find);
        return names;
    }

private:
    static void RemoveTree(const std::wstring& path) {
        WIN32_FIND_DATAW data;
        const HANDLE find = FindFirstFileW((path + L"\\*").c_str(), &data);
        if (find != INVALID_HANDLE_VALUE) {
            do {
                const std::wstring name = data.cFileName;
                if (name == L"." || name == L"..") continue;
                const std::wstring child = path + L"\\" + name;
                if (data.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) {
                    RemoveTree(child);
                } else {
                    SetFileAttributesW(child.c_str(), FILE_ATTRIBUTE_NORMAL);
                    DeleteFileW(child.c_str());
                }
            } while (FindNextFileW(find, &data));
            FindClose(find);
        }
        RemoveDirectoryW(path.c_str());
    }

    std::wstring path_;
    static inline std::atomic<int> counter_{0};
};

ComPtr<IWICBitmap> MakeBitmap(UINT width, UINT height, const std::function<Bgra(UINT, UINT)>& color) {
    std::vector<Bgra> data(static_cast<size_t>(width) * height);
    for (UINT y = 0; y < height; ++y) {
        for (UINT x = 0; x < width; ++x) data[static_cast<size_t>(y) * width + x] = color(x, y);
    }
    ComPtr<IWICBitmap> bitmap;
    CHECK_HR(Factory()->CreateBitmapFromMemory(width, height, GUID_WICPixelFormat32bppBGRA, width * 4,
                                               static_cast<UINT>(data.size() * 4),
                                               reinterpret_cast<BYTE*>(data.data()), &bitmap));
    return bitmap;
}

// Four solid quadrants: red, green / blue, yellow. Easy to track through rotations.
ComPtr<IWICBitmap> Quadrants(UINT width, UINT height, bool transparentCorner = false) {
    return MakeBitmap(width, height, [=](UINT x, UINT y) {
        const bool right = x >= width / 2;
        const bool bottom = y >= height / 2;
        if (transparentCorner && right && bottom) return kClear;
        if (!bottom) return right ? kGreen : kRed;
        return right ? kYellow : kBlue;
    });
}

void SaveWithWic(IWICBitmapSource* source, const GUID& container, const std::wstring& path, UINT orientation = 0,
                 REFWICPixelFormatGUID pixelFormat = GUID_WICPixelFormat32bppBGRA) {
    ComPtr<IWICImagingFactory> factory = Factory();
    ComPtr<IStream> stream;
    ComPtr<IWICBitmapEncoder> encoder;
    ComPtr<IWICBitmapFrameEncode> frame;
    ComPtr<IPropertyBag2> options;
    UINT width = 0, height = 0;
    CHECK_HR(source->GetSize(&width, &height));
    CHECK_HR(SHCreateStreamOnFileEx(iris::ToApiPath(path).c_str(), STGM_WRITE | STGM_CREATE, FILE_ATTRIBUTE_NORMAL,
                                    TRUE, nullptr, &stream));
    CHECK_HR(factory->CreateEncoder(container, nullptr, &encoder));
    CHECK_HR(encoder->Initialize(stream.Get(), WICBitmapEncoderNoCache));
    CHECK_HR(encoder->CreateNewFrame(&frame, &options));
    CHECK_HR(frame->Initialize(options.Get()));
    CHECK_HR(frame->SetSize(width, height));
    WICPixelFormatGUID format = pixelFormat;
    CHECK_HR(frame->SetPixelFormat(&format));
    if (orientation) {
        ComPtr<IWICMetadataQueryWriter> writer;
        CHECK_HR(frame->GetMetadataQueryWriter(&writer));
        PROPVARIANT value;
        PropVariantInit(&value);
        value.vt = VT_UI2;
        value.uiVal = static_cast<USHORT>(orientation);
        CHECK_HR(writer->SetMetadataByName(L"/app1/ifd/{ushort=274}", &value));
    }
    ComPtr<IWICFormatConverter> converter;
    CHECK_HR(factory->CreateFormatConverter(&converter));
    CHECK_HR(converter->Initialize(source, format, WICBitmapDitherTypeNone, nullptr, 0, WICBitmapPaletteTypeCustom));
    CHECK_HR(frame->WriteSource(converter.Get(), nullptr));
    CHECK_HR(frame->Commit());
    CHECK_HR(encoder->Commit());
}

void SaveImage(IWICBitmapSource* source, Format format, const std::wstring& path) {
    iris::Image image;
    image.pixels = source;
    image.hasAlpha = true;
    ComPtr<IStream> stream;
    CHECK_HR(SHCreateStreamOnFileEx(iris::ToApiPath(path).c_str(), STGM_WRITE | STGM_CREATE, FILE_ATTRIBUTE_NORMAL,
                                    TRUE, nullptr, &stream));
    CHECK_HR(iris::EncodeImage(Factory().Get(), image, format, false, stream.Get()));
    CHECK_HR(stream->Commit(STGC_DEFAULT));
}

Pixels Load(const std::wstring& path) {
    ComPtr<IWICImagingFactory> factory = Factory();
    iris::Image image;
    CHECK_HR(iris::DecodeImage(factory.Get(), path, image));
    Pixels pixels;
    pixels.container = image.container;
    CHECK_HR(image.pixels->GetSize(&pixels.width, &pixels.height));
    ComPtr<IWICFormatConverter> converter;
    CHECK_HR(factory->CreateFormatConverter(&converter));
    CHECK_HR(converter->Initialize(image.pixels.Get(), GUID_WICPixelFormat32bppBGRA, WICBitmapDitherTypeNone, nullptr,
                                   0, WICBitmapPaletteTypeCustom));
    pixels.data.resize(static_cast<size_t>(pixels.width) * pixels.height);
    CHECK_HR(converter->CopyPixels(nullptr, pixels.width * 4, static_cast<UINT>(pixels.data.size() * 4),
                                   reinterpret_cast<BYTE*>(pixels.data.data())));
    return pixels;
}

std::vector<BYTE> ReadBytes(const std::wstring& path) {
    std::vector<BYTE> bytes;
    const HANDLE file = CreateFileW(iris::ToApiPath(path).c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr,
                                    OPEN_EXISTING, 0, nullptr);
    CHECK(file != INVALID_HANDLE_VALUE);
    LARGE_INTEGER size{};
    GetFileSizeEx(file, &size);
    bytes.resize(static_cast<size_t>(size.QuadPart));
    DWORD read = 0;
    const BOOL ok = ReadFile(file, bytes.data(), static_cast<DWORD>(bytes.size()), &read, nullptr);
    CloseHandle(file);
    CHECK(ok && read == bytes.size());
    return bytes;
}

void WriteBytes(const std::wstring& path, const void* data, size_t size) {
    const HANDLE file = CreateFileW(iris::ToApiPath(path).c_str(), GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS, 0, nullptr);
    CHECK(file != INVALID_HANDLE_VALUE);
    DWORD written = 0;
    const BOOL ok = WriteFile(file, data, static_cast<DWORD>(size), &written, nullptr);
    CloseHandle(file);
    CHECK(ok && written == size);
}

bool Exists(const std::wstring& path) {
    return GetFileAttributesW(iris::ToApiPath(path).c_str()) != INVALID_FILE_ATTRIBUTES;
}

// Compression is FreeView's opt-in and off by default, as in the menu.
iris::FileResult Convert(const std::wstring& path, Format format, bool compress = false) {
    return iris::ConvertFile(path, format, compress);
}

void CheckPixel(const Pixels& p, UINT x, UINT y, Bgra expected, int tolerance) {
    const Bgra actual = p.At(x, y);
    if (Near(actual, expected, tolerance)) return;
    throw Failure{"pixel (" + std::to_string(x) + ", " + std::to_string(y) + ") is BGRA " +
                  std::to_string(actual.b) + "," + std::to_string(actual.g) + "," + std::to_string(actual.r) + "," +
                  std::to_string(actual.a) + ", expected " + std::to_string(expected.b) + "," +
                  std::to_string(expected.g) + "," + std::to_string(expected.r) + "," + std::to_string(expected.a)};
}

void CheckQuadrants(const Pixels& p, Bgra topLeft, Bgra topRight, Bgra bottomLeft, Bgra bottomRight,
                    int tolerance = 12) {
    const UINT x0 = p.width / 4, x1 = p.width * 3 / 4, y0 = p.height / 4, y1 = p.height * 3 / 4;
    CheckPixel(p, x0, y0, topLeft, tolerance);
    CheckPixel(p, x1, y0, topRight, tolerance);
    CheckPixel(p, x0, y1, bottomLeft, tolerance);
    CheckPixel(p, x1, y1, bottomRight, tolerance);
}

// Converts a quadrant image saved as `from` into `to` and checks the result.
Pixels RoundTrip(const TempDir& dir, Format from, Format to, bool alpha, bool compress = false) {
    const std::wstring source = dir / (std::wstring(L"source") + iris::FormatExtension(from));
    SaveImage(Quadrants(64, 48, alpha).Get(), from, source);
    const iris::FileResult result = Convert(source, to, compress);
    CHECK(result.outcome == Outcome::Converted);
    CHECK(result.outputPath == dir / (std::wstring(L"source") + iris::FormatExtension(to)));
    Pixels pixels = Load(result.outputPath);
    CHECK(pixels.width == 64 && pixels.height == 48);
    return pixels;
}

// --- Conversion tests ------------------------------------------------------

TEST(PngToJpeg) {
    TempDir dir;
    const Pixels p = RoundTrip(dir, Format::Png, Format::Jpeg, false);
    CHECK(p.container == GUID_ContainerFormatJpeg);
    CheckQuadrants(p, kRed, kGreen, kBlue, kYellow, 24);
}

TEST(JpegToPng) {
    TempDir dir;
    const Pixels p = RoundTrip(dir, Format::Jpeg, Format::Png, false);
    CHECK(p.container == GUID_ContainerFormatPng);
    CheckQuadrants(p, kRed, kGreen, kBlue, kYellow, 24);
}

TEST(PngToWebPKeepsAlpha) {
    TempDir dir;
    const Pixels p = RoundTrip(dir, Format::Png, Format::WebP, true);
    CHECK(p.container == GUID_ContainerFormatWebp);
    CheckQuadrants(p, kRed, kGreen, kBlue, kClear, 16);
}

TEST(WebPToPng) {
    TempDir dir;
    const Pixels p = RoundTrip(dir, Format::WebP, Format::Png, true);
    CHECK(p.container == GUID_ContainerFormatPng);
    CheckQuadrants(p, kRed, kGreen, kBlue, kClear, 16);
}

TEST(PngToBmpKeepsAlpha) {
    TempDir dir;
    const Pixels p = RoundTrip(dir, Format::Png, Format::Bmp, true);
    CHECK(p.container == GUID_ContainerFormatBmp);
    CheckQuadrants(p, kRed, kGreen, kBlue, kClear, 0);
}

TEST(TiffEncodeAndDecode) {
    TempDir dir;
    const Pixels tiff = RoundTrip(dir, Format::Png, Format::Tiff, true);
    CHECK(tiff.container == GUID_ContainerFormatTiff);
    CheckQuadrants(tiff, kRed, kGreen, kBlue, kClear, 0);
    const iris::FileResult back = Convert(dir / L"source.tiff", Format::Png);
    CHECK(back.outcome == Outcome::Converted);
    CHECK(back.outputPath == dir / L"source (1).png");
    CheckQuadrants(Load(back.outputPath), kRed, kGreen, kBlue, kClear, 0);
}

TEST(GifKeepsTransparency) {
    TempDir dir;
    const Pixels p = RoundTrip(dir, Format::Png, Format::Gif, true);
    CHECK(p.container == GUID_ContainerFormatGif);
    CheckQuadrants(p, kRed, kGreen, kBlue, kClear, 8);
}

TEST(AnimatedGifUsesFirstFrame) {
    TempDir dir;
    const std::wstring path = dir / L"animated.gif";
    {
        ComPtr<IWICImagingFactory> factory = Factory();
        ComPtr<IStream> stream;
        ComPtr<IWICBitmapEncoder> encoder;
        CHECK_HR(SHCreateStreamOnFileEx(path.c_str(), STGM_WRITE | STGM_CREATE, 0, TRUE, nullptr, &stream));
        CHECK_HR(factory->CreateEncoder(GUID_ContainerFormatGif, nullptr, &encoder));
        CHECK_HR(encoder->Initialize(stream.Get(), WICBitmapEncoderNoCache));
        for (Bgra color : {kRed, kBlue}) {
            ComPtr<IWICBitmapFrameEncode> frame;
            CHECK_HR(encoder->CreateNewFrame(&frame, nullptr));
            CHECK_HR(frame->Initialize(nullptr));
            CHECK_HR(frame->SetSize(16, 16));
            WICPixelFormatGUID format = GUID_WICPixelFormat8bppIndexed;
            CHECK_HR(frame->SetPixelFormat(&format));
            ComPtr<IWICPalette> palette;
            CHECK_HR(factory->CreatePalette(&palette));
            CHECK_HR(palette->InitializePredefined(WICBitmapPaletteTypeFixedHalftone256, FALSE));
            CHECK_HR(frame->SetPalette(palette.Get()));
            ComPtr<IWICFormatConverter> converter;
            CHECK_HR(factory->CreateFormatConverter(&converter));
            CHECK_HR(converter->Initialize(MakeBitmap(16, 16, [=](UINT, UINT) { return color; }).Get(), format,
                                           WICBitmapDitherTypeNone, palette.Get(), 0, WICBitmapPaletteTypeFixedHalftone256));
            CHECK_HR(frame->WriteSource(converter.Get(), nullptr));
            CHECK_HR(frame->Commit());
        }
        CHECK_HR(encoder->Commit());
    }
    const iris::FileResult result = Convert(path, Format::Png);
    CHECK(result.outcome == Outcome::Converted);
    const Pixels p = Load(result.outputPath);
    CHECK(p.width == 16 && p.height == 16);
    CHECK(Near(p.At(8, 8), kRed, 40));
}

void CheckMultiSizeIcon(bool compress) {
    TempDir dir;
    const std::wstring source = dir / L"logo.png";
    SaveImage(Quadrants(300, 200, true).Get(), Format::Png, source);
    const iris::FileResult result = Convert(source, Format::Ico, compress);
    CHECK(result.outcome == Outcome::Converted);

    const std::vector<BYTE> bytes = ReadBytes(result.outputPath);
    CHECK(bytes.size() > 6);
    const WORD reserved = *reinterpret_cast<const WORD*>(&bytes[0]);
    const WORD type = *reinterpret_cast<const WORD*>(&bytes[2]);
    const WORD count = *reinterpret_cast<const WORD*>(&bytes[4]);
    CHECK(reserved == 0 && type == 1 && count == 7);
    const UINT expected[] = {16, 24, 32, 48, 64, 128, 256};
    for (WORD i = 0; i < count; ++i) {
        const BYTE* entry = &bytes[6 + i * 16];
        const UINT size = entry[0] == 0 ? 256 : entry[0];
        const DWORD length = *reinterpret_cast<const DWORD*>(entry + 8);
        const DWORD offset = *reinterpret_cast<const DWORD*>(entry + 12);
        CHECK(size == expected[i] && entry[1] == entry[0]);
        CHECK(length > 25 && offset + length <= bytes.size());
        CHECK(bytes[offset + 24] == 8 && bytes[offset + 25] == 6);
        CHECK(std::memcmp(&bytes[offset], "\x89PNG", 4) == 0);
    }

    // Windows' own icon decoder must read every entry.
    ComPtr<IWICImagingFactory> factory = Factory();
    ComPtr<IWICBitmapDecoder> decoder;
    CHECK_HR(factory->CreateDecoderFromFilename(result.outputPath.c_str(), nullptr, GENERIC_READ,
                                                WICDecodeMetadataCacheOnDemand, &decoder));
    UINT frames = 0;
    CHECK_HR(decoder->GetFrameCount(&frames));
    CHECK(frames == 7);
    const Pixels largest = Load(result.outputPath);  // Iris decodes the largest entry.
    CHECK(largest.width == 256 && largest.height == 256);
    CHECK(largest.At(128, 10).a == 0);  // Letterbox padding is transparent.
    CHECK(Near(largest.At(70, 100), kRed, 16));
}

TEST(IcoIsValidMultiSizeIcon) { CheckMultiSizeIcon(false); }

TEST(CompressedIcoKeepsRgbaAtEverySize) { CheckMultiSizeIcon(true); }

TEST(SmallImageToIcoIsNotUpscaled) {
    TempDir dir;
    const std::wstring source = dir / L"tiny.png";
    SaveImage(Quadrants(20, 20).Get(), Format::Png, source);
    const iris::FileResult result = Convert(source, Format::Ico);
    CHECK(result.outcome == Outcome::Converted);
    const std::vector<BYTE> bytes = ReadBytes(result.outputPath);
    CHECK(*reinterpret_cast<const WORD*>(&bytes[4]) == 1);  // Only 16x16.
}

TEST(JpegFlattensTransparencyOnWhite) {
    TempDir dir;
    const Pixels p = RoundTrip(dir, Format::Png, Format::Jpeg, true);
    CheckQuadrants(p, kRed, kGreen, kBlue, kWhite, 24);
}

TEST(ExifOrientationIsApplied) {
    // Where a stored pixel (x, y) is displayed for each EXIF orientation.
    auto display = [](UINT o, int x, int y, int w, int h) -> std::pair<int, int> {
        switch (o) {
            case 2: return {w - 1 - x, y};
            case 3: return {w - 1 - x, h - 1 - y};
            case 4: return {x, h - 1 - y};
            case 5: return {y, x};
            case 6: return {h - 1 - y, x};
            case 7: return {h - 1 - y, w - 1 - x};
            case 8: return {y, w - 1 - x};
            default: return {x, y};
        }
    };
    const int w = 64, h = 32;
    const ComPtr<IWICBitmap> stored = Quadrants(w, h);
    for (UINT orientation = 1; orientation <= 8; ++orientation) {
        TempDir dir;
        const std::wstring source = dir / L"photo.jpg";
        SaveWithWic(stored.Get(), GUID_ContainerFormatJpeg, source, orientation);
        const iris::FileResult result = Convert(source, Format::Png);
        CHECK(result.outcome == Outcome::Converted);
        const Pixels p = Load(result.outputPath);
        const bool swapped = orientation >= 5;
        CHECK(p.width == UINT(swapped ? h : w) && p.height == UINT(swapped ? w : h));
        const std::pair<int, int> samples[] = {{w / 4, h / 4}, {w * 3 / 4, h / 4}, {w / 4, h * 3 / 4}, {w * 3 / 4, h * 3 / 4}};
        const Bgra colors[] = {kRed, kGreen, kBlue, kYellow};
        for (int i = 0; i < 4; ++i) {
            const auto [x, y] = display(orientation, samples[i].first, samples[i].second, w, h);
            if (!Near(p.At(x, y), colors[i], 40)) {
                throw Failure{"orientation " + std::to_string(orientation) + ", quadrant " + std::to_string(i)};
            }
        }
    }
}

TEST(OddDimensionsArePreserved) {
    TempDir dir;
    const std::wstring source = dir / L"odd.png";
    SaveImage(Quadrants(1, 999).Get(), Format::Png, source);
    for (Format format : iris::kAllFormats) {
        if (format == Format::Png || format == Format::Ico) continue;
        const iris::FileResult result = Convert(source, format);
        CHECK(result.outcome == Outcome::Converted);
        const Pixels p = Load(result.outputPath);
        CHECK(p.width == 1 && p.height == 999);
    }
}

TEST(CorruptImageFailsCleanly) {
    TempDir dir;
    const std::wstring good = dir / L"good.png";
    SaveImage(Quadrants(64, 64).Get(), Format::Png, good);
    std::vector<BYTE> bytes = ReadBytes(good);
    bytes.resize(bytes.size() / 2);
    WriteBytes(dir / L"truncated.png", bytes.data(), bytes.size());
    std::vector<BYTE> noise(4096);
    for (size_t i = 0; i < noise.size(); ++i) noise[i] = static_cast<BYTE>(i * 7919 + 13);
    std::memcpy(noise.data(), "\x89PNG\r\n\x1a\n", 8);
    WriteBytes(dir / L"garbage.png", noise.data(), noise.size());
    const char riff[] = "RIFF\x10\0\0\0WEBPVP8 \x04\0\0\0abcd";
    WriteBytes(dir / L"broken.webp", riff, sizeof(riff) - 1);

    // Unreadable data must fail with a message and leave nothing behind.
    for (const wchar_t* name : {L"garbage.png", L"broken.webp"}) {
        for (Format format : {Format::Jpeg, Format::WebP, Format::Ico}) {
            const iris::FileResult result = Convert(dir / name, format);
            CHECK(result.outcome == Outcome::Failed);
            CHECK(!iris::DescribeError(result.error).empty());
        }
    }
    // Like other Windows viewers, WIC renders a truncated PNG with its missing
    // rows blank. Either outcome is fine as long as it is safe and complete.
    const iris::FileResult truncated = Convert(dir / L"truncated.png", Format::Bmp);
    if (truncated.outcome == Outcome::Converted) {
        CHECK(Load(truncated.outputPath).height == 64);
        CHECK(DeleteFileW(truncated.outputPath.c_str()));
    }
    CHECK(dir.Files().size() == 4);  // Nothing new, no temporary files left.
}

TEST(UnsupportedFileFails) {
    TempDir dir;
    const char text[] = "This is not an image.";
    WriteBytes(dir / L"notes.png", text, sizeof(text) - 1);
    WriteBytes(dir / L"empty.jpg", "", 0);
    const iris::FileResult result = Convert(dir / L"notes.png", Format::Jpeg);
    CHECK(result.outcome == Outcome::Failed);
    CHECK(iris::DescribeError(result.error) == (PRIMARYLANGID(GetUserDefaultUILanguage()) == LANG_CHINESE
        ? L"不支持此图片格式" : L"The file is not a supported image"));
    CHECK(Convert(dir / L"empty.jpg", Format::Png).outcome == Outcome::Failed);
    CHECK(Convert(dir / L"missing.png", Format::Jpeg).outcome == Outcome::Failed);
    CHECK(dir.Files().size() == 2);
}

TEST(SameFormatIsSkippedWithoutCompression) {
    TempDir dir;
    const std::wstring source = dir / L"photo.bmp";
    SaveImage(Quadrants(8, 8).Get(), Format::Bmp, source);
    CHECK(Convert(source, Format::Bmp, true).outcome == Outcome::AlreadyInFormat);
    CHECK(dir.Files().size() == 1);
}

TEST(SamePngIsSkippedWhenCompressionIsOff) {
    TempDir dir;
    const std::wstring source = dir / L"flat.png";
    SaveWithWic(Quadrants(256, 256).Get(), GUID_ContainerFormatPng, source);
    CHECK(Convert(source, Format::Png).outcome == Outcome::AlreadyInFormat);
    CHECK(dir.Files().size() == 1);
}

TEST(JpegWithoutCompressionStaysBaselineWic) {
    TempDir dir;
    const std::wstring source = dir / L"photo.png";
    SaveImage(Quadrants(64, 64).Get(), Format::Png, source);
    const iris::FileResult result = Convert(source, Format::Jpeg);
    CHECK(result.outcome == Outcome::Converted);
    const std::vector<BYTE> bytes = ReadBytes(result.outputPath);
    bool progressive = false;  // jpegli writes SOF2; Iris' WIC encoder writes baseline SOF0.
    for (size_t i = 0; i + 1 < bytes.size(); ++i) progressive = progressive || (bytes[i] == 0xFF && bytes[i + 1] == 0xC2);
    CHECK(!progressive);
}

TEST(SamePngIsCompressedOnce) {
    TempDir dir;
    const std::wstring source = dir / L"flat.png";
    SaveWithWic(Quadrants(256, 256).Get(), GUID_ContainerFormatPng, source);
    const auto original = ReadBytes(source);
    const iris::FileResult result = Convert(source, Format::Png, true);
    CHECK(result.outcome == Outcome::Converted);
    CHECK(ReadBytes(source) == original);
    CHECK(result.outputPath == dir / L"flat (1).png");
    CHECK(ReadBytes(result.outputPath).size() < ReadBytes(source).size());
    CheckQuadrants(Load(result.outputPath), kRed, kGreen, kBlue, kYellow, 0);
    // Compressing the result again cannot make it smaller, so nothing is written.
    CHECK(Convert(result.outputPath, Format::Png, true).outcome == Outcome::NotSmaller);
    CHECK(dir.Files().size() == 2);
}

// Many repeated colors, just over a 256-entry palette. A lossy encoder
// could shrink this image further, but every shade must survive.
TEST(CompressedGraphicKeepsMoreThan256Colors) {
    TempDir dir;
    const std::wstring source = dir / L"line art.bmp";
    const auto shade = [](UINT x, UINT y) {
        return Bgra{static_cast<BYTE>(x), static_cast<BYTE>(y % 2), 93, 255};
    };
    SaveImage(MakeBitmap(256, 256, shade).Get(), Format::Bmp, source);
    const auto result = Convert(source, Format::Png, true);
    CHECK(result.outcome == Outcome::Converted);
    const Pixels decoded = Load(result.outputPath);
    for (UINT x = 0; x < 256; ++x) {
        for (UINT y = 0; y < 2; ++y) CheckPixel(decoded, x, y, shade(x, y), 0);
    }
}

TEST(CompressedPngKeepsTransparency) {
    TempDir dir;
    const Pixels p = RoundTrip(dir, Format::Bmp, Format::Png, true, true);
    CHECK(p.At(48, 36).a == 0);
    CHECK(Near(p.At(16, 12), kRed, 0));
    CHECK(Near(p.At(48, 12), kGreen, 0));
}

TEST(JpegUsesProgressiveJpegliScans) {
    TempDir dir;
    const std::wstring source = dir / L"photo.png";
    SaveImage(Quadrants(64, 64).Get(), Format::Png, source);
    const iris::FileResult result = Convert(source, Format::Jpeg, true);
    CHECK(result.outcome == Outcome::Converted);
    const std::vector<BYTE> bytes = ReadBytes(result.outputPath);
    bool progressive = false;  // SOF2 marker; the WIC encoder only writes baseline SOF0.
    for (size_t i = 0; i + 1 < bytes.size(); ++i) progressive = progressive || (bytes[i] == 0xFF && bytes[i + 1] == 0xC2);
    CHECK(progressive);
    CheckQuadrants(Load(result.outputPath), kRed, kGreen, kBlue, kYellow, 24);
}

bool HasChunk(const std::vector<BYTE>& bytes, const char (&tag)[5]) {
    return std::search(bytes.begin(), bytes.end(), tag, tag + 4) != bytes.end();
}

// PNG color type, byte 25 of the IHDR chunk; 3 means a palette.
BYTE PngColorType(const std::vector<BYTE>& png) { return png.size() > 25 ? png[25] : 0; }

// Every pixel a different color, like a photo.
Bgra PhotoLike(UINT x, UINT y) { return Bgra{static_cast<BYTE>(x * 7 + y), static_cast<BYTE>(y), static_cast<BYTE>(x), 255}; }

// A graphic (few distinct colors) may become an exact palette PNG and is also
// tried as lossless WebP, which is exact and smaller here. Without
// compression WebP stays lossy, as before.
TEST(CompressedGraphicUsesPaletteAndLosslessWebP) {
    TempDir dir;
    const std::wstring source = dir / L"flat.bmp";
    SaveImage(Quadrants(256, 256).Get(), Format::Bmp, source);
    const iris::FileResult png = Convert(source, Format::Png, true);
    CHECK(png.outcome == Outcome::Converted);
    CHECK(PngColorType(ReadBytes(png.outputPath)) == 3);
    CheckQuadrants(Load(png.outputPath), kRed, kGreen, kBlue, kYellow, 0);

    const iris::FileResult plain = Convert(source, Format::WebP);
    const iris::FileResult compressed = Convert(source, Format::WebP, true);
    CHECK(plain.outcome == Outcome::Converted && compressed.outcome == Outcome::Converted);
    const std::vector<BYTE> plainBytes = ReadBytes(plain.outputPath);
    const std::vector<BYTE> compressedBytes = ReadBytes(compressed.outputPath);
    CHECK(!HasChunk(plainBytes, "VP8L") && HasChunk(compressedBytes, "VP8L"));
    CHECK(compressedBytes.size() < plainBytes.size());
    CheckQuadrants(Load(compressed.outputPath), kRed, kGreen, kBlue, kYellow, 0);
}

// A photo stays full color and lossless in PNG, since a palette would dither
// it, and stays lossy in WebP, where lossless would be several times larger.
TEST(CompressedPhotoKeepsFullColorPng) {
    TempDir dir;
    const std::wstring source = dir / L"photo.bmp";
    SaveImage(MakeBitmap(256, 256, PhotoLike).Get(), Format::Bmp, source);
    const iris::FileResult png = Convert(source, Format::Png, true);
    CHECK(png.outcome == Outcome::Converted);
    CHECK(PngColorType(ReadBytes(png.outputPath)) != 3);
    const Pixels p = Load(png.outputPath);
    for (UINT y = 0; y < 256; y += 17) {
        for (UINT x = 0; x < 256; x += 13) CheckPixel(p, x, y, PhotoLike(x, y), 0);
    }
    const iris::FileResult webp = Convert(source, Format::WebP, true);
    CHECK(webp.outcome == Outcome::Converted);
    CHECK(!HasChunk(ReadBytes(webp.outputPath), "VP8L"));
}

TEST(SixteenBitImageStaysLosslessInPng) {
    TempDir dir;
    constexpr UINT kSize = 8;
    std::vector<USHORT> data(kSize * kSize * 4);
    for (size_t i = 0; i < data.size(); i += 4) {
        data[i] = 0x1234;
        data[i + 1] = 0x5678;
        data[i + 2] = 0x9ABC;
        data[i + 3] = 0xFFFF;
    }
    ComPtr<IWICBitmap> bitmap;
    CHECK_HR(Factory()->CreateBitmapFromMemory(kSize, kSize, GUID_WICPixelFormat64bppRGBA, kSize * 8,
                                               static_cast<UINT>(data.size() * 2),
                                               reinterpret_cast<BYTE*>(data.data()), &bitmap));
    const std::wstring source = dir / L"deep.tiff";
    SaveWithWic(bitmap.Get(), GUID_ContainerFormatTiff, source, 0, GUID_WICPixelFormat64bppRGBA);
    const iris::FileResult result = Convert(source, Format::Png, true);
    CHECK(result.outcome == Outcome::Converted);

    ComPtr<IWICImagingFactory> factory = Factory();
    ComPtr<IWICBitmapDecoder> decoder;
    ComPtr<IWICBitmapFrameDecode> frame;
    ComPtr<IWICFormatConverter> converter;
    CHECK_HR(factory->CreateDecoderFromFilename(result.outputPath.c_str(), nullptr, GENERIC_READ,
                                                WICDecodeMetadataCacheOnDemand, &decoder));
    CHECK_HR(decoder->GetFrame(0, &frame));
    CHECK(ReadBytes(result.outputPath)[24] == 16);
    CHECK_HR(factory->CreateFormatConverter(&converter));
    CHECK_HR(converter->Initialize(frame.Get(), GUID_WICPixelFormat64bppRGBA, WICBitmapDitherTypeNone, nullptr, 0,
                                   WICBitmapPaletteTypeCustom));
    USHORT pixel[4] = {};
    const WICRect first{0, 0, 1, 1};
    CHECK_HR(converter->CopyPixels(&first, 8, sizeof(pixel), reinterpret_cast<BYTE*>(pixel)));
    CHECK(pixel[0] == 0x1234 && pixel[1] == 0x5678 && pixel[2] == 0x9ABC && pixel[3] == 0xFFFF);
}

TEST(OversizedWebPFailsWithoutLeftovers) {
    TempDir dir;
    const std::wstring source = dir / L"wide.png";
    SaveImage(MakeBitmap(17000, 1, [](UINT, UINT) { return kRed; }).Get(), Format::Png, source);
    const iris::FileResult result = Convert(source, Format::WebP);
    CHECK(result.outcome == Outcome::Failed && result.error == iris::kErrorTooLargeForWebP);
    CHECK(dir.Files().size() == 1);
}

TEST(HugeDimensionsAreRejected) {
    // A valid header announcing 60000 x 60000 pixels (3.6 gigapixels).
    TempDir dir;
    const BYTE header[] = {0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R',
                           0, 0, 0xEA, 0x60, 0, 0, 0xEA, 0x60, 8, 6, 0, 0, 0, 0, 0, 0, 0};
    WriteBytes(dir / L"bomb.png", header, sizeof(header));
    const iris::FileResult result = Convert(dir / L"bomb.png", Format::Jpeg);
    CHECK(result.outcome == Outcome::Failed);
    CHECK(dir.Files().size() == 1);
}

// --- File handling tests ---------------------------------------------------

TEST(UnicodeAndSpacesInNames) {
    TempDir dir;
    const std::wstring source = dir / L"Ph\x00f6to \x5199\x771f \x0444\x043e\x0442\x043e #1 & (copy) \xd83d\xdcf7.png";
    SaveImage(Quadrants(16, 16).Get(), Format::Png, source);
    const iris::FileResult result = Convert(source, Format::WebP);
    CHECK(result.outcome == Outcome::Converted);
    CHECK(result.outputPath == dir / L"Ph\x00f6to \x5199\x771f \x0444\x043e\x0442\x043e #1 & (copy) \xd83d\xdcf7.webp");
    CHECK(Exists(result.outputPath));
}

TEST(ExistingFilesAreNeverOverwritten) {
    TempDir dir;
    const std::wstring source = dir / L"photo.png";
    SaveImage(Quadrants(16, 16).Get(), Format::Png, source);
    const std::vector<BYTE> original = ReadBytes(source);
    const char existing[] = "keep me";
    WriteBytes(dir / L"photo.webp", existing, sizeof(existing));

    CHECK(Convert(source, Format::WebP).outputPath == dir / L"photo (1).webp");
    CHECK(Convert(source, Format::WebP).outputPath == dir / L"photo (2).webp");
    CHECK(ReadBytes(dir / L"photo.webp").size() == sizeof(existing));
    CHECK(ReadBytes(source) == original);
}

TEST(NamesWithoutOrWithExtraDots) {
    CHECK(iris::CandidateName(L"a.b\\photo", L".png", 0) == L"a.b\\photo.png");
    CHECK(iris::CandidateName(L"a\\my.photo.v2.jpg", L".webp", 3) == L"a\\my.photo.v2 (3).webp");
    CHECK(iris::CandidateName(L"a\\.hidden.png", L".jpg", 0) == L"a\\.hidden.jpg");
}

TEST(ConcurrentConversionsGetDistinctNames) {
    TempDir dir;
    const std::wstring source = dir / L"shared.png";
    SaveImage(Quadrants(256, 256).Get(), Format::Png, source);
    constexpr int kThreads = 8;
    std::vector<std::wstring> outputs(kThreads);
    std::vector<std::thread> threads;
    for (int i = 0; i < kThreads; ++i) {
        threads.emplace_back([&, i] {
            CoInitializeEx(nullptr, COINIT_MULTITHREADED);
            outputs[i] = iris::ConvertFile(source, Format::Jpeg, false).outputPath;
            CoUninitialize();
        });
    }
    for (std::thread& thread : threads) thread.join();
    for (int i = 0; i < kThreads; ++i) {
        CHECK(!outputs[i].empty());
        for (int j = 0; j < i; ++j) CHECK(outputs[i] != outputs[j]);
        CHECK(Load(outputs[i]).width == 256);
    }
    CHECK(dir.Files().size() == kThreads + 1);
}

TEST(ReadOnlyFolderFailsCleanly) {
    TempDir dir;
    const std::wstring source = dir / L"photo.png";
    SaveImage(Quadrants(16, 16).Get(), Format::Png, source);

    // Deny creating files in the folder, keep everything else allowed.
    PSECURITY_DESCRIPTOR descriptor = nullptr;
    CHECK(ConvertStringSecurityDescriptorToSecurityDescriptorW(L"D:P(D;;0x2;;;WD)(A;OICI;FA;;;WD)", SDDL_REVISION_1,
                                                                &descriptor, nullptr));
    CHECK(SetFileSecurityW(dir.path().c_str(), DACL_SECURITY_INFORMATION, descriptor));
    const iris::FileResult result = Convert(source, Format::Jpeg);
    PSECURITY_DESCRIPTOR open = nullptr;
    ConvertStringSecurityDescriptorToSecurityDescriptorW(L"D:P(A;OICI;FA;;;WD)", SDDL_REVISION_1, &open, nullptr);
    SetFileSecurityW(dir.path().c_str(), DACL_SECURITY_INFORMATION, open);
    LocalFree(descriptor);
    LocalFree(open);

    CHECK(result.outcome == Outcome::Failed);
    CHECK(result.error == E_ACCESSDENIED);
    CHECK(dir.Files().size() == 1);
}

TEST(LongPaths) {
    TempDir dir;
    std::wstring folder = dir.path();
    while (folder.size() < 300) {
        folder += L"\\a-rather-long-folder-name-for-testing";
        CHECK(CreateDirectoryW(iris::ToApiPath(folder).c_str(), nullptr));
    }
    const std::wstring source = folder + L"\\picture.png";
    SaveImage(Quadrants(16, 16).Get(), Format::Png, source);
    const iris::FileResult result = Convert(source, Format::Tiff);
    CHECK(result.outcome == Outcome::Converted);
    CHECK(result.outputPath.size() > MAX_PATH);
    CHECK(Load(result.outputPath).width == 16);
}

TEST(BatchContinuesAfterFailures) {
    TempDir dir;
    std::vector<std::wstring> paths;
    for (int i = 0; i < 12; ++i) {
        paths.push_back(dir / (L"image" + std::to_wstring(i) + L".png"));
        SaveImage(Quadrants(40 + i, 30).Get(), Format::Png, paths.back());
    }
    WriteBytes(dir / L"bad.png", "nope", 4);
    paths.insert(paths.begin() + 5, dir / L"bad.png");
    paths.push_back(dir / L"image3.png");  // Selected twice: gets its own name.

    const std::vector<iris::FileResult> results = iris::ConvertFiles(paths, Format::WebP, false);
    CHECK(results.size() == paths.size());
    int converted = 0;
    for (size_t i = 0; i < results.size(); ++i) {
        if (i == 5) {
            CHECK(results[i].outcome == Outcome::Failed);
        } else {
            CHECK(results[i].outcome == Outcome::Converted);
            ++converted;
        }
    }
    CHECK(converted == 13);
    CHECK(Exists(dir / L"image3 (1).webp"));
    CHECK(dir.Files().size() == 13 + 13);
}

// --- End-to-end tests with Iris.exe ----------------------------------------

DWORD RunWorker(const std::wstring& arguments) {
    std::wstring commandLine = L"\"" + g_worker + L"\" " + arguments;
    STARTUPINFOW startup{sizeof(startup)};
    PROCESS_INFORMATION process{};
    CHECK(CreateProcessW(g_worker.c_str(), commandLine.data(), nullptr, nullptr, FALSE, 0, nullptr, nullptr,
                         &startup, &process));
    WaitForSingleObject(process.hProcess, 60000);
    DWORD exitCode = 0;
    GetExitCodeProcess(process.hProcess, &exitCode);
    CloseHandle(process.hThread);
    CloseHandle(process.hProcess);
    return exitCode;
}

TEST(WorkerConvertsArguments) {
    if (g_worker.empty()) return;
    TempDir dir;
    SaveImage(Quadrants(32, 32).Get(), Format::Png, dir / L"a b.png");
    SaveImage(Quadrants(32, 32).Get(), Format::Png, dir / L"c.png");
    CHECK(RunWorker(L"convert jpg \"" + (dir / L"a b.png") + L"\" \"" + (dir / L"c.png") + L"\"") == 0);
    CHECK(Exists(dir / L"a b.jpg") && Exists(dir / L"c.jpg"));
}

TEST(WorkerReadsAndDeletesListFile) {
    if (g_worker.empty()) return;
    TempDir dir;
    std::wstring list;
    for (int i = 0; i < 3; ++i) {
        const std::wstring path = dir / (L"list" + std::to_wstring(i) + L".png");
        SaveImage(Quadrants(16, 16).Get(), Format::Png, path);
        list += path + L"\r\n";
    }
    TempDir listDir;
    const std::wstring listPath = listDir / L"selection.txt";
    WriteBytes(listPath, list.data(), list.size() * sizeof(wchar_t));
    CHECK(RunWorker(L"convert bmp --list \"" + listPath + L"\"") == 0);
    for (int i = 0; i < 3; ++i) CHECK(Exists(dir / (L"list" + std::to_wstring(i) + L".bmp")));
    CHECK(!Exists(listPath));
}

TEST(WorkerRejectsBadArguments) {
    if (g_worker.empty()) return;
    CHECK(RunWorker(L"") == 2);
    CHECK(RunWorker(L"convert avif x.png") == 2);
    CHECK(RunWorker(L"delete png x.png") == 2);
    CHECK(RunWorker(L"convert png --compress") == 2);
}

TEST(WorkerCompressesWithFlag) {
    if (g_worker.empty()) return;
    TempDir dir;
    SaveWithWic(Quadrants(256, 256).Get(), GUID_ContainerFormatPng, dir / L"flat.png");
    CHECK(RunWorker(L"convert png --compress \"" + (dir / L"flat.png") + L"\"") == 0);
    CHECK(Exists(dir / L"flat (1).png"));
    CHECK(ReadBytes(dir / L"flat (1).png").size() < ReadBytes(dir / L"flat.png").size());
}


// --- Shell extension tests (load the real IrisShell.dll) ------------------

constexpr CLSID kRootCommand = {0x74A1A8F3, 0x92CD, 0x4788, {0xA0, 0x5E, 0x5D, 0xA8, 0xDF, 0x5F, 0x56, 0x10}};

ComPtr<IExplorerCommand> LoadRootCommand() {
    if (g_packaged) {
        // Explicit opt-in: exercise Windows' registered packaged COM server,
        // without loading the development DLL or changing any registration.
        ComPtr<IExplorerCommand> root;
        CHECK_HR(CoCreateInstance(kRootCommand, nullptr, CLSCTX_LOCAL_SERVER, IID_PPV_ARGS(&root)));
        return root;
    }
    const std::wstring dll = g_worker.substr(0, g_worker.find_last_of(L'\\')) + L"\\FreeViewConvertShell.dll";
    const HMODULE module = LoadLibraryW(dll.c_str());
    CHECK(module != nullptr);
    using GetClassObject = HRESULT(STDAPICALLTYPE*)(REFCLSID, REFIID, void**);
    const auto getClassObject = reinterpret_cast<GetClassObject>(GetProcAddress(module, "DllGetClassObject"));
    CHECK(getClassObject != nullptr);
    ComPtr<IClassFactory> factory;
    CHECK_HR(getClassObject(kRootCommand, IID_PPV_ARGS(&factory)));
    ComPtr<IExplorerCommand> root;
    CHECK_HR(factory->CreateInstance(nullptr, IID_PPV_ARGS(&root)));
    return root;
}

ComPtr<IShellItemArray> ItemArray(const std::vector<std::wstring>& paths) {
    std::vector<PIDLIST_ABSOLUTE> ids;
    for (const std::wstring& path : paths) {
        PIDLIST_ABSOLUTE id = nullptr;
        CHECK_HR(SHParseDisplayName(path.c_str(), nullptr, &id, 0, nullptr));
        ids.push_back(id);
    }
    ComPtr<IShellItemArray> items;
    CHECK_HR(SHCreateShellItemArrayFromIDLists(static_cast<UINT>(ids.size()),
                                               const_cast<PCIDLIST_ABSOLUTE_ARRAY>(ids.data()), &items));
    for (PIDLIST_ABSOLUTE id : ids) CoTaskMemFree(id);
    return items;
}

std::vector<ComPtr<IExplorerCommand>> SubCommands(IExplorerCommand* root) {
    ComPtr<IEnumExplorerCommand> enumerator;
    CHECK_HR(root->EnumSubCommands(&enumerator));
    std::vector<ComPtr<IExplorerCommand>> commands;
    ComPtr<IExplorerCommand> command;
    while (enumerator->Next(1, &command, nullptr) == S_OK) commands.push_back(std::move(command));
    return commands;
}

std::wstring Title(IExplorerCommand* command) {
    PWSTR title = nullptr;
    CHECK_HR(command->GetTitle(nullptr, &title));
    std::wstring result = title;
    CoTaskMemFree(title);
    return result;
}

EXPCMDSTATE State(IExplorerCommand* command, IShellItemArray* items) {
    EXPCMDSTATE state{};
    CHECK_HR(command->GetState(items, FALSE, &state));
    return state;
}

// FreeView's compression switch, read by the menu DLL (shell_extension.cpp).
constexpr wchar_t kSettingsKey[] = L"Software\\FreeView\\ImageConversion";

// Sets the switch for one test and restores the user's own value afterwards,
// because the menu DLL only reads this fixed per-user key.
class CompressionSetting {
public:
    explicit CompressionSetting(bool on) {
        DWORD size = sizeof(previous_);
        had_ = RegGetValueW(HKEY_CURRENT_USER, kSettingsKey, L"Compress", RRF_RT_REG_DWORD, nullptr, &previous_,
                            &size) == ERROR_SUCCESS;
        CHECK(Write(on ? 1 : 0));
    }
    ~CompressionSetting() {
        if (had_) {
            Write(previous_);
        } else {
            RegDeleteKeyValueW(HKEY_CURRENT_USER, kSettingsKey, L"Compress");
        }
    }
    CompressionSetting(const CompressionSetting&) = delete;
    CompressionSetting& operator=(const CompressionSetting&) = delete;

private:
    static bool Write(DWORD value) {
        return RegSetKeyValueW(HKEY_CURRENT_USER, kSettingsKey, L"Compress", REG_DWORD, &value, sizeof(value)) ==
               ERROR_SUCCESS;
    }
    DWORD previous_ = 0;
    bool had_ = false;
};

TEST(ShellMenuStructure) {
    if (g_worker.empty()) return;
    const ComPtr<IExplorerCommand> root = LoadRootCommand();
    CHECK(Title(root.Get()) == (PRIMARYLANGID(GetUserDefaultUILanguage()) == LANG_CHINESE ? L"FreeView 格式转换" : L"FreeView Convert image"));
    EXPCMDFLAGS flags = 0;
    CHECK_HR(root->GetFlags(&flags));
    CHECK(flags & ECF_HASSUBCOMMANDS);
    const std::vector<ComPtr<IExplorerCommand>> commands = SubCommands(root.Get());
    const wchar_t* expected[] = {L"PNG", L"JPG", L"WebP", L"BMP", L"GIF", L"TIFF", L"ICO"};
    CHECK(commands.size() == 7);
    for (size_t i = 0; i < commands.size(); ++i) CHECK(Title(commands[i].Get()) == expected[i]);
}

std::wstring TitleFor(IExplorerCommand* command, IShellItemArray* items) {
    LPWSTR text = nullptr;
    CHECK_HR(command->GetTitle(items, &text));
    const std::wstring title = text;
    CoTaskMemFree(text);
    return title;
}

// With the switch off the menu keeps Iris' behavior: an entry for the format
// the whole selection already uses is hidden, and titles stay plain.
TEST(ShellHidesOwnFormatWithoutCompression) {
    if (g_worker.empty()) return;
    TempDir dir;
    for (const wchar_t* name : {L"a.png", L"b.PNG", L"c.jpeg"}) {
        SaveImage(Quadrants(8, 8).Get(), name[2] == L'j' ? Format::Jpeg : Format::Png, dir / name);
    }
    const CompressionSetting off(false);
    const std::vector<ComPtr<IExplorerCommand>> commands = SubCommands(LoadRootCommand().Get());
    const ComPtr<IShellItemArray> pngs = ItemArray({dir / L"a.png", dir / L"b.PNG"});
    const ComPtr<IShellItemArray> mixed = ItemArray({dir / L"a.png", dir / L"c.jpeg"});
    const ComPtr<IShellItemArray> jpeg = ItemArray({dir / L"c.jpeg"});
    CHECK(State(commands[0].Get(), pngs.Get()) == ECS_HIDDEN);   // PNG
    CHECK(TitleFor(commands[0].Get(), pngs.Get()) == L"PNG");
    CHECK(State(commands[1].Get(), pngs.Get()) == ECS_ENABLED);  // JPG
    CHECK(State(commands[0].Get(), mixed.Get()) == ECS_ENABLED);
    CHECK(State(commands[1].Get(), mixed.Get()) == ECS_ENABLED);
    CHECK(State(commands[1].Get(), jpeg.Get()) == ECS_HIDDEN);   // .jpeg counts as JPG
}

TEST(ShellOffersCompressionForOwnFormat) {
    if (g_worker.empty()) return;
    TempDir dir;
    for (const wchar_t* name : {L"a.png", L"b.PNG", L"c.jpeg", L"d.bmp", L"e.apng"}) {
        const Format format = name[2] == L'j' ? Format::Jpeg : name[2] == L'b' ? Format::Bmp : Format::Png;
        SaveImage(Quadrants(8, 8).Get(), format, dir / name);
    }
    const CompressionSetting on(true);
    const std::vector<ComPtr<IExplorerCommand>> commands = SubCommands(LoadRootCommand().Get());
    const ComPtr<IShellItemArray> pngs = ItemArray({dir / L"a.png", dir / L"b.PNG", dir / L"e.apng"});
    const ComPtr<IShellItemArray> mixed = ItemArray({dir / L"a.png", dir / L"c.jpeg"});
    const ComPtr<IShellItemArray> jpeg = ItemArray({dir / L"c.jpeg"});
    const ComPtr<IShellItemArray> bmp = ItemArray({dir / L"d.bmp"});
    const bool zh = PRIMARYLANGID(GetUserDefaultUILanguage()) == LANG_CHINESE;
    CHECK(State(commands[0].Get(), pngs.Get()) == ECS_ENABLED);  // PNG: compress
    CHECK(TitleFor(commands[0].Get(), pngs.Get()) == (zh ? L"压缩 PNG" : L"Compress PNG"));
    CHECK(State(commands[1].Get(), pngs.Get()) == ECS_ENABLED);  // JPG
    CHECK(TitleFor(commands[1].Get(), pngs.Get()) == L"JPG");
    CHECK(State(commands[0].Get(), mixed.Get()) == ECS_ENABLED);
    CHECK(TitleFor(commands[0].Get(), mixed.Get()) == L"PNG");
    CHECK(State(commands[1].Get(), mixed.Get()) == ECS_ENABLED);
    CHECK(State(commands[1].Get(), jpeg.Get()) == ECS_ENABLED);  // .jpeg counts as JPG
    CHECK(TitleFor(commands[1].Get(), jpeg.Get()) == (zh ? L"压缩 JPG" : L"Compress JPG"));
    CHECK(State(commands[3].Get(), bmp.Get()) == ECS_HIDDEN);    // BMP is never recompressed
}

// Compressing is what the user picks every time, so with the switch on the
// selection's own format moves to the top; otherwise the order stays.
TEST(ShellPutsCompressionFirst) {
    if (g_worker.empty()) return;
    TempDir dir;
    SaveImage(Quadrants(8, 8).Get(), Format::Jpeg, dir / L"a.jpg");
    SaveImage(Quadrants(8, 8).Get(), Format::Png, dir / L"b.png");
    SaveImage(Quadrants(8, 8).Get(), Format::Bmp, dir / L"c.bmp");
    const bool zh = PRIMARYLANGID(GetUserDefaultUILanguage()) == LANG_CHINESE;
    const auto titles = [&](bool on, const std::vector<std::wstring>& paths) {
        const CompressionSetting setting(on);
        const ComPtr<IExplorerCommand> root = LoadRootCommand();
        const ComPtr<IShellItemArray> items = ItemArray(paths);
        State(root.Get(), items.Get());  // What Explorer asks before expanding the menu.
        std::vector<std::wstring> result;
        for (const ComPtr<IExplorerCommand>& command : SubCommands(root.Get())) result.push_back(TitleFor(command.Get(), items.Get()));
        return result;
    };
    const std::vector<std::wstring> jpeg = titles(true, {dir / L"a.jpg"});
    CHECK(jpeg.size() == 7 && jpeg[0] == (zh ? L"压缩 JPG" : L"Compress JPG") && jpeg[1] == L"PNG" && jpeg[2] == L"WebP");
    const std::vector<std::wstring> plain[] = {titles(false, {dir / L"a.jpg"}), titles(true, {dir / L"a.jpg", dir / L"b.png"}),
                                               titles(true, {dir / L"c.bmp"})};
    for (const std::vector<std::wstring>& list : plain) CHECK(list.size() == 7 && list[0] == L"PNG" && list[1] == L"JPG");
}

TEST(ShellMenuIsFastForLargeSelections) {
    if (g_worker.empty()) return;
    TempDir dir;
    std::vector<std::wstring> paths;
    const std::vector<BYTE> png = [&] {
        SaveImage(Quadrants(8, 8).Get(), Format::Png, dir / L"seed.png");
        return ReadBytes(dir / L"seed.png");
    }();
    for (int i = 0; i < 500; ++i) {
        paths.push_back(dir / (L"many" + std::to_wstring(i) + L".png"));
        WriteBytes(paths.back(), png.data(), png.size());
    }
    const ComPtr<IShellItemArray> items = ItemArray(paths);
    const ComPtr<IExplorerCommand> root = LoadRootCommand();
    LARGE_INTEGER frequency, start, end;
    QueryPerformanceFrequency(&frequency);
    QueryPerformanceCounter(&start);
    const std::vector<ComPtr<IExplorerCommand>> commands = SubCommands(root.Get());
    for (const ComPtr<IExplorerCommand>& command : commands) State(command.Get(), items.Get());
    QueryPerformanceCounter(&end);
    const double ms = (end.QuadPart - start.QuadPart) * 1000.0 / frequency.QuadPart;
    std::printf("         menu for 500 selected files built in %.2f ms\n", ms);
    CHECK(ms < 250);
}

TEST(ShellInvokeStartsWorker) {
    if (g_worker.empty()) return;
    TempDir dir;
    SaveImage(Quadrants(16, 16).Get(), Format::Png, dir / L"menu one.png");
    SaveImage(Quadrants(16, 16).Get(), Format::Png, dir / L"menu two.png");
    const std::vector<ComPtr<IExplorerCommand>> commands = SubCommands(LoadRootCommand().Get());
    CHECK_HR(commands[2]->Invoke(ItemArray({dir / L"menu one.png", dir / L"menu two.png"}).Get(), nullptr));  // WebP
    for (int i = 0; i < 200 && !(Exists(dir / L"menu one.webp") && Exists(dir / L"menu two.webp")); ++i) Sleep(50);
    CHECK(Exists(dir / L"menu one.webp") && Exists(dir / L"menu two.webp"));
    Sleep(200);  // Let the worker exit before the folder is removed.
}

}  // namespace

int wmain(int argc, wchar_t** argv) {
    if (argc > 1) g_worker = argv[1];
    if (argc > 2) g_packaged = lstrcmpW(argv[2], L"--packaged") == 0;
    if (FAILED(CoInitializeEx(nullptr, COINIT_MULTITHREADED))) return 1;

    int failed = 0;
    for (const TestCase& test : Registry()) {
        const ULONGLONG start = GetTickCount64();
        try {
            test.body();
            std::printf("[ PASS ] %s (%llu ms)\n", test.name, GetTickCount64() - start);
        } catch (const Failure& failure) {
            ++failed;
            std::printf("[ FAIL ] %s\n         %s\n", test.name, failure.message.c_str());
        }
    }
    std::printf("\n%zu tests, %d failed\n", Registry().size(), failed);
    CoUninitialize();
    return failed == 0 ? 0 : 1;
}
