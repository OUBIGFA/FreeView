import * as THREE from 'three/webgpu';
import { unzipSync } from 'three/addons/libs/fflate.module.js';

const ADDONS_BASE = 'freeview3d://app/three/addons/';

const loadedScripts = new Map();

export function loadGlobalScript(url, globalName) {
  if (globalName && typeof globalThis[globalName] !== 'undefined') {
    return Promise.resolve(globalThis[globalName]);
  }
  if (loadedScripts.has(url)) {
    return loadedScripts.get(url);
  }
  const promise = new Promise((resolve, reject) => {
    const script = document.createElement('script');
    script.src = url;
    script.async = true;
    script.onload = () => {
      resolve(globalName ? globalThis[globalName] : true);
    };
    script.onerror = () => {
      loadedScripts.delete(url);
      reject(new Error('Failed to load bundled script: ' + url));
    };
    document.head.appendChild(script);
  });
  loadedScripts.set(url, promise);
  return promise;
}

// ---------------------------------------------------------------------------
// OpenCASCADE WASM (occt-import-js): STEP, IGES, BREP, FreeCAD (.fcstd)
// ---------------------------------------------------------------------------

let occtPromise = null;

async function ensureOCCT() {
  if (!occtPromise) {
    occtPromise = (async () => {
      const factory = await loadGlobalScript(
        ADDONS_BASE + 'occt-import-js/dist/occt-import-js.js',
        'occtimportjs',
      );
      if (typeof factory !== 'function') {
        throw new Error('occt-import-js failed to initialize');
      }
      return factory({
        locateFile(file) {
          return ADDONS_BASE + 'occt-import-js/dist/' + file;
        },
      });
    })().catch((err) => {
      occtPromise = null;
      throw err;
    });
  }
  return occtPromise;
}

function makeCadMaterial(rgb, cache) {
  let r = 0.78, g = 0.80, b = 0.83;
  if (Array.isArray(rgb) && rgb.length >= 3) {
    r = THREE.MathUtils.clamp(Number(rgb[0]) || 0, 0, 1);
    g = THREE.MathUtils.clamp(Number(rgb[1]) || 0, 0, 1);
    b = THREE.MathUtils.clamp(Number(rgb[2]) || 0, 0, 1);
  }
  const key = Math.round(r * 255) + ',' + Math.round(g * 255) + ',' + Math.round(b * 255);
  let mat = cache.get(key);
  if (!mat) {
    mat = new THREE.MeshStandardMaterial({
      color: new THREE.Color(r, g, b),
      roughness: 0.42,
      metalness: 0.12,
      side: THREE.DoubleSide,
    });
    cache.set(key, mat);
  }
  return mat;
}

function buildOCCTGroup(result, label) {
  if (!result || !result.success || !Array.isArray(result.meshes) || result.meshes.length === 0) {
    throw new Error('No readable CAD geometry found in ' + label);
  }
  const matCache = new Map();
  const builtMeshes = result.meshes.map((m, idx) => {
    const posArr = m.attributes && m.attributes.position && m.attributes.position.array;
    if (!posArr || posArr.length < 9) return null;
    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.Float32BufferAttribute(posArr, 3));
    if (m.attributes.normal && m.attributes.normal.array && m.attributes.normal.array.length === posArr.length) {
      geo.setAttribute('normal', new THREE.Float32BufferAttribute(m.attributes.normal.array, 3));
    }
    const idxArr = m.index && m.index.array;
    if (idxArr && idxArr.length >= 3) {
      geo.setIndex(new THREE.BufferAttribute(Uint32Array.from(idxArr), 1));
    }
    if (!geo.attributes.normal) {
      geo.computeVertexNormals();
      geo.userData.__computedNormals = true;
    }

    const baseMat = makeCadMaterial(m.color, matCache);
    let meshMat = baseMat;

    if (idxArr && Array.isArray(m.brep_faces) && m.brep_faces.length > 0) {
      const hasDistinctFaceColor = m.brep_faces.some((f) => Array.isArray(f.color) && f.color.length >= 3);
      if (hasDistinctFaceColor) {
        const materials = [baseMat];
        const faceMatIndex = new Map();
        const getFaceMatIdx = (rgb) => {
          if (!Array.isArray(rgb) || rgb.length < 3) return 0;
          const k = Math.round(rgb[0] * 255) + ',' + Math.round(rgb[1] * 255) + ',' + Math.round(rgb[2] * 255);
          if (faceMatIndex.has(k)) return faceMatIndex.get(k);
          const mi = materials.length;
          materials.push(makeCadMaterial(rgb, matCache));
          faceMatIndex.set(k, mi);
          return mi;
        };
        const sortedFaces = m.brep_faces.slice().sort((a, b) => a.first - b.first);
        const triCount = Math.floor(idxArr.length / 3);
        let tri = 0;
        let fi = 0;
        while (tri < triCount) {
          const first = tri;
          let last = triCount;
          let matIdx = 0;
          while (fi < sortedFaces.length && sortedFaces[fi].last < tri) {
            fi++;
          }
          if (fi < sortedFaces.length) {
            const face = sortedFaces[fi];
            if (tri < face.first) {
              last = Math.min(triCount, face.first);
              matIdx = 0;
            } else {
              last = Math.min(triCount, face.last + 1);
              matIdx = getFaceMatIdx(face.color);
              fi++;
            }
          }
          if (last > first) {
            geo.addGroup(first * 3, (last - first) * 3, matIdx);
          }
          tri = Math.max(last, first + 1);
        }
        meshMat = materials.length > 1 ? materials : baseMat;
      }
    }

    const mesh = new THREE.Mesh(geo, meshMat);
    mesh.name = (m.name && String(m.name).trim()) || ('Part ' + (idx + 1));
    return mesh;
  });

  const used = new Set();
  const buildNode = (node) => {
    const grp = new THREE.Group();
    if (node && node.name) grp.name = String(node.name);
    if (node && Array.isArray(node.meshes)) {
      for (const mi of node.meshes) {
        const mesh = builtMeshes[mi];
        if (mesh) {
          used.add(mi);
          grp.add(mesh);
        }
      }
    }
    if (node && Array.isArray(node.children)) {
      for (const child of node.children) {
        const sub = buildNode(child);
        if (sub.children.length > 0) grp.add(sub);
      }
    }
    return grp;
  };

  let root = result.root ? buildNode(result.root) : new THREE.Group();
  for (let i = 0; i < builtMeshes.length; i++) {
    if (builtMeshes[i] && !used.has(i)) {
      root.add(builtMeshes[i]);
    }
  }
  if (!root.name) root.name = label;
  return root;
}

export async function loadOCCTCAD(url, ext, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const bytes = new Uint8Array(await resp.arrayBuffer());
  const occt = await ensureOCCT();
  const params = {
    linearUnit: 'millimeter',
    linearDeflectionType: 'bounding_box_ratio',
    linearDeflection: 0.0025,
    angularDeflection: 0.5,
  };

  if (ext === 'fcstd') {
    const files = unzipSync(bytes);
    const root = new THREE.Group();
    root.name = fileName;
    const brepEntries = Object.entries(files).filter(([name]) => /\.brp$|\.brep$/i.test(name));
    if (brepEntries.length === 0) {
      throw new Error('No BRep shape found inside FreeCAD archive');
    }
    for (const [entryName, data] of brepEntries) {
      if (!data || data.length === 0) continue;
      // Skip FreeCAD binary BRep format (BinTools) that OCCT ASCII BRep reader cannot parse directly
      if (data.length >= 12 && new TextDecoder('latin1').decode(data.subarray(0, 12)).startsWith('DBRep_DrawableShape') === false && data[0] === 0x00) {
        continue;
      }
      try {
        const res = occt.ReadBrepFile(data, params);
        if (res && res.success && res.meshes && res.meshes.length > 0) {
          const part = buildOCCTGroup(res, entryName.replace(/\.[^.]+$/, ''));
          root.add(part);
        }
      } catch (_) {
        // skip individual malformed shapes inside multi-part FreeCAD archives
      }
    }
    if (root.children.length === 0) {
      throw new Error('Could not tessellate any shape inside FreeCAD archive');
    }
    return root;
  }

  let result;
  if (ext === 'iges' || ext === 'igs') {
    result = occt.ReadIgesFile(bytes, params);
  } else if (ext === 'brep') {
    result = occt.ReadBrepFile(bytes, params);
  } else {
    result = occt.ReadStepFile(bytes, params);
  }
  return buildOCCTGroup(result, fileName);
}

// ---------------------------------------------------------------------------
// web-ifc WASM: IFC BIM (.ifc)
// ---------------------------------------------------------------------------

let ifcApiPromise = null;

async function ensureWebIFC() {
  if (!ifcApiPromise) {
    ifcApiPromise = (async () => {
      const WebIFC = await import('web-ifc');
      const api = new WebIFC.IfcAPI();
      api.SetWasmPath(ADDONS_BASE + 'web-ifc/', true);
      await api.Init((file) => ADDONS_BASE + 'web-ifc/' + file, true);
      return api;
    })().catch((err) => {
      ifcApiPromise = null;
      throw err;
    });
  }
  return ifcApiPromise;
}

export async function loadIFC(url, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const bytes = new Uint8Array(await resp.arrayBuffer());
  const api = await ensureWebIFC();

  const modelID = api.OpenModel(bytes, {
    COORDINATE_TO_ORIGIN: true,
    CIRCLE_SEGMENTS: 24,
  });

  const root = new THREE.Group();
  root.name = fileName;
  const matCache = new Map();
  const geoCache = new Map();

  const getMaterial = (col) => {
    const r = col ? THREE.MathUtils.clamp(col.x, 0, 1) : 0.78;
    const g = col ? THREE.MathUtils.clamp(col.y, 0, 1) : 0.80;
    const b = col ? THREE.MathUtils.clamp(col.z, 0, 1) : 0.82;
    const a = col ? THREE.MathUtils.clamp(col.w, 0, 1) : 1.0;
    const key = Math.round(r * 255) + ',' + Math.round(g * 255) + ',' + Math.round(b * 255) + ',' + Math.round(a * 100);
    let mat = matCache.get(key);
    if (!mat) {
      mat = new THREE.MeshStandardMaterial({
        color: new THREE.Color(r, g, b),
        roughness: a < 0.99 ? 0.15 : 0.58,
        metalness: 0.04,
        transparent: a < 0.99,
        opacity: a,
        depthWrite: a >= 0.99,
        side: THREE.DoubleSide,
      });
      matCache.set(key, mat);
    }
    return mat;
  };

  try {
    api.StreamAllMeshes(modelID, (flatMesh) => {
      const placedList = flatMesh.geometries;
      const count = placedList.size();
      if (count === 0) return;

      let elemName = '';
      try {
        const line = api.GetLine(modelID, flatMesh.expressID, false);
        if (line && line.Name && line.Name.value) {
          elemName = String(line.Name.value);
        }
      } catch (_) {
        // optional metadata lookup
      }

      for (let i = 0; i < count; i++) {
        const placed = placedList.get(i);
        const geomID = placed.geometryExpressID;
        let geo = geoCache.get(geomID);
        if (!geo) {
          const ifcGeo = api.GetGeometry(modelID, geomID);
          try {
            const verts = api.GetVertexArray(ifcGeo.GetVertexData(), ifcGeo.GetVertexDataSize());
            const indices = api.GetIndexArray(ifcGeo.GetIndexData(), ifcGeo.GetIndexDataSize());
            if (verts.length >= 18 && indices.length >= 3) {
              const vCount = verts.length / 6;
              const pos = new Float32Array(vCount * 3);
              const norm = new Float32Array(vCount * 3);
              for (let v = 0; v < vCount; v++) {
                const s = v * 6;
                const d = v * 3;
                pos[d] = verts[s];
                pos[d + 1] = verts[s + 1];
                pos[d + 2] = verts[s + 2];
                norm[d] = verts[s + 3];
                norm[d + 1] = verts[s + 4];
                norm[d + 2] = verts[s + 5];
              }
              geo = new THREE.BufferGeometry();
              geo.setAttribute('position', new THREE.BufferAttribute(pos, 3));
              geo.setAttribute('normal', new THREE.BufferAttribute(norm, 3));
              geo.setIndex(new THREE.BufferAttribute(Uint32Array.from(indices), 1));
              geoCache.set(geomID, geo);
            }
          } finally {
            if (typeof ifcGeo.delete === 'function') ifcGeo.delete();
          }
        }
        if (!geo) continue;

        const mat = getMaterial(placed.color);
        const mesh = new THREE.Mesh(geo, mat);
        mesh.name = elemName || ('Element #' + flatMesh.expressID);
        if (placed.flatTransformation && placed.flatTransformation.length === 16) {
          const m4 = new THREE.Matrix4().fromArray(placed.flatTransformation);
          mesh.applyMatrix4(m4);
        }
        root.add(mesh);
      }
      if (typeof flatMesh.delete === 'function') flatMesh.delete();
    });
  } finally {
    api.CloseModel(modelID);
  }

  if (root.children.length === 0) {
    throw new Error('No 3D geometry found in IFC model');
  }
  return root;
}

// ---------------------------------------------------------------------------
// AutoCAD DXF (.dxf) via bundled dxf-parser
// ---------------------------------------------------------------------------

function resolveDxfColor(entity, dxf) {
  if (typeof entity.color === 'number' && entity.color > 0) {
    return entity.color;
  }
  const layers = dxf && dxf.tables && dxf.tables.layer && dxf.tables.layer.layers;
  if (layers && entity.layer && layers[entity.layer] && typeof layers[entity.layer].color === 'number') {
    const c = layers[entity.layer].color;
    if (c > 0) return c;
  }
  return 0xd8dce2;
}

function addBulgeArcPoints(out, p1, p2, bulge) {
  const dx = p2.x - p1.x;
  const dy = p2.y - p1.y;
  const chord = Math.hypot(dx, dy);
  if (chord < 1e-9 || Math.abs(bulge) < 1e-6) {
    out.push(p2);
    return;
  }
  const theta = 4 * Math.atan(bulge);
  const radius = chord / (2 * Math.sin(Math.abs(theta) * 0.5));
  const midX = (p1.x + p2.x) * 0.5;
  const midY = (p1.y + p2.y) * 0.5;
  const h = Math.sqrt(Math.max(0, radius * radius - (chord * 0.5) * (chord * 0.5)));
  const sign = bulge > 0 ? 1 : -1;
  const dir = Math.abs(theta) > Math.PI ? -sign : sign;
  const nx = -dy / chord;
  const ny = dx / chord;
  const cx = midX + nx * h * dir;
  const cy = midY + ny * h * dir;
  const startA = Math.atan2(p1.y - cy, p1.x - cx);
  const segs = Math.max(4, Math.min(48, Math.ceil(Math.abs(theta) / (Math.PI / 18))));
  const z1 = p1.z || 0;
  const z2 = p2.z || 0;
  for (let i = 1; i <= segs; i++) {
    const t = i / segs;
    const a = startA + theta * t;
    out.push({
      x: cx + Math.cos(a) * radius,
      y: cy + Math.sin(a) * radius,
      z: z1 + (z2 - z1) * t,
    });
  }
}

function emitDxfEntities(entities, dxf, parentGroup, depth) {
  if (!Array.isArray(entities) || depth > 8) return;
  const lineBuckets = new Map();
  const faceBuckets = new Map();
  const pointCoords = [];

  const toLightColor = (hex) => {
    const c = new THREE.Color(hex);
    if (c.r * 0.299 + c.g * 0.587 + c.b * 0.114 < 0.18) {
      return 0xd8dce2;
    }
    return hex;
  };

  const pushSeg = (color, a, b) => {
    const visColor = toLightColor(color);
    let arr = lineBuckets.get(visColor);
    if (!arr) {
      arr = [];
      lineBuckets.set(visColor, arr);
    }
    arr.push(a.x || 0, a.y || 0, a.z || 0, b.x || 0, b.y || 0, b.z || 0);
  };

  const pushTri = (color, a, b, c) => {
    let arr = faceBuckets.get(color);
    if (!arr) {
      arr = [];
      faceBuckets.set(color, arr);
    }
    arr.push(a.x || 0, a.y || 0, a.z || 0, b.x || 0, b.y || 0, b.z || 0, c.x || 0, c.y || 0, c.z || 0);
  };

  for (const ent of entities) {
    if (!ent || !ent.type) continue;
    const color = resolveDxfColor(ent, dxf);
    switch (ent.type) {
      case 'LINE': {
        if (ent.vertices && ent.vertices.length >= 2) {
          pushSeg(color, ent.vertices[0], ent.vertices[1]);
        }
        break;
      }
      case 'LWPOLYLINE':
      case 'POLYLINE': {
        const verts = ent.vertices || [];
        if (verts.length < 2) break;
        const closed = Boolean(ent.shape || ent.closed);
        const pts = [verts[0]];
        for (let i = 0; i < verts.length - 1; i++) {
          const cur = verts[i];
          const next = verts[i + 1];
          if (cur.bulge) addBulgeArcPoints(pts, cur, next, cur.bulge);
          else pts.push(next);
        }
        if (closed) {
          const last = verts[verts.length - 1];
          if (last.bulge) addBulgeArcPoints(pts, last, verts[0], last.bulge);
          else pts.push(verts[0]);
        }
        for (let i = 0; i + 1 < pts.length; i++) {
          pushSeg(color, pts[i], pts[i + 1]);
        }
        break;
      }
      case 'CIRCLE':
      case 'ARC': {
        if (!ent.center || !ent.radius) break;
        const startA = ent.type === 'ARC' ? (ent.startAngle || 0) : 0;
        let endA = ent.type === 'ARC' ? (ent.endAngle || Math.PI * 2) : Math.PI * 2;
        if (endA <= startA) endA += Math.PI * 2;
        const span = endA - startA;
        const segs = Math.max(12, Math.min(96, Math.ceil(span / (Math.PI / 24))));
        const cx = ent.center.x || 0;
        const cy = ent.center.y || 0;
        const cz = ent.center.z || 0;
        let prev = {
          x: cx + Math.cos(startA) * ent.radius,
          y: cy + Math.sin(startA) * ent.radius,
          z: cz,
        };
        for (let i = 1; i <= segs; i++) {
          const a = startA + (span * i) / segs;
          const cur = {
            x: cx + Math.cos(a) * ent.radius,
            y: cy + Math.sin(a) * ent.radius,
            z: cz,
          };
          pushSeg(color, prev, cur);
          prev = cur;
        }
        break;
      }
      case 'ELLIPSE': {
        if (!ent.center || !ent.majorAxisEndPoint) break;
        const mx = ent.majorAxisEndPoint.x || 0;
        const my = ent.majorAxisEndPoint.y || 0;
        const mz = ent.majorAxisEndPoint.z || 0;
        const ratio = ent.axisRatio || 1;
        const majorLen = Math.hypot(mx, my, mz) || 1;
        const majorVec = new THREE.Vector3(mx, my, mz);
        const ext = ent.extrusionDirection
          ? new THREE.Vector3(ent.extrusionDirection.x || 0, ent.extrusionDirection.y || 0, ent.extrusionDirection.z || 1).normalize()
          : new THREE.Vector3(0, 0, 1);
        let minorVec = new THREE.Vector3().crossVectors(ext, majorVec);
        if (minorVec.lengthSq() < 1e-8) {
          minorVec.set(-my, mx, 0);
        }
        minorVec.normalize().multiplyScalar(majorLen * ratio);
        const startP = ent.startAngle || 0;
        let endP = ent.endAngle !== undefined ? ent.endAngle : Math.PI * 2;
        if (endP <= startP) endP += Math.PI * 2;
        const segs = 48;
        let prev = null;
        for (let i = 0; i <= segs; i++) {
          const t = startP + ((endP - startP) * i) / segs;
          const ct = Math.cos(t), st = Math.sin(t);
          const cur = {
            x: (ent.center.x || 0) + mx * ct + minorVec.x * st,
            y: (ent.center.y || 0) + my * ct + minorVec.y * st,
            z: (ent.center.z || 0) + mz * ct + minorVec.z * st,
          };
          if (prev) pushSeg(color, prev, cur);
          prev = cur;
        }
        break;
      }
      case 'SPLINE': {
        const cps = ent.controlPoints || ent.fitPoints || [];
        if (cps.length < 2) break;
        const vecs = cps.map((p) => new THREE.Vector3(p.x || 0, p.y || 0, p.z || 0));
        const curve = new THREE.CatmullRomCurve3(vecs);
        const sampled = curve.getPoints(Math.min(128, Math.max(16, cps.length * 6)));
        for (let i = 0; i + 1 < sampled.length; i++) {
          pushSeg(color, sampled[i], sampled[i + 1]);
        }
        break;
      }
      case '3DFACE':
      case 'SOLID': {
        const vs = ent.vertices || [];
        if (vs.length >= 3) {
          pushTri(color, vs[0], vs[1], vs[2]);
          if (vs.length >= 4) {
            const p2 = vs[2], p3 = vs[3];
            if (p3.x !== p2.x || p3.y !== p2.y || p3.z !== p2.z) {
              pushTri(color, vs[0], vs[2], vs[3]);
            }
          }
        }
        break;
      }
      case 'POINT': {
        if (ent.position) {
          pointCoords.push(ent.position.x || 0, ent.position.y || 0, ent.position.z || 0);
        }
        break;
      }
      case 'INSERT': {
        const blk = dxf && dxf.blocks && dxf.blocks[ent.name];
        if (!blk || !blk.entities) break;
        const sub = new THREE.Group();
        sub.name = ent.name || 'Block';
        if (ent.position) {
          sub.position.set(ent.position.x || 0, ent.position.y || 0, ent.position.z || 0);
        }
        if (ent.rotation) {
          sub.rotation.z = THREE.MathUtils.degToRad(ent.rotation);
        }
        sub.scale.set(ent.xScale || 1, ent.yScale || 1, ent.zScale || 1);
        emitDxfEntities(blk.entities, dxf, sub, depth + 1);
        if (sub.children.length > 0) parentGroup.add(sub);
        break;
      }
    }
  }

  for (const [color, coords] of faceBuckets.entries()) {
    if (coords.length < 9) continue;
    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.Float32BufferAttribute(coords, 3));
    geo.computeVertexNormals();
    geo.userData.__computedNormals = true;
    const mat = new THREE.MeshStandardMaterial({
      color: new THREE.Color(color),
      roughness: 0.55,
      metalness: 0.08,
      side: THREE.DoubleSide,
    });
    const mesh = new THREE.Mesh(geo, mat);
    mesh.name = 'DXF Faces';
    parentGroup.add(mesh);
  }

  for (const [color, coords] of lineBuckets.entries()) {
    if (coords.length < 6) continue;
    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.Float32BufferAttribute(coords, 3));
    const mat = new THREE.LineBasicMaterial({ color: new THREE.Color(color) });
    const lines = new THREE.LineSegments(geo, mat);
    lines.name = 'DXF Wireframe';
    parentGroup.add(lines);
  }

  if (pointCoords.length >= 3) {
    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.Float32BufferAttribute(pointCoords, 3));
    const mat = new THREE.PointsMaterial({ color: 0xd8dce2, size: 0.03, sizeAttenuation: true });
    parentGroup.add(new THREE.Points(geo, mat));
  }
}

export async function loadDXF(url, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const text = await resp.text();
  const DxfParser = await loadGlobalScript(
    ADDONS_BASE + 'dxf-parser/dist/dxf-parser.js',
    'DxfParser',
  );
  if (typeof DxfParser !== 'function') {
    throw new Error('dxf-parser failed to initialize');
  }
  const parser = new DxfParser();
  const dxf = parser.parseSync(text);
  const root = new THREE.Group();
  root.name = fileName;
  emitDxfEntities(dxf && dxf.entities, dxf, root, 0);
  if (root.children.length === 0) {
    throw new Error('No readable DXF geometry found');
  }
  return root;
}

// ---------------------------------------------------------------------------
// CityGML (.gml) — GML 3D polygon & surface mesh parser
// ---------------------------------------------------------------------------

function parsePosList(text, srsDim) {
  const nums = text.trim().split(/\s+/).map(Number).filter(Number.isFinite);
  const dim = srsDim >= 2 ? srsDim : 3;
  const pts = [];
  for (let i = 0; i + dim - 1 < nums.length; i += dim) {
    pts.push([nums[i], nums[i + 1], dim >= 3 ? nums[i + 2] : 0]);
  }
  return pts;
}

function triangulatePolygon3D(ring, outPos) {
  if (ring.length < 3) return;
  let n = ring.length;
  const first = ring[0];
  const last = ring[n - 1];
  if (n > 3 && Math.abs(first[0] - last[0]) < 1e-7 && Math.abs(first[1] - last[1]) < 1e-7 && Math.abs(first[2] - last[2]) < 1e-7) {
    n--;
  }
  if (n < 3) return;
  if (n === 3) {
    outPos.push(...ring[0], ...ring[1], ...ring[2]);
    return;
  }
  // Compute Newell normal and project to best 2D plane for earcut triangulation
  let nx = 0, ny = 0, nz = 0;
  for (let i = 0; i < n; i++) {
    const a = ring[i];
    const b = ring[(i + 1) % n];
    nx += (a[1] - b[1]) * (a[2] + b[2]);
    ny += (a[2] - b[2]) * (a[0] + b[0]);
    nz += (a[0] - b[0]) * (a[1] + b[1]);
  }
  const ax = Math.abs(nx), ay = Math.abs(ny), az = Math.abs(nz);
  const contour = [];
  for (let i = 0; i < n; i++) {
    const p = ring[i];
    if (az >= ax && az >= ay) contour.push(new THREE.Vector2(p[0], p[1]));
    else if (ax >= ay) contour.push(new THREE.Vector2(p[1], p[2]));
    else contour.push(new THREE.Vector2(p[2], p[0]));
  }
  const faces = THREE.ShapeUtils.triangulateShape(contour, []);
  if (faces.length === 0) {
    for (let i = 1; i + 1 < n; i++) {
      outPos.push(...ring[0], ...ring[i], ...ring[i + 1]);
    }
    return;
  }
  for (const [i0, i1, i2] of faces) {
    outPos.push(...ring[i0], ...ring[i1], ...ring[i2]);
  }
}

export async function loadCityGML(url, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const xmlText = await resp.text();
  const doc = new DOMParser().parseFromString(xmlText, 'application/xml');
  if (doc.querySelector('parsererror')) {
    throw new Error('Invalid CityGML XML');
  }
  const positions = [];
  const allEls = doc.getElementsByTagName('*');
  for (let i = 0; i < allEls.length; i++) {
    const el = allEls[i];
    const local = el.localName;
    if (local === 'LinearRing') {
      const posLists = el.getElementsByTagName('*');
      let ring = [];
      for (let j = 0; j < posLists.length; j++) {
        const sub = posLists[j];
        if (sub.localName === 'posList') {
          const dim = parseInt(sub.getAttribute('srsDimension') || '3', 10) || 3;
          ring = parsePosList(sub.textContent || '', dim);
          break;
        }
        if (sub.localName === 'pos') {
          const vals = (sub.textContent || '').trim().split(/\s+/).map(Number).filter(Number.isFinite);
          if (vals.length >= 2) ring.push([vals[0], vals[1], vals.length >= 3 ? vals[2] : 0]);
        }
      }
      if (ring.length >= 3) {
        triangulatePolygon3D(ring, positions);
      }
    }
  }
  if (positions.length < 9) {
    throw new Error('No 3D polygon surfaces found in CityGML');
  }
  // Subtract first vertex (re-center) in double precision to avoid float32 jitter on georeferenced UTM coordinates
  const ox = positions[0], oy = positions[1], oz = positions[2];
  const f32 = new Float32Array(positions.length);
  for (let i = 0; i < positions.length; i += 3) {
    f32[i] = positions[i] - ox;
    f32[i + 1] = positions[i + 1] - oy;
    f32[i + 2] = positions[i + 2] - oz;
  }
  const geo = new THREE.BufferGeometry();
  geo.setAttribute('position', new THREE.BufferAttribute(f32, 3));
  geo.computeVertexNormals();
  geo.userData.__computedNormals = true;
  const mat = new THREE.MeshStandardMaterial({
    color: 0xd0d4da,
    roughness: 0.65,
    metalness: 0.05,
    side: THREE.DoubleSide,
  });
  const mesh = new THREE.Mesh(geo, mat);
  mesh.name = fileName;
  return mesh;
}

// ---------------------------------------------------------------------------
// Geomview OFF (.off) mesh loader
// ---------------------------------------------------------------------------

export async function loadOFF(url, fileName) {
  const resp = await fetch(url);
  if (!resp.ok) throw new Error('HTTP ' + resp.status + ' loading ' + fileName);
  const text = await resp.text();
  const lines = text.split(/\r?\n/);
  const dataLines = [];
  let hasColor = false;
  let hasNormal = false;
  let vCount = 0;
  let fCount = 0;
  let stage = 0; // 0: header, 1: counts, 2: data

  for (const raw of lines) {
    const clean = raw.replace(/#.*$/, '').trim();
    if (!clean) continue;
    if (stage === 0) {
      const p = clean.split(/\s+/);
      if (/OFF$/i.test(p[0])) {
        const prefix = p[0].slice(0, -3).toUpperCase();
        hasColor = prefix.includes('C');
        hasNormal = prefix.includes('N');
        if (p.length >= 4) {
          vCount = parseInt(p[1], 10);
          fCount = parseInt(p[2], 10);
          stage = 2;
        } else {
          stage = 1;
        }
        continue;
      }
      // Header omitted; treat line as counts
      vCount = parseInt(p[0], 10);
      fCount = parseInt(p[1], 10);
      stage = 2;
      continue;
    }
    if (stage === 1) {
      const p = clean.split(/\s+/);
      vCount = parseInt(p[0], 10);
      fCount = parseInt(p[1], 10);
      stage = 2;
      continue;
    }
    dataLines.push(clean);
  }
  if (!Number.isFinite(vCount) || vCount <= 0) throw new Error('Invalid OFF vertex count');

  const verts = new Float32Array(vCount * 3);
  let colors = null;
  for (let i = 0; i < vCount && i < dataLines.length; i++) {
    const p = dataLines[i].split(/\s+/).map(Number);
    verts[i * 3] = p[0] || 0;
    verts[i * 3 + 1] = p[1] || 0;
    verts[i * 3 + 2] = p[2] || 0;
    const colorOff = hasNormal ? 6 : 3;
    if ((hasColor || p.length >= colorOff + 3) && p.length >= colorOff + 3) {
      if (!colors) {
        colors = new Float32Array(vCount * 3);
        colors.fill(0.8);
      }
      let r = p[colorOff], g = p[colorOff + 1], b = p[colorOff + 2];
      if (r > 1 || g > 1 || b > 1) { r /= 255; g /= 255; b /= 255; }
      colors[i * 3] = THREE.MathUtils.clamp(r, 0, 1);
      colors[i * 3 + 1] = THREE.MathUtils.clamp(g, 0, 1);
      colors[i * 3 + 2] = THREE.MathUtils.clamp(b, 0, 1);
    }
  }

  const indices = [];
  for (let fi = 0; fi < fCount && vCount + fi < dataLines.length; fi++) {
    const p = dataLines[vCount + fi].split(/\s+/).map(Number);
    const n = p[0] | 0;
    if (n < 3) continue;
    const i0 = p[1] | 0;
    for (let k = 1; k + 1 < n; k++) {
      const i1 = p[1 + k] | 0;
      const i2 = p[2 + k] | 0;
      if (i0 >= 0 && i0 < vCount && i1 >= 0 && i1 < vCount && i2 >= 0 && i2 < vCount) {
        indices.push(i0, i1, i2);
      }
    }
  }

  const geo = new THREE.BufferGeometry();
  geo.setAttribute('position', new THREE.BufferAttribute(verts, 3));
  if (colors) geo.setAttribute('color', new THREE.BufferAttribute(colors, 3));
  if (indices.length > 0) {
    geo.setIndex(indices);
    geo.computeVertexNormals();
    geo.userData.__computedNormals = true;
    const mat = new THREE.MeshStandardMaterial({
      color: colors ? 0xffffff : 0xc8ccd0,
      roughness: 0.48,
      metalness: 0.05,
      vertexColors: Boolean(colors),
      side: THREE.DoubleSide,
    });
    const mesh = new THREE.Mesh(geo, mat);
    mesh.name = fileName;
    return mesh;
  }
  const ptsMat = new THREE.PointsMaterial({
    size: 0.03,
    sizeAttenuation: true,
    color: colors ? 0xffffff : 0xd4d4d4,
    vertexColors: Boolean(colors),
  });
  const pts = new THREE.Points(geo, ptsMat);
  pts.name = fileName;
  return pts;
}
