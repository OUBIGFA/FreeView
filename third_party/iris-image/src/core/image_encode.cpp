// Encoding: WIC for PNG, JPEG, BMP, GIF and TIFF; libwebp for WebP (WIC has no
// WebP encoder); ICO is written here as a multi-size icon with PNG entries.
// FreeView's optional compression switches JPEG to mozjpeg and PNG to
// libimagequant + oxipng (Rust, png_compress.h), raises libwebp's effort and
// optimizes the ICO entries with oxipng.

#include <shlwapi.h>
#include <webp/encode.h>
#include <webp/mux.h>

#include <algorithm>
#include <cmath>
#include <csetjmp>
#include <cstdio>
#include <cstdlib>
#include <cstring>

// jpeglib.h needs FILE and size_t declared first.
#include <jpeglib.h>
#include <jerror.h>

#include "errors.h"
#include "image.h"
#include "png_compress.h"

using Microsoft::WRL::ComPtr;

namespace iris {
namespace {

// Without compression: Iris' original settings, WIC JPEG at 0.90 and libwebp
// at quality 90 with its default effort.
constexpr float kPlainJpegQuality = 0.90f;
constexpr float kPlainWebPQuality = 90.0f;
// With compression, lossy quality 0-100.
// Measured on photos, line art and UI screenshots: mozjpeg tuned for PSNR at
// 80 and libwebp method 6 at 88 keep the old PSNR within about 1 dB while
// most files get 5-45% smaller.
constexpr int kJpegQuality = 80;
constexpr float kWebPQuality = 88.0f;
// libwebp effort 0-6: 6 tries the most encoding choices for the smallest file.
constexpr int kWebPMethod = 6;
// mozjpeg reads the image in strips of this many rows.
constexpr UINT kJpegStripRows = 16;
constexpr int kWebPMaxDimension = 16383;
constexpr UINT kIconSizes[] = {16, 24, 32, 48, 64, 128, 256};

struct FrameSettings {
    GUID container;
    WICPixelFormatGUID pixelFormat;
    const wchar_t* optionName = nullptr;  // One encoder option is all any format needs.
    VARIANT optionValue{};
    bool embedProfile = false;
    IWICPalette* palette = nullptr;
    int transparentIndex = -1;  // GIF only.
};

HRESULT ConvertPixels(IWICImagingFactory* factory, IWICBitmapSource* source,
                      REFWICPixelFormatGUID format, ComPtr<IWICBitmapSource>& result) {
    WICPixelFormatGUID current{};
    HRESULT hr = source->GetPixelFormat(&current);
    if (FAILED(hr)) return hr;
    if (current == format) {
        result = source;
        return S_OK;
    }
    ComPtr<IWICFormatConverter> converter;
    hr = factory->CreateFormatConverter(&converter);
    if (SUCCEEDED(hr)) {
        hr = converter->Initialize(source, format, WICBitmapDitherTypeNone, nullptr, 0.0,
                                   WICBitmapPaletteTypeMedianCut);
    }
    if (SUCCEEDED(hr)) result = converter;
    return hr;
}

// Decodes the whole image into memory once, for encoders that read it repeatedly.
HRESULT LoadBgra(IWICImagingFactory* factory, IWICBitmapSource* source, REFWICPixelFormatGUID format,
                 ComPtr<IWICBitmap>& bitmap) {
    ComPtr<IWICBitmapSource> converted;
    HRESULT hr = ConvertPixels(factory, source, format, converted);
    if (SUCCEEDED(hr)) hr = factory->CreateBitmapFromSource(converted.Get(), WICBitmapCacheOnLoad, &bitmap);
    return hr;
}

bool IsIndexed(IWICImagingFactory* factory, REFWICPixelFormatGUID format) {
    ComPtr<IWICComponentInfo> info;
    ComPtr<IWICPixelFormatInfo2> pixelInfo;
    WICPixelFormatNumericRepresentation representation{};
    return SUCCEEDED(factory->CreateComponentInfo(format, &info)) && SUCCEEDED(info.As(&pixelInfo)) &&
           SUCCEEDED(pixelInfo->GetNumericRepresentation(&representation)) &&
           representation == WICPixelFormatNumericRepresentationIndexed;
}

// PNG and TIFF keep the source pixel format (16-bit, grayscale...) when the
// encoder supports it; everything else is written as 8-bit BGR(A).
WICPixelFormatGUID PreferredPixelFormat(IWICImagingFactory* factory, const Image& image, bool keepNative) {
    WICPixelFormatGUID native{};
    if (keepNative && SUCCEEDED(image.pixels->GetPixelFormat(&native)) && !IsIndexed(factory, native)) {
        return native;
    }
    return image.hasAlpha ? GUID_WICPixelFormat32bppBGRA : GUID_WICPixelFormat24bppBGR;
}

HRESULT SetGifTransparency(IWICBitmapFrameEncode* frame, int index) {
    ComPtr<IWICMetadataQueryWriter> writer;
    HRESULT hr = frame->GetMetadataQueryWriter(&writer);
    if (FAILED(hr)) return hr;
    PROPVARIANT value;
    PropVariantInit(&value);
    value.vt = VT_BOOL;
    value.boolVal = VARIANT_TRUE;
    hr = writer->SetMetadataByName(L"/grctlext/TransparencyFlag", &value);
    if (SUCCEEDED(hr)) {
        value.vt = VT_UI1;
        value.bVal = static_cast<BYTE>(index);
        hr = writer->SetMetadataByName(L"/grctlext/TransparentColorIndex", &value);
    }
    return hr;
}

HRESULT WriteFrame(IWICImagingFactory* factory, IWICBitmapSource* source, const Image& image,
                   FrameSettings settings, IStream* output) {
    UINT width = 0;
    UINT height = 0;
    ComPtr<IWICBitmapEncoder> encoder;
    ComPtr<IWICBitmapFrameEncode> frame;
    ComPtr<IPropertyBag2> options;
    HRESULT hr = source->GetSize(&width, &height);
    if (SUCCEEDED(hr)) hr = factory->CreateEncoder(settings.container, nullptr, &encoder);
    if (SUCCEEDED(hr)) hr = encoder->Initialize(output, WICBitmapEncoderNoCache);
    if (SUCCEEDED(hr)) hr = encoder->CreateNewFrame(&frame, &options);
    if (SUCCEEDED(hr) && settings.optionName) {
        PROPBAG2 option{};
        option.pstrName = const_cast<LPOLESTR>(settings.optionName);
        hr = options->Write(1, &option, &settings.optionValue);
    }
    if (SUCCEEDED(hr)) hr = frame->Initialize(options.Get());
    if (SUCCEEDED(hr)) hr = frame->SetSize(width, height);
    if (SUCCEEDED(hr)) hr = frame->SetResolution(image.dpiX, image.dpiY);

    // The encoder may answer with the closest pixel format it supports.
    WICPixelFormatGUID format = settings.pixelFormat;
    if (SUCCEEDED(hr)) hr = frame->SetPixelFormat(&format);
    if (SUCCEEDED(hr) && settings.palette) hr = frame->SetPalette(settings.palette);
    if (SUCCEEDED(hr) && settings.embedProfile && !image.rgbProfile.empty()) {
        // A profile the encoder cannot store is not worth failing the conversion for.
        ComPtr<IWICColorContext> profile;
        if (SUCCEEDED(factory->CreateColorContext(&profile)) &&
            SUCCEEDED(profile->InitializeFromMemory(image.rgbProfile.data(),
                                                    static_cast<UINT>(image.rgbProfile.size())))) {
            IWICColorContext* contexts[] = {profile.Get()};
            frame->SetColorContexts(1, contexts);
        }
    }
    if (SUCCEEDED(hr) && settings.transparentIndex >= 0) {
        hr = SetGifTransparency(frame.Get(), settings.transparentIndex);
    }

    ComPtr<IWICBitmapSource> pixels;
    if (SUCCEEDED(hr)) hr = ConvertPixels(factory, source, format, pixels);
    if (SUCCEEDED(hr)) hr = frame->WriteSource(pixels.Get(), nullptr);
    if (SUCCEEDED(hr)) hr = frame->Commit();
    if (SUCCEEDED(hr)) hr = encoder->Commit();
    return hr;
}

HRESULT LockPixels(IWICBitmap* bitmap, ComPtr<IWICBitmapLock>& lock, UINT& stride, BYTE*& data) {
    UINT width = 0;
    UINT height = 0;
    UINT size = 0;
    HRESULT hr = bitmap->GetSize(&width, &height);
    const WICRect all{0, 0, static_cast<INT>(width), static_cast<INT>(height)};
    if (SUCCEEDED(hr)) hr = bitmap->Lock(&all, WICBitmapLockRead | WICBitmapLockWrite, &lock);
    if (SUCCEEDED(hr)) hr = lock->GetStride(&stride);
    if (SUCCEEDED(hr)) hr = lock->GetDataPointer(&size, &data);
    return hr;
}

HRESULT WriteAll(IStream* output, const void* data, size_t size);

// --- JPEG (mozjpeg) ----------------------------------------------------------

// libjpeg hands these back to the callbacks as their first member.
struct JpegErrors {
    jpeg_error_mgr base;
    std::jmp_buf* jump;
};

// Growable output buffer, freed with std::free by its owner.
struct JpegOutput {
    jpeg_destination_mgr base;
    JOCTET* data;
    size_t capacity;
};

void JpegFail(j_common_ptr cinfo) { std::longjmp(*reinterpret_cast<JpegErrors*>(cinfo->err)->jump, 1); }

void JpegIgnoreMessage(j_common_ptr) {}

void JpegStartOutput(j_compress_ptr cinfo) {
    JpegOutput* out = reinterpret_cast<JpegOutput*>(cinfo->dest);
    out->capacity = 1 << 16;
    out->data = static_cast<JOCTET*>(std::malloc(out->capacity));
    if (!out->data) ERREXIT(cinfo, JERR_OUT_OF_MEMORY);
    out->base.next_output_byte = out->data;
    out->base.free_in_buffer = out->capacity;
}

// libjpeg calls this only when the whole buffer is full: double it.
boolean JpegGrowOutput(j_compress_ptr cinfo) {
    JpegOutput* out = reinterpret_cast<JpegOutput*>(cinfo->dest);
    JOCTET* larger = static_cast<JOCTET*>(std::realloc(out->data, out->capacity * 2));
    if (!larger) ERREXIT(cinfo, JERR_OUT_OF_MEMORY);
    out->data = larger;
    out->base.next_output_byte = larger + out->capacity;
    out->base.free_in_buffer = out->capacity;
    out->capacity *= 2;
    return TRUE;
}

void JpegEndOutput(j_compress_ptr) {}

UINT16 DensityValue(double dpi) { return static_cast<UINT16>(std::clamp(std::lround(dpi), 1L, 65535L)); }

// Every libjpeg call that can fail runs here. Nothing in this frame has a
// destructor, so the longjmp out of an error never skips C++ cleanup.
#pragma warning(push)
#pragma warning(disable : 4611)
HRESULT CompressJpeg(IWICBitmapSource* bgr, UINT width, UINT height, const Image& image, BYTE* strip,
                     JpegOutput* output) {
    jpeg_compress_struct cinfo;
    JpegErrors errors;
    std::jmp_buf jump;
    std::memset(&cinfo, 0, sizeof(cinfo));
    cinfo.err = jpeg_std_error(&errors.base);
    errors.base.error_exit = JpegFail;
    errors.base.output_message = JpegIgnoreMessage;
    errors.jump = &jump;
    if (setjmp(jump)) {
        jpeg_destroy_compress(&cinfo);
        return errors.base.msg_code == JERR_OUT_OF_MEMORY ? E_OUTOFMEMORY : E_FAIL;
    }
    jpeg_create_compress(&cinfo);
    output->base.init_destination = JpegStartOutput;
    output->base.empty_output_buffer = JpegGrowOutput;
    output->base.term_destination = JpegEndOutput;
    cinfo.dest = &output->base;
    cinfo.image_width = width;
    cinfo.image_height = height;
    cinfo.input_components = 3;
    cinfo.in_color_space = JCS_EXT_BGR;
    // mozjpeg's defaults: progressive scans, trellis quantization, optimized Huffman tables.
    jpeg_set_defaults(&cinfo);
    // cjpeg -tune-psnr: the default PSNR-HVS tuning blurred sharp edges in line
    // art and screenshots (up to 11 dB lower PSNR than the old WIC output).
    jpeg_c_set_int_param(&cinfo, JINT_BASE_QUANT_TBL_IDX, 1);
    jpeg_c_set_float_param(&cinfo, JFLOAT_LAMBDA_LOG_SCALE1, 9.0f);
    jpeg_c_set_float_param(&cinfo, JFLOAT_LAMBDA_LOG_SCALE2, 0.0f);
    jpeg_c_set_bool_param(&cinfo, JBOOLEAN_USE_LAMBDA_WEIGHT_TBL, FALSE);
    jpeg_set_quality(&cinfo, kJpegQuality, TRUE);
    cinfo.density_unit = 1;  // Dots per inch.
    cinfo.X_density = DensityValue(image.dpiX);
    cinfo.Y_density = DensityValue(image.dpiY);
    jpeg_start_compress(&cinfo, TRUE);
    if (!image.rgbProfile.empty()) {
        jpeg_write_icc_profile(&cinfo, image.rgbProfile.data(), static_cast<unsigned int>(image.rgbProfile.size()));
    }
    const UINT stride = width * 3;
    JSAMPROW rows[kJpegStripRows];
    while (cinfo.next_scanline < height) {
        const UINT first = cinfo.next_scanline;
        const UINT count = std::min(kJpegStripRows, height - first);
        const WICRect rect{0, static_cast<INT>(first), static_cast<INT>(width), static_cast<INT>(count)};
        const HRESULT hr = bgr->CopyPixels(&rect, stride, stride * count, strip);
        if (FAILED(hr)) {
            jpeg_destroy_compress(&cinfo);
            return hr;
        }
        for (UINT i = 0; i < count; ++i) rows[i] = strip + static_cast<size_t>(i) * stride;
        UINT written = 0;
        while (written < count) written += jpeg_write_scanlines(&cinfo, rows + written, count - written);
    }
    jpeg_finish_compress(&cinfo);
    jpeg_destroy_compress(&cinfo);
    return S_OK;
}
#pragma warning(pop)

HRESULT FlattenOnWhite(IWICImagingFactory* factory, const Image& image, ComPtr<IWICBitmapSource>& result) {
    // JPEG has no transparency: composite onto white. With premultiplied alpha
    // that is simply color + (255 - alpha) per channel.
    ComPtr<IWICBitmap> bitmap;
    HRESULT hr = LoadBgra(factory, image.pixels.Get(), GUID_WICPixelFormat32bppPBGRA, bitmap);
    if (FAILED(hr)) return hr;
    {
        ComPtr<IWICBitmapLock> lock;
        UINT stride = 0;
        BYTE* data = nullptr;
        UINT width = 0;
        UINT height = 0;
        hr = bitmap->GetSize(&width, &height);
        if (SUCCEEDED(hr)) hr = LockPixels(bitmap.Get(), lock, stride, data);
        if (FAILED(hr)) return hr;
        for (UINT y = 0; y < height; ++y) {
            BYTE* pixel = data + static_cast<size_t>(y) * stride;
            for (UINT x = 0; x < width; ++x, pixel += 4) {
                const BYTE background = static_cast<BYTE>(255 - pixel[3]);
                pixel[0] = static_cast<BYTE>(pixel[0] + background);
                pixel[1] = static_cast<BYTE>(pixel[1] + background);
                pixel[2] = static_cast<BYTE>(pixel[2] + background);
                pixel[3] = 255;
            }
        }
    }
    result = bitmap;
    return S_OK;
}

// The JPEG encoder used without compression, as Iris shipped it.
HRESULT EncodeJpegWithWic(IWICImagingFactory* factory, const Image& image, IStream* output) {
    FrameSettings settings{GUID_ContainerFormatJpeg, GUID_WICPixelFormat24bppBGR};
    settings.optionName = L"ImageQuality";
    settings.optionValue.vt = VT_R4;
    settings.optionValue.fltVal = kPlainJpegQuality;
    settings.embedProfile = true;
    ComPtr<IWICBitmapSource> source = image.pixels;
    HRESULT hr = image.hasAlpha ? FlattenOnWhite(factory, image, source) : S_OK;
    if (SUCCEEDED(hr)) hr = WriteFrame(factory, source.Get(), image, settings, output);
    return hr;
}

HRESULT EncodeJpeg(IWICImagingFactory* factory, const Image& image, IStream* output) {
    ComPtr<IWICBitmapSource> source = image.pixels;
    HRESULT hr = image.hasAlpha ? FlattenOnWhite(factory, image, source) : S_OK;
    ComPtr<IWICBitmapSource> bgr;
    UINT width = 0;
    UINT height = 0;
    if (SUCCEEDED(hr)) hr = ConvertPixels(factory, source.Get(), GUID_WICPixelFormat24bppBGR, bgr);
    if (SUCCEEDED(hr)) hr = bgr->GetSize(&width, &height);
    if (FAILED(hr)) return hr;
    std::vector<BYTE> strip(static_cast<size_t>(width) * 3 * kJpegStripRows);
    JpegOutput compressed{};
    hr = CompressJpeg(bgr.Get(), width, height, image, strip.data(), &compressed);
    if (SUCCEEDED(hr)) hr = WriteAll(output, compressed.data, compressed.capacity - compressed.base.free_in_buffer);
    std::free(compressed.data);
    return hr;
}

HRESULT EncodeGif(IWICImagingFactory* factory, const Image& image, IStream* output) {
    // Building the palette and mapping pixels both read the image, so decode it once.
    ComPtr<IWICBitmap> bitmap;
    ComPtr<IWICPalette> palette;
    ComPtr<IWICFormatConverter> indexed;
    HRESULT hr = LoadBgra(factory, image.pixels.Get(), GUID_WICPixelFormat32bppBGRA, bitmap);
    if (SUCCEEDED(hr)) hr = factory->CreatePalette(&palette);
    if (SUCCEEDED(hr)) hr = palette->InitializeFromBitmap(bitmap.Get(), 256, image.hasAlpha);
    if (SUCCEEDED(hr)) hr = factory->CreateFormatConverter(&indexed);
    if (SUCCEEDED(hr)) {
        // Pixels under 50% opacity map to the transparent palette entry.
        hr = indexed->Initialize(bitmap.Get(), GUID_WICPixelFormat8bppIndexed,
                                 WICBitmapDitherTypeErrorDiffusion, palette.Get(), 50.0,
                                 WICBitmapPaletteTypeCustom);
    }
    if (FAILED(hr)) return hr;

    FrameSettings settings{GUID_ContainerFormatGif, GUID_WICPixelFormat8bppIndexed};
    settings.palette = palette.Get();
    if (image.hasAlpha) {
        WICColor colors[256] = {};
        UINT count = 0;
        hr = palette->GetColors(256, colors, &count);
        if (FAILED(hr)) return hr;
        for (UINT i = 0; i < count; ++i) {
            if ((colors[i] >> 24) == 0) {
                settings.transparentIndex = static_cast<int>(i);
                break;
            }
        }
    }
    return WriteFrame(factory, indexed.Get(), image, settings, output);
}

HRESULT WriteAll(IStream* output, const void* data, size_t size) {
    const BYTE* bytes = static_cast<const BYTE*>(data);
    while (size > 0) {
        const ULONG chunk = static_cast<ULONG>(std::min<size_t>(size, 1u << 30));
        ULONG written = 0;
        const HRESULT hr = output->Write(bytes, chunk, &written);
        if (FAILED(hr)) return hr;
        if (written == 0) return STG_E_MEDIUMFULL;
        bytes += written;
        size -= written;
    }
    return S_OK;
}

HRESULT EncodeWebP(IWICImagingFactory* factory, const Image& image, bool compress, IStream* output) {
    UINT width = 0;
    UINT height = 0;
    HRESULT hr = image.pixels->GetSize(&width, &height);
    if (FAILED(hr)) return hr;
    if (width > kWebPMaxDimension || height > kWebPMaxDimension) return kErrorTooLargeForWebP;

    WebPConfig config;
    WebPPicture picture;
    if (!WebPConfigPreset(&config, WEBP_PRESET_DEFAULT, compress ? kWebPQuality : kPlainWebPQuality) ||
        !WebPPictureInit(&picture)) {
        return E_UNEXPECTED;
    }
    if (compress) config.method = kWebPMethod;  // Otherwise the preset's default effort, as before.
    if (!WebPValidateConfig(&config)) return E_UNEXPECTED;
    picture.width = static_cast<int>(width);
    picture.height = static_cast<int>(height);

    {
        // Lossy WebP is YUV inside: importing BGR(A) converts straight into it,
        // so this temporary buffer is the only full-size BGR copy and is freed
        // before encoding starts.
        const UINT bytesPerPixel = image.hasAlpha ? 4 : 3;
        const UINT stride = width * bytesPerPixel;
        ComPtr<IWICBitmapSource> pixels;
        hr = ConvertPixels(factory, image.pixels.Get(),
                           image.hasAlpha ? GUID_WICPixelFormat32bppBGRA : GUID_WICPixelFormat24bppBGR,
                           pixels);
        if (FAILED(hr)) return hr;
        std::vector<BYTE> buffer(static_cast<size_t>(stride) * height);
        hr = pixels->CopyPixels(nullptr, stride, static_cast<UINT>(buffer.size()), buffer.data());
        if (FAILED(hr)) return hr;
        const int imported = image.hasAlpha
                                 ? WebPPictureImportBGRA(&picture, buffer.data(), static_cast<int>(stride))
                                 : WebPPictureImportBGR(&picture, buffer.data(), static_cast<int>(stride));
        if (!imported) return E_OUTOFMEMORY;
    }

    WebPMemoryWriter writer;
    WebPMemoryWriterInit(&writer);
    picture.writer = WebPMemoryWrite;
    picture.custom_ptr = &writer;
    const int encoded = WebPEncode(&config, &picture);
    const WebPEncodingError encodeError = picture.error_code;
    WebPPictureFree(&picture);
    if (!encoded) {
        WebPMemoryWriterClear(&writer);
        return encodeError == VP8_ENC_ERROR_OUT_OF_MEMORY ? E_OUTOFMEMORY : E_FAIL;
    }

    if (image.rgbProfile.empty()) {
        hr = WriteAll(output, writer.mem, writer.size);
    } else {
        // Wrap the bitstream in an extended container carrying the ICC profile.
        WebPMux* mux = WebPMuxNew();
        const WebPData bitstream{writer.mem, writer.size};
        const WebPData profile{image.rgbProfile.data(), image.rgbProfile.size()};
        WebPData assembled{};
        hr = mux && WebPMuxSetImage(mux, &bitstream, 0) == WEBP_MUX_OK &&
                     WebPMuxSetChunk(mux, "ICCP", &profile, 0) == WEBP_MUX_OK &&
                     WebPMuxAssemble(mux, &assembled) == WEBP_MUX_OK
                 ? WriteAll(output, assembled.bytes, assembled.size)
                 : E_OUTOFMEMORY;
        WebPDataClear(&assembled);
        WebPMuxDelete(mux);
    }
    WebPMemoryWriterClear(&writer);
    return hr;
}

HRESULT StreamBytes(IStream* stream, std::vector<BYTE>& bytes) {
    STATSTG stat{};
    HRESULT hr = stream->Stat(&stat, STATFLAG_NONAME);
    if (FAILED(hr)) return hr;
    bytes.resize(static_cast<size_t>(stat.cbSize.QuadPart));
    const LARGE_INTEGER start{};
    hr = stream->Seek(start, STREAM_SEEK_SET, nullptr);
    ULONG read = 0;
    if (SUCCEEDED(hr)) hr = stream->Read(bytes.data(), static_cast<ULONG>(bytes.size()), &read);
    if (SUCCEEDED(hr) && read != bytes.size()) hr = E_FAIL;
    return hr;
}

// Owns a buffer returned by the Rust PNG library.
struct RustPng {
    std::uint8_t* data = nullptr;
    size_t size = 0;
    RustPng() = default;
    RustPng(const RustPng&) = delete;
    RustPng& operator=(const RustPng&) = delete;
    ~RustPng() { freeview_png_free(data, size); }
};

HRESULT PngResult(int code) {
    if (code == kPngOk) return S_OK;
    return code == kPngInvalid ? E_INVALIDARG : E_FAIL;
}

HRESULT WritePngWithWic(IWICImagingFactory* factory, IWICBitmapSource* source, const Image& image,
                        const FrameSettings& settings, std::vector<BYTE>& png) {
    ComPtr<IStream> stream;
    stream.Attach(SHCreateMemStream(nullptr, 0));
    if (!stream) return E_OUTOFMEMORY;
    HRESULT hr = WriteFrame(factory, source, image, settings, stream.Get());
    if (SUCCEEDED(hr)) hr = StreamBytes(stream.Get(), png);
    return hr;
}

// Re-encodes a PNG losslessly with oxipng.
HRESULT OptimizePng(std::vector<BYTE>& png, bool keepRgba) {
    RustPng optimized;
    const HRESULT hr = PngResult(
        freeview_png_optimize(png.data(), png.size(), keepRgba ? 1 : 0, &optimized.data, &optimized.size));
    if (SUCCEEDED(hr)) png.assign(optimized.data, optimized.data + optimized.size);
    return hr;
}

// More than 8 bits per channel (16-bit, float) cannot go through the 8-bit palette.
bool HasHighBitDepth(IWICImagingFactory* factory, REFWICPixelFormatGUID format) {
    ComPtr<IWICComponentInfo> info;
    ComPtr<IWICPixelFormatInfo> pixelInfo;
    UINT bits = 0;
    UINT channels = 0;
    if (FAILED(factory->CreateComponentInfo(format, &info)) || FAILED(info.As(&pixelInfo)) ||
        FAILED(pixelInfo->GetBitsPerPixel(&bits)) || FAILED(pixelInfo->GetChannelCount(&channels))) {
        return false;
    }
    // 32-bit BGR has 3 channels and padding, so only gray formats count at 9-32 bits.
    return bits > 32 || (channels == 1 && bits > 8);
}

UINT PixelsPerMeter(double dpi) { return static_cast<UINT>(std::lround(dpi / 0.0254)); }

HRESULT EncodePng(IWICImagingFactory* factory, const Image& image, IStream* output) {
    WICPixelFormatGUID native{};
    HRESULT hr = image.pixels->GetPixelFormat(&native);
    if (FAILED(hr)) return hr;
    if (HasHighBitDepth(factory, native)) {
        // High bit depth is kept: WIC writes the PNG and oxipng only
        // recompresses it losslessly.
        FrameSettings settings{GUID_ContainerFormatPng, PreferredPixelFormat(factory, image, true)};
        settings.embedProfile = true;
        std::vector<BYTE> png;
        hr = WritePngWithWic(factory, image.pixels.Get(), image, settings, png);
        if (SUCCEEDED(hr)) hr = OptimizePng(png, false);
        if (SUCCEEDED(hr)) hr = WriteAll(output, png.data(), png.size());
        return hr;
    }

    UINT width = 0;
    UINT height = 0;
    ComPtr<IWICBitmapSource> rgba;
    hr = image.pixels->GetSize(&width, &height);
    if (SUCCEEDED(hr)) hr = ConvertPixels(factory, image.pixels.Get(), GUID_WICPixelFormat32bppRGBA, rgba);
    if (FAILED(hr)) return hr;
    std::vector<BYTE> pixels(static_cast<size_t>(width) * height * 4);
    hr = rgba->CopyPixels(nullptr, width * 4, static_cast<UINT>(pixels.size()), pixels.data());
    if (FAILED(hr)) return hr;
    rgba.Reset();
    RustPng png;
    hr = PngResult(freeview_png_compress(pixels.data(), width, height, 1, image.rgbProfile.data(),
                                         image.rgbProfile.size(), PixelsPerMeter(image.dpiX),
                                         PixelsPerMeter(image.dpiY), &png.data, &png.size));
    if (SUCCEEDED(hr)) hr = WriteAll(output, png.data, png.size);
    return hr;
}

// Renders one square icon entry: the image scaled to fit, centered on transparency.
HRESULT RenderIconEntry(IWICImagingFactory* factory, IWICBitmap* source, UINT size, bool compress,
                        std::vector<BYTE>& png) {
    UINT width = 0;
    UINT height = 0;
    HRESULT hr = source->GetSize(&width, &height);
    if (FAILED(hr)) return hr;
    const UINT longest = std::max(width, height);
    const UINT scaledWidth = std::max(1u, static_cast<UINT>((static_cast<UINT64>(width) * size + longest / 2) / longest));
    const UINT scaledHeight = std::max(1u, static_cast<UINT>((static_cast<UINT64>(height) * size + longest / 2) / longest));

    const UINT stride = size * 4;
    std::vector<BYTE> square(static_cast<size_t>(stride) * size, 0);
    const size_t offset = static_cast<size_t>((size - scaledHeight) / 2) * stride + (size - scaledWidth) / 2 * 4;

    ComPtr<IWICBitmapScaler> scaler;
    hr = factory->CreateBitmapScaler(&scaler);
    if (SUCCEEDED(hr)) {
        hr = scaler->Initialize(source, scaledWidth, scaledHeight, WICBitmapInterpolationModeHighQualityCubic);
    }
    if (SUCCEEDED(hr)) {
        hr = scaler->CopyPixels(nullptr, stride, static_cast<UINT>(square.size() - offset), square.data() + offset);
    }

    ComPtr<IWICBitmap> entry;
    if (SUCCEEDED(hr)) {
        hr = factory->CreateBitmapFromMemory(size, size, GUID_WICPixelFormat32bppBGRA, stride,
                                             static_cast<UINT>(square.size()), square.data(), &entry);
    }
    if (SUCCEEDED(hr)) {
        Image entryImage;
        entryImage.dpiX = entryImage.dpiY = 96.0;
        hr = WritePngWithWic(factory, entry.Get(), entryImage,
                             FrameSettings{GUID_ContainerFormatPng, GUID_WICPixelFormat32bppBGRA}, png);
    }
    // Icon entries stay lossless 32-bit RGBA; only their PNG encoding is optimized.
    if (SUCCEEDED(hr) && compress) hr = OptimizePng(png, true);
    return hr;
}

#pragma pack(push, 1)
struct IconDirectory {
    WORD reserved;
    WORD type;   // 1 = icon.
    WORD count;
};
struct IconDirectoryEntry {
    BYTE width;   // 0 means 256.
    BYTE height;
    BYTE colorCount;
    BYTE reserved;
    WORD planes;
    WORD bitCount;
    DWORD bytesInResource;
    DWORD imageOffset;
};
#pragma pack(pop)

// Writes a standard .ico with the common Windows icon sizes up to the size of
// the source (never upscaled), each stored as a 32-bit PNG entry.
HRESULT EncodeIco(IWICImagingFactory* factory, const Image& image, bool compress, IStream* output) {
    ComPtr<IWICBitmap> bitmap;
    UINT width = 0;
    UINT height = 0;
    HRESULT hr = LoadBgra(factory, image.pixels.Get(), GUID_WICPixelFormat32bppBGRA, bitmap);
    if (SUCCEEDED(hr)) hr = bitmap->GetSize(&width, &height);
    if (FAILED(hr)) return hr;

    const UINT longest = std::max(width, height);
    std::vector<UINT> sizes;
    for (UINT size : kIconSizes) {
        if (size <= longest) sizes.push_back(size);
    }
    if (sizes.empty()) sizes.push_back(longest);

    std::vector<std::vector<BYTE>> entries(sizes.size());
    for (size_t i = 0; i < sizes.size() && SUCCEEDED(hr); ++i) {
        hr = RenderIconEntry(factory, bitmap.Get(), sizes[i], compress, entries[i]);
    }
    if (FAILED(hr)) return hr;

    const IconDirectory directory{0, 1, static_cast<WORD>(sizes.size())};
    hr = WriteAll(output, &directory, sizeof(directory));
    DWORD offset = static_cast<DWORD>(sizeof(IconDirectory) + sizes.size() * sizeof(IconDirectoryEntry));
    for (size_t i = 0; i < sizes.size() && SUCCEEDED(hr); ++i) {
        const BYTE dimension = sizes[i] >= 256 ? 0 : static_cast<BYTE>(sizes[i]);
        const IconDirectoryEntry entry{dimension, dimension, 0, 0, 1, 32,
                                       static_cast<DWORD>(entries[i].size()), offset};
        hr = WriteAll(output, &entry, sizeof(entry));
        offset += entry.bytesInResource;
    }
    for (size_t i = 0; i < entries.size() && SUCCEEDED(hr); ++i) {
        hr = WriteAll(output, entries[i].data(), entries[i].size());
    }
    return hr;
}

}  // namespace

HRESULT EncodeImage(IWICImagingFactory* factory, const Image& image, Format format, bool compress, IStream* output) {
    switch (format) {
        case Format::Png: {
            if (compress) return EncodePng(factory, image, output);
            FrameSettings settings{GUID_ContainerFormatPng, PreferredPixelFormat(factory, image, true)};
            settings.embedProfile = true;
            return WriteFrame(factory, image.pixels.Get(), image, settings, output);
        }
        case Format::Tiff: {
            FrameSettings settings{GUID_ContainerFormatTiff, PreferredPixelFormat(factory, image, true)};
            settings.optionName = L"TiffCompressionMethod";
            settings.optionValue.vt = VT_UI1;
            settings.optionValue.bVal = WICTiffCompressionZIP;  // Lossless and widely supported.
            settings.embedProfile = true;
            return WriteFrame(factory, image.pixels.Get(), image, settings, output);
        }
        case Format::Bmp: {
            FrameSettings settings{GUID_ContainerFormatBmp, PreferredPixelFormat(factory, image, false)};
            if (image.hasAlpha) {
                settings.optionName = L"EnableV5Header32bppBGRA";
                settings.optionValue.vt = VT_BOOL;
                settings.optionValue.boolVal = VARIANT_TRUE;
            }
            return WriteFrame(factory, image.pixels.Get(), image, settings, output);
        }
        case Format::Jpeg: return compress ? EncodeJpeg(factory, image, output) : EncodeJpegWithWic(factory, image, output);
        case Format::Gif: return EncodeGif(factory, image, output);
        case Format::WebP: return EncodeWebP(factory, image, compress, output);
        case Format::Ico: return EncodeIco(factory, image, compress, output);
    }
    return E_INVALIDARG;
}

}  // namespace iris
