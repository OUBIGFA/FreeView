// Adapted from ai-psd-thumbnails v0.4.2 crates/core/src/psd.rs
// Copyright (c) 2026 Tam L (teexiii), MIT. See third_party/README.md.
// The original COM server drains and clones its input before decoding. Supply
// just the selected resource or composite, without changing its pixel decoder.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <shlwapi.h>
#include <shobjidl.h>
#include <thumbcache.h>
#include <wrl.h>
#include <memory>

using namespace Microsoft::WRL;

namespace {
using Offset = ULONGLONG;

unsigned be32(const BYTE *p) {
    return (unsigned(p[0]) << 24) | (p[1] << 16) | (p[2] << 8) | p[3];
}

bool readAt(IStream *stream, Offset offset, void *data, ULONG count) {
    LARGE_INTEGER at;
    at.QuadPart = static_cast<LONGLONG>(offset);
    if (FAILED(stream->Seek(at, STREAM_SEEK_SET, nullptr))) return false;
    ULONG got = 0;
    return SUCCEEDED(stream->Read(data, count, &got)) && got == count;
}

// Construct the minimum input understood by the pinned PSD/PSB decoder.
// A zero-length color section is followed by a single 8BIM block, or by
// empty resource and layer sections and the original RAW/RLE composite.
HRESULT compact(IStream *source, const BYTE *header, Offset offset, ULONG count,
                unsigned id, IStream **result) {
    const ULONG start = id ? 46 : (header[5] == 2 ? 42 : 38);
    const ULONG size = start + count + (id ? count % 2 : 0);
    std::unique_ptr<BYTE[]> data(new (std::nothrow) BYTE[size]());
    if (!data) return E_OUTOFMEMORY;
    BYTE *p = data.get();
    memcpy(p, header, 26);
    if (id) {
        const ULONG section = _byteswap_ulong(size - 34), length = _byteswap_ulong(count);
        memcpy(p + 30, &section, 4);
        memcpy(p + 34, "8BIM", 4);
        p[38] = BYTE(id >> 8);
        p[39] = BYTE(id);
        memcpy(p + 42, &length, 4);
    }
    if (!readAt(source, offset, p + start, count)) return STG_E_READFAULT;
    *result = SHCreateMemStream(p, size);
    return *result ? S_OK : E_OUTOFMEMORY;
}

HRESULT photoshop(IStream *stream, const BYTE *header, Offset size, IStream **result) {
    // Color and resource sizes are 32-bit even in PSB. Always add in 64 bits.
    Offset pos = 30ULL + be32(header + 26);
    BYTE field[8];
    if (pos + 4 > size || !readAt(stream, pos, field, 4)) return STG_E_READFAULT;
    pos += 4;
    const Offset end = pos + be32(field);
    if (end > size) return STG_E_READFAULT;
    Offset legacy = 0;
    ULONG legacySize = 0;
    for (unsigned blocks = 0; pos < end; ++blocks) {
        // Bound seeks as well as allocations on malformed inputs.
        if (blocks == 65536 || end - pos < 12 || !readAt(stream, pos, field, 7) ||
            memcmp(field, "8BIM", 4) != 0) return STG_E_READFAULT;
        const unsigned id = (field[4] << 8) | field[5];
        pos += 6 + ((field[6] + 2u) & ~1u); // even-padded Pascal name
        if (pos + 4 > end || !readAt(stream, pos, field, 4)) return STG_E_READFAULT;
        pos += 4;
        const ULONG length = be32(field);
        const Offset next = pos + length + length % 2;
        if (next > end) return STG_E_READFAULT;
        if (length > 28 && length <= (16u << 20)) {
            if (id == 1036) return compact(stream, header, pos, length, id, result);
            if (id == 1033) {
                legacy = pos;
                legacySize = length;
            }
        }
        pos = next;
    }
    if (legacy) return compact(stream, header, legacy, legacySize, 1033, result);

    // No thumbnail. Skip even multi-gigabyte layer data and retain the upstream
    // fallback for 8-bit composites up to 4096 x 4096, including PackBits.
    const ULONG width = header[5] == 2 ? 8 : 4;
    if (pos + width > size || !readAt(stream, pos, field, width)) return STG_E_READFAULT;
    pos += width;
    Offset layers = be32(field);
    if (width == 8) layers = (layers << 32) | be32(field + 4);
    if (layers > size - pos) return STG_E_READFAULT;
    pos += layers;
    if (size - pos < 2 || size - pos > (128ULL << 20) ||
        be32(header + 14) > 4096 || be32(header + 18) > 4096 ||
        header[22] != 0 || header[23] != 8) return E_FAIL;
    return compact(stream, header, pos, static_cast<ULONG>(size - pos), 0, result);
}

HRESULT initialize(IInitializeWithStream *original, IStream *stream, DWORD mode) {
    if (!stream) return E_POINTER;
    STATSTG info = {};
    ULARGE_INTEGER current = {};
    if (FAILED(stream->Stat(&info, STATFLAG_NONAME)) || info.cbSize.QuadPart <= (8u << 20))
        return original->Initialize(stream, mode);

    // A stream the upstream server would reject must never be drained just
    // because it cannot seek or a different file has a Photoshop extension.
    const bool tooLarge = info.cbSize.QuadPart > (2ULL << 30);
    if (FAILED(stream->Seek({}, STREAM_SEEK_CUR, &current)) || current.QuadPart != 0)
        return tooLarge ? E_FAIL : original->Initialize(stream, mode);
    BYTE header[30];
    if (!readAt(stream, 0, header, sizeof(header))) return STG_E_READFAULT;
    if (memcmp(header, "8BPS", 4) != 0) {
        if (tooLarge) return E_FAIL;
        HRESULT hr = stream->Seek({}, STREAM_SEEK_SET, nullptr);
        return FAILED(hr) ? hr : original->Initialize(stream, mode);
    }
    if (header[4] != 0 || (header[5] != 1 && header[5] != 2)) return E_FAIL;
    ComPtr<IStream> reduced;
    HRESULT hr = photoshop(stream, header, info.cbSize.QuadPart, &reduced);
    return FAILED(hr) ? hr : original->Initialize(reduced.Get(), mode);
}

// Preserve a single COM identity regardless of which interface Explorer asks
// for first. Only Initialize changes the input. The upstream objects still own
// rendering, bitmap creation, window lifetime and the server's unload count.
using Classic = RuntimeClassFlags<ClassicCom>;
class Thumbnail final : public RuntimeClass<Classic, IInitializeWithStream, IThumbnailProvider> {
public:
    ComPtr<IInitializeWithStream> source;
    ComPtr<IThumbnailProvider> thumb;
    HRESULT connect() { return source.As(&thumb); }
    IFACEMETHODIMP Initialize(IStream *s, DWORD mode) override { return initialize(source.Get(), s, mode); }
    IFACEMETHODIMP GetThumbnail(UINT size, HBITMAP *bmp, WTS_ALPHATYPE *alpha) override {
        return thumb->GetThumbnail(size, bmp, alpha);
    }
};

class Preview final : public RuntimeClass<Classic, IInitializeWithStream, IPreviewHandler, IOleWindow, IObjectWithSite> {
    ComPtr<IPreviewHandler> pane;
    ComPtr<IOleWindow> window;
    ComPtr<IObjectWithSite> site;
public:
    ComPtr<IInitializeWithStream> source;
    HRESULT connect() {
        HRESULT hr = source.As(&pane);
        if (SUCCEEDED(hr)) hr = source.As(&window);
        if (SUCCEEDED(hr)) hr = source.As(&site);
        return hr;
    }
    IFACEMETHODIMP Initialize(IStream *s, DWORD mode) override { return initialize(source.Get(), s, mode); }
    IFACEMETHODIMP SetWindow(HWND h, const RECT *r) override { return pane->SetWindow(h, r); }
    IFACEMETHODIMP SetRect(const RECT *r) override { return pane->SetRect(r); }
    IFACEMETHODIMP DoPreview() override { return pane->DoPreview(); }
    IFACEMETHODIMP Unload() override { return pane->Unload(); }
    IFACEMETHODIMP SetFocus() override { return pane->SetFocus(); }
    IFACEMETHODIMP QueryFocus(HWND *h) override { return pane->QueryFocus(h); }
    IFACEMETHODIMP TranslateAccelerator(MSG *m) override { return pane->TranslateAccelerator(m); }
    IFACEMETHODIMP GetWindow(HWND *h) override { return window->GetWindow(h); }
    IFACEMETHODIMP ContextSensitiveHelp(BOOL on) override { return window->ContextSensitiveHelp(on); }
    IFACEMETHODIMP SetSite(IUnknown *s) override { return site->SetSite(s); }
    IFACEMETHODIMP GetSite(REFIID id, void **p) override { return site->GetSite(id, p); }
};

class Factory final : public RuntimeClass<Classic, IClassFactory> {
    template<class Handler>
    HRESULT create(REFIID iid, void **object) {
        auto handler = Make<Handler>();
        if (!handler) return E_OUTOFMEMORY;
        HRESULT hr = source->CreateInstance(nullptr, IID_PPV_ARGS(&handler->source));
        if (SUCCEEDED(hr)) hr = handler->connect();
        return FAILED(hr) ? hr : handler.CopyTo(iid, object);
    }
public:
    ComPtr<IClassFactory> source;
    BOOL preview;
    IFACEMETHODIMP CreateInstance(IUnknown *outer, REFIID iid, void **object) override {
        if (!object) return E_POINTER;
        *object = nullptr;
        if (outer) return CLASS_E_NOAGGREGATION;
        return preview ? create<Preview>(iid, object) : create<Thumbnail>(iid, object);
    }
    IFACEMETHODIMP LockServer(BOOL lock) override { return source->LockServer(lock); }
};
} // namespace

extern "C" HRESULT wrapDesignFactory(IClassFactory *source, BOOL preview, REFIID iid, void **object) {
    auto wrapper = Make<Factory>();
    if (!wrapper) return E_OUTOFMEMORY;
    wrapper->source = source;
    wrapper->preview = preview;
    return wrapper.CopyTo(iid, object);
}
