#pragma once

#include <windows.h>
#include <objidl.h>

#include <functional>
#include <string>

namespace iris {

// Run FinPNG only on a private copy. For conversions WIC writes it directly.
HRESULT CompressPng(IStream* output, bool icon, const std::function<HRESULT(IStream*)>& writeSource);
HRESULT CompressPngFile(const std::wstring& path, IStream* output);

}  // namespace iris
