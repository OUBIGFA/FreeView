import * as THREE from 'three/webgpu';
import { pass, mrt, normalView, builtinAOContext, screenUV, renderOutput } from 'three/tsl';
import { ao } from 'three/addons/tsl/display/GTAONode.js';
import { fxaa } from 'three/addons/tsl/display/FXAANode.js';
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { GLTFGaussianSplatLoaderExtension } from 'three/addons/loaders/GLTFGaussianSplatLoaderExtension.js';
import { DRACOLoader } from 'three/addons/loaders/DRACOLoader.js';
import { KTX2Loader } from 'three/addons/loaders/KTX2Loader.js';
import { FBXLoader } from 'three/addons/loaders/FBXLoader.js';
import { OBJLoader } from 'three/addons/loaders/OBJLoader.js';
import { MTLLoader } from 'three/addons/loaders/MTLLoader.js';
import { USDLoader } from 'three/addons/loaders/USDLoader.js';
import { ColladaLoader } from 'three/addons/loaders/ColladaLoader.js';
import { KMZLoader } from 'three/addons/loaders/KMZLoader.js';
import { TDSLoader } from 'three/addons/loaders/TDSLoader.js';
import { STLLoader } from 'three/addons/loaders/STLLoader.js';
import { PLYLoader } from 'three/addons/loaders/PLYLoader.js';
import { GaussianSplatPLYLoader } from 'three/addons/loaders/GaussianSplatPLYLoader.js';
import { SPLATLoader } from 'three/addons/loaders/SPLATLoader.js';
import { SPZLoader } from 'three/addons/loaders/SPZLoader.js';
import { KSPLATLoader } from 'three/addons/loaders/KSPLATLoader.js';
import { GaussianSplat } from 'three/addons/objects/GaussianSplat.js';
import { ThreeMFLoader } from 'three/addons/loaders/3MFLoader.js';
import { AMFLoader } from 'three/addons/loaders/AMFLoader.js';
import { VRMLLoader } from 'three/addons/loaders/VRMLLoader.js';
import { VOXLoader, buildMesh as buildVoxMesh } from 'three/addons/loaders/VOXLoader.js';
import { LWOLoader } from 'three/addons/loaders/LWOLoader.js';
import { MD2Loader } from 'three/addons/loaders/MD2Loader.js';
import { PCDLoader } from 'three/addons/loaders/PCDLoader.js';
import { XYZLoader } from 'three/addons/loaders/XYZLoader.js';
import { VTKLoader } from 'three/addons/loaders/VTKLoader.js';
import { TGALoader } from 'three/addons/loaders/TGALoader.js';
import { DDSLoader } from 'three/addons/loaders/DDSLoader.js';
import { TIFFLoader } from 'three/addons/loaders/TIFFLoader.js';
import { MeshoptDecoder } from 'three/addons/libs/meshopt_decoder.module.js';
import { mergeGeometries } from 'three/addons/utils/BufferGeometryUtils.js';
import { loadOCCTCAD, loadIFC, loadDXF, loadCityGML, loadOFF } from './loaders_cad.js';
import { loadOpenVDB, loadNRRD, loadMetaIO, loadDICOM, loadVTKXML, loadNetCDF, loadLASorLAZ, loadPTSorPTX } from './loaders_sci.js';

const APP_BASE = 'freeview3d://app/three/';
const BG_COLOR = 0x181818;
const OIDN_WEIGHTS_URL = APP_BASE + 'addons/oidn-weights/rt_hdr_alb_nrm_small.tza';
const RT_MAX_SAMPLES = 48;
const DRAG_COPY_GUARD_MS = 650;
const MAX_MERGED_VERTICES = 2500000;

function post(payload) {
  try {
    if (window.nsgo && typeof window.nsgo.postMessage === 'function') {
      window.nsgo.postMessage(JSON.stringify(payload));
    }
  } catch (_) {
    // ignore bridge errors during shutdown
  }
}

window.addEventListener('error', (event) => {
  post({ type: 'error', message: event.message || 'Viewer script error' });
});

window.addEventListener('unhandledrejection', (event) => {
  const reason = event.reason;
  const msg = reason && reason.message ? reason.message : String(reason || 'Unhandled promise rejection');
  post({ type: 'error', message: msg });
});

const container = document.getElementById('viewport');

const renderer = new THREE.WebGPURenderer({
  antialias: true,
  alpha: false,
  powerPreference: 'high-performance',
});
let lastViewportW = Math.max(1, container.clientWidth);
let lastViewportH = Math.max(1, container.clientHeight);
let lastPixelRatio = Math.min(window.devicePixelRatio || 1, 2);
renderer.setPixelRatio(lastPixelRatio);
renderer.setSize(lastViewportW, lastViewportH, false);
renderer.domElement.style.width = '';
renderer.domElement.style.height = '';
renderer.outputColorSpace = THREE.SRGBColorSpace;
renderer.toneMapping = THREE.AgXToneMapping;
renderer.toneMappingExposure = 1.05;
renderer.shadowMap.enabled = true;
renderer.shadowMap.type = THREE.PCFSoftShadowMap;
renderer.shadowMap.autoUpdate = false;
renderer.shadowMap.needsUpdate = true;
container.appendChild(renderer.domElement);

function markShadowDirty() {
  renderer.shadowMap.needsUpdate = true;
}

let rendererReady = false;
let isWebGPU = false;
let backendName = 'WebGL2';
const pendingMessages = [];

const scene = new THREE.Scene();
const bgColor = new THREE.Color(BG_COLOR);
scene.background = bgColor;

const studioEnvCache = new Map();
let activeEnvTexture = null;

function smoothstep(edge0, edge1, x) {
  const t = Math.max(0, Math.min(1, (x - edge0) / (edge1 - edge0)));
  return t * t * (3 - 2 * t);
}

function softboxWeight(dx, dy, dz, cx, cy, cz, rx, ry, softness) {
  const dirLen = Math.hypot(cx, cy, cz) || 1;
  const nx = cx / dirLen;
  const ny = cy / dirLen;
  const nz = cz / dirLen;
  const dot = dx * nx + dy * ny + dz * nz;
  if (dot <= 0) return 0;
  let ux = -nz;
  let uy = 0;
  let uz = nx;
  const uLen = Math.hypot(ux, uy, uz);
  if (uLen < 1e-4) {
    ux = 1; uy = 0; uz = 0;
  } else {
    ux /= uLen; uz /= uLen;
  }
  const vx = ny * uz - nz * uy;
  const vy = nz * ux - nx * uz;
  const vz = nx * uy - ny * ux;
  const px = (dx * ux + dy * uy + dz * uz) / dot;
  const py = (dx * vx + dy * vy + dz * vz) / dot;
  const wx = 1 - smoothstep(rx, rx + softness, Math.abs(px));
  const wy = 1 - smoothstep(ry, ry + softness, Math.abs(py));
  return wx * wy * Math.pow(dot, 0.35);
}

function createStudioHDRI(preset) {
  const width = 512;
  const height = 256;
  const data = new Uint16Array(width * height * 4);
  const toHalf = THREE.DataUtils.toHalfFloat;

  let panels;
  let skyTop, skyHorizon, groundColor, sunDir, sunColor;

  if (preset === 'contrast') {
    skyTop = [0.16, 0.17, 0.20];
    skyHorizon = [0.09, 0.10, 0.11];
    groundColor = [0.03, 0.03, 0.035];
    panels = [
      { dir: [0.62, 0.68, 0.56], rx: 0.42, ry: 0.36, soft: 0.22, col: [15.5, 14.6, 13.4] },
      { dir: [-0.82, 0.28, 0.42], rx: 0.35, ry: 0.55, soft: 0.35, col: [2.2, 2.7, 3.6] },
      { dir: [0.08, 0.58, -0.84], rx: 0.85, ry: 0.16, soft: 0.16, col: [10.5, 11.2, 12.6] },
      { dir: [0.0, 0.98, 0.05], rx: 0.65, ry: 0.55, soft: 0.35, col: [2.4, 2.5, 2.7] },
    ];
  } else if (preset === 'soft') {
    skyTop = [0.95, 0.98, 1.04];
    skyHorizon = [0.58, 0.60, 0.64];
    groundColor = [0.22, 0.22, 0.23];
    panels = [
      { dir: [0.0, 1.0, 0.0], rx: 1.4, ry: 1.4, soft: 0.85, col: [4.2, 4.25, 4.35] },
      { dir: [0.55, 0.52, 0.65], rx: 0.85, ry: 0.65, soft: 0.55, col: [5.2, 5.1, 4.95] },
      { dir: [-0.72, 0.38, 0.45], rx: 0.90, ry: 0.65, soft: 0.55, col: [3.6, 3.8, 4.15] },
      { dir: [0.05, 0.45, -0.88], rx: 1.0, ry: 0.45, soft: 0.45, col: [3.2, 3.35, 3.6] },
    ];
  } else if (preset === 'outdoor') {
    skyTop = [0.32, 0.62, 1.28];
    skyHorizon = [0.92, 0.96, 1.02];
    groundColor = [0.16, 0.15, 0.14];
    sunDir = new THREE.Vector3(0.55, 0.62, 0.56).normalize();
    sunColor = [26.0, 22.8, 18.2];
    panels = [
      { dir: [-0.65, 0.48, -0.58], rx: 1.1, ry: 0.65, soft: 0.65, col: [1.3, 1.65, 2.25] },
    ];
  } else {
    // Default F3D-inspired neutral studio cyclorama with crisp softbox highlights
    skyTop = [0.34, 0.37, 0.42];
    skyHorizon = [0.20, 0.21, 0.24];
    groundColor = [0.05, 0.05, 0.06];
    panels = [
      { dir: [0.0, 0.98, 0.12], rx: 0.88, ry: 0.65, soft: 0.36, col: [4.8, 4.9, 5.1] },
      { dir: [0.64, 0.56, 0.52], rx: 0.48, ry: 0.44, soft: 0.26, col: [9.2, 8.8, 8.2] },
      { dir: [-0.78, 0.32, 0.52], rx: 0.46, ry: 0.60, soft: 0.34, col: [3.2, 3.6, 4.3] },
      { dir: [0.12, 0.52, -0.84], rx: 0.90, ry: 0.20, soft: 0.18, col: [6.2, 6.6, 7.3] },
    ];
  }

  for (let y = 0; y < height; y++) {
    const v = (y + 0.5) / height;
    const theta = v * Math.PI;
    const sinT = Math.sin(theta);
    const cosT = Math.cos(theta);

    for (let x = 0; x < width; x++) {
      const u = (x + 0.5) / width;
      const phi = (u - 0.5) * Math.PI * 2;
      const dx = sinT * Math.sin(phi);
      // DataTexture defaults to flipY=false (y=0 is bottom/south pole, y=height-1 is top/north pole).
      const dy = -cosT;
      const dz = sinT * Math.cos(phi);

      let r, g, b;
      if (dy >= 0) {
        const t = Math.pow(dy, 0.55);
        r = skyHorizon[0] * (1 - t) + skyTop[0] * t;
        g = skyHorizon[1] * (1 - t) + skyTop[1] * t;
        b = skyHorizon[2] * (1 - t) + skyTop[2] * t;
      } else {
        const t = smoothstep(0, -0.35, dy);
        r = skyHorizon[0] * 0.55 * (1 - t) + groundColor[0] * t;
        g = skyHorizon[1] * 0.55 * (1 - t) + groundColor[1] * t;
        b = skyHorizon[2] * 0.55 * (1 - t) + groundColor[2] * t;
      }

      for (const p of panels) {
        const w = softboxWeight(dx, dy, dz, p.dir[0], p.dir[1], p.dir[2], p.rx, p.ry, p.soft);
        if (w > 0) {
          r += p.col[0] * w;
          g += p.col[1] * w;
          b += p.col[2] * w;
        }
      }

      if (sunDir) {
        const sdot = Math.max(0, dx * sunDir.x + dy * sunDir.y + dz * sunDir.z);
        const disk = smoothstep(0.9965, 0.9992, sdot);
        const halo = Math.pow(sdot, 36) * 0.22;
        const s = disk + halo;
        if (s > 0) {
          r += sunColor[0] * s;
          g += sunColor[1] * s;
          b += sunColor[2] * s;
        }
      }

      const idx = (y * width + x) * 4;
      data[idx] = toHalf(Math.min(r, 65000));
      data[idx + 1] = toHalf(Math.min(g, 65000));
      data[idx + 2] = toHalf(Math.min(b, 65000));
      data[idx + 3] = toHalf(1.0);
    }
  }

  const tex = new THREE.DataTexture(data, width, height, THREE.RGBAFormat, THREE.HalfFloatType);
  tex.mapping = THREE.EquirectangularReflectionMapping;
  tex.colorSpace = THREE.LinearSRGBColorSpace;
  tex.minFilter = THREE.LinearFilter;
  tex.magFilter = THREE.LinearFilter;
  tex.generateMipmaps = false;
  tex.needsUpdate = true;
  return tex;
}

function getStudioHDRI(preset) {
  const key = preset || 'studio';
  let tex = studioEnvCache.get(key);
  if (!tex) {
    tex = createStudioHDRI(key);
    studioEnvCache.set(key, tex);
  }
  return tex;
}

activeEnvTexture = getStudioHDRI('studio');
scene.environment = activeEnvTexture;
scene.environmentIntensity = 1.05;

const perspCamera = new THREE.PerspectiveCamera(40, 1, 0.01, 1000);
const orthoCamera = new THREE.OrthographicCamera(-2, 2, 2, -2, 0.01, 1000);
let activeCamera = perspCamera;

const controls = new OrbitControls(activeCamera, renderer.domElement);
controls.enableDamping = true;
controls.dampingFactor = 0.08;
controls.screenSpacePanning = true;
controls.autoRotateSpeed = 1.6;

const lightRig = new THREE.Group();
const hemiLight = new THREE.HemisphereLight(0xf6f8fc, 0x2a2d33, 0.65);
const keyLight = new THREE.DirectionalLight(0xfff9f2, 2.2);
keyLight.position.set(5, 8, 6);
keyLight.castShadow = true;
keyLight.shadow.mapSize.set(2048, 2048);
keyLight.shadow.bias = -0.0004;
keyLight.shadow.normalBias = 0.02;
const fillLight = new THREE.DirectionalLight(0xdce8ff, 0.9);
fillLight.position.set(-6, 4, 4);
const rimLight = new THREE.DirectionalLight(0xf2f6ff, 1.0);
rimLight.position.set(1, 5, -7);
lightRig.add(hemiLight, keyLight, fillLight, rimLight);
scene.add(lightRig);

const helpersGroup = new THREE.Group();
scene.add(helpersGroup);

let gridHelper = null;
let axesHelper = null;
const shadowPlaneGeo = new THREE.PlaneGeometry(1, 1);
shadowPlaneGeo.rotateX(-Math.PI / 2);
const shadowPlaneMat = new THREE.ShadowMaterial({ opacity: 0.34, depthWrite: false });
const shadowPlane = new THREE.Mesh(shadowPlaneGeo, shadowPlaneMat);
shadowPlane.receiveShadow = true;
shadowPlane.visible = false;
helpersGroup.add(shadowPlane);

// Soft radial-faded dark studio floor used during GPU path tracing for
// physically-based contact shadows that blend seamlessly into the lightbox background.
function createRadialFloorAlphaTexture() {
  const size = 256;
  const data = new Uint8Array(size * size * 4);
  for (let y = 0; y < size; y++) {
    const dy = (y + 0.5) / size - 0.5;
    for (let x = 0; x < size; x++) {
      const dx = (x + 0.5) / size - 0.5;
      const r = Math.hypot(dx, dy);
      const fade = 1.0 - smoothstep(0.16, 0.48, r);
      const v = Math.round(fade * fade * 255);
      const idx = (y * size + x) * 4;
      data[idx] = v;
      data[idx + 1] = v;
      data[idx + 2] = v;
      data[idx + 3] = 255;
    }
  }
  const tex = new THREE.DataTexture(data, size, size, THREE.RGBAFormat);
  tex.minFilter = THREE.LinearFilter;
  tex.magFilter = THREE.LinearFilter;
  tex.generateMipmaps = false;
  tex.needsUpdate = true;
  return tex;
}

const ptFloorAlphaTexture = createRadialFloorAlphaTexture();
const ptShadowCatcherGeo = new THREE.CircleGeometry(1, 64);
ptShadowCatcherGeo.rotateX(-Math.PI / 2);
const ptShadowCatcherMat = new THREE.MeshStandardMaterial({
  color: 0x050506,
  roughness: 0.72,
  metalness: 0.02,
  transparent: true,
  opacity: 0.9,
  alphaMap: ptFloorAlphaTexture,
});
const ptShadowCatcher = new THREE.Mesh(ptShadowCatcherGeo, ptShadowCatcherMat);
ptShadowCatcher.visible = false;
scene.add(ptShadowCatcher);

// Post-processing GTAO + FXAA pipeline (WebGPU raster mode)
let renderPipeline = null;
let aoPassNode = null;
let pipelineCamera = null;
let pipelineFailed = false;

// Lazy-loaded GPU Path Tracer + Intel OIDN AI Denoiser state
let ptModulePromise = null;
let ptModule = null;
let oidnModule = null;
let pathTracer = null;
let oidnDenoiser = null;
let ptReady = false;
let ptBuilding = false;
let ptSceneDirty = false;
let ptNeedsCameraSync = false;
let ptComplete = false;
let ptUsingPTMaterials = false;
let ptBuildSeq = 0;
let ptLastReport = 0;
let ptLastSamples = 0;

const upRoot = new THREE.Group();
scene.add(upRoot);
let modelRoot = null;
let currentToken = 0;
let loadSeq = 0;
let modelRadius = 1.0;
let modelCenter = new THREE.Vector3(0, 0.5, 0);
let modelSize = new THREE.Vector3(1, 1, 1);
let loadedStats = { meshCount: 0, vertexCount: 0, triangleCount: 0, materialCount: 0 };
let emaFrameMs = 8.0;
let activeRenderDPR = lastPixelRatio;
let wheelInteracting = false;
let wheelSettleTimer = 0;

let mixer = null;
let animClips = [];
let animAction = null;
let animIndex = 0;
let animPlaying = false;
let animDuration = 0;
let lastAnimReport = 0;

const nodeById = new Map();

const studioMatCapTexture = createStudioMatCapTexture();
const uvCheckerTexture = createUVCheckerTexture();

const sharedClayMat = new THREE.MeshStandardMaterial({
  color: 0xdcdcdc,
  roughness: 0.72,
  metalness: 0.0,
  envMapIntensity: 0.55,
});

const sharedClayWireBaseMat = new THREE.MeshStandardMaterial({
  color: 0xdcdcdc,
  roughness: 0.72,
  metalness: 0.0,
  envMapIntensity: 0.55,
  polygonOffset: true,
  polygonOffsetFactor: 1,
  polygonOffsetUnits: 1,
});

const sharedWireOverlayMat = new THREE.MeshBasicMaterial({
  color: 0x161616,
  wireframe: true,
  transparent: true,
  opacity: 0.44,
  depthWrite: false,
});

const sharedPureWireMat = new THREE.MeshBasicMaterial({
  color: 0xd4d4d4,
  wireframe: true,
  transparent: true,
  opacity: 0.85,
});

const sharedNormalSmoothMat = new THREE.MeshNormalMaterial({ flatShading: false });
const sharedNormalFlatMat = new THREE.MeshNormalMaterial({ flatShading: true });

const sharedMatCapMat = new THREE.MeshMatcapMaterial({
  matcap: studioMatCapTexture,
});

const sharedUVMat = new THREE.MeshStandardMaterial({
  map: uvCheckerTexture,
  roughness: 0.55,
  metalness: 0.0,
  envMapIntensity: 0.35,
});

const dracoLoader = new DRACOLoader();
dracoLoader.setDecoderPath(APP_BASE + 'examples/jsm/libs/draco/');

const ktx2Loader = new KTX2Loader();
ktx2Loader.setTranscoderPath(APP_BASE + 'examples/jsm/libs/basis/');

let options = {
  displayMode: 'material',
  lighting: 'studio',
  toneMapping: 'agx',
  ambientOcclusion: true,
  envBackdrop: false,
  envRotation: 0,
  rayTracing: false,
  rayTracingDenoise: true,
  grid: true,
  axis: true,
  groundShadow: true,
  orthographic: false,
  backfaceCulling: false,
  autoRotate: false,
  upDirection: '+Y',
};

let needsRender = true;
let controlsMoving = false;
const clock = new THREE.Clock();

function isCameraInteracting() {
  return controlsMoving || envDragging || wheelInteracting;
}

function syncInteractivePixelRatio() {
  const baseDPR = Math.min(window.devicePixelRatio || 1, 2);
  lastPixelRatio = baseDPR;
  const heavyScene = loadedStats.triangleCount >= 1200000 || loadedStats.meshCount >= 1200 || emaFrameMs > 24;
  const wantDPR = (isCameraInteracting() && heavyScene && baseDPR > 1) ? 1 : baseDPR;
  if (Math.abs(wantDPR - activeRenderDPR) > 0.01) {
    activeRenderDPR = wantDPR;
    renderer.setPixelRatio(wantDPR);
    renderer.setSize(lastViewportW, lastViewportH, false);
    renderer.domElement.style.width = '';
    renderer.domElement.style.height = '';
  }
}

controls.addEventListener('change', () => {
  needsRender = true;
  if (ptReady) {
    ptNeedsCameraSync = true;
    ptComplete = false;
  }
});
controls.addEventListener('start', () => {
  controlsMoving = true;
  syncInteractivePixelRatio();
  needsRender = true;
  if (ptReady) {
    ptNeedsCameraSync = true;
    ptComplete = false;
  }
});
controls.addEventListener('end', () => {
  controlsMoving = false;
  syncInteractivePixelRatio();
  needsRender = true;
  if (ptReady) {
    ptNeedsCameraSync = true;
    ptComplete = false;
  }
});

function createStudioMatCapTexture() {
  const size = 256;
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  const img = ctx.createImageData(size, size);
  const data = img.data;

  const keyDir = new THREE.Vector3(0.45, 0.62, 0.64).normalize();
  const fillDir = new THREE.Vector3(-0.68, 0.25, 0.68).normalize();
  const rimDir = new THREE.Vector3(0.0, 0.55, -0.83).normalize();
  const viewDir = new THREE.Vector3(0, 0, 1);
  const halfKey = keyDir.clone().add(viewDir).normalize();

  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const nx = (x / (size - 1)) * 2 - 1;
      const ny = 1 - (y / (size - 1)) * 2;
      const r2 = nx * nx + ny * ny;
      const nz = r2 < 1 ? Math.sqrt(1 - r2) : 0;
      const n = new THREE.Vector3(nx, ny, nz).normalize();

      const diffKey = Math.max(0, n.dot(keyDir));
      const diffFill = Math.max(0, n.dot(fillDir));
      const specKey = Math.pow(Math.max(0, n.dot(halfKey)), 42);
      const fresnel = Math.pow(1 - Math.max(0, n.dot(viewDir)), 2.6);
      const rim = Math.max(0, n.dot(rimDir)) * 0.35 + fresnel * 0.28;

      const base = 0.14 + diffKey * 0.62 + diffFill * 0.20 + rim * 0.30;
      const r = Math.min(1, base * 0.98 + specKey * 0.52);
      const g = Math.min(1, base * 0.99 + specKey * 0.52);
      const b = Math.min(1, base * 1.02 + specKey * 0.55);

      const idx = (y * size + x) * 4;
      data[idx] = Math.round(Math.pow(r, 1 / 2.2) * 255);
      data[idx + 1] = Math.round(Math.pow(g, 1 / 2.2) * 255);
      data[idx + 2] = Math.round(Math.pow(b, 1 / 2.2) * 255);
      data[idx + 3] = 255;
    }
  }
  ctx.putImageData(img, 0, 0);
  const tex = new THREE.CanvasTexture(canvas);
  tex.colorSpace = THREE.SRGBColorSpace;
  tex.needsUpdate = true;
  return tex;
}

function createUVCheckerTexture() {
  const size = 512;
  const cells = 8;
  const step = size / cells;
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');

  const palette = [
    '#363a42', '#4a505c', '#5e6472', '#475666',
    '#594b54', '#4b5b52', '#645c4b', '#4d5264',
  ];
  const letters = 'ABCDEFGH';

  for (let row = 0; row < cells; row++) {
    for (let col = 0; col < cells; col++) {
      const x = col * step;
      const y = row * step;
      const even = (row + col) % 2 === 0;
      ctx.fillStyle = even ? '#d8dce2' : palette[(row + col) % palette.length];
      ctx.fillRect(x, y, step, step);

      ctx.strokeStyle = even ? 'rgba(24,24,24,0.16)' : 'rgba(255,255,255,0.16)';
      ctx.lineWidth = 1;
      ctx.strokeRect(x + 0.5, y + 0.5, step - 1, step - 1);
      ctx.beginPath();
      ctx.moveTo(x + step / 2, y);
      ctx.lineTo(x + step / 2, y + step);
      ctx.moveTo(x, y + step / 2);
      ctx.lineTo(x + step, y + step / 2);
      ctx.stroke();

      ctx.fillStyle = even ? '#202226' : '#f0f2f5';
      ctx.font = '600 18px "Segoe UI", sans-serif';
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText(letters[col] + String(cells - row), x + step / 2, y + step / 2);

      ctx.fillStyle = even ? '#555b66' : '#c6ccd6';
      ctx.fillRect(x + step / 2 - 4, y + 4, 8, 3);
    }
  }

  const tex = new THREE.CanvasTexture(canvas);
  tex.colorSpace = THREE.SRGBColorSpace;
  tex.wrapS = THREE.RepeatWrapping;
  tex.wrapT = THREE.RepeatWrapping;
  tex.anisotropy = 8;
  tex.needsUpdate = true;
  return tex;
}

function createLoadingManager() {
  const manager = new THREE.LoadingManager();
  manager.addHandler(/\.tga$/i, new TGALoader(manager));
  manager.addHandler(/\.dds$/i, new DDSLoader(manager));
  manager.addHandler(/\.tiff?$/i, new TIFFLoader(manager));
  manager.addHandler(/\.ktx2$/i, ktx2Loader);
  return manager;
}

function disposeObject(root) {
  if (!root) return;
  const sharedMats = new Set([
    sharedClayMat,
    sharedClayWireBaseMat,
    sharedWireOverlayMat,
    sharedPureWireMat,
    sharedNormalSmoothMat,
    sharedNormalFlatMat,
    sharedMatCapMat,
    sharedUVMat,
  ]);
  const disposedGeos = new Set();
  const disposedMats = new Set();
  const disposedTex = new Set();

  const disposeMaterial = (mat) => {
    if (!mat || sharedMats.has(mat) || disposedMats.has(mat)) return;
    disposedMats.add(mat);
    for (const key of Object.keys(mat)) {
      const val = mat[key];
      let isEnvTex = val === activeEnvTexture;
      if (!isEnvTex && val && val.isTexture) {
        for (const cached of studioEnvCache.values()) {
          if (cached === val) {
            isEnvTex = true;
            break;
          }
        }
      }
      if (val && val.isTexture && val !== studioMatCapTexture && val !== uvCheckerTexture && !isEnvTex && !disposedTex.has(val)) {
        disposedTex.add(val);
        val.dispose();
      }
    }
    mat.dispose();
  };

  root.traverse((obj) => {
    if (obj.isGaussianSplat && typeof obj.dispose === 'function') {
      obj.dispose();
      if (obj.splatGeometry && !disposedGeos.has(obj.splatGeometry)) {
        disposedGeos.add(obj.splatGeometry);
        obj.splatGeometry.dispose();
      }
      return;
    }
    if (obj.userData && obj.userData.__volumeTexture) {
      const vt = obj.userData.__volumeTexture;
      if (!disposedTex.has(vt)) {
        disposedTex.add(vt);
        vt.dispose();
      }
    }
    if (obj.userData && obj.userData.__origMaterial) {
      const orig = obj.userData.__origMaterial;
      if (Array.isArray(orig)) orig.forEach(disposeMaterial);
      else disposeMaterial(orig);
    }
    if (obj.userData && obj.userData.__unlitMaterial) {
      const unlit = obj.userData.__unlitMaterial;
      if (Array.isArray(unlit)) unlit.forEach(disposeMaterial);
      else disposeMaterial(unlit);
    }
    if (obj.userData && obj.userData.__ptMaterial) {
      const ptm = obj.userData.__ptMaterial;
      if (Array.isArray(ptm)) ptm.forEach(disposeMaterial);
      else disposeMaterial(ptm);
    }
    if (obj.material) {
      if (Array.isArray(obj.material)) obj.material.forEach(disposeMaterial);
      else disposeMaterial(obj.material);
    }
    if (obj.geometry && !disposedGeos.has(obj.geometry)) {
      disposedGeos.add(obj.geometry);
      obj.geometry.dispose();
    }
  });
}

function clearModel() {
  ptBuildSeq++;
  ptReady = false;
  ptBuilding = false;
  ptSceneDirty = false;
  ptComplete = false;
  ptUsingPTMaterials = false;
  ptShadowCatcher.visible = false;
  lightRig.visible = true;
  helpersGroup.visible = true;
  if (mixer) {
    mixer.stopAllAction();
    mixer = null;
  }
  animClips = [];
  animAction = null;
  animIndex = 0;
  animPlaying = false;
  animDuration = 0;
  loadedStats = { meshCount: 0, vertexCount: 0, triangleCount: 0, materialCount: 0 };
  emaFrameMs = 8.0;
  nodeById.clear();
  if (modelRoot) {
    upRoot.remove(modelRoot);
    disposeObject(modelRoot);
    modelRoot = null;
  }
  markShadowDirty();
}

function ensureGeometryNormals(geo) {
  if (!geo || !geo.isBufferGeometry) return;
  if (!geo.attributes.normal) {
    geo.computeVertexNormals();
    geo.userData.__computedNormals = true;
  }
}

function buildDefaultGeometryMesh(geo, label) {
  ensureGeometryNormals(geo);
  const hasColor = Boolean(geo.attributes.color);
  const mat = new THREE.MeshStandardMaterial({
    color: hasColor ? 0xffffff : 0xc8ccd0,
    roughness: 0.48,
    metalness: 0.05,
    vertexColors: hasColor,
  });
  const mesh = new THREE.Mesh(geo, mat);
  mesh.name = label || 'Mesh';
  return mesh;
}

async function loadOBJWithOptionalMTL(url, manager) {
  const baseUrl = url.substring(0, url.lastIndexOf('/') + 1);
  const fileName = url.substring(url.lastIndexOf('/') + 1);
  const resp = await fetch(url);
  if (!resp.ok) {
    throw new Error('HTTP ' + resp.status + ' loading OBJ');
  }
  const objText = await resp.text();

  let mtlName = '';
  const headerSlice = objText.length > 65536 ? objText.slice(0, 65536) : objText;
  const match = headerSlice.match(/^\s*mtllib\s+(.+?)\s*$/m);
  if (match && match[1]) {
    mtlName = match[1].trim();
  } else {
    mtlName = fileName.replace(/\.obj$/i, '.mtl');
  }

  const objLoader = new OBJLoader(manager);
  if (mtlName) {
    try {
      const mtlUrl = baseUrl + encodeURIComponent(mtlName).replace(/%2F/g, '/');
      const mtlResp = await fetch(mtlUrl);
      if (mtlResp.ok) {
        const mtlText = await mtlResp.text();
        const mtlLoader = new MTLLoader(manager);
        mtlLoader.setResourcePath(baseUrl);
        const materials = mtlLoader.parse(mtlText, baseUrl);
        materials.preload();
        objLoader.setMaterials(materials);
      }
    } catch (_) {
      // MTL is optional
    }
  }
  return objLoader.parse(objText);
}

async function loadModelByExtension(url, fileName) {
  const ext = (fileName.split('.').pop() || '').toLowerCase();
  const manager = createLoadingManager();
  const baseUrl = url.substring(0, url.lastIndexOf('/') + 1);
  let root = null;
  let clips = [];

  switch (ext) {
    case 'glb':
    case 'gltf': {
      const loader = new GLTFLoader(manager);
      loader.setDRACOLoader(dracoLoader);
      loader.setKTX2Loader(ktx2Loader);
      loader.setMeshoptDecoder(MeshoptDecoder);
      loader.register((parser) => new GLTFGaussianSplatLoaderExtension(parser));
      const gltf = await loader.loadAsync(url);
      root = gltf.scene || (gltf.scenes && gltf.scenes[0]) || new THREE.Group();
      clips = gltf.animations || [];
      break;
    }
    case 'fbx': {
      const loader = new FBXLoader(manager);
      loader.setResourcePath(baseUrl);
      root = await loader.loadAsync(url);
      clips = root.animations || [];
      break;
    }
    case 'obj': {
      root = await loadOBJWithOptionalMTL(url, manager);
      break;
    }
    case 'usd':
    case 'usda':
    case 'usdc':
    case 'usdz': {
      const loader = new USDLoader(manager);
      root = await loader.loadAsync(url);
      clips = root.animations || [];
      break;
    }
    case 'dae': {
      const loader = new ColladaLoader(manager);
      loader.setResourcePath(baseUrl);
      const collada = await loader.loadAsync(url);
      root = collada.scene;
      clips = (collada.scene && collada.scene.animations) || collada.animations || [];
      break;
    }
    case 'kmz': {
      const loader = new KMZLoader(manager);
      const kmz = await loader.loadAsync(url);
      root = kmz.scene || new THREE.Group();
      break;
    }
    case '3ds': {
      const loader = new TDSLoader(manager);
      loader.setResourcePath(baseUrl);
      root = await loader.loadAsync(url);
      break;
    }
    case 'wrl':
    case 'vrml': {
      const loader = new VRMLLoader(manager);
      root = await loader.loadAsync(url);
      break;
    }
    case 'lwo': {
      const loader = new LWOLoader(manager);
      loader.setResourcePath(baseUrl);
      const res = await loader.loadAsync(url);
      const grp = new THREE.Group();
      for (const m of res.meshes || []) grp.add(m);
      root = grp;
      break;
    }
    case 'md2': {
      const loader = new MD2Loader(manager);
      const geo = await loader.loadAsync(url);
      root = buildDefaultGeometryMesh(geo, fileName);
      break;
    }
    case 'stl': {
      const loader = new STLLoader(manager);
      const geo = await loader.loadAsync(url);
      root = buildDefaultGeometryMesh(geo, fileName);
      break;
    }
    case 'ply': {
      const resp = await fetch(url);
      if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading PLY');
      const buf = await resp.arrayBuffer();
      const head = new TextDecoder('latin1').decode(new Uint8Array(buf, 0, Math.min(buf.byteLength, 8192)));
      const is3DGS = head.includes('f_dc_0') && head.includes('scale_0') && head.includes('rot_0') && head.includes('opacity');
      if (is3DGS) {
        const gsLoader = new GaussianSplatPLYLoader(manager);
        const gsGeo = gsLoader.parse(buf);
        const splat = new GaussianSplat(gsGeo);
        splat.name = fileName;
        root = splat;
      } else {
        const loader = new PLYLoader(manager);
        const geo = loader.parse(buf);
        if (!geo.index && !geo.attributes.normal && geo.attributes.position && geo.attributes.position.count > 0) {
          const ptsMat = new THREE.PointsMaterial({
            size: 0.03,
            sizeAttenuation: true,
            color: geo.attributes.color ? 0xffffff : 0xd4d4d4,
            vertexColors: Boolean(geo.attributes.color),
          });
          root = new THREE.Points(geo, ptsMat);
        } else {
          root = buildDefaultGeometryMesh(geo, fileName);
        }
      }
      break;
    }
    case 'splat': {
      const loader = new SPLATLoader(manager);
      const geo = await loader.loadAsync(url);
      const splat = new GaussianSplat(geo);
      splat.name = fileName;
      root = splat;
      break;
    }
    case 'spz': {
      const loader = new SPZLoader(manager);
      const geo = await loader.loadAsync(url);
      const splat = new GaussianSplat(geo);
      splat.name = fileName;
      root = splat;
      break;
    }
    case 'ksplat': {
      const loader = new KSPLATLoader(manager);
      const geo = await loader.loadAsync(url);
      const splat = new GaussianSplat(geo);
      splat.name = fileName;
      root = splat;
      break;
    }
    case 'off': {
      root = await loadOFF(url, fileName);
      break;
    }
    case 'step':
    case 'stp':
    case 'stpnc':
    case 'p21':
    case '210':
    case 'iges':
    case 'igs':
    case 'brep':
    case 'fcstd': {
      root = await loadOCCTCAD(url, ext, fileName);
      break;
    }
    case 'ifc': {
      root = await loadIFC(url, fileName);
      break;
    }
    case 'dxf': {
      root = await loadDXF(url, fileName);
      break;
    }
    case 'gml': {
      root = await loadCityGML(url, fileName);
      break;
    }
    case 'vdb': {
      root = await loadOpenVDB(url, fileName);
      break;
    }
    case 'nrrd':
    case 'nhdr': {
      root = await loadNRRD(url, fileName, manager);
      break;
    }
    case 'mhd':
    case 'mha': {
      root = await loadMetaIO(url, fileName);
      break;
    }
    case 'dcm': {
      root = await loadDICOM(url, fileName);
      break;
    }
    case 'vtp':
    case 'vtu':
    case 'vti':
    case 'vtr':
    case 'vts':
    case 'vtm': {
      root = await loadVTKXML(url, ext, fileName);
      break;
    }
    case 'nc':
    case 'cdf':
    case 'ncdf': {
      root = await loadNetCDF(url, fileName);
      break;
    }
    case 'las':
    case 'laz': {
      root = await loadLASorLAZ(url, fileName);
      break;
    }
    case 'pts':
    case 'ptx': {
      root = await loadPTSorPTX(url, ext, fileName);
      break;
    }
    case '3mf': {
      const loader = new ThreeMFLoader(manager);
      root = await loader.loadAsync(url);
      break;
    }
    case 'amf': {
      const loader = new AMFLoader(manager);
      root = await loader.loadAsync(url);
      break;
    }
    case 'drc': {
      const geo = await dracoLoader.loadAsync(url);
      root = buildDefaultGeometryMesh(geo, fileName);
      break;
    }
    case 'vox': {
      const loader = new VOXLoader(manager);
      const vox = await loader.loadAsync(url);
      if (vox && vox.scene) {
        root = vox.scene;
      } else {
        const grp = new THREE.Group();
        const chunks = Array.isArray(vox) ? vox : (vox && vox.chunks) || [];
        for (const chunk of chunks) {
          grp.add(buildVoxMesh(chunk));
        }
        root = grp;
      }
      break;
    }
    case 'vtk': {
      const loader = new VTKLoader(manager);
      const geo = await loader.loadAsync(url);
      root = buildDefaultGeometryMesh(geo, fileName);
      break;
    }
    case 'pcd': {
      const loader = new PCDLoader(manager);
      const pts = await loader.loadAsync(url);
      if (pts.material) {
        pts.material.size = Math.max(pts.material.size || 0.02, 0.025);
        pts.material.sizeAttenuation = true;
      }
      root = pts;
      break;
    }
    case 'xyz': {
      const loader = new XYZLoader(manager);
      const geo = await loader.loadAsync(url);
      const ptsMat = new THREE.PointsMaterial({
        size: 0.03,
        sizeAttenuation: true,
        color: geo.attributes.color ? 0xffffff : 0xd4d4d4,
        vertexColors: Boolean(geo.attributes.color),
      });
      root = new THREE.Points(geo, ptsMat);
      break;
    }
    default:
      throw new Error('Unsupported 3D format: .' + ext);
  }
  return { root, clips };
}

function prepareModelMeshes(root) {
  const matsSeen = new Set();
  let meshCount = 0;
  let vertexCount = 0;
  let triangleCount = 0;

  root.traverse((obj) => {
    if (obj.userData && obj.userData.__isWireOverlay) return;
    if (obj.isGaussianSplat) {
      meshCount++;
      if (obj.splatGeometry && obj.splatGeometry.attributes && obj.splatGeometry.attributes.position) {
        vertexCount += obj.splatGeometry.attributes.position.count;
      }
      obj.castShadow = false;
      obj.receiveShadow = false;
      return;
    }
    if (obj.userData && obj.userData.__isVolume) {
      meshCount++;
      obj.castShadow = false;
      obj.receiveShadow = false;
      if (obj.material) {
        obj.userData.__origMaterial = obj.material;
        matsSeen.add(obj.material);
      }
      return;
    }
    if (obj.isMesh) {
      meshCount++;
      ensureGeometryNormals(obj.geometry);
      if (obj.geometry && obj.geometry.attributes && obj.geometry.attributes.position) {
        vertexCount += obj.geometry.attributes.position.count;
        if (obj.geometry.index) {
          triangleCount += Math.floor(obj.geometry.index.count / 3);
        } else {
          triangleCount += Math.floor(obj.geometry.attributes.position.count / 3);
        }
      }
      if (!obj.material) {
        obj.material = new THREE.MeshStandardMaterial({
          color: 0xc8ccd0,
          roughness: 0.48,
          metalness: 0.05,
        });
      }
      obj.castShadow = true;
      obj.receiveShadow = true;
      obj.userData.__origMaterial = obj.material;

      const list = Array.isArray(obj.material) ? obj.material : [obj.material];
      for (const m of list) {
        if (!m) continue;
        matsSeen.add(m);
        if (m.userData.__origSide === undefined) {
          m.userData.__origSide = m.side;
          m.userData.__origPolyOffset = Boolean(m.polygonOffset);
          m.userData.__origPolyFactor = m.polygonOffsetFactor || 0;
          m.userData.__origPolyUnits = m.polygonOffsetUnits || 0;
        }
      }
    } else if (obj.isPoints) {
      meshCount++;
      if (obj.geometry && obj.geometry.attributes && obj.geometry.attributes.position) {
        vertexCount += obj.geometry.attributes.position.count;
      }
      if (obj.material) {
        obj.userData.__origMaterial = obj.material;
        matsSeen.add(obj.material);
      }
    } else if (obj.isLine) {
      meshCount++;
      if (obj.geometry && obj.geometry.attributes && obj.geometry.attributes.position) {
        vertexCount += obj.geometry.attributes.position.count;
      }
      if (obj.material) {
        obj.userData.__origMaterial = obj.material;
        matsSeen.add(obj.material);
      }
    }
  });

  return { meshCount, vertexCount, triangleCount, materialCount: matsSeen.size };
}

// mergeStaticModelMeshes coalesces multi-hundred/multi-thousand static leaf
// meshes sharing identical material and vertex-attribute layout into chunked
// BufferGeometries, cutting GPU draw calls on large CAD/BIM/kitbash/voxel
// scenes across all formats while preserving display modes and path tracing.
function mergeStaticModelMeshes(root, clips, rawStats) {
  if (!root || (clips && clips.length > 0) || !rawStats || rawStats.meshCount <= 256) {
    return;
  }
  try {
    root.updateMatrixWorld(true);
    const invRoot = new THREE.Matrix4().copy(root.matrixWorld).invert();
    const matIds = new Map();
    let nextMatId = 1;
    const buckets = new Map();

    const isChainVisible = (obj) => {
      let cur = obj;
      while (cur && cur !== root) {
        if (cur.visible === false) return false;
        cur = cur.parent;
      }
      return true;
    };

    root.traverse((obj) => {
      if (!obj.isMesh || obj.isSkinnedMesh || obj.isInstancedMesh || obj.isBatchedMesh || obj.isGaussianSplat) return;
      if (obj.userData && (obj.userData.__isWireOverlay || obj.userData.__isVolume)) return;
      if (obj.children.length > 0 || Array.isArray(obj.material) || !isChainVisible(obj)) return;
      const geo = obj.geometry;
      if (!geo || !geo.isBufferGeometry || !geo.attributes || !geo.attributes.position) return;
      if (geo.morphAttributes && Object.keys(geo.morphAttributes).length > 0) return;
      if (geo.groups && geo.groups.length > 1) return;
      const vCount = geo.attributes.position.count;
      if (vCount <= 0 || vCount > MAX_MERGED_VERTICES) return;

      let matId = matIds.get(obj.material);
      if (!matId) {
        matId = nextMatId++;
        matIds.set(obj.material, matId);
      }
      const attrNames = Object.keys(geo.attributes).sort();
      const attrSig = attrNames.map((k) => {
        const a = geo.attributes[k];
        return k + ':' + a.itemSize + ':' + (a.normalized ? 1 : 0);
      }).join(',');
      const flat = Boolean(geo.userData && geo.userData.__computedNormals);
      const key = matId + '|' + (geo.index ? 'I' : 'N') + '|' + (flat ? 'F' : 'S') + '|' + attrSig;
      let list = buckets.get(key);
      if (!list) {
        list = [];
        buckets.set(key, list);
      }
      list.push(obj);
    });

    const mergedGroup = new THREE.Group();
    mergedGroup.name = 'Merged Geometry';
    const removedGeos = [];
    let mergedAny = false;
    const relMat = new THREE.Matrix4();

    for (const list of buckets.values()) {
      if (list.length < 2) continue;
      let start = 0;
      while (start < list.length) {
        let verts = 0;
        let end = start;
        while (end < list.length) {
          const vc = list[end].geometry.attributes.position.count;
          if (end > start && verts + vc > MAX_MERGED_VERTICES) break;
          verts += vc;
          end++;
        }
        if (end - start < 2) {
          start = end;
          continue;
        }
        const slice = list.slice(start, end);
        start = end;
        const clones = [];
        for (const m of slice) {
          const g = m.geometry.clone();
          relMat.multiplyMatrices(invRoot, m.matrixWorld);
          g.applyMatrix4(relMat);
          clones.push(g);
        }
        const mergedGeo = mergeGeometries(clones, false);
        for (const c of clones) c.dispose();
        if (!mergedGeo) continue;

        const first = slice[0];
        mergedGeo.userData.__computedNormals = Boolean(first.geometry && first.geometry.userData.__computedNormals);
        const mat = first.userData.__origMaterial || first.material;
        const mergedMesh = new THREE.Mesh(mergedGeo, mat);
        mergedMesh.name = (mat && mat.name ? mat.name : (first.name || 'Part')) + ' (' + slice.length + ')';
        mergedMesh.castShadow = true;
        mergedMesh.receiveShadow = true;
        mergedMesh.userData.__origMaterial = mat;
        mergedGroup.add(mergedMesh);
        mergedAny = true;

        for (const m of slice) {
          if (m.parent) m.parent.remove(m);
          removedGeos.push(m.geometry);
        }
      }
    }

    if (!mergedAny) return;

    const stillUsedGeos = new Set();
    root.traverse((obj) => {
      if (obj.geometry) stillUsedGeos.add(obj.geometry);
    });
    for (const g of removedGeos) {
      if (g && !stillUsedGeos.has(g)) {
        g.dispose();
      }
    }

    const pruneEmpty = (node) => {
      for (let i = node.children.length - 1; i >= 0; i--) {
        const ch = node.children[i];
        pruneEmpty(ch);
        if (!ch.isMesh && !ch.isPoints && !ch.isLine && !ch.isLight && !ch.isCamera && ch.children.length === 0) {
          node.remove(ch);
        }
      }
    };
    pruneEmpty(root);
    root.add(mergedGroup);
  } catch (_) {
    // Keep original scene graph untouched if an exotic loader layout refuses merging.
  }
}

function buildUnlitForMaterial(origMat) {
  if (!origMat) return new THREE.MeshBasicMaterial({ color: 0xc8ccd0 });
  return new THREE.MeshBasicMaterial({
    color: origMat.color ? origMat.color.clone() : new THREE.Color(0xffffff),
    map: origMat.map || null,
    alphaMap: origMat.alphaMap || null,
    vertexColors: Boolean(origMat.vertexColors),
    transparent: Boolean(origMat.transparent),
    opacity: origMat.opacity !== undefined ? origMat.opacity : 1.0,
    alphaTest: origMat.alphaTest || 0,
    side: origMat.side,
  });
}

function getOrCreateUnlit(mesh) {
  if (mesh.userData.__unlitMaterial) {
    return mesh.userData.__unlitMaterial;
  }
  const orig = mesh.userData.__origMaterial;
  const unlit = Array.isArray(orig) ? orig.map(buildUnlitForMaterial) : buildUnlitForMaterial(orig);
  mesh.userData.__unlitMaterial = unlit;
  return unlit;
}

function convertMaterialForPathTracer(mat) {
  if (!mat) {
    return new THREE.MeshStandardMaterial({ color: 0xc8ccd0, roughness: 0.48, metalness: 0.05 });
  }
  if (mat.isMeshStandardMaterial || mat.isMeshPhysicalMaterial) {
    return mat;
  }
  let roughness = 0.55;
  if (typeof mat.shininess === 'number') {
    roughness = THREE.MathUtils.clamp(1 - Math.sqrt(Math.max(0, mat.shininess) / 100), 0.08, 0.95);
  }
  return new THREE.MeshStandardMaterial({
    color: mat.color ? mat.color.clone() : new THREE.Color(0xffffff),
    map: mat.map || null,
    normalMap: mat.normalMap || null,
    bumpMap: mat.bumpMap || null,
    bumpScale: mat.bumpScale || 1,
    emissive: mat.emissive ? mat.emissive.clone() : new THREE.Color(0x000000),
    emissiveMap: mat.emissiveMap || null,
    emissiveIntensity: mat.emissiveIntensity !== undefined ? mat.emissiveIntensity : 1,
    alphaMap: mat.alphaMap || null,
    roughness,
    metalness: 0.0,
    vertexColors: Boolean(mat.vertexColors),
    transparent: Boolean(mat.transparent),
    opacity: mat.opacity !== undefined ? mat.opacity : 1.0,
    alphaTest: mat.alphaTest || 0,
    side: mat.side,
  });
}

function getOrCreatePTMaterial(mesh) {
  const orig = mesh.userData.__origMaterial;
  if (!orig) return sharedClayMat;
  if (mesh.userData.__ptMaterial) return mesh.userData.__ptMaterial;
  const converted = Array.isArray(orig) ? orig.map(convertMaterialForPathTracer) : convertMaterialForPathTracer(orig);
  mesh.userData.__ptMaterial = converted;
  return converted;
}

function removeWireOverlays(root) {
  if (!root) return;
  const toRemove = [];
  root.traverse((obj) => {
    if (obj.userData && obj.userData.__isWireOverlay) {
      toRemove.push(obj);
    }
  });
  for (const overlay of toRemove) {
    if (overlay.parent) {
      overlay.parent.remove(overlay);
    }
  }
}

function attachWireOverlay(mesh) {
  let overlay;
  if (mesh.isSkinnedMesh && mesh.skeleton) {
    overlay = new THREE.SkinnedMesh(mesh.geometry, sharedWireOverlayMat);
    overlay.bind(mesh.skeleton, mesh.bindMatrix);
    overlay.position.copy(mesh.position);
    overlay.quaternion.copy(mesh.quaternion);
    overlay.scale.copy(mesh.scale);
    overlay.userData.__isWireOverlay = true;
    overlay.userData.__overlayOwner = mesh;
    overlay.raycast = () => {};
    overlay.renderOrder = 2;
    overlay.visible = mesh.visible;
    if (mesh.parent) {
      mesh.parent.add(overlay);
    }
    return;
  }
  overlay = new THREE.Mesh(mesh.geometry, sharedWireOverlayMat);
  overlay.userData.__isWireOverlay = true;
  overlay.raycast = () => {};
  overlay.renderOrder = 2;
  mesh.add(overlay);
}

function applySideAndOffset(matOrArr, sideMode, usePolyOffset) {
  const list = Array.isArray(matOrArr) ? matOrArr : [matOrArr];
  for (const m of list) {
    if (!m) continue;
    if (sideMode !== null) {
      m.side = sideMode;
    } else if (m.userData && m.userData.__origSide !== undefined) {
      m.side = m.userData.__origSide;
    }
    if (usePolyOffset) {
      m.polygonOffset = true;
      m.polygonOffsetFactor = 1;
      m.polygonOffsetUnits = 1;
    } else if (m.userData && m.userData.__origPolyOffset !== undefined) {
      m.polygonOffset = m.userData.__origPolyOffset;
      m.polygonOffsetFactor = m.userData.__origPolyFactor;
      m.polygonOffsetUnits = m.userData.__origPolyUnits;
    }
    m.needsUpdate = true;
  }
}

function applyDisplayMode() {
  if (!modelRoot) return;
  removeWireOverlays(modelRoot);

  const mode = options.displayMode || 'material';
  const side = options.backfaceCulling ? THREE.FrontSide : THREE.DoubleSide;

  sharedClayMat.side = side;
  sharedClayWireBaseMat.side = side;
  sharedPureWireMat.side = side;
  sharedNormalSmoothMat.side = side;
  sharedNormalFlatMat.side = side;
  sharedMatCapMat.side = side;
  sharedUVMat.side = side;
  sharedWireOverlayMat.color.setHex(mode === 'clay-wire' ? 0x1a1a1a : 0x121212);
  sharedWireOverlayMat.opacity = mode === 'clay-wire' ? 0.48 : 0.40;

  const meshes = [];
  modelRoot.traverse((obj) => {
    if (obj.userData && (obj.userData.__isWireOverlay || obj.userData.__isVolume)) return;
    if (obj.isGaussianSplat) return;
    if (obj.isMesh) meshes.push(obj);
  });

  for (const mesh of meshes) {
    const orig = mesh.userData.__origMaterial;
    switch (mode) {
      case 'material':
        mesh.material = orig;
        applySideAndOffset(orig, side, false);
        mesh.castShadow = true;
        mesh.receiveShadow = true;
        break;
      case 'material-wire':
        mesh.material = orig;
        applySideAndOffset(orig, side, true);
        mesh.castShadow = true;
        mesh.receiveShadow = true;
        attachWireOverlay(mesh);
        break;
      case 'clay':
        mesh.material = sharedClayMat;
        mesh.castShadow = true;
        mesh.receiveShadow = true;
        break;
      case 'clay-wire':
        mesh.material = sharedClayWireBaseMat;
        mesh.castShadow = true;
        mesh.receiveShadow = true;
        attachWireOverlay(mesh);
        break;
      case 'wireframe':
        mesh.material = sharedPureWireMat;
        mesh.castShadow = false;
        mesh.receiveShadow = false;
        break;
      case 'unlit': {
        const unlit = getOrCreateUnlit(mesh);
        mesh.material = unlit;
        applySideAndOffset(unlit, side, false);
        mesh.castShadow = false;
        mesh.receiveShadow = false;
        break;
      }
      case 'normals': {
        const flat = Boolean(mesh.geometry && mesh.geometry.userData.__computedNormals);
        mesh.material = flat ? sharedNormalFlatMat : sharedNormalSmoothMat;
        mesh.castShadow = false;
        mesh.receiveShadow = false;
        break;
      }
      case 'matcap':
        mesh.material = sharedMatCapMat;
        mesh.castShadow = true;
        mesh.receiveShadow = false;
        break;
      case 'uv':
        mesh.material = sharedUVMat;
        mesh.castShadow = true;
        mesh.receiveShadow = true;
        break;
      default:
        mesh.material = orig;
        applySideAndOffset(orig, side, false);
        break;
    }
  }

  const allowShadow = options.groundShadow && !modelHasSpecialShaderObjects() && (
    mode === 'material' || mode === 'material-wire' ||
    mode === 'clay' || mode === 'clay-wire' ||
    mode === 'matcap' || mode === 'uv'
  );
  shadowPlane.visible = allowShadow;
  keyLight.castShadow = allowShadow;
  if (allowShadow) {
    markShadowDirty();
  }

  applyToneMapping();
  needsRender = true;
}

function applyToneMapping() {
  const mode = options.displayMode || 'material';
  if (mode === 'unlit' || mode === 'normals') {
    renderer.toneMapping = THREE.NoToneMapping;
    return;
  }
  switch (options.toneMapping || 'agx') {
    case 'neutral':
      renderer.toneMapping = THREE.NeutralToneMapping;
      break;
    case 'aces':
      renderer.toneMapping = THREE.ACESFilmicToneMapping;
      break;
    case 'none':
      renderer.toneMapping = THREE.NoToneMapping;
      break;
    default:
      renderer.toneMapping = THREE.AgXToneMapping;
      break;
  }
}

function applyLightingPreset() {
  const preset = options.lighting || 'studio';
  activeEnvTexture = getStudioHDRI(preset);
  scene.environment = activeEnvTexture;

  const rotRad = THREE.MathUtils.degToRad(Number(options.envRotation) || 0);
  scene.environmentRotation.set(0, rotRad, 0);
  scene.backgroundRotation.set(0, rotRad, 0);

  if (options.envBackdrop) {
    scene.background = activeEnvTexture;
    scene.backgroundBlurriness = 0.48;
    scene.backgroundIntensity = preset === 'contrast' ? 0.35 : (preset === 'soft' ? 0.42 : 0.48);
  } else {
    scene.background = bgColor;
    scene.backgroundBlurriness = 0;
    scene.backgroundIntensity = 1.0;
  }

  if (preset === 'contrast') {
    hemiLight.intensity = 0.22;
    keyLight.intensity = 2.1;
    fillLight.intensity = 0.30;
    rimLight.intensity = 1.15;
    scene.environmentIntensity = 1.0;
    renderer.toneMappingExposure = 1.08;
    shadowPlaneMat.opacity = 0.44;
  } else if (preset === 'soft') {
    hemiLight.intensity = 0.65;
    keyLight.intensity = 1.0;
    fillLight.intensity = 0.72;
    rimLight.intensity = 0.45;
    scene.environmentIntensity = 0.95;
    renderer.toneMappingExposure = 1.0;
    shadowPlaneMat.opacity = 0.22;
  } else if (preset === 'outdoor') {
    hemiLight.intensity = 0.52;
    keyLight.intensity = 1.95;
    keyLight.color.setHex(0xfff1dc);
    fillLight.intensity = 0.48;
    fillLight.color.setHex(0xb8d4ff);
    rimLight.intensity = 0.55;
    scene.environmentIntensity = 1.05;
    renderer.toneMappingExposure = 1.02;
    shadowPlaneMat.opacity = 0.38;
  } else {
    hemiLight.intensity = 0.36;
    keyLight.intensity = 1.45;
    keyLight.color.setHex(0xfff9f2);
    fillLight.intensity = 0.50;
    fillLight.color.setHex(0xdce8ff);
    rimLight.intensity = 0.65;
    scene.environmentIntensity = 1.05;
    renderer.toneMappingExposure = 1.05;
    shadowPlaneMat.opacity = 0.34;
  }
  updateShadowBounds();
  if (ptReady && pathTracer) {
    scene.environmentIntensity = shouldUsePathTracer() ? (preset === 'soft' ? 0.78 : 0.88) : scene.environmentIntensity;
    pathTracer.updateEnvironment();
    ptComplete = false;
  }
  needsRender = true;
}

function applyUpAxisAndLayout(resetCam) {
  if (!modelRoot) return;
  upRoot.rotation.set(0, 0, 0);
  upRoot.position.set(0, 0, 0);

  switch (options.upDirection) {
    case '+Z':
      upRoot.rotation.x = -Math.PI / 2;
      break;
    case '-Z':
      upRoot.rotation.x = Math.PI / 2;
      break;
    case '-Y':
      upRoot.rotation.x = Math.PI;
      break;
    default:
      break;
  }

  upRoot.updateMatrixWorld(true);
  const box = new THREE.Box3();
  upRoot.traverse((obj) => {
    if (obj.isGaussianSplat) {
      if (obj.boundingBox === null) obj.computeBoundingBox();
      if (obj.boundingBox && !obj.boundingBox.isEmpty()) {
        const b = obj.boundingBox.clone().applyMatrix4(obj.matrixWorld);
        box.union(b);
      }
    }
  });
  if (box.isEmpty()) {
    box.setFromObject(upRoot);
  }
  if (box.isEmpty()) {
    box.setFromCenterAndSize(new THREE.Vector3(0, 0.5, 0), new THREE.Vector3(1, 1, 1));
  }
  const center = box.getCenter(new THREE.Vector3());

  upRoot.position.set(-center.x, -box.min.y, -center.z);
  upRoot.updateMatrixWorld(true);

  const groundedBox = new THREE.Box3();
  upRoot.traverse((obj) => {
    if (obj.isGaussianSplat && obj.boundingBox && !obj.boundingBox.isEmpty()) {
      const b = obj.boundingBox.clone().applyMatrix4(obj.matrixWorld);
      groundedBox.union(b);
    }
  });
  if (groundedBox.isEmpty()) {
    groundedBox.setFromObject(upRoot);
  }
  if (groundedBox.isEmpty()) {
    groundedBox.setFromCenterAndSize(new THREE.Vector3(0, 0.5, 0), new THREE.Vector3(1, 1, 1));
  }
  const sphere = groundedBox.getBoundingSphere(new THREE.Sphere());
  modelRadius = Math.max(sphere.radius, 0.001);
  modelCenter = groundedBox.getCenter(new THREE.Vector3());
  modelSize = groundedBox.getSize(new THREE.Vector3());

  rebuildHelpers();
  updateShadowBounds();
  if (resetCam) {
    frameCamera('reset');
  }
  needsRender = true;
}

function rebuildHelpers() {
  if (gridHelper) {
    helpersGroup.remove(gridHelper);
    gridHelper.geometry.dispose();
    gridHelper.material.dispose();
    gridHelper = null;
  }
  if (axesHelper) {
    helpersGroup.remove(axesHelper);
    axesHelper.geometry.dispose();
    axesHelper.material.dispose();
    axesHelper = null;
  }

  const footprint = Math.max(modelSize.x, modelSize.z, modelRadius * 2, 0.2);
  const gridSize = Math.max(footprint * 2.2, 0.5);
  gridHelper = new THREE.GridHelper(gridSize, 16, 0x3a3a3a, 0x262626);
  gridHelper.position.y = -modelRadius * 0.002;
  gridHelper.visible = Boolean(options.grid);
  helpersGroup.add(gridHelper);

  axesHelper = new THREE.AxesHelper(Math.max(modelRadius * 0.65, 0.15));
  axesHelper.position.y = modelRadius * 0.001;
  axesHelper.visible = Boolean(options.axis);
  helpersGroup.add(axesHelper);

  const planeSize = gridSize * 1.8;
  shadowPlane.scale.set(planeSize, 1, planeSize);
  shadowPlane.position.y = -modelRadius * 0.001;
  ptShadowCatcher.scale.set(planeSize * 1.6, 1, planeSize * 1.6);
  ptShadowCatcher.position.y = -modelRadius * 0.001;
  if (aoPassNode) {
    aoPassNode.radius.value = THREE.MathUtils.clamp(modelRadius * 0.22, 0.02, 2.5);
  }
}

function updateShadowBounds() {
  const d = Math.max(modelRadius * 1.8, 0.5);
  const rot = THREE.MathUtils.degToRad(Number(options.envRotation) || 0);
  const rotXZ = (ox, oz) => {
    const c = Math.cos(rot);
    const s = Math.sin(rot);
    return [ox * c + oz * s, -ox * s + oz * c];
  };
  const [kx, kz] = rotXZ(d * 1.4, d * 1.6);
  const [fx, fz] = rotXZ(-d * 1.8, d * 1.2);
  const [rx, rz] = rotXZ(d * 0.3, -d * 2.0);

  keyLight.position.set(modelCenter.x + kx, modelCenter.y + d * 2.2, modelCenter.z + kz);
  keyLight.target.position.copy(modelCenter);
  keyLight.target.updateMatrixWorld();
  fillLight.position.set(modelCenter.x + fx, modelCenter.y + d * 1.0, modelCenter.z + fz);
  rimLight.position.set(modelCenter.x + rx, modelCenter.y + d * 1.4, modelCenter.z + rz);

  const cam = keyLight.shadow.camera;
  cam.left = -d;
  cam.right = d;
  cam.top = d;
  cam.bottom = -d;
  cam.near = Math.max(d * 0.05, 0.01);
  cam.far = d * 8.0;
  cam.updateProjectionMatrix();
  markShadowDirty();
}

function syncProjection() {
  const w = Math.max(1, container.clientWidth);
  const h = Math.max(1, container.clientHeight);
  const aspect = w / h;
  const dist = Math.max(activeCamera.position.distanceTo(controls.target), modelRadius * 0.1);

  perspCamera.aspect = aspect;
  perspCamera.near = Math.max(modelRadius * 0.002, 0.001);
  perspCamera.far = Math.max(modelRadius * 120, 100);
  perspCamera.updateProjectionMatrix();

  const halfH = dist * Math.tan(THREE.MathUtils.degToRad(perspCamera.fov * 0.5));
  const halfW = halfH * aspect;
  orthoCamera.left = -halfW;
  orthoCamera.right = halfW;
  orthoCamera.top = halfH;
  orthoCamera.bottom = -halfH;
  orthoCamera.near = -Math.max(modelRadius * 40, 50);
  orthoCamera.far = Math.max(modelRadius * 120, 100);
  orthoCamera.updateProjectionMatrix();
}

function applyCameraProjection(useOrtho) {
  const want = useOrtho ? orthoCamera : perspCamera;
  if (want === activeCamera) {
    syncProjection();
    return;
  }
  const pos = activeCamera.position.clone();
  const target = controls.target.clone();
  const up = activeCamera.up.clone();

  if (activeCamera === orthoCamera && want === perspCamera) {
    const dir = pos.clone().sub(target);
    const curDist = Math.max(dir.length(), modelRadius * 0.1);
    const adjustedDist = curDist / Math.max(orthoCamera.zoom, 0.05);
    dir.normalize().multiplyScalar(adjustedDist);
    pos.copy(target).add(dir);
  }

  activeCamera = want;
  activeCamera.position.copy(pos);
  activeCamera.up.copy(up);
  controls.object = activeCamera;
  controls.target.copy(target);
  if (want === orthoCamera) {
    orthoCamera.zoom = 1;
  }
  syncProjection();
  controls.update();
  if (ptReady && pathTracer) {
    pathTracer.setCamera(activeCamera);
    ptComplete = false;
  }
  needsRender = true;
}

function frameCamera(preset) {
  const fovRad = THREE.MathUtils.degToRad(perspCamera.fov);
  const fitDist = (modelRadius / Math.sin(fovRad * 0.5)) * 1.18;
  const dir = new THREE.Vector3();

  switch (preset) {
    case 'front':
      dir.set(0, 0, 1);
      break;
    case 'back':
      dir.set(0, 0, -1);
      break;
    case 'right':
      dir.set(1, 0, 0);
      break;
    case 'left':
      dir.set(-1, 0, 0);
      break;
    case 'top':
      dir.set(0, 1, 0.001).normalize();
      break;
    case 'bottom':
      dir.set(0, -1, 0.001).normalize();
      break;
    default:
      dir.set(0.58, 0.38, 0.72).normalize();
      break;
  }

  const target = modelCenter.clone();
  const pos = target.clone().addScaledVector(dir, fitDist);
  perspCamera.position.copy(pos);
  orthoCamera.position.copy(pos);
  orthoCamera.zoom = 1;
  activeCamera.position.copy(pos);
  controls.target.copy(target);
  controls.minDistance = Math.max(modelRadius * 0.08, 0.005);
  controls.maxDistance = Math.max(modelRadius * 25, 25);
  syncProjection();
  controls.update();
  if (ptReady && pathTracer) {
    pathTracer.updateCamera();
    ptComplete = false;
  }
  needsRender = true;
}

function zoomCamera(zoomIn) {
  const factor = zoomIn ? 0.84 : 1.19;
  if (activeCamera === orthoCamera) {
    orthoCamera.zoom = THREE.MathUtils.clamp(orthoCamera.zoom / factor, 0.05, 50);
    orthoCamera.updateProjectionMatrix();
  } else {
    const offset = activeCamera.position.clone().sub(controls.target);
    const nextLen = THREE.MathUtils.clamp(offset.length() * factor, controls.minDistance, controls.maxDistance);
    offset.setLength(nextLen);
    activeCamera.position.copy(controls.target).add(offset);
  }
  controls.update();
  if (ptReady && pathTracer) {
    pathTracer.updateCamera();
    ptComplete = false;
  }
  needsRender = true;
}

function collectHierarchy(root) {
  const nodes = [];
  let nextId = 1;
  const limit = 120;

  function walk(obj, level) {
    if (nodes.length >= limit) return;
    if (obj.userData && obj.userData.__isWireOverlay) return;
    const isLeaf = obj.isMesh || obj.isPoints || obj.isLine || obj.isGaussianSplat;
    const hasName = Boolean(obj.name && obj.name.trim());
    const include = level > 0 && (isLeaf || (hasName && obj.children.length > 0));
    if (include) {
      const id = nextId++;
      nodeById.set(id, obj);
      const fallback = isLeaf ? (obj.isPoints ? 'Points' : 'Mesh') + ' ' + id : 'Group ' + id;
      nodes.push({
        id,
        label: hasName ? obj.name.trim() : fallback,
        level: Math.max(0, level - 1),
        visible: obj.visible,
      });
    }
    for (const child of obj.children) {
      walk(child, include ? level + 1 : level);
    }
  }
  walk(root, 0);
  return nodes;
}

function setupAnimations(root, clips) {
  animClips = clips || [];
  animIndex = 0;
  animPlaying = false;
  animDuration = 0;
  if (animClips.length === 0) return [];
  mixer = new THREE.AnimationMixer(root);
  selectAnimation(0, false);
  return animClips.map((clip, idx) => ({
    name: clip.name || ('Animation ' + (idx + 1)),
    duration: Number.isFinite(clip.duration) ? clip.duration : 0,
  }));
}

function selectAnimation(index, play) {
  if (!mixer || index < 0 || index >= animClips.length) return;
  if (animAction) {
    animAction.stop();
  }
  animIndex = index;
  const clip = animClips[index];
  animDuration = Number.isFinite(clip.duration) ? clip.duration : 0;
  animAction = mixer.clipAction(clip);
  animAction.reset();
  animAction.play();
  animAction.paused = !play;
  animPlaying = Boolean(play);
  mixer.setTime(0);
  needsRender = true;
}

function setAnimationTime(t) {
  if (!mixer || !animAction) return;
  const clamped = Math.max(0, Math.min(t, Math.max(animDuration, 0.001)));
  animAction.paused = true;
  animPlaying = false;
  mixer.setTime(clamped);
  needsRender = true;
}

function setAnimationPlaying(play) {
  if (!mixer || !animAction) return;
  animPlaying = Boolean(play);
  animAction.paused = !animPlaying;
  if (animPlaying && ptUsingPTMaterials) {
    exitPathTracingVisualState();
  } else if (!animPlaying && shouldUsePathTracer()) {
    schedulePathTracerBuild();
  }
  needsRender = true;
}

function modelHasSpecialShaderObjects() {
  if (!modelRoot) return false;
  let found = false;
  modelRoot.traverse((obj) => {
    if (!found && (obj.isGaussianSplat || (obj.userData && obj.userData.__isVolume))) {
      found = true;
    }
  });
  return found;
}

function modelHasTraceableMeshes() {
  if (!modelRoot) return false;
  let found = false;
  modelRoot.traverse((obj) => {
    if (!found && obj.isMesh && obj.visible && !obj.isGaussianSplat && !(obj.userData && (obj.userData.__isWireOverlay || obj.userData.__isVolume))) {
      found = true;
    }
  });
  return found;
}

function shouldUsePathTracer() {
  if (!isWebGPU || !options.rayTracing || !modelRoot || animPlaying) return false;
  const mode = options.displayMode || 'material';
  if (mode !== 'material' && mode !== 'clay') return false;
  return modelHasTraceableMeshes();
}

function shouldUseGTAO() {
  if (!isWebGPU || !options.ambientOcclusion || pipelineFailed || !modelRoot) return false;
  if (modelHasSpecialShaderObjects()) return false;
  if (isCameraInteracting() && (loadedStats.triangleCount >= 400000 || loadedStats.meshCount >= 600 || emaFrameMs > 20)) {
    return false;
  }
  const mode = options.displayMode || 'material';
  return mode === 'material' || mode === 'material-wire' || mode === 'clay' || mode === 'clay-wire' || mode === 'uv';
}

function ensureRenderPipeline() {
  if (renderPipeline && pipelineCamera === activeCamera) {
    return renderPipeline;
  }
  try {
    const prePass = pass(scene, activeCamera);
    prePass.transparent = false;
    prePass.setMRT(mrt({ output: normalView }));
    const prePassNormal = prePass.getTextureNode();
    const prePassDepth = prePass.getTextureNode('depth');

    const scenePass = pass(scene, activeCamera);
    aoPassNode = ao(prePassDepth, prePassNormal, activeCamera);
    aoPassNode.samples.value = 12;
    aoPassNode.scale.value = 0.5;
    aoPassNode.distanceExponent.value = 1.6;
    aoPassNode.thickness.value = 1.0;
    aoPassNode.radius.value = THREE.MathUtils.clamp(modelRadius * 0.22, 0.02, 2.5);

    const aoTex = aoPassNode.getTextureNode();
    scenePass.contextNode = builtinAOContext(aoTex.sample(screenUV).r);

    const pipeline = new THREE.RenderPipeline(renderer);
    pipeline.outputColorTransform = false;
    pipeline.outputNode = fxaa(renderOutput(scenePass));
    renderPipeline = pipeline;
    pipelineCamera = activeCamera;
    return renderPipeline;
  } catch (_) {
    pipelineFailed = true;
    renderPipeline = null;
    aoPassNode = null;
    return null;
  }
}

function enterPathTracingVisualState() {
  if (!modelRoot) return;
  const mode = options.displayMode || 'material';
  const side = options.backfaceCulling ? THREE.FrontSide : THREE.DoubleSide;
  modelRoot.traverse((obj) => {
    if (obj.userData && (obj.userData.__isWireOverlay || obj.userData.__isVolume)) return;
    if (!obj.isMesh || obj.isGaussianSplat) return;
    if (mode === 'clay') {
      sharedClayMat.side = side;
      obj.material = sharedClayMat;
    } else {
      const ptMat = getOrCreatePTMaterial(obj);
      applySideAndOffset(ptMat, side, false);
      obj.material = ptMat;
    }
  });
  helpersGroup.visible = false;
  lightRig.visible = false;
  ptShadowCatcher.visible = Boolean(options.groundShadow);
  scene.environmentIntensity = (options.lighting === 'soft') ? 0.78 : 0.88;
  ptUsingPTMaterials = true;
}

function exitPathTracingVisualState() {
  ptUsingPTMaterials = false;
  ptShadowCatcher.visible = false;
  helpersGroup.visible = true;
  lightRig.visible = true;
  applyLightingPreset();
  if (modelRoot) {
    applyDisplayMode();
  }
}

async function ensurePathTracerModules() {
  if (ptModule) return ptModule;
  if (!ptModulePromise) {
    ptModulePromise = Promise.all([
      import('three-gpu-pathtracer/webgpu'),
      import('oidn-webgpu'),
    ]).then(([pt, oidn]) => {
      ptModule = pt;
      oidnModule = oidn;
      return pt;
    });
  }
  return ptModulePromise;
}

function syncPathTracerDenoiser() {
  if (!pathTracer || !ptModule) return;
  if (options.rayTracingDenoise && oidnModule && oidnModule.initUNetFromURL) {
    if (!oidnDenoiser) {
      oidnDenoiser = new ptModule.OIDNDenoiser({
        initUNetFromURL: oidnModule.initUNetFromURL,
        auxWeightsUrl: OIDN_WEIGHTS_URL,
        useAuxiliaryBuffers: true,
      });
      oidnDenoiser.addEventListener('error', (ev) => {
        const msg = ev && ev.error && ev.error.message ? ev.error.message : 'OIDN denoise failed';
        post({ type: 'rtStatus', token: currentToken, stage: 'error', message: msg });
      });
    }
    pathTracer.setDenoiser(oidnDenoiser);
  } else {
    pathTracer.setDenoiser(null);
  }
  ptComplete = false;
}

function postRTStatus(stage, samples, maxSamples, message) {
  post({
    type: 'rtStatus',
    token: currentToken,
    stage,
    samples: samples || 0,
    maxSamples: maxSamples || RT_MAX_SAMPLES,
    message: message || '',
  });
}

async function schedulePathTracerBuild() {
  if (!shouldUsePathTracer()) {
    if (ptUsingPTMaterials) {
      exitPathTracingVisualState();
    }
    ptReady = false;
    ptComplete = false;
    postRTStatus('', 0, RT_MAX_SAMPLES);
    return;
  }

  const seq = ++ptBuildSeq;
  ptBuilding = true;
  ptReady = false;
  ptComplete = false;
  ptLastSamples = 0;
  postRTStatus('building', 0, RT_MAX_SAMPLES);

  try {
    const pt = await ensurePathTracerModules();
    if (seq !== ptBuildSeq || !shouldUsePathTracer()) return;

    if (!pathTracer) {
      pathTracer = new pt.WebGPUPathTracer(renderer);
      pathTracer.maxBounces = 6;
      pathTracer.maxTransparentBounces = 8;
      pathTracer.frameBudget = 250000;
      pathTracer.maxSamples = RT_MAX_SAMPLES;
      pathTracer.synchronizeRenderSize = true;
      pathTracer.setMultipleImportanceSampling(true);
      if (pt.RANDOM_BLUE_DITHER) {
        pathTracer.setRandom(pt.RANDOM_BLUE_DITHER);
      }
      pathTracer.addEventListener('progress', (ev) => {
        if (!shouldUsePathTracer() || ptBuilding) return;
        const now = performance.now();
        if (ev.stage === 'rendering' && ev.samples) {
          const avg = Math.min(RT_MAX_SAMPLES, Math.max(1, Math.round(ev.samples.avg || 0)));
          ptLastSamples = avg;
          if (now - ptLastReport > 140) {
            ptLastReport = now;
            postRTStatus('rendering', avg, RT_MAX_SAMPLES);
          }
        } else if (ev.stage === 'building' || ev.stage === 'compiling' || ev.stage === 'denoising') {
          postRTStatus(ev.stage, ptLastSamples, RT_MAX_SAMPLES);
        }
      });
      pathTracer.addEventListener('complete', () => {
        if (!shouldUsePathTracer() || ptBuilding) return;
        ptComplete = true;
        postRTStatus('complete', RT_MAX_SAMPLES, RT_MAX_SAMPLES);
      });
    }

    syncPathTracerDenoiser();
    enterPathTracingVisualState();
    await pathTracer.setScene(scene, activeCamera);
    if (seq !== ptBuildSeq || !shouldUsePathTracer()) {
      exitPathTracingVisualState();
      return;
    }

    ptBuilding = false;
    ptReady = true;
    ptSceneDirty = false;
    ptNeedsCameraSync = false;
    ptComplete = false;
    needsRender = true;
  } catch (err) {
    if (seq !== ptBuildSeq) return;
    ptBuilding = false;
    ptReady = false;
    exitPathTracingVisualState();
    postRTStatus('error', 0, RT_MAX_SAMPLES, err && err.message ? err.message : String(err));
    needsRender = true;
  }
}

function renderRasterFrame() {
  const t0 = performance.now();
  const restorePT = ptUsingPTMaterials;
  if (restorePT) {
    exitPathTracingVisualState();
  }
  if (shouldUseGTAO()) {
    const pipeline = ensureRenderPipeline();
    if (pipeline) {
      try {
        pipeline.render();
        const dt = performance.now() - t0;
        emaFrameMs = emaFrameMs * 0.8 + dt * 0.2;
        return;
      } catch (_) {
        pipelineFailed = true;
        renderPipeline = null;
        aoPassNode = null;
      }
    }
  }
  renderer.render(scene, activeCamera);
  const dt = performance.now() - t0;
  emaFrameMs = emaFrameMs * 0.8 + dt * 0.2;
}

function captureViewportPNG(token) {
  try {
    if (activeRenderDPR !== lastPixelRatio) {
      activeRenderDPR = lastPixelRatio;
      renderer.setPixelRatio(lastPixelRatio);
      renderer.setSize(lastViewportW, lastViewportH, false);
      renderer.domElement.style.width = '';
      renderer.domElement.style.height = '';
    }
    if (shouldUsePathTracer() && ptReady && pathTracer && !ptBuilding) {
      if (!ptUsingPTMaterials) {
        enterPathTracingVisualState();
      }
      pathTracer.renderSample();
    } else {
      renderRasterFrame();
    }
    const dataUrl = renderer.domElement.toDataURL('image/png');
    const prefix = 'data:image/png;base64,';
    const data = dataUrl.startsWith(prefix) ? dataUrl.slice(prefix.length) : '';
    if (data) {
      post({ type: 'capturedImage', token: token || currentToken, data });
    }
  } catch (_) {
    // ignore capture failure on disposed context
  }
}

async function handleLoad(msg) {
  const seq = ++loadSeq;
  currentToken = msg.token || 0;
  if (msg.options) {
    options = { ...options, ...msg.options };
  }
  clearModel();
  applyLightingPreset();
  applyToneMapping();
  controls.autoRotate = Boolean(options.autoRotate);

  try {
    const { root, clips } = await loadModelByExtension(msg.url, msg.fileName || 'model.glb');
    if (seq !== loadSeq) {
      disposeObject(root);
      return;
    }
    modelRoot = root;
    upRoot.add(modelRoot);

    const stats = prepareModelMeshes(modelRoot);
    loadedStats = stats;
    mergeStaticModelMeshes(modelRoot, clips, stats);
    const nodes = collectHierarchy(modelRoot);
    const animations = setupAnimations(modelRoot, clips);

    // Gaussian Splat PLY shares the .ply extension with ordinary meshes: switch
    // to crisp splat presentation defaults once we confirm it is a 3DGS scene.
    if (modelRoot.isGaussianSplat && msg.fileName && /\.ply$/i.test(msg.fileName)) {
      options.upDirection = '-Y';
      options.grid = false;
      options.groundShadow = false;
      options.ambientOcclusion = false;
      options.toneMapping = 'none';
      applyToneMapping();
    }

    applyUpAxisAndLayout(true);
    applyDisplayMode();
    applyCameraProjection(Boolean(options.orthographic));
    syncInteractivePixelRatio();

    post({
      type: 'loaded',
      token: currentToken,
      meshCount: stats.meshCount,
      vertexCount: stats.vertexCount,
      triangleCount: stats.triangleCount,
      materialCount: stats.materialCount,
      renderer: backendName,
      rayTracingAvailable: isWebGPU,
      nodes,
      animations,
    });
    needsRender = true;
    if (shouldUsePathTracer()) {
      schedulePathTracerBuild();
    }
  } catch (err) {
    if (seq !== loadSeq) return;
    post({
      type: 'error',
      token: currentToken,
      message: err && err.message ? err.message : String(err),
    });
  }
}

function handleOptions(next) {
  const prevUp = options.upDirection;
  const prevOrtho = options.orthographic;
  const prevRT = options.rayTracing;
  const prevDenoise = options.rayTracingDenoise;
  const prevMode = options.displayMode;
  const prevShadow = options.groundShadow;
  const prevBackface = options.backfaceCulling;
  options = { ...options, ...next };

  if (gridHelper) gridHelper.visible = Boolean(options.grid);
  if (axesHelper) axesHelper.visible = Boolean(options.axis);
  controls.autoRotate = Boolean(options.autoRotate);

  applyLightingPreset();
  applyToneMapping();
  if (options.upDirection !== prevUp) {
    applyUpAxisAndLayout(true);
  }
  applyDisplayMode();
  if (Boolean(options.orthographic) !== Boolean(prevOrtho)) {
    applyCameraProjection(Boolean(options.orthographic));
  }

  if (shouldUsePathTracer()) {
    const needRebuild = !ptReady
      || options.rayTracing !== prevRT
      || options.upDirection !== prevUp
      || options.displayMode !== prevMode
      || options.groundShadow !== prevShadow
      || options.backfaceCulling !== prevBackface;
    if (needRebuild) {
      schedulePathTracerBuild();
    } else if (options.rayTracingDenoise !== prevDenoise) {
      syncPathTracerDenoiser();
      pathTracer.reset();
      ptComplete = false;
    } else if (pathTracer) {
      pathTracer.updateEnvironment();
      ptComplete = false;
    }
  } else if (ptUsingPTMaterials || prevRT) {
    ptBuildSeq++;
    ptBuilding = false;
    ptReady = false;
    ptComplete = false;
    exitPathTracingVisualState();
    postRTStatus('', 0, RT_MAX_SAMPLES);
  }
  needsRender = true;
}

function handleNodeVisibility(id, visible) {
  const obj = nodeById.get(id);
  if (!obj) return;
  obj.visible = Boolean(visible);
  if (obj.parent) {
    for (const sib of obj.parent.children) {
      if (sib.userData && sib.userData.__overlayOwner === obj) {
        sib.visible = obj.visible;
      }
    }
  }
  markShadowDirty();
  if (shouldUsePathTracer()) {
    schedulePathTracerBuild();
  }
  needsRender = true;
}

function dispatchMessage(msg) {
  if (!msg || typeof msg !== 'object') return;
  switch (msg.type) {
    case 'load':
      handleLoad(msg);
      break;
    case 'options':
      handleOptions(msg.options || {});
      break;
    case 'camera':
      if (msg.preset === 'zoomIn') zoomCamera(true);
      else if (msg.preset === 'zoomOut') zoomCamera(false);
      else frameCamera(msg.preset || 'reset');
      break;
    case 'nodeVisibility':
      handleNodeVisibility(msg.id, msg.visible);
      break;
    case 'captureImage':
      captureViewportPNG(msg.token);
      break;
    case 'animation':
      if (typeof msg.index === 'number') {
        selectAnimation(msg.index, Boolean(msg.playing));
      } else if (typeof msg.time === 'number') {
        setAnimationTime(msg.time);
      } else if (typeof msg.playing === 'boolean') {
        setAnimationPlaying(msg.playing);
      }
      break;
    case 'clear':
      clearModel();
      needsRender = true;
      break;
  }
}

window.addEventListener('message', (event) => {
  let msg = event.data;
  if (typeof msg === 'string') {
    try {
      msg = JSON.parse(msg);
    } catch (_) {
      return;
    }
  }
  if (!rendererReady) {
    pendingMessages.push(msg);
    return;
  }
  dispatchMessage(msg);
});

let rightDownAt = null;
let envDragging = false;
let envDragLastX = 0;
const trackedPointers = new Map();
let pointerDragActive = false;
let suppressCopyUntil = 0;

function setPointerDragActive(active) {
  if (pointerDragActive === active) return;
  pointerDragActive = active;
  post({ type: 'interaction', active });
}

window.addEventListener('pointerdown', (event) => {
  trackedPointers.set(event.pointerId, { x: event.clientX, y: event.clientY, dragged: false });
}, { capture: true });

window.addEventListener('pointermove', (event) => {
  const entry = trackedPointers.get(event.pointerId);
  if (!entry) return;
  if (!entry.dragged && Math.hypot(event.clientX - entry.x, event.clientY - entry.y) >= 3) {
    entry.dragged = true;
    suppressCopyUntil = performance.now() + DRAG_COPY_GUARD_MS;
    setPointerDragActive(true);
  } else if (entry.dragged) {
    suppressCopyUntil = performance.now() + DRAG_COPY_GUARD_MS;
  }
}, { capture: true });

function finishTrackedPointer(pointerId) {
  const entry = trackedPointers.get(pointerId);
  trackedPointers.delete(pointerId);
  if (entry && entry.dragged) {
    suppressCopyUntil = performance.now() + DRAG_COPY_GUARD_MS;
  }
  let stillDragging = false;
  for (const item of trackedPointers.values()) {
    if (item.dragged) {
      stillDragging = true;
      break;
    }
  }
  if (!stillDragging && !envDragging) {
    setPointerDragActive(false);
  }
}

window.addEventListener('pointerup', (event) => {
  finishTrackedPointer(event.pointerId);
}, { capture: true });

window.addEventListener('pointercancel', (event) => {
  finishTrackedPointer(event.pointerId);
}, { capture: true });

window.addEventListener('blur', () => {
  if (pointerDragActive) {
    suppressCopyUntil = performance.now() + DRAG_COPY_GUARD_MS;
    trackedPointers.clear();
    setPointerDragActive(false);
  }
});

renderer.domElement.addEventListener('wheel', () => {
  wheelInteracting = true;
  syncInteractivePixelRatio();
  if (wheelSettleTimer) clearTimeout(wheelSettleTimer);
  wheelSettleTimer = setTimeout(() => {
    wheelSettleTimer = 0;
    wheelInteracting = false;
    syncInteractivePixelRatio();
    needsRender = true;
  }, 140);
}, { passive: true });

renderer.domElement.addEventListener('pointerdown', (event) => {
  if (event.button === 2 && event.shiftKey) {
    event.preventDefault();
    rightDownAt = { x: event.clientX, y: event.clientY };
    envDragging = true;
    envDragLastX = event.clientX;
    controls.enabled = false;
    suppressCopyUntil = performance.now() + DRAG_COPY_GUARD_MS;
    setPointerDragActive(true);
    syncInteractivePixelRatio();
  } else if (event.button === 2) {
    rightDownAt = { x: event.clientX, y: event.clientY };
  } else if (event.button === 3 || event.button === 4) {
    event.preventDefault();
    post({ type: 'mouseButton', button: event.button, x: event.clientX, y: event.clientY });
  }
});
window.addEventListener('pointermove', (event) => {
  if (!envDragging) return;
  const dx = event.clientX - envDragLastX;
  envDragLastX = event.clientX;
  if (dx === 0) return;
  options.envRotation = ((Number(options.envRotation) || 0) + dx * 0.55 + 360) % 360;
  applyLightingPreset();
  needsRender = true;
});
window.addEventListener('pointerup', (event) => {
  if (envDragging && event.button === 2) {
    envDragging = false;
    controls.enabled = true;
    suppressCopyUntil = performance.now() + DRAG_COPY_GUARD_MS;
    setPointerDragActive(false);
    syncInteractivePixelRatio();
    needsRender = true;
    post({ type: 'envRotation', envRotation: Math.round(options.envRotation) });
  }
});
window.addEventListener('mouseup', (event) => {
  if (event.button === 3 || event.button === 4) {
    event.preventDefault();
  }
});
renderer.domElement.addEventListener('contextmenu', (event) => {
  event.preventDefault();
  const dragged = rightDownAt && Math.hypot(event.clientX - rightDownAt.x, event.clientY - rightDownAt.y) >= 5;
  rightDownAt = null;
  if (!dragged) {
    post({ type: 'contextMenu', x: event.clientX, y: event.clientY });
  }
});

renderer.domElement.addEventListener('dblclick', (event) => {
  event.preventDefault();
  suppressCopyUntil = performance.now() + DRAG_COPY_GUARD_MS;
  post({ type: 'interaction', active: false });
  frameCamera('reset');
});

window.addEventListener('dragover', (event) => event.preventDefault());
window.addEventListener('drop', (event) => event.preventDefault());

window.addEventListener('keydown', (event) => {
  if (event.key === 'Control' || event.key === 'Shift' || event.key === 'Alt' || event.key === 'Meta') {
    return;
  }
  // Desktop selection utilities (WinOne.Selection, Pot, Quicker, DeepL, etc.)
  // synthesize Ctrl+C right after a mouse drag or double-click on non-text
  // surfaces; swallow that synthetic probe so rotating a 3D model never
  // triggers CopyImage or overwrites the user's clipboard.
  if ((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && String(event.key).toLowerCase() === 'c') {
    if (pointerDragActive || envDragging || controlsMoving || performance.now() < suppressCopyUntil) {
      event.preventDefault();
      event.stopPropagation();
      return;
    }
  }
  event.preventDefault();
  post({
    type: 'keydown',
    key: event.key,
    code: event.code,
    ctrl: event.ctrlKey,
    shift: event.shiftKey,
    alt: event.altKey,
    repeat: event.repeat,
  });
});

function handleResize(force) {
  const w = Math.max(1, container.clientWidth);
  const h = Math.max(1, container.clientHeight);
  const dpr = Math.min(window.devicePixelRatio || 1, 2);
  if (!force && w === lastViewportW && h === lastViewportH && dpr === lastPixelRatio) {
    return;
  }
  lastViewportW = w;
  lastViewportH = h;
  lastPixelRatio = dpr;
  activeRenderDPR = dpr;
  renderer.setPixelRatio(dpr);
  renderer.setSize(w, h, false);
  renderer.domElement.style.width = '';
  renderer.domElement.style.height = '';
  syncProjection();
  if (ptReady && pathTracer) {
    ptNeedsCameraSync = true;
    ptComplete = false;
  }
  needsRender = true;
  if (rendererReady) {
    needsRender = false;
    renderRasterFrame();
  }
}
window.addEventListener('resize', () => handleResize(false));
if (typeof ResizeObserver !== 'undefined') {
  new ResizeObserver(() => handleResize(false)).observe(container);
}

function animate() {
  requestAnimationFrame(animate);
  if (!rendererReady) return;
  const dt = Math.min(clock.getDelta(), 0.1);

  if (mixer && animPlaying && animDuration > 0) {
    mixer.update(dt);
    markShadowDirty();
    needsRender = true;
    const now = performance.now();
    if (now - lastAnimReport > 90) {
      lastAnimReport = now;
      const cur = animAction ? (animAction.time % Math.max(animDuration, 0.001)) : 0;
      post({ type: 'animTime', token: currentToken, time: cur });
    }
  }

  const updated = controls.update();
  if (updated || controlsMoving || options.autoRotate) {
    needsRender = true;
    if (ptReady) {
      ptNeedsCameraSync = true;
      ptComplete = false;
    }
  }

  if (shouldUsePathTracer() && ptReady && pathTracer && !ptBuilding) {
    if (controlsMoving || updated || envDragging) {
      // Stay buttery-smooth 60 FPS in raster while interactively moving camera or lighting.
      needsRender = false;
      renderRasterFrame();
      return;
    }
    if (!ptUsingPTMaterials) {
      enterPathTracingVisualState();
    }
    if (ptNeedsCameraSync) {
      ptNeedsCameraSync = false;
      pathTracer.updateCamera();
      ptComplete = false;
    }
    if (!ptComplete) {
      needsRender = false;
      pathTracer.renderSample();
    }
    return;
  }

  if (needsRender) {
    needsRender = false;
    renderRasterFrame();
  }
}

async function bootstrap() {
  try {
    await renderer.init();
    isWebGPU = Boolean(renderer.backend && renderer.backend.isWebGPUBackend);
    backendName = isWebGPU ? 'WebGPU' : 'WebGL2';
    try {
      if (isWebGPU && renderer.backend && renderer.backend.adapter && renderer.backend.adapter.info) {
        const info = renderer.backend.adapter.info;
        const desc = info.description || info.device || info.vendor;
        if (desc) backendName = 'WebGPU · ' + desc;
      } else if (renderer.backend && renderer.backend.gl) {
        const gl = renderer.backend.gl;
        const ext = gl.getExtension('WEBGL_debug_renderer_info');
        if (ext) {
          const raw = gl.getParameter(ext.UNMASKED_RENDERER_WEBGL);
          if (raw) backendName = 'WebGL2 · ' + String(raw);
        }
      }
    } catch (_) {}
    if (typeof renderer.getMaxAnisotropy === 'function') {
      uvCheckerTexture.anisotropy = Math.min(8, renderer.getMaxAnisotropy());
    }
    ktx2Loader.detectSupport(renderer);
  } catch (err) {
    post({ type: 'error', message: err && err.message ? err.message : String(err) });
    return;
  }

  rendererReady = true;
  handleResize(true);
  animate();
  post({ type: 'ready', rayTracingAvailable: isWebGPU, renderer: backendName });
  while (pendingMessages.length > 0) {
    dispatchMessage(pendingMessages.shift());
  }
}

bootstrap();
