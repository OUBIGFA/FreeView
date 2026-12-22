import * as THREE from 'three';
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';
import { RoomEnvironment } from 'three/addons/environments/RoomEnvironment.js';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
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

const APP_BASE = 'freeview3d://app/three/';
const BG_COLOR = 0x181818;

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

const renderer = new THREE.WebGLRenderer({
  antialias: true,
  alpha: false,
  powerPreference: 'high-performance',
});
renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
renderer.setSize(Math.max(1, container.clientWidth), Math.max(1, container.clientHeight));
renderer.outputColorSpace = THREE.SRGBColorSpace;
renderer.toneMapping = THREE.ACESFilmicToneMapping;
renderer.toneMappingExposure = 1.05;
renderer.shadowMap.enabled = true;
renderer.shadowMap.type = THREE.PCFSoftShadowMap;
container.appendChild(renderer.domElement);

const scene = new THREE.Scene();
scene.background = new THREE.Color(BG_COLOR);

const pmrem = new THREE.PMREMGenerator(renderer);
const studioEnvRT = pmrem.fromScene(new RoomEnvironment(), 0.04);
scene.environment = studioEnvRT.texture;
pmrem.dispose();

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

const upRoot = new THREE.Group();
scene.add(upRoot);
let modelRoot = null;
let currentToken = 0;
let loadSeq = 0;
let modelRadius = 1.0;
let modelCenter = new THREE.Vector3(0, 0.5, 0);
let modelSize = new THREE.Vector3(1, 1, 1);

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
ktx2Loader.detectSupport(renderer);

let options = {
  displayMode: 'material',
  lighting: 'studio',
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

controls.addEventListener('change', () => {
  needsRender = true;
});
controls.addEventListener('start', () => {
  controlsMoving = true;
  needsRender = true;
});
controls.addEventListener('end', () => {
  controlsMoving = false;
  needsRender = true;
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
  tex.anisotropy = Math.min(8, renderer.capabilities.getMaxAnisotropy());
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
      if (val && val.isTexture && val !== studioMatCapTexture && val !== uvCheckerTexture && val !== studioEnvRT.texture && !disposedTex.has(val)) {
        disposedTex.add(val);
        val.dispose();
      }
    }
    mat.dispose();
  };

  root.traverse((obj) => {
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
  if (mixer) {
    mixer.stopAllAction();
    mixer = null;
  }
  animClips = [];
  animAction = null;
  animIndex = 0;
  animPlaying = false;
  animDuration = 0;
  nodeById.clear();
  if (modelRoot) {
    upRoot.remove(modelRoot);
    disposeObject(modelRoot);
    modelRoot = null;
  }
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
  const match = objText.match(/^\s*mtllib\s+(.+?)\s*$/m);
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
      const loader = new PLYLoader(manager);
      const geo = await loader.loadAsync(url);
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
    }
  });

  return { meshCount, vertexCount, triangleCount, materialCount: matsSeen.size };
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
    if (obj.userData && obj.userData.__isWireOverlay) return;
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

  const allowShadow = options.groundShadow && (
    mode === 'material' || mode === 'material-wire' ||
    mode === 'clay' || mode === 'clay-wire' ||
    mode === 'matcap' || mode === 'uv'
  );
  shadowPlane.visible = allowShadow;
  keyLight.castShadow = allowShadow;

  renderer.toneMapping = (mode === 'unlit' || mode === 'normals')
    ? THREE.NoToneMapping
    : THREE.ACESFilmicToneMapping;

  needsRender = true;
}

function applyLightingPreset() {
  const preset = options.lighting || 'studio';
  if (preset === 'contrast') {
    hemiLight.intensity = 0.35;
    keyLight.intensity = 3.0;
    fillLight.intensity = 0.45;
    rimLight.intensity = 1.65;
    renderer.toneMappingExposure = 1.12;
    shadowPlaneMat.opacity = 0.42;
  } else if (preset === 'soft') {
    hemiLight.intensity = 1.05;
    keyLight.intensity = 1.45;
    fillLight.intensity = 1.15;
    rimLight.intensity = 0.7;
    renderer.toneMappingExposure = 1.0;
    shadowPlaneMat.opacity = 0.22;
  } else {
    hemiLight.intensity = 0.65;
    keyLight.intensity = 2.2;
    fillLight.intensity = 0.9;
    rimLight.intensity = 1.0;
    renderer.toneMappingExposure = 1.05;
    shadowPlaneMat.opacity = 0.34;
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
  const box = new THREE.Box3().setFromObject(upRoot);
  if (box.isEmpty()) {
    box.setFromCenterAndSize(new THREE.Vector3(0, 0.5, 0), new THREE.Vector3(1, 1, 1));
  }
  const center = box.getCenter(new THREE.Vector3());

  upRoot.position.set(-center.x, -box.min.y, -center.z);
  upRoot.updateMatrixWorld(true);

  const groundedBox = new THREE.Box3().setFromObject(upRoot);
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
  shadowPlane.scale.set(planeSize, planeSize, 1);
  shadowPlane.position.y = -modelRadius * 0.001;
}

function updateShadowBounds() {
  const d = Math.max(modelRadius * 1.8, 0.5);
  keyLight.position.set(modelCenter.x + d * 1.4, modelCenter.y + d * 2.2, modelCenter.z + d * 1.6);
  keyLight.target.position.copy(modelCenter);
  keyLight.target.updateMatrixWorld();
  fillLight.position.set(modelCenter.x - d * 1.8, modelCenter.y + d * 1.0, modelCenter.z + d * 1.2);
  rimLight.position.set(modelCenter.x + d * 0.3, modelCenter.y + d * 1.4, modelCenter.z - d * 2.0);

  const cam = keyLight.shadow.camera;
  cam.left = -d;
  cam.right = d;
  cam.top = d;
  cam.bottom = -d;
  cam.near = Math.max(d * 0.05, 0.01);
  cam.far = d * 8.0;
  cam.updateProjectionMatrix();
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
  orthoCamera.zoom = 1;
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
  syncProjection();
  controls.update();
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
  needsRender = true;
}

function collectHierarchy(root) {
  const nodes = [];
  let nextId = 1;
  const limit = 120;

  function walk(obj, level) {
    if (nodes.length >= limit) return;
    if (obj.userData && obj.userData.__isWireOverlay) return;
    const isLeaf = obj.isMesh || obj.isPoints || obj.isLine;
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
  needsRender = true;
}

async function handleLoad(msg) {
  const seq = ++loadSeq;
  currentToken = msg.token || 0;
  if (msg.options) {
    options = { ...options, ...msg.options };
  }
  clearModel();
  applyLightingPreset();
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
    const nodes = collectHierarchy(modelRoot);
    const animations = setupAnimations(modelRoot, clips);

    applyUpAxisAndLayout(true);
    applyDisplayMode();
    applyCameraProjection(Boolean(options.orthographic));

    const gl = renderer.getContext();
    let rendererName = 'WebGL2';
    try {
      const ext = gl.getExtension('WEBGL_debug_renderer_info');
      if (ext) {
        const raw = gl.getParameter(ext.UNMASKED_RENDERER_WEBGL);
        if (raw) rendererName = String(raw);
      }
    } catch (_) {}

    post({
      type: 'loaded',
      token: currentToken,
      meshCount: stats.meshCount,
      vertexCount: stats.vertexCount,
      triangleCount: stats.triangleCount,
      materialCount: stats.materialCount,
      renderer: rendererName,
      nodes,
      animations,
    });
    needsRender = true;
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
  options = { ...options, ...next };

  if (gridHelper) gridHelper.visible = Boolean(options.grid);
  if (axesHelper) axesHelper.visible = Boolean(options.axis);
  controls.autoRotate = Boolean(options.autoRotate);

  applyLightingPreset();
  if (options.upDirection !== prevUp) {
    applyUpAxisAndLayout(true);
  }
  applyDisplayMode();
  if (Boolean(options.orthographic) !== Boolean(prevOrtho)) {
    applyCameraProjection(Boolean(options.orthographic));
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
  needsRender = true;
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
});

let rightDownAt = null;
renderer.domElement.addEventListener('pointerdown', (event) => {
  if (event.button === 2) {
    rightDownAt = { x: event.clientX, y: event.clientY };
  } else if (event.button === 3 || event.button === 4) {
    event.preventDefault();
    post({ type: 'mouseButton', button: event.button, x: event.clientX, y: event.clientY });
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
  frameCamera('reset');
});

window.addEventListener('dragover', (event) => event.preventDefault());
window.addEventListener('drop', (event) => event.preventDefault());

window.addEventListener('keydown', (event) => {
  if (event.key === 'Control' || event.key === 'Shift' || event.key === 'Alt' || event.key === 'Meta') {
    return;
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

function handleResize() {
  const w = Math.max(1, container.clientWidth);
  const h = Math.max(1, container.clientHeight);
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.setSize(w, h, false);
  syncProjection();
  needsRender = true;
}
window.addEventListener('resize', handleResize);
if (typeof ResizeObserver !== 'undefined') {
  new ResizeObserver(handleResize).observe(container);
}

function animate() {
  requestAnimationFrame(animate);
  const dt = Math.min(clock.getDelta(), 0.1);

  if (mixer && animPlaying && animDuration > 0) {
    mixer.update(dt);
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
  }

  if (needsRender) {
    needsRender = false;
    renderer.render(scene, activeCamera);
  }
}

handleResize();
animate();
post({ type: 'ready' });
