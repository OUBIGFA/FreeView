#pragma once

#include <windows.h>

#include <string>
#include <vector>

#include "formats.h"

namespace iris {

enum class Outcome {
    Converted,
    AlreadyInFormat,  // Nothing written: same format and nothing to compress (compression off, or BMP/GIF/TIFF/ICO).
    NotSmaller,       // Nothing written: compressing into the same format did not make the file smaller.
    Failed,
};

struct FileResult {
    Outcome outcome = Outcome::Failed;
    HRESULT error = S_OK;     // Set when outcome is Failed.
    std::wstring outputPath;  // Set when outcome is Converted.
};

// Converts one image into a new file next to it. COM must be initialized on
// the calling thread. `compress` is FreeView's opt-in: it selects the
// compressing encoders and lets PNG, JPG and WebP compress into their own
// format. Without it the encoders and the same-format skip stay as before.
FileResult ConvertFile(const std::wstring& sourcePath, Format target, bool compress);

// Converts several images with a small, bounded number of worker threads.
// Results are in the same order as the paths. One failure never stops the rest.
std::vector<FileResult> ConvertFiles(const std::vector<std::wstring>& sourcePaths, Format target, bool compress);

}  // namespace iris
