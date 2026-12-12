//! PNG compression for FreeView's Explorer conversion worker.
//!
//! libimagequant reduces the image to a palette of at most 256 colors (lossy);
//! oxipng then searches for the smallest lossless PNG encoding of the result.
//! Both run on the calling thread, so the worker keeps its two threads.

use std::{ptr, slice};

use oxipng::{BitDepth, ColorType, Deflater, FilterStrategy, Options, RawImage, StripChunks, RGBA8};

/// The palette must reach at least this libimagequant quality (0-100, the
/// scale of pngquant's --quality). Below it the PNG is kept in full color and
/// only compressed losslessly. The caller asks for a palette only for
/// graphics (few distinct colors); there 85-98 scored at least 89 in
/// SSIMULACRA2 (90 is visually lossless) where 70-90 dropped to 72.
const QUALITY_MIN: u8 = 85;
/// libimagequant stops refining the palette once this quality is reached.
const QUALITY_TARGET: u8 = 98;
/// 1 is slowest, 10 fastest. libimagequant's default 4 reached the same quality
/// as 3 on photos and screenshots and quantized a 12-megapixel photo 35% faster.
const QUANTIZE_SPEED: i32 = 4;
/// oxipng's level (0-6); 2 is oxipng's own default. Level 4 made a 12-megapixel
/// photo take about 14 s on one thread for a few percent less size.
const OXIPNG_PRESET: u8 = 2;
/// Full-color images above this many pixels (photos, in practice) skip the
/// slowest steps. On a 12-megapixel photo level 1 took 10.7 s for 19% less
/// than WIC's PNG; the Bigrams filter alone at libdeflate level 8 took 4.1 s
/// for 12% less. Palette images are a quarter of the data and keep level 2.
const LARGE_PIXELS: u64 = 4_000_000;
const LARGE_DEFLATE_LEVEL: u8 = 8;

pub const FREEVIEW_PNG_OK: i32 = 0;
pub const FREEVIEW_PNG_INVALID: i32 = 1;
pub const FREEVIEW_PNG_FAILED: i32 = 2;

/// Compresses 8-bit RGBA rows (`width * 4` bytes each, no padding) into a PNG.
///
/// `lossy` allows palette quantization. `icc` is an optional RGB profile and
/// `ppm_x`/`ppm_y` the resolution in pixels per meter (0 leaves it out).
/// The release profile aborts on panic, so no unwind can reach the C++ caller.
///
/// # Safety
/// `rgba` must point to `width * height * 4` bytes and `icc` to `icc_len`
/// bytes (it may be null when `icc_len` is 0). A returned buffer must be
/// released with `freeview_png_free`.
#[no_mangle]
pub unsafe extern "C" fn freeview_png_compress(
    rgba: *const u8,
    width: u32,
    height: u32,
    lossy: i32,
    icc: *const u8,
    icc_len: usize,
    ppm_x: u32,
    ppm_y: u32,
    out: *mut *mut u8,
    out_len: *mut usize,
) -> i32 {
    if rgba.is_null() || out.is_null() || out_len.is_null() || width == 0 || height == 0 || (icc.is_null() && icc_len != 0) {
        return FREEVIEW_PNG_INVALID;
    }
    let Some(len) = (width as usize).checked_mul(height as usize).and_then(|n| n.checked_mul(4)) else {
        return FREEVIEW_PNG_INVALID;
    };
    let pixels = slice::from_raw_parts(rgba, len);
    let profile: &[u8] = if icc_len == 0 { &[] } else { slice::from_raw_parts(icc, icc_len) };
    match compress(pixels, width, height, lossy != 0, profile, ppm_x, ppm_y) {
        Ok(png) => hand_out(png, out, out_len),
        Err(()) => FREEVIEW_PNG_FAILED,
    }
}

/// Releases a buffer returned by `freeview_png_compress`.
///
/// # Safety
/// `data` and `len` must come from one successful `freeview_png_compress` call.
#[no_mangle]
pub unsafe extern "C" fn freeview_png_free(data: *mut u8, len: usize) {
    if !data.is_null() {
        drop(Box::from_raw(ptr::slice_from_raw_parts_mut(data, len)));
    }
}

/// Re-encodes an existing PNG losslessly (oxipng only, no palette quantization).
///
/// `keep_rgba` keeps 8-bit RGBA pixels: Windows reads PNG icon entries only in that form.
///
/// # Safety
/// `png` must point to `png_len` bytes. A returned buffer must be released
/// with `freeview_png_free`.
#[no_mangle]
pub unsafe extern "C" fn freeview_png_optimize(png: *const u8, png_len: usize, keep_rgba: i32, out: *mut *mut u8, out_len: *mut usize) -> i32 {
    if png.is_null() || png_len == 0 || out.is_null() || out_len.is_null() {
        return FREEVIEW_PNG_INVALID;
    }
    let data = slice::from_raw_parts(png, png_len);
    // 16-bit images and icon entries are full color.
    let mut options = options(png_pixels(data), true);
    if keep_rgba != 0 {
        options.bit_depth_reduction = false;
        options.color_type_reduction = false;
        options.palette_reduction = false;
        options.grayscale_reduction = false;
    }
    match oxipng::optimize_from_memory(data, &options) {
        Ok(png) => hand_out(png, out, out_len),
        Err(_) => FREEVIEW_PNG_FAILED,
    }
}

unsafe fn hand_out(png: Vec<u8>, out: *mut *mut u8, out_len: *mut usize) -> i32 {
    let png = png.into_boxed_slice();
    *out_len = png.len();
    *out = Box::into_raw(png).cast::<u8>();
    FREEVIEW_PNG_OK
}

/// Width times height from the PNG header (IHDR, bytes 16-23); 0 when too short.
fn png_pixels(png: &[u8]) -> u64 {
    if png.len() < 24 {
        return 0;
    }
    let width = u32::from_be_bytes([png[16], png[17], png[18], png[19]]) as u64;
    let height = u32::from_be_bytes([png[20], png[21], png[22], png[23]]) as u64;
    width * height
}

fn options(pixels: u64, full_color: bool) -> Options {
    let mut options = Options::from_preset(OXIPNG_PRESET);
    if full_color && pixels > LARGE_PIXELS {
        options.filters = [FilterStrategy::Bigrams].into_iter().collect();
        options.deflater = Deflater::Libdeflater { compression: LARGE_DEFLATE_LEVEL };
    }
    // Keep only what changes how the image looks (color profile, resolution).
    options.strip = StripChunks::Safe;
    // optimize_alpha stays off: programs that ignore alpha (and later BMP or
    // TIFF conversions) would show the invented colors of transparent pixels.
    options
}

fn compress(pixels: &[u8], width: u32, height: u32, lossy: bool, profile: &[u8], ppm_x: u32, ppm_y: u32) -> Result<Vec<u8>, ()> {
    let palette = if lossy { quantize(pixels, width as usize, height as usize)? } else { None };
    let options = options(width as u64 * height as u64, palette.is_none());
    let mut image = match palette {
        Some((palette, indices)) => RawImage::new(width, height, ColorType::Indexed { palette }, BitDepth::Eight, indices),
        None => RawImage::new(width, height, ColorType::RGBA, BitDepth::Eight, pixels.to_vec()),
    }
    .map_err(|_| ())?;
    if !profile.is_empty() {
        image.add_icc_profile(profile);
    }
    if ppm_x > 0 && ppm_y > 0 {
        let mut phys = Vec::with_capacity(9);
        phys.extend_from_slice(&ppm_x.to_be_bytes());
        phys.extend_from_slice(&ppm_y.to_be_bytes());
        phys.push(1); // Unit: meter.
        image.add_png_chunk(*b"pHYs", phys);
    }
    image.create_optimized_png(&options).map_err(|_| ())
}

/// Returns `None` when 256 colors cannot reach `QUALITY_MIN`.
fn quantize(pixels: &[u8], width: usize, height: usize) -> Result<Option<(Vec<RGBA8>, Vec<u8>)>, ()> {
    let mut attributes = imagequant::new();
    attributes.set_quality(QUALITY_MIN, QUALITY_TARGET).map_err(|_| ())?;
    attributes.set_speed(QUANTIZE_SPEED).map_err(|_| ())?;
    // imagequant::RGBA is four bytes in R, G, B, A order (repr(C), alignment 1),
    // so the rows are read in place instead of copying the whole image.
    let rgba = unsafe { slice::from_raw_parts(pixels.as_ptr().cast::<imagequant::RGBA>(), pixels.len() / 4) };
    let mut image = attributes.new_image_borrowed(rgba, width, height, 0.0).map_err(|_| ())?;
    let mut result = match attributes.quantize(&mut image) {
        Ok(result) => result,
        Err(imagequant::Error::QualityTooLow) => return Ok(None),
        Err(_) => return Err(()),
    };
    result.set_dithering_level(1.0).map_err(|_| ())?;
    let (palette, indices) = result.remapped(&mut image).map_err(|_| ())?;
    // libimagequant may give the fully transparent entry an averaged color;
    // store it as transparent black so programs that ignore alpha show nothing odd.
    let palette = palette
        .into_iter()
        .map(|c| if c.a == 0 { RGBA8::new(0, 0, 0, 0) } else { RGBA8::new(c.r, c.g, c.b, c.a) })
        .collect();
    Ok(Some((palette, indices)))
}
