// Keep the bundled and standalone providers independent. The stream adapter
// holds a reference to the upstream factory or handler for its entire lifetime.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <objbase.h>
#include <wchar.h>

#pragma comment(linker, "/export:DllGetClassObject,PRIVATE")
#pragma comment(linker, "/export:DllCanUnloadNow,PRIVATE")

static const CLSID thumbnail = {0xc86cfac4,0x676a,0x4c90,{0xa1,0x98,0x9a,0xac,0xa4,0x90,0x3f,0x12}};
static const CLSID preview = {0x59a93a62,0xcb9e,0x45b5,{0x86,0x2d,0x1a,0x91,0xb0,0x0a,0x85,0xfb}};
static const CLSID upstreamThumbnail = {0x90e3822e,0x5f70,0x40bf,{0x88,0x4e,0x77,0x54,0x47,0x97,0xad,0x41}};
static const CLSID upstreamPreview = {0x2cfc1f9e,0x0b23,0x48c3,{0xae,0x46,0x29,0x02,0x52,0x09,0xd0,0xd4}};

extern IMAGE_DOS_HEADER __ImageBase;
static HMODULE server;
static SRWLOCK lock = SRWLOCK_INIT;
static union { FARPROC proc; HRESULT (WINAPI *call)(REFCLSID, REFIID, void **); } factory;
static union { FARPROC proc; HRESULT (WINAPI *call)(void); } unload;
HRESULT wrapDesignFactory(IClassFactory *source, BOOL isPreview, REFIID iid, void **object);

static HRESULT loadServer(void) {
    WCHAR path[32768];
    DWORD n = GetModuleFileNameW((HMODULE)&__ImageBase, path, ARRAYSIZE(path));
    if (!n || n >= ARRAYSIZE(path)) return HRESULT_FROM_WIN32(GetLastError());
    WCHAR *leaf = wcsrchr(path, L'\\');
    static const WCHAR name[] = L"\\thumb_viewer.dll";
    if (!leaf || ARRAYSIZE(path) - (leaf - path) < ARRAYSIZE(name))
        return HRESULT_FROM_WIN32(ERROR_BAD_PATHNAME);
    CopyMemory(leaf, name, sizeof(name));
    server = LoadLibraryExW(path, NULL, LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | LOAD_LIBRARY_SEARCH_SYSTEM32);
    if (!server) return HRESULT_FROM_WIN32(GetLastError());
    factory.proc = GetProcAddress(server, "DllGetClassObject");
    unload.proc = GetProcAddress(server, "DllCanUnloadNow");
    if (factory.proc && unload.proc) return S_OK;
    FreeLibrary(server);
    server = NULL;
    return HRESULT_FROM_WIN32(ERROR_PROC_NOT_FOUND);
}

HRESULT WINAPI DllGetClassObject(REFCLSID id, REFIID iid, void **object) {
    if (!object) return E_POINTER;
    *object = NULL;
    const CLSID *mapped;
    if (IsEqualCLSID(id, &thumbnail)) mapped = &upstreamThumbnail;
    else if (IsEqualCLSID(id, &preview)) mapped = &upstreamPreview;
    else return CLASS_E_CLASSNOTAVAILABLE;
    AcquireSRWLockExclusive(&lock);
    HRESULT hr = server ? S_OK : loadServer();
    if (SUCCEEDED(hr)) {
        IClassFactory *source = NULL;
        hr = factory.call(mapped, &IID_IClassFactory, (void **)&source);
        if (SUCCEEDED(hr)) {
            hr = wrapDesignFactory(source, mapped == &upstreamPreview, iid, object);
            source->lpVtbl->Release(source);
        }
    }
    ReleaseSRWLockExclusive(&lock);
    return hr;
}

HRESULT WINAPI DllCanUnloadNow(void) {
    AcquireSRWLockExclusive(&lock);
    HRESULT hr = server ? unload.call() : S_OK;
    if (server && hr == S_OK) {
        FreeLibrary(server);
        server = NULL;
    }
    ReleaseSRWLockExclusive(&lock);
    return hr;
}
