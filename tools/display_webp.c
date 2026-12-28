// libwebp 1.6.0 uses its runtime SIMD dispatch. Decode to the caller's
// premultiplied RGBA buffer without allocating a full-size second image.
#include <webp/decode.h>

__declspec(dllexport) int DecodeWebP(const uint8_t *data, size_t size,
                                     uint8_t *dst, size_t capacity,
                                     int width, int height) {
    WebPDecoderConfig config;
    if (!WebPInitDecoderConfig(&config) ||
        WebPGetFeatures(data, size, &config.input) != VP8_STATUS_OK ||
        config.input.has_animation || width <= 0 || height <= 0 ||
        width > config.input.width || height > config.input.height) {
        return 0;
    }
    config.output.colorspace = MODE_rgbA;
    config.output.is_external_memory = 1;
    config.output.u.RGBA.rgba = dst;
    config.output.u.RGBA.stride = width * 4;
    config.output.u.RGBA.size = capacity;
    config.options.use_scaling = width != config.input.width || height != config.input.height;
    config.options.scaled_width = width;
    config.options.scaled_height = height;
    const VP8StatusCode result = WebPDecode(data, size, &config);
    WebPFreeDecBuffer(&config.output);
    return result == VP8_STATUS_OK;
}
