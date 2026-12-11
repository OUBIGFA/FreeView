#pragma once

// PNG compression implemented in Rust (third_party/iris-image/png) and linked
// statically: libimagequant palette quantization, then oxipng.

#include <cstddef>
#include <cstdint>

namespace iris {
inline constexpr int kPngOk = 0;
inline constexpr int kPngInvalid = 1;  // Bad arguments; any other value is a failed encode.
}  // namespace iris

extern "C" {
// Encodes 8-bit RGBA rows (width * 4 bytes each). lossy != 0 allows a
// 256-color palette when it reaches the quality floor; otherwise the image
// stays full color. icc may be null when icc_len is 0; ppm_x and ppm_y are
// pixels per meter (0 leaves the resolution out).
int freeview_png_compress(const std::uint8_t* rgba, std::uint32_t width, std::uint32_t height, std::int32_t lossy,
                          const std::uint8_t* icc, std::size_t icc_len, std::uint32_t ppm_x, std::uint32_t ppm_y,
                          std::uint8_t** out, std::size_t* out_len);
// Re-encodes an existing PNG losslessly. keep_rgba != 0 keeps 8-bit RGBA
// pixels, which Windows requires for PNG icon entries.
int freeview_png_optimize(const std::uint8_t* png, std::size_t png_len, std::int32_t keep_rgba, std::uint8_t** out,
                          std::size_t* out_len);
// Releases a buffer returned by either function; null is ignored.
void freeview_png_free(std::uint8_t* data, std::size_t len);
}
