import * as THREE from 'three/webgpu';
import { texture3D, vec3, vec4, float, Fn, If, Discard } from 'three/tsl';
import { RaymarchingBox } from 'three/addons/tsl/utils/Raymarching.js';
import { MarchingCubes } from 'three/addons/objects/MarchingCubes.js';
import { NRRDLoader } from 'three/addons/loaders/NRRDLoader.js';
import { gunzipSync, unzlibSync } from 'three/addons/libs/fflate.module.js';
import { loadGlobalScript } from './loaders_cad.js';

const ADDONS_BASE = 'freeview3d://app/three/addons/';
const MAX_VOLUME_DIM = 160;
const MAX_POINT_CLOUD_POINTS = 2500000;

// ---------------------------------------------------------------------------
// Shared Volume Raymarcher (TSL WebGPU/WebGL2) & Scalar Visualization
// ---------------------------------------------------------------------------

function normalizeScalarVolumeToUint8(rawData, nx, ny, nz, windowCenter, windowWidth) {
  const total = nx * ny * nz;
  // Downsample huge medical/scientific grids to fit smoothly into GPU 3D texture
  const maxDim = Math.max(nx, ny, nz);
  const scale = maxDim > MAX_VOLUME_DIM ? MAX_VOLUME_DIM / maxDim : 1.0;
  const dx = Math.max(1, Math.round(nx * scale));
  const dy = Math.max(1, Math.round(ny * scale));
  const dz = Math.max(1, Math.round(nz * scale));

  let lo = Infinity;
  let hi = -Infinity;
  if (Number.isFinite(windowCenter) && Number.isFinite(windowWidth) && windowWidth > 0) {
    lo = windowCenter - windowWidth * 0.5;
    hi = windowCenter + windowWidth * 0.5;
  } else {
    const step = Math.max(1, Math.floor(total / 262144));
    for (let i = 0; i < total; i += step) {
      const v = rawData[i];
      if (!Number.isFinite(v)) continue;
      if (v < lo) lo = v;
      if (v > hi) hi = v;
    }
    if (!Number.isFinite(lo) || !Number.isFinite(hi) || hi <= lo) {
      lo = 0;
      hi = 1;
    }
  }
  const invRange = 255.0 / Math.max(hi - lo, 1e-6);

  const out = new Uint8Array(dx * dy * dz);
  if (dx === nx && dy === ny && dz === nz) {
    for (let i = 0; i < total; i++) {
      const n = (rawData[i] - lo) * invRange;
      out[i] = n <= 0 ? 0 : (n >= 255 ? 255 : (n + 0.5) | 0);
    }
  } else {
    let dst = 0;
    for (let z = 0; z < dz; z++) {
      const sz = Math.min(nz - 1, Math.floor((z / dz) * nz));
      const zOff = sz * ny * nx;
      for (let y = 0; y < dy; y++) {
        const sy = Math.min(ny - 1, Math.floor((y / dy) * ny));
        const yOff = zOff + sy * nx;
        for (let x = 0; x < dx; x++) {
          const sx = Math.min(nx - 1, Math.floor((x / dx) * nx));
          const n = (rawData[yOff + sx] - lo) * invRange;
          out[dst++] = n <= 0 ? 0 : (n >= 255 ? 255 : (n + 0.5) | 0);
        }
      }
    }
  }
  return { data: out, dims: [dx, dy, dz], minVal: lo, maxVal: hi };
}

export function createVolumeMesh(rawData, nx, ny, nz, spacing, label, opts = {}) {
  if (nz <= 1) {
    // 2D single-slice DICOM / scientific grid -> textured quad in 3D lightbox
    const norm = normalizeScalarVolumeToUint8(rawData, nx, ny, 1, opts.windowCenter, opts.windowWidth);
    const rgba = new Uint8Array(norm.dims[0] * norm.dims[1] * 4);
    for (let i = 0; i < norm.data.length; i++) {
      const v = norm.data[i];
      rgba[i * 4] = v;
      rgba[i * 4 + 1] = v;
      rgba[i * 4 + 2] = v;
      rgba[i * 4 + 3] = 255;
    }
    const tex = new THREE.DataTexture(rgba, norm.dims[0], norm.dims[1], THREE.RGBAFormat);
    tex.colorSpace = THREE.SRGBColorSpace;
    tex.magFilter = THREE.LinearFilter;
    tex.minFilter = THREE.LinearFilter;
    tex.flipY = true;
    tex.needsUpdate = true;
    const sx = Math.max(1e-4, nx * (spacing[0] || 1));
    const sy = Math.max(1e-4, ny * (spacing[1] || 1));
    const maxS = Math.max(sx, sy);
    const geo = new THREE.PlaneGeometry(sx / maxS, sy / maxS);
    const mat = new THREE.MeshBasicMaterial({ map: tex, side: THREE.DoubleSide });
    const mesh = new THREE.Mesh(geo, mat);
    mesh.name = label || 'Slice';
    mesh.userData.__isVolume = true;
    return mesh;
  }

  const norm = normalizeScalarVolumeToUint8(rawData, nx, ny, nz, opts.windowCenter, opts.windowWidth);
  const [dx, dy, dz] = norm.dims;
  const tex3D = new THREE.Data3DTexture(norm.data, dx, dy, dz);
  tex3D.format = THREE.RedFormat;
  tex3D.type = THREE.UnsignedByteType;
  tex3D.minFilter = THREE.LinearFilter;
  tex3D.magFilter = THREE.LinearFilter;
  tex3D.unpackAlignment = 1;
  tex3D.needsUpdate = true;

  const steps = Math.min(160, Math.max(72, Math.max(dx, dy, dz)));
  const densityGain = float(opts.densityGain || 2.8);
  const threshold = float(opts.threshold !== undefined ? opts.threshold : 0.06);
  const useWarmMap = Boolean(opts.warmTransfer);

  const raymarchFn = Fn(() => {
    const accum = vec4(0.0).toVar();
    const volTex = texture3D(tex3D);

    RaymarchingBox(steps, ({ positionRay, stepSize }) => {
      const uvw = positionRay.add(0.5);
      const val = volTex.sample(uvw).r;
      If(val.greaterThan(threshold), () => {
        const t = val.sub(threshold).div(float(1.0).sub(threshold)).clamp(0.0, 1.0);
        const alpha = float(1.0).sub(t.mul(stepSize).mul(densityGain).negate().exp());
        let col;
        if (useWarmMap) {
          // Volumetric cloud / smoke transfer ramp
          col = vec3(
            t.mul(0.85).add(0.18),
            t.mul(0.88).add(0.18),
            t.mul(0.92).add(0.20),
          );
        } else {
          // Medical / scientific soft-tissue-to-bone grayscale + subtle cool/warm cue
          col = vec3(
            t.pow(0.85).mul(0.96).add(0.04),
            t.pow(0.95).mul(0.94).add(0.04),
            t.pow(1.05).mul(0.90).add(0.06),
          );
        }
        const oneMinusA = float(1.0).sub(accum.a);
        accum.rgb.addAssign(col.mul(alpha).mul(oneMinusA));
        accum.a.addAssign(alpha.mul(oneMinusA));
      });
    });

    If(accum.a.lessThan(0.005), () => {
      Discard();
    });
    return accum;
  });

  const mat = new THREE.MeshBasicNodeMaterial();
  mat.colorNode = raymarchFn();
  mat.transparent = true;
  mat.premultipliedAlpha = true;
  mat.side = THREE.BackSide;
  mat.depthWrite = false;

  const sx = Math.max(1e-4, nx * (spacing[0] || 1));
  const sy = Math.max(1e-4, ny * (spacing[1] || 1));
  const sz = Math.max(1e-4, nz * (spacing[2] || 1));
  const maxS = Math.max(sx, sy, sz);
  const geo = new THREE.BoxGeometry(1, 1, 1);
  const mesh = new THREE.Mesh(geo, mat);
  mesh.scale.set(sx / maxS, sy / maxS, sz / maxS);
  mesh.name = label || 'Volume';
  mesh.userData.__isVolume = true;
  mesh.userData.__volumeTexture = tex3D;
  return mesh;
}

// ---------------------------------------------------------------------------
// OpenVDB (.vdb) via bundled openvdb (MIT)
// ---------------------------------------------------------------------------

let openvdbModPromise = null;

async function ensureOpenVDB() {
  if (!openvdbModPromise) {
    openvdbModPromise = import('openvdb').catch((err) => {
      openvdbModPromise = null;
      throw err;
    });
  }
  return openvdbModPromise;
}

export async function loadOpenVDB(url, fileName) {
  const OpenVDB = await ensureOpenVDB();
  const openvdbReader = await OpenVDB.loadVDB(url);
  const grids = Object.values(openvdbReader.grids || {}).filter((g) => g && !g.isSkipped);
  if (grids.length === 0) {
    throw new Error('No readable grids found in OpenVDB file');
  }

  // Prefer density / surface / level-set grids first
  grids.sort((a, b) => {
    const score = (g) => {
      const n = String(g.gridName || g.uniqueName || '').toLowerCase();
      if (n.includes('density') || n.includes('surface') || n.includes('ls_')) return 0;
      if (g.isLevelSet && g.isLevelSet()) return 1;
      if (g.isPointData && g.isPointData()) return 2;
      return 3;
    };
    return score(a) - score(b);
  });

  const grid = grids[0];
  const gridLabel = grid.gridName || grid.uniqueName || fileName;

  if (grid.isPointData && grid.isPointData() && typeof OpenVDB.createPointData === 'function') {
    const pd = OpenVDB.createPointData(grid, { maxPoints: 1000000 });
    if (pd && pd.task) {
      for (const _ of pd.task) { /* consume generator */ }
    }
    if (pd && pd.positions && pd.positions.length >= 3) {
      const geo = new THREE.BufferGeometry();
      geo.setAttribute('position', new THREE.BufferAttribute(pd.positions, 3));
      if (pd.colors) geo.setAttribute('color', new THREE.BufferAttribute(pd.colors, 3));
      const mat = new THREE.PointsMaterial({
        size: 0.025,
        sizeAttenuation: true,
        color: pd.colors ? 0xffffff : 0xd8dce2,
        vertexColors: Boolean(pd.colors),
      });
      const pts = new THREE.Points(geo, mat);
      pts.name = gridLabel;
      return pts;
    }
  }

  const bbox = grid.evalActiveVoxelBoundingBox ? grid.evalActiveVoxelBoundingBox() : null;
  if (!bbox || !bbox[0] || !bbox[1]) {
    throw new Error('OpenVDB grid has no active voxels');
  }
  const minI = bbox[0];
  const maxI = bbox[1];
  const spanX = Math.max(1, maxI.x - minI.x + 1);
  const spanY = Math.max(1, maxI.y - minI.y + 1);
  const spanZ = Math.max(1, maxI.z - minI.z + 1);
  const maxSpan = Math.max(spanX, spanY, spanZ);

  if (grid.isLevelSet && grid.isLevelSet()) {
    // Extract smooth surface mesh via MarchingCubes (indexed geometry)
    const res = Math.min(80, Math.max(32, maxSpan + 4));
    const mat = new THREE.MeshStandardMaterial({
      color: 0xd0d4da,
      roughness: 0.45,
      metalness: 0.08,
      side: THREE.DoubleSide,
    });
    const mc = new MarchingCubes(res, mat, false, false, 200000);
    mc.isolation = 0.0;
    const field = mc.field;
    const pad = 2;
    const usable = res - pad * 2 - 1;
    const pos = { x: 0, y: 0, z: 0 };
    for (let z = 0; z < res; z++) {
      const fz = ((z - pad) / usable) * (spanZ - 1) + minI.z;
      const zOff = z * res * res;
      for (let y = 0; y < res; y++) {
        const fy = ((y - pad) / usable) * (spanY - 1) + minI.y;
        const yOff = zOff + y * res;
        for (let x = 0; x < res; x++) {
          const fx = ((x - pad) / usable) * (spanX - 1) + minI.x;
          pos.x = fx;
          pos.y = fy;
          pos.z = fz;
          const v = grid.getValue(pos);
          // Invert SDF so interior (< 0) becomes positive > isolation (0)
          field[yOff + x] = Number.isFinite(v) ? -v : -1.0;
        }
      }
    }
    mc.update();
    const indexCount = mc.geometry.drawRange ? mc.geometry.drawRange.count : 0;
    const vertCount = mc._vertexCount || (mc.geometry.attributes.position ? mc.geometry.attributes.position.count : 0);
    if (indexCount >= 3 && vertCount > 0) {
      const srcPos = mc.geometry.attributes.position.array.slice(0, vertCount * 3);
      const srcNorm = mc.geometry.attributes.normal.array.slice(0, vertCount * 3);
      const cleanGeo = new THREE.BufferGeometry();
      cleanGeo.setAttribute('position', new THREE.BufferAttribute(srcPos, 3));
      cleanGeo.setAttribute('normal', new THREE.BufferAttribute(srcNorm, 3));
      if (mc.geometry.index) {
        const idxSlice = mc.geometry.index.array.slice(0, indexCount);
        cleanGeo.setIndex(new THREE.BufferAttribute(Uint32Array.from(idxSlice), 1));
      }
      mc.geometry.dispose();
      const mesh = new THREE.Mesh(cleanGeo, mat);
      mesh.scale.set(spanX / maxSpan, spanY / maxSpan, spanZ / maxSpan);
      mesh.name = gridLabel;
      return mesh;
    }
    mc.geometry.dispose();
  }

  // Fog / density / generic scalar OpenVDB grid -> dense 3D texture raymarching
  const targetMax = Math.min(96, Math.max(24, maxSpan));
  const nx = Math.max(2, Math.round((spanX / maxSpan) * targetMax));
  const ny = Math.max(2, Math.round((spanY / maxSpan) * targetMax));
  const nz = Math.max(2, Math.round((spanZ / maxSpan) * targetMax));
  const vals = new Float32Array(nx * ny * nz);
  const probe = { x: 0, y: 0, z: 0 };
  let idx = 0;
  for (let z = 0; z < nz; z++) {
    probe.z = minI.z + (z / Math.max(1, nz - 1)) * (spanZ - 1);
    for (let y = 0; y < ny; y++) {
      probe.y = minI.y + (y / Math.max(1, ny - 1)) * (spanY - 1);
      for (let x = 0; x < nx; x++) {
        probe.x = minI.x + (x / Math.max(1, nx - 1)) * (spanX - 1);
        const v = grid.getValue(probe);
        if (typeof v === 'number') {
          vals[idx++] = Number.isFinite(v) ? v : 0;
        } else if (v && typeof v === 'object') {
          vals[idx++] = Math.hypot(v.x || 0, v.y || 0, v.z || 0);
        } else {
          vals[idx++] = 0;
        }
      }
    }
  }
  return createVolumeMesh(vals, nx, ny, nz, [spanX / nx, spanY / ny, spanZ / nz], gridLabel, {
    warmTransfer: true,
    densityGain: 4.5,
    threshold: 0.03,
  });
}

// ---------------------------------------------------------------------------
// NRRD / NHDR (.nrrd, .nhdr) via Three.js NRRDLoader + detached data support
// ---------------------------------------------------------------------------

export async function loadNRRD(url, fileName, manager) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  let buf = await resp.arrayBuffer();

  // Support detached .nhdr header files referencing a sibling "data file: <name>"
  const headBytes = new Uint8Array(buf, 0, Math.min(buf.byteLength, 8192));
  const headText = new TextDecoder('latin1').decode(headBytes);
  const dataFileMatch = headText.match(/^(?:data file|datafile)\s*:\s*(.+?)\s*$/mi);
  if (dataFileMatch && dataFileMatch[1] && !/^LIST$/i.test(dataFileMatch[1].trim())) {
    const relFile = dataFileMatch[1].trim();
    const baseUrl = url.substring(0, url.lastIndexOf('/') + 1);
    const dataResp = await fetch(baseUrl + encodeURIComponent(relFile).replace(/%2F/g, '/'));
    if (!dataResp.ok) {
      throw new Error('Missing detached NRRD data file: ' + relFile);
    }
    const rawPayload = new Uint8Array(await dataResp.arrayBuffer());
    const strippedHeader = headText.replace(/^(?:data file|datafile)\s*:.*$/gmi, '').trimEnd() + '\n\n';
    const hdrBytes = new TextEncoder().encode(strippedHeader);
    const combined = new Uint8Array(hdrBytes.length + rawPayload.length);
    combined.set(hdrBytes, 0);
    combined.set(rawPayload, hdrBytes.length);
    buf = combined.buffer;
  }

  const loader = new NRRDLoader(manager);
  const vol = loader.parse(buf);
  if (!vol || !vol.data || !vol.dimensions) {
    throw new Error('Invalid NRRD volume data');
  }
  const [nx, ny, nz] = vol.dimensions;
  const spacing = vol.spacing || [1, 1, 1];
  return createVolumeMesh(vol.data, nx, ny, nz || 1, spacing, fileName);
}

// ---------------------------------------------------------------------------
// MetaIO (.mhd / .mha) medical volume loader
// ---------------------------------------------------------------------------

function makeTypedView(bytes, elemType) {
  const ab = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength);
  switch ((elemType || '').toUpperCase()) {
    case 'MET_CHAR': return new Int8Array(ab);
    case 'MET_UCHAR': return new Uint8Array(ab);
    case 'MET_SHORT': return new Int16Array(ab);
    case 'MET_USHORT': return new Uint16Array(ab);
    case 'MET_INT': return new Int32Array(ab);
    case 'MET_UINT': return new Uint32Array(ab);
    case 'MET_FLOAT': return new Float32Array(ab);
    case 'MET_DOUBLE': return new Float64Array(ab);
    default: return new Uint8Array(ab);
  }
}

export async function loadMetaIO(url, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const bytes = new Uint8Array(await resp.arrayBuffer());

  // Locate end of ASCII header ("ElementDataFile = ...\n")
  const scanLen = Math.min(bytes.length, 32768);
  const headText = new TextDecoder('latin1').decode(bytes.subarray(0, scanLen));
  const lines = headText.split(/\r?\n/);
  const meta = {};
  let headerEndOffset = 0;
  let cursor = 0;
  for (const line of lines) {
    const nextCursor = headText.indexOf('\n', cursor);
    const lineEnd = nextCursor === -1 ? headText.length : nextCursor + 1;
    const eq = line.indexOf('=');
    if (eq !== -1) {
      const k = line.slice(0, eq).trim().toLowerCase();
      const v = line.slice(eq + 1).trim();
      meta[k] = v;
      if (k === 'elementdatafile') {
        headerEndOffset = lineEnd;
        break;
      }
    }
    cursor = lineEnd;
  }

  const dims = (meta.dimsize || '').split(/\s+/).map(Number).filter(Number.isFinite);
  if (dims.length < 2) throw new Error('Invalid MetaIO DimSize');
  const nx = dims[0];
  const ny = dims[1];
  const nz = dims[2] || 1;
  const spacing = (meta.elementspacing || '1 1 1').split(/\s+/).map(Number);
  const compressed = /^true$/i.test(meta.compresseddata || '');
  const dataFile = (meta.elementdatafile || 'LOCAL').trim();

  let payload;
  if (/^local$/i.test(dataFile)) {
    payload = bytes.subarray(headerEndOffset);
  } else {
    const baseUrl = url.substring(0, url.lastIndexOf('/') + 1);
    const dataResp = await fetch(baseUrl + encodeURIComponent(dataFile).replace(/%2F/g, '/'));
    if (!dataResp.ok) throw new Error('Missing MetaIO data file: ' + dataFile);
    payload = new Uint8Array(await dataResp.arrayBuffer());
  }

  if (compressed) {
    if (payload.length >= 2 && payload[0] === 0x1f && payload[1] === 0x8b) {
      payload = gunzipSync(payload);
    } else {
      payload = unzlibSync(payload);
    }
  }

  const typed = makeTypedView(payload, meta.elementtype || 'MET_UCHAR');
  return createVolumeMesh(typed, nx, ny, nz, [spacing[0] || 1, spacing[1] || 1, spacing[2] || 1], fileName);
}

// ---------------------------------------------------------------------------
// DICOM (.dcm) via bundled dicom-parser (MIT)
// ---------------------------------------------------------------------------

export async function loadDICOM(url, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const bytes = new Uint8Array(await resp.arrayBuffer());
  const dicomParser = await loadGlobalScript(
    ADDONS_BASE + 'dicom-parser/dist/dicomParser.min.js',
    'dicomParser',
  );
  if (!dicomParser || typeof dicomParser.parseDicom !== 'function') {
    throw new Error('dicom-parser failed to initialize');
  }
  const dataSet = dicomParser.parseDicom(bytes);
  const rows = dataSet.uint16('x00280010') || 0;
  const cols = dataSet.uint16('x00280011') || 0;
  const frames = Math.max(1, parseInt(dataSet.string('x00280008') || '1', 10) || 1);
  const bitsAlloc = dataSet.uint16('x00280100') || 16;
  const pixelRep = dataSet.uint16('x00280103') || 0;
  const samplesPerPixel = dataSet.uint16('x00280002') || 1;
  const slope = dataSet.floatString('x00281053') || 1.0;
  const intercept = dataSet.floatString('x00281052') || 0.0;
  const winCenter = dataSet.floatString('x00281050');
  const winWidth = dataSet.floatString('x00281051');
  const pixelEl = dataSet.elements.x7fe00010;
  if (!pixelEl || !rows || !cols) {
    throw new Error('DICOM file has no uncompressed pixel data');
  }
  if (pixelEl.encapsulatedPixelData) {
    throw new Error('Encapsulated compressed DICOM transfer syntax is not supported in lightweight preview');
  }

  const rawSlice = bytes.subarray(pixelEl.dataOffset, pixelEl.dataOffset + pixelEl.length);
  const ab = rawSlice.buffer.slice(rawSlice.byteOffset, rawSlice.byteOffset + rawSlice.byteLength);
  let samples;
  if (bitsAlloc <= 8) {
    samples = pixelRep ? new Int8Array(ab) : new Uint8Array(ab);
  } else if (bitsAlloc <= 16) {
    samples = pixelRep ? new Int16Array(ab) : new Uint16Array(ab);
  } else {
    samples = new Float32Array(ab);
  }

  const totalVox = rows * cols * frames;
  const scalars = new Float32Array(totalVox);
  if (samplesPerPixel >= 3) {
    for (let i = 0; i < totalVox && i * samplesPerPixel + 2 < samples.length; i++) {
      const b = i * samplesPerPixel;
      scalars[i] = 0.299 * samples[b] + 0.587 * samples[b + 1] + 0.114 * samples[b + 2];
    }
  } else {
    const n = Math.min(totalVox, samples.length);
    for (let i = 0; i < n; i++) {
      scalars[i] = samples[i] * slope + intercept;
    }
  }

  const psStr = dataSet.string('x00280030') || '';
  const psParts = psStr.split('\\').map(Number).filter(Number.isFinite);
  const sliceThick = dataSet.floatString('x00180050') || dataSet.floatString('x00180088') || 1.0;
  const spacing = [psParts[1] || 1, psParts[0] || 1, sliceThick || 1];
  return createVolumeMesh(scalars, cols, rows, frames, spacing, fileName, {
    windowCenter: winCenter,
    windowWidth: winWidth,
  });
}

// ---------------------------------------------------------------------------
// VTK XML (.vtp, .vtu, .vti, .vtr, .vts, .vtm) scientific geometry & volumes
// ---------------------------------------------------------------------------

function base64ToUint8Array(b64) {
  const clean = b64.replace(/\s+/g, '');
  const bin = atob(clean);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function decodeVTKDataArray(el, headerType, compressor, appendedBytes) {
  const format = (el.getAttribute('format') || 'ascii').toLowerCase();
  const type = (el.getAttribute('type') || 'Float32').toLowerCase();
  const ctorMap = {
    int8: Int8Array, uint8: Uint8Array,
    int16: Int16Array, uint16: Uint16Array,
    int32: Int32Array, uint32: Uint32Array,
    float32: Float32Array, float64: Float64Array,
    int64: Float64Array, uint64: Float64Array,
  };
  const Ctor = ctorMap[type] || Float32Array;

  if (format === 'ascii') {
    const nums = (el.textContent || '').trim().split(/\s+/).map(Number).filter(Number.isFinite);
    return new Ctor(nums);
  }

  let rawBytes = null;
  if (format === 'binary') {
    rawBytes = base64ToUint8Array(el.textContent || '');
  } else if (format === 'appended' && appendedBytes) {
    const offset = parseInt(el.getAttribute('offset') || '0', 10) || 0;
    rawBytes = appendedBytes.subarray(offset);
  }
  if (!rawBytes || rawBytes.length < 4) return new Ctor(0);

  const hdr64 = (headerType || '').toLowerCase() === 'uint64';
  const hdrStep = hdr64 ? 8 : 4;
  const dv = new DataView(rawBytes.buffer, rawBytes.byteOffset, rawBytes.byteLength);
  const readHdr = (off) => hdr64 ? Number(dv.getBigUint64(off, true)) : dv.getUint32(off, true);

  let payloadBytes;
  if (compressor && /zlib/i.test(compressor)) {
    const numBlocks = readHdr(0);
    const blockSize = readHdr(hdrStep);
    const lastBlockSize = readHdr(hdrStep * 2);
    const compSizes = [];
    for (let i = 0; i < numBlocks; i++) {
      compSizes.push(readHdr(hdrStep * (3 + i)));
    }
    let dataPos = hdrStep * (3 + numBlocks);
    const chunks = [];
    let totalOut = 0;
    for (let i = 0; i < numBlocks; i++) {
      const cLen = compSizes[i];
      const dec = unzlibSync(rawBytes.subarray(dataPos, dataPos + cLen));
      chunks.push(dec);
      totalOut += dec.length;
      dataPos += cLen;
    }
    payloadBytes = new Uint8Array(totalOut);
    let p = 0;
    for (const c of chunks) {
      payloadBytes.set(c, p);
      p += c.length;
    }
  } else {
    const byteLen = readHdr(0);
    payloadBytes = rawBytes.subarray(hdrStep, hdrStep + byteLen);
  }

  const ab = payloadBytes.buffer.slice(payloadBytes.byteOffset, payloadBytes.byteOffset + payloadBytes.byteLength);
  if (type === 'int64' || type === 'uint64') {
    const view = new DataView(ab);
    const count = Math.floor(ab.byteLength / 8);
    const out = new Float64Array(count);
    for (let i = 0; i < count; i++) {
      out[i] = type === 'int64' ? Number(view.getBigInt64(i * 8, true)) : Number(view.getBigUint64(i * 8, true));
    }
    return out;
  }
  return new Ctor(ab);
}

function appendPolygonFan(indices, conn, start, end) {
  const n = end - start;
  if (n < 3) return;
  const i0 = conn[start];
  for (let k = 1; k + 1 < n; k++) {
    indices.push(i0, conn[start + k], conn[start + k + 1]);
  }
}

function appendUnstructuredCell(indices, conn, start, end, cellType) {
  const n = end - start;
  const v = (k) => conn[start + k];
  switch (cellType) {
    case 5: // VTK_TRIANGLE
      if (n >= 3) indices.push(v(0), v(1), v(2));
      break;
    case 6: // VTK_TRIANGLE_STRIP
      for (let k = 0; k + 2 < n; k++) {
        if (k % 2 === 0) indices.push(v(k), v(k + 1), v(k + 2));
        else indices.push(v(k + 1), v(k), v(k + 2));
      }
      break;
    case 7: // VTK_POLYGON
    case 9: // VTK_QUAD
      appendPolygonFan(indices, conn, start, end);
      break;
    case 10: // VTK_TETRA
      if (n >= 4) {
        indices.push(v(0), v(2), v(1), v(0), v(1), v(3), v(1), v(2), v(3), v(2), v(0), v(3));
      }
      break;
    case 12: // VTK_HEXAHEDRON
      if (n >= 8) {
        const quads = [
          [0, 3, 2, 1], [4, 5, 6, 7],
          [0, 1, 5, 4], [2, 3, 7, 6],
          [0, 4, 7, 3], [1, 2, 6, 5],
        ];
        for (const [a, b, c, d] of quads) {
          indices.push(v(a), v(b), v(c), v(a), v(c), v(d));
        }
      }
      break;
    case 13: // VTK_WEDGE
      if (n >= 6) {
        indices.push(v(0), v(1), v(2), v(3), v(5), v(4));
        const quads = [[0, 3, 4, 1], [1, 4, 5, 2], [2, 5, 3, 0]];
        for (const [a, b, c, d] of quads) {
          indices.push(v(a), v(b), v(c), v(a), v(c), v(d));
        }
      }
      break;
    case 14: // VTK_PYRAMID
      if (n >= 5) {
        indices.push(v(0), v(3), v(2), v(0), v(2), v(1));
        indices.push(v(0), v(1), v(4), v(1), v(2), v(4), v(2), v(3), v(4), v(3), v(0), v(4));
      }
      break;
    default:
      if (n >= 3) appendPolygonFan(indices, conn, start, end);
      break;
  }
}

function buildSurfaceMeshFromGrid(pointsF32, nx, ny, nz, label) {
  const idx = (x, y, z) => z * ny * nx + y * nx + x;
  const indices = [];
  const addQuad = (a, b, c, d) => indices.push(a, b, c, a, c, d);
  // Emit outer boundary skin of structured/rectilinear grid (or single 2D surface when nz==1)
  if (nz === 1) {
    for (let y = 0; y < ny - 1; y++) {
      for (let x = 0; x < nx - 1; x++) {
        addQuad(idx(x, y, 0), idx(x + 1, y, 0), idx(x + 1, y + 1, 0), idx(x, y + 1, 0));
      }
    }
  } else {
    for (const z of [0, nz - 1]) {
      for (let y = 0; y < ny - 1; y++) {
        for (let x = 0; x < nx - 1; x++) {
          addQuad(idx(x, y, z), idx(x + 1, y, z), idx(x + 1, y + 1, z), idx(x, y + 1, z));
        }
      }
    }
    for (const y of [0, ny - 1]) {
      for (let z = 0; z < nz - 1; z++) {
        for (let x = 0; x < nx - 1; x++) {
          addQuad(idx(x, y, z), idx(x + 1, y, z), idx(x + 1, y, z + 1), idx(x, y, z + 1));
        }
      }
    }
    for (const x of [0, nx - 1]) {
      for (let z = 0; z < nz - 1; z++) {
        for (let y = 0; y < ny - 1; y++) {
          addQuad(idx(x, y, z), idx(x, y + 1, z), idx(x, y + 1, z + 1), idx(x, y, z + 1));
        }
      }
    }
  }
  const geo = new THREE.BufferGeometry();
  geo.setAttribute('position', new THREE.BufferAttribute(pointsF32, 3));
  geo.setIndex(indices);
  geo.computeVertexNormals();
  geo.userData.__computedNormals = true;
  const mat = new THREE.MeshStandardMaterial({
    color: 0xc8ccd0,
    roughness: 0.48,
    metalness: 0.05,
    side: THREE.DoubleSide,
  });
  const mesh = new THREE.Mesh(geo, mat);
  mesh.name = label;
  return mesh;
}

export async function loadVTKXML(url, ext, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const rawBytes = new Uint8Array(await resp.arrayBuffer());

  // Extract optional <AppendedData> section before parsing XML header (handles raw binary safely)
  const latin1 = new TextDecoder('latin1').decode(rawBytes);
  let xmlStr = latin1;
  let appendedBytes = null;
  const appStart = latin1.indexOf('<AppendedData');
  if (appStart !== -1) {
    const tagClose = latin1.indexOf('>', appStart);
    const appEnd = latin1.indexOf('</AppendedData>', tagClose);
    if (tagClose !== -1 && appEnd !== -1) {
      const encodingMatch = latin1.slice(appStart, tagClose).match(/encoding\s*=\s*["']([^"']+)["']/i);
      const enc = encodingMatch ? encodingMatch[1].toLowerCase() : 'base64';
      const underscoreIdx = latin1.indexOf('_', tagClose);
      if (underscoreIdx !== -1 && underscoreIdx < appEnd) {
        if (enc === 'raw') {
          appendedBytes = rawBytes.subarray(underscoreIdx + 1, appEnd);
        } else {
          appendedBytes = base64ToUint8Array(latin1.slice(underscoreIdx + 1, appEnd));
        }
      }
      xmlStr = latin1.slice(0, appStart) + latin1.slice(appEnd + '</AppendedData>'.length);
    }
  }

  const doc = new DOMParser().parseFromString(xmlStr, 'application/xml');
  if (doc.querySelector('parsererror')) {
    throw new Error('Invalid VTK XML file');
  }
  const vtkEl = doc.documentElement;
  const headerType = vtkEl.getAttribute('header_type') || 'UInt32';
  const compressor = vtkEl.getAttribute('compressor') || '';

  // MultiBlock (.vtm) -> fetch referenced sub-datasets in sibling folder
  if (ext === 'vtm' || vtkEl.getAttribute('type') === 'vtkMultiBlockDataSet') {
    const baseUrl = url.substring(0, url.lastIndexOf('/') + 1);
    const datasets = Array.from(doc.getElementsByTagName('DataSet'));
    const root = new THREE.Group();
    root.name = fileName;
    for (const ds of datasets) {
      const rel = ds.getAttribute('file');
      if (!rel) continue;
      const subExt = (rel.split('.').pop() || '').toLowerCase();
      try {
        const subUrl = baseUrl + rel.split('/').map(encodeURIComponent).join('/');
        const child = await loadVTKXML(subUrl, subExt, ds.getAttribute('name') || rel);
        root.add(child);
      } catch (_) {
        // skip missing optional multiblock parts
      }
    }
    if (root.children.length === 0) throw new Error('No readable datasets in VTM multiblock');
    return root;
  }

  // ImageData (.vti) -> Volume raymarching
  const imageDataEl = doc.getElementsByTagName('ImageData')[0];
  if (imageDataEl) {
    const extent = (imageDataEl.getAttribute('WholeExtent') || '0 0 0 0 0 0').trim().split(/\s+/).map(Number);
    const spacing = (imageDataEl.getAttribute('Spacing') || '1 1 1').trim().split(/\s+/).map(Number);
    const nx = Math.max(1, (extent[1] - extent[0]) + 1);
    const ny = Math.max(1, (extent[3] - extent[2]) + 1);
    const nz = Math.max(1, (extent[5] - extent[4]) + 1);
    const pointData = imageDataEl.getElementsByTagName('PointData')[0] || imageDataEl.getElementsByTagName('CellData')[0];
    const da = pointData && pointData.getElementsByTagName('DataArray')[0];
    if (!da) throw new Error('VTK ImageData has no scalar DataArray');
    const scalars = decodeVTKDataArray(da, headerType, compressor, appendedBytes);
    return createVolumeMesh(scalars, nx, ny, nz, spacing, fileName);
  }

  // RectilinearGrid (.vtr)
  const rectEl = doc.getElementsByTagName('RectilinearGrid')[0];
  if (rectEl) {
    const extent = (rectEl.getAttribute('WholeExtent') || '0 0 0 0 0 0').trim().split(/\s+/).map(Number);
    const nx = Math.max(1, (extent[1] - extent[0]) + 1);
    const ny = Math.max(1, (extent[3] - extent[2]) + 1);
    const nz = Math.max(1, (extent[5] - extent[4]) + 1);
    const coords = rectEl.getElementsByTagName('Coordinates')[0];
    const das = coords ? Array.from(coords.getElementsByTagName('DataArray')) : [];
    if (das.length < 3) throw new Error('VTK RectilinearGrid missing coordinates');
    const xs = decodeVTKDataArray(das[0], headerType, compressor, appendedBytes);
    const ys = decodeVTKDataArray(das[1], headerType, compressor, appendedBytes);
    const zs = decodeVTKDataArray(das[2], headerType, compressor, appendedBytes);
    const pts = new Float32Array(nx * ny * nz * 3);
    let p = 0;
    for (let z = 0; z < nz; z++) {
      for (let y = 0; y < ny; y++) {
        for (let x = 0; x < nx; x++) {
          pts[p++] = xs[x] || 0;
          pts[p++] = ys[y] || 0;
          pts[p++] = zs[z] || 0;
        }
      }
    }
    return buildSurfaceMeshFromGrid(pts, nx, ny, nz, fileName);
  }

  // StructuredGrid (.vts)
  const structEl = doc.getElementsByTagName('StructuredGrid')[0];
  if (structEl) {
    const extent = (structEl.getAttribute('WholeExtent') || '0 0 0 0 0 0').trim().split(/\s+/).map(Number);
    const nx = Math.max(1, (extent[1] - extent[0]) + 1);
    const ny = Math.max(1, (extent[3] - extent[2]) + 1);
    const nz = Math.max(1, (extent[5] - extent[4]) + 1);
    const ptEl = structEl.getElementsByTagName('Points')[0];
    const da = ptEl && ptEl.getElementsByTagName('DataArray')[0];
    if (!da) throw new Error('VTK StructuredGrid missing Points');
    const pts = Float32Array.from(decodeVTKDataArray(da, headerType, compressor, appendedBytes));
    return buildSurfaceMeshFromGrid(pts, nx, ny, nz, fileName);
  }

  // PolyData (.vtp) & UnstructuredGrid (.vtu)
  const pieces = Array.from(doc.getElementsByTagName('Piece'));
  if (pieces.length === 0) throw new Error('No Piece found in VTK XML');
  const root = new THREE.Group();
  root.name = fileName;

  for (let pi = 0; pi < pieces.length; pi++) {
    const piece = pieces[pi];
    const pointsEl = piece.getElementsByTagName('Points')[0];
    const posDA = pointsEl && pointsEl.getElementsByTagName('DataArray')[0];
    if (!posDA) continue;
    const pos = Float32Array.from(decodeVTKDataArray(posDA, headerType, compressor, appendedBytes));
    if (pos.length < 3) continue;

    const indices = [];
    const readConnOffsets = (containerTag) => {
      const container = piece.getElementsByTagName(containerTag)[0];
      if (!container) return null;
      const arrays = Array.from(container.getElementsByTagName('DataArray'));
      let conn = null, offsets = null, types = null;
      for (const da of arrays) {
        const name = (da.getAttribute('Name') || '').toLowerCase();
        if (name === 'connectivity') conn = decodeVTKDataArray(da, headerType, compressor, appendedBytes);
        else if (name === 'offsets') offsets = decodeVTKDataArray(da, headerType, compressor, appendedBytes);
        else if (name === 'types') types = decodeVTKDataArray(da, headerType, compressor, appendedBytes);
      }
      return conn && offsets ? { conn, offsets, types } : null;
    };

    const polys = readConnOffsets('Polys');
    if (polys) {
      let prev = 0;
      for (let i = 0; i < polys.offsets.length; i++) {
        const end = polys.offsets[i];
        appendPolygonFan(indices, polys.conn, prev, end);
        prev = end;
      }
    }
    const strips = readConnOffsets('Strips');
    if (strips) {
      let prev = 0;
      for (let i = 0; i < strips.offsets.length; i++) {
        const end = strips.offsets[i];
        appendUnstructuredCell(indices, strips.conn, prev, end, 6);
        prev = end;
      }
    }
    const cells = readConnOffsets('Cells');
    if (cells) {
      let prev = 0;
      for (let i = 0; i < cells.offsets.length; i++) {
        const end = cells.offsets[i];
        const ct = cells.types ? cells.types[i] : 7;
        appendUnstructuredCell(indices, cells.conn, prev, end, ct);
        prev = end;
      }
    }

    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.BufferAttribute(pos, 3));
    if (indices.length >= 3) {
      geo.setIndex(indices);
      geo.computeVertexNormals();
      geo.userData.__computedNormals = true;
      const mat = new THREE.MeshStandardMaterial({
        color: 0xc8ccd0,
        roughness: 0.48,
        metalness: 0.05,
        side: THREE.DoubleSide,
      });
      const mesh = new THREE.Mesh(geo, mat);
      mesh.name = pieces.length > 1 ? ('Piece ' + (pi + 1)) : fileName;
      root.add(mesh);
    } else {
      const mat = new THREE.PointsMaterial({ size: 0.03, sizeAttenuation: true, color: 0xd4d4d4 });
      const pts = new THREE.Points(geo, mat);
      pts.name = pieces.length > 1 ? ('Points ' + (pi + 1)) : fileName;
      root.add(pts);
    }
  }

  if (root.children.length === 0) throw new Error('No readable geometry in VTK XML');
  return root.children.length === 1 ? root.children[0] : root;
}

// ---------------------------------------------------------------------------
// NetCDF Classic (.nc, .cdf, .ncdf) via bundled netcdfjs (MIT)
// ---------------------------------------------------------------------------

export async function loadNetCDF(url, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const ab = await resp.arrayBuffer();
  const { NetCDFReader } = await import('netcdfjs');
  const reader = new NetCDFReader(ab);

  // Pick the highest-dimensional numeric grid variable (prefer 3D volume, fallback to 2D surface)
  const dimSizes = reader.dimensions.map((d) => d.size);
  const candidates = (reader.variables || [])
    .filter((v) => v.type !== 'char' && Array.isArray(v.dimensions) && v.dimensions.length >= 2)
    .map((v) => {
      const shape = v.dimensions.map((di) => dimSizes[di] || 1);
      const count = shape.reduce((a, b) => a * b, 1);
      return { v, shape, count };
    })
    .filter((c) => c.count >= 4)
    .sort((a, b) => (b.shape.length - a.shape.length) || (b.count - a.count));

  if (candidates.length === 0) {
    throw new Error('No 2D/3D numeric grid variable found in NetCDF file');
  }

  const best = candidates[0];
  const raw = reader.getDataVariable(best.v);
  const values = Float32Array.from(raw, (x) => Number.isFinite(Number(x)) ? Number(x) : 0);

  if (best.shape.length >= 3) {
    // Take the last 3 spatial dimensions (nz, ny, nx in C-order)
    const nz = best.shape[best.shape.length - 3];
    const ny = best.shape[best.shape.length - 2];
    const nx = best.shape[best.shape.length - 1];
    const sliceLen = nx * ny * nz;
    const sub = values.length > sliceLen ? values.subarray(0, sliceLen) : values;
    return createVolumeMesh(sub, nx, ny, nz, [1, 1, 1], best.v.name || fileName);
  }

  // 2D heightfield surface mesh
  const ny = best.shape[0];
  const nx = best.shape[1];
  const stepX = Math.max(1, Math.ceil(nx / 256));
  const stepY = Math.max(1, Math.ceil(ny / 256));
  const gx = Math.ceil(nx / stepX);
  const gy = Math.ceil(ny / stepY);
  let lo = Infinity, hi = -Infinity;
  for (let i = 0; i < values.length; i++) {
    const v = values[i];
    if (v < lo) lo = v;
    if (v > hi) hi = v;
  }
  const span = Math.max(hi - lo, 1e-6);
  const positions = new Float32Array(gx * gy * 3);
  const colors = new Float32Array(gx * gy * 3);
  const maxG = Math.max(gx, gy, 1);
  let p = 0;
  for (let y = 0; y < gy; y++) {
    const sy = Math.min(ny - 1, y * stepY);
    for (let x = 0; x < gx; x++) {
      const sx = Math.min(nx - 1, x * stepX);
      const t = (values[sy * nx + sx] - lo) / span;
      positions[p] = (x / maxG) - (gx / maxG) * 0.5;
      positions[p + 1] = t * 0.35;
      positions[p + 2] = (y / maxG) - (gy / maxG) * 0.5;
      colors[p] = 0.22 + t * 0.72;
      colors[p + 1] = 0.26 + t * 0.62;
      colors[p + 2] = 0.34 + (1 - t) * 0.52;
      p += 3;
    }
  }
  const indices = [];
  for (let y = 0; y < gy - 1; y++) {
    for (let x = 0; x < gx - 1; x++) {
      const a = y * gx + x;
      const b = a + 1;
      const c = a + gx;
      const d = c + 1;
      indices.push(a, c, b, b, c, d);
    }
  }
  const geo = new THREE.BufferGeometry();
  geo.setAttribute('position', new THREE.BufferAttribute(positions, 3));
  geo.setAttribute('color', new THREE.BufferAttribute(colors, 3));
  geo.setIndex(indices);
  geo.computeVertexNormals();
  geo.userData.__computedNormals = true;
  const mat = new THREE.MeshStandardMaterial({
    color: 0xffffff,
    roughness: 0.55,
    metalness: 0.04,
    vertexColors: true,
    side: THREE.DoubleSide,
  });
  const mesh = new THREE.Mesh(geo, mat);
  mesh.name = best.v.name || fileName;
  return mesh;
}

// ---------------------------------------------------------------------------
// LiDAR & ASCII Point Clouds: LAS / LAZ (via laz-perf WASM), PTS, PTX
// ---------------------------------------------------------------------------

let lazPerfPromise = null;

async function ensureLazPerf() {
  if (!lazPerfPromise) {
    lazPerfPromise = (async () => {
      const factory = await loadGlobalScript(
        ADDONS_BASE + 'laz-perf/lib/web/laz-perf.js',
        'createLazPerf',
      );
      if (typeof factory !== 'function') {
        throw new Error('laz-perf failed to initialize');
      }
      return factory({
        locateFile(file) {
          return ADDONS_BASE + 'laz-perf/lib/web/' + file;
        },
      });
    })().catch((err) => {
      lazPerfPromise = null;
      throw err;
    });
  }
  return lazPerfPromise;
}

function rgbOffsetForLASFormat(fmt) {
  switch (fmt) {
    case 2: return 20;
    case 3: return 28;
    case 5: return 28;
    case 7: return 30;
    case 8: return 30;
    case 10: return 30;
    default: return -1;
  }
}

export async function loadLASorLAZ(url, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const bytes = new Uint8Array(await resp.arrayBuffer());
  if (bytes.length < 227 || bytes[0] !== 0x4c || bytes[1] !== 0x41 || bytes[2] !== 0x53 || bytes[3] !== 0x46) {
    throw new Error('Invalid LAS/LAZ header signature');
  }

  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const verMajor = bytes[24];
  const verMinor = bytes[25];
  const offsetToPoints = dv.getUint32(96, true);
  const rawFormat = bytes[104];
  const isCompressed = (rawFormat & 0x80) !== 0;
  const pointFormat = rawFormat & 0x3f;
  const recordLen = dv.getUint16(105, true);
  let pointCount = dv.getUint32(107, true);
  if (verMajor === 1 && verMinor >= 4 && bytes.length >= 255) {
    const extCount = Number(dv.getBigUint64(247, true));
    if (extCount > 0) pointCount = extCount;
  }
  const scaleX = dv.getFloat64(131, true) || 0.001;
  const scaleY = dv.getFloat64(139, true) || 0.001;
  const scaleZ = dv.getFloat64(147, true) || 0.001;
  const offX = dv.getFloat64(155, true);
  const offY = dv.getFloat64(163, true);
  const offZ = dv.getFloat64(171, true);
  const minX = dv.getFloat64(187, true);
  const minY = dv.getFloat64(203, true);
  const minZ = dv.getFloat64(219, true);

  if (pointCount <= 0 || recordLen < 20) {
    throw new Error('LAS/LAZ file contains no readable points');
  }

  const stride = Math.max(1, Math.ceil(pointCount / MAX_POINT_CLOUD_POINTS));
  const outCount = Math.ceil(pointCount / stride);
  const positions = new Float32Array(outCount * 3);
  const rgbOff = rgbOffsetForLASFormat(pointFormat);
  const hasRGB = rgbOff > 0 && rgbOff + 6 <= recordLen;
  const colors = new Float32Array(outCount * 3);

  // Center in float64 using header min bounds to prevent float32 UTM jitter
  const originX = Number.isFinite(minX) ? minX : offX;
  const originY = Number.isFinite(minY) ? minY : offY;
  const originZ = Number.isFinite(minZ) ? minZ : offZ;

  let actual = 0;
  let maxColorVal = 0;

  const storePoint = (view, byteOff) => {
    const ix = view.getInt32(byteOff, true);
    const iy = view.getInt32(byteOff + 4, true);
    const iz = view.getInt32(byteOff + 8, true);
    const o3 = actual * 3;
    positions[o3] = ix * scaleX + (offX - originX);
    positions[o3 + 1] = iy * scaleY + (offY - originY);
    positions[o3 + 2] = iz * scaleZ + (offZ - originZ);
    if (hasRGB) {
      const r = view.getUint16(byteOff + rgbOff, true);
      const g = view.getUint16(byteOff + rgbOff + 2, true);
      const b = view.getUint16(byteOff + rgbOff + 4, true);
      if (r > maxColorVal) maxColorVal = r;
      if (g > maxColorVal) maxColorVal = g;
      if (b > maxColorVal) maxColorVal = b;
      colors[o3] = r;
      colors[o3 + 1] = g;
      colors[o3 + 2] = b;
    } else {
      const inten = view.getUint16(byteOff + 12, true);
      const c = inten > 0 ? Math.min(1, inten / 65535 + 0.25) : 0.82;
      colors[o3] = c;
      colors[o3 + 1] = c;
      colors[o3 + 2] = c;
    }
    actual++;
  };

  if (isCompressed) {
    const lp = await ensureLazPerf();
    const filePtr = lp._malloc(bytes.length);
    const ptPtr = lp._malloc(recordLen);
    const laszip = new lp.LASZip();
    try {
      lp.HEAPU8.set(bytes, filePtr);
      laszip.open(filePtr, bytes.length);
      const count = laszip.getCount();
      let heapBuf = lp.HEAPU8.buffer;
      let heapView = new DataView(heapBuf);
      for (let i = 0; i < count && actual < outCount; i++) {
        laszip.getPoint(ptPtr);
        if (i % stride === 0) {
          if (lp.HEAPU8.buffer !== heapBuf) {
            heapBuf = lp.HEAPU8.buffer;
            heapView = new DataView(heapBuf);
          }
          storePoint(heapView, ptPtr);
        }
      }
    } finally {
      laszip.delete();
      lp._free(ptPtr);
      lp._free(filePtr);
    }
  } else {
    const maxReadable = Math.min(pointCount, Math.floor((bytes.length - offsetToPoints) / recordLen));
    for (let i = 0; i < maxReadable && actual < outCount; i += stride) {
      storePoint(dv, offsetToPoints + i * recordLen);
    }
  }

  if (hasRGB) {
    const div = maxColorVal > 255 ? 65535 : (maxColorVal > 0 ? 255 : 1);
    for (let i = 0; i < actual * 3; i++) {
      colors[i] = maxColorVal > 0 ? THREE.MathUtils.clamp(colors[i] / div, 0, 1) : 0.82;
    }
  }

  const geo = new THREE.BufferGeometry();
  geo.setAttribute('position', new THREE.BufferAttribute(positions.subarray(0, actual * 3), 3));
  geo.setAttribute('color', new THREE.BufferAttribute(colors.subarray(0, actual * 3), 3));
  geo.computeBoundingSphere();
  const ptRadius = (geo.boundingSphere && Number.isFinite(geo.boundingSphere.radius) && geo.boundingSphere.radius > 0)
    ? geo.boundingSphere.radius
    : 1.0;
  const mat = new THREE.PointsMaterial({
    size: Math.max(ptRadius * 0.012, 0.01),
    sizeAttenuation: true,
    color: 0xffffff,
    vertexColors: true,
  });
  const pts = new THREE.Points(geo, mat);
  pts.name = fileName;
  return pts;
}

export async function loadPTSorPTX(url, ext, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const text = await resp.text();
  const lines = text.split(/\r?\n/);

  const pos = [];
  const col = [];
  let hasColor = false;
  let startLine = 0;

  if (ext === 'ptx') {
    // Leica PTX header: cols, rows, scanner pos (1), scanner axes (3), 4x4 transform (4) = 10 lines
    startLine = 10;
  } else if (lines.length > 0 && /^\s*\d+\s*$/.test(lines[0])) {
    startLine = 1;
  }

  const totalData = Math.max(1, lines.length - startLine);
  const stride = Math.max(1, Math.ceil(totalData / MAX_POINT_CLOUD_POINTS));
  let originX = null, originY = null, originZ = null;

  for (let i = startLine; i < lines.length; i += stride) {
    const line = lines[i].trim();
    if (!line || line.startsWith('#') || line.startsWith('//')) continue;
    const parts = line.split(/[\s,;]+/).map(Number);
    if (parts.length < 3 || !Number.isFinite(parts[0]) || !Number.isFinite(parts[1]) || !Number.isFinite(parts[2])) {
      continue;
    }
    if (ext === 'ptx' && parts[0] === 0 && parts[1] === 0 && parts[2] === 0 && (parts[3] === 0 || parts[3] === undefined)) {
      continue; // PTX empty grid sample
    }
    if (originX === null) {
      originX = parts[0];
      originY = parts[1];
      originZ = parts[2];
    }
    pos.push(parts[0] - originX, parts[1] - originY, parts[2] - originZ);
    if (parts.length >= 7 && Number.isFinite(parts[4]) && Number.isFinite(parts[5]) && Number.isFinite(parts[6])) {
      hasColor = true;
      let r = parts[4], g = parts[5], b = parts[6];
      if (r > 1 || g > 1 || b > 1) { r /= 255; g /= 255; b /= 255; }
      col.push(THREE.MathUtils.clamp(r, 0, 1), THREE.MathUtils.clamp(g, 0, 1), THREE.MathUtils.clamp(b, 0, 1));
    } else if (parts.length >= 6 && Number.isFinite(parts[3]) && Number.isFinite(parts[4]) && Number.isFinite(parts[5])) {
      hasColor = true;
      let r = parts[3], g = parts[4], b = parts[5];
      if (r > 1 || g > 1 || b > 1) { r /= 255; g /= 255; b /= 255; }
      col.push(THREE.MathUtils.clamp(r, 0, 1), THREE.MathUtils.clamp(g, 0, 1), THREE.MathUtils.clamp(b, 0, 1));
    } else {
      col.push(0.83, 0.83, 0.83);
    }
  }

  if (pos.length < 3) {
    throw new Error('No readable points found in ' + fileName);
  }
  const geo = new THREE.BufferGeometry();
  geo.setAttribute('position', new THREE.Float32BufferAttribute(pos, 3));
  if (hasColor) {
    geo.setAttribute('color', new THREE.Float32BufferAttribute(col, 3));
  }
  geo.computeBoundingSphere();
  const ptRadius = (geo.boundingSphere && Number.isFinite(geo.boundingSphere.radius) && geo.boundingSphere.radius > 0)
    ? geo.boundingSphere.radius
    : 1.0;
  const mat = new THREE.PointsMaterial({
    size: Math.max(ptRadius * 0.012, 0.01),
    sizeAttenuation: true,
    color: hasColor ? 0xffffff : 0xd4d4d4,
    vertexColors: hasColor,
  });
  const pts = new THREE.Points(geo, mat);
  pts.name = fileName;
  return pts;
}
