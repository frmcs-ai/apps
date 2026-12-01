/* MMT IoT — interactive 3D sensor mesh → gateway → CSE (Three.js r128)
   A central glowing CSE hub, a ring of field gateways, and an outer cloud of
   sensor nodes. Data pulses travel inward along the links: node → gateway → CSE. */
(function () {
  if (typeof THREE === 'undefined') { console.warn('three.js failed to load'); return; }
  const canvas = document.getElementById('mesh-canvas');
  if (!canvas) return;
  const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  const COL = { cyan: 0x22d3ee, emerald: 0x34d399, violet: 0x8b5cf6, blue: 0x3b82f6 };

  const scene = new THREE.Scene();
  scene.fog = new THREE.FogExp2(0x04070e, 0.038);

  const camera = new THREE.PerspectiveCamera(44, innerWidth / innerHeight, 0.1, 100);
  camera.position.set(5.2, 2.4, 7.4);

  const renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: true });
  renderer.setSize(innerWidth, innerHeight);
  renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
  renderer.outputEncoding = THREE.sRGBEncoding;

  // ---- lighting ----
  scene.add(new THREE.AmbientLight(0x3a5a8c, 0.6));
  const key = new THREE.DirectionalLight(0xffffff, 1.0); key.position.set(6, 9, 5); scene.add(key);
  const lCyan = new THREE.PointLight(COL.cyan, 2.2, 26); lCyan.position.set(-5, 3, 4); scene.add(lCyan);
  const lEmer = new THREE.PointLight(COL.emerald, 1.8, 26); lEmer.position.set(5, -2, -4); scene.add(lEmer);

  const root = new THREE.Group();
  scene.add(root);

  // ---- materials ----
  const glow = (c, i) => new THREE.MeshStandardMaterial({ color: c, emissive: c, emissiveIntensity: i || 2 });
  const matHubCore = glow(COL.cyan, 2.4);
  const matGw = new THREE.MeshStandardMaterial({ color: 0x16243f, metalness: .7, roughness: .35,
    emissive: COL.emerald, emissiveIntensity: .35 });
  const matNode = new THREE.MeshStandardMaterial({ color: 0x101a30, metalness: .6, roughness: .5 });

  // ===== central CSE hub: an icosahedron core in a wireframe shell =====
  const hub = new THREE.Group(); root.add(hub);
  const core = new THREE.Mesh(new THREE.IcosahedronGeometry(0.62, 0), matHubCore);
  hub.add(core);
  const shell = new THREE.Mesh(
    new THREE.IcosahedronGeometry(1.05, 1),
    new THREE.MeshBasicMaterial({ color: COL.cyan, wireframe: true, transparent: true, opacity: .28 }));
  hub.add(shell);
  const shell2 = new THREE.Mesh(
    new THREE.IcosahedronGeometry(1.4, 1),
    new THREE.MeshBasicMaterial({ color: COL.violet, wireframe: true, transparent: true, opacity: .14 }));
  hub.add(shell2);

  // ===== gateways: a ring of nodes at mid radius =====
  const gateways = [];
  const GW = 5, gwR = 3.0;
  for (let i = 0; i < GW; i++) {
    const a = (i / GW) * Math.PI * 2;
    const g = new THREE.Group();
    const x = Math.cos(a) * gwR, z = Math.sin(a) * gwR, y = Math.sin(a * 2) * 0.35;
    g.position.set(x, y, z);
    const box = new THREE.Mesh(new THREE.BoxGeometry(0.34, 0.34, 0.34), matGw);
    const ring = new THREE.Mesh(new THREE.TorusGeometry(0.32, 0.02, 10, 28), glow(COL.emerald, 1.8));
    ring.rotation.x = Math.PI / 2;
    g.add(box); g.add(ring);
    root.add(g);
    gateways.push(g.position.clone());
    makeLink(new THREE.Vector3(0, 0, 0), g.position.clone(), COL.cyan, 0.6);
  }

  // ===== sensor nodes: outer cloud, each tethered to nearest gateway =====
  const NODES = 26, nodeR = 5.2;
  for (let i = 0; i < NODES; i++) {
    const a = (i / NODES) * Math.PI * 2 + 0.3;
    const r = nodeR + (i % 3) * 0.5;
    const y = (Math.sin(i * 1.7) ) * 1.5;
    const p = new THREE.Vector3(Math.cos(a) * r, y, Math.sin(a) * r);
    const n = new THREE.Mesh(new THREE.OctahedronGeometry(0.13, 0), matNode);
    n.position.copy(p);
    const dot = new THREE.Mesh(new THREE.SphereGeometry(0.05, 12, 12),
      glow(i % 2 ? COL.emerald : COL.cyan, 2.6));
    dot.position.copy(p);
    root.add(n); root.add(dot);
    // link to nearest gateway
    let best = gateways[0], bd = 1e9;
    gateways.forEach(gp => { const d = gp.distanceToSquared(p); if (d < bd) { bd = d; best = gp; } });
    makeLink(p, best.clone(), i % 2 ? COL.emerald : COL.cyan, 0.32);
  }

  // ---- links + travelling data pulses ----
  const pulses = [];
  function makeLink(from, to, color, opacity) {
    const geo = new THREE.BufferGeometry().setFromPoints([from, to]);
    const line = new THREE.Line(geo, new THREE.LineBasicMaterial({
      color, transparent: true, opacity: opacity * 0.5 }));
    root.add(line);
    // a glowing packet that slides from -> to (inward)
    const packet = new THREE.Mesh(new THREE.SphereGeometry(0.055, 10, 10), glow(color, 3));
    root.add(packet);
    pulses.push({ from: from.clone(), to: to.clone(), packet, t: Math.random(),
      speed: 0.25 + Math.random() * 0.5 });
  }

  // ---- starfield ----
  const starGeo = new THREE.BufferGeometry();
  const sp = [];
  for (let i = 0; i < 420; i++) sp.push((Math.random() - .5) * 70, (Math.random() - .3) * 46, (Math.random() - .5) * 70);
  starGeo.setAttribute('position', new THREE.Float32BufferAttribute(sp, 3));
  const stars = new THREE.Points(starGeo, new THREE.PointsMaterial({ color: 0x6fa8ff, size: .05, transparent: true, opacity: .55 }));
  scene.add(stars);

  // ---- floor grid ----
  const grid = new THREE.GridHelper(60, 60, 0x14498a, 0x0a1730);
  grid.position.y = -3.4; grid.material.opacity = .42; grid.material.transparent = true;
  scene.add(grid);

  // ---- controls ----
  let controls = null;
  if (THREE.OrbitControls) {
    controls = new THREE.OrbitControls(camera, renderer.domElement);
    controls.enableDamping = true; controls.dampingFactor = .06;
    controls.enablePan = false; controls.enableZoom = false;
    controls.autoRotate = !reduce; controls.autoRotateSpeed = .55;
    controls.minPolarAngle = Math.PI * .28; controls.maxPolarAngle = Math.PI * .62;
    controls.target.set(0, 0, 0);
  }

  // ---- pointer parallax ----
  let px = 0, py = 0;
  addEventListener('pointermove', (e) => { px = e.clientX / innerWidth - .5; py = e.clientY / innerHeight - .5; });

  const clock = new THREE.Clock();
  function animate() {
    requestAnimationFrame(animate);
    const t = clock.getElapsedTime();
    if (!reduce) {
      core.rotation.y += 0.006; core.rotation.x += 0.003;
      shell.rotation.y -= 0.004; shell2.rotation.y += 0.0025; shell2.rotation.x -= 0.0015;
      const s = 1 + Math.sin(t * 2) * 0.04; core.scale.setScalar(s);
      stars.rotation.y = t * 0.008;
      lCyan.position.x = Math.sin(t * 0.5) * 5;
      lEmer.position.z = Math.cos(t * 0.4) * 5;
      pulses.forEach(p => {
        p.t += p.speed * 0.006;
        if (p.t > 1) p.t -= 1;
        p.packet.position.lerpVectors(p.from, p.to, p.t);
        const fade = Math.sin(p.t * Math.PI);
        p.packet.material.emissiveIntensity = 0.6 + fade * 3;
        p.packet.scale.setScalar(0.6 + fade * 0.8);
      });
    }
    camera.position.x += (5.2 + px * 1.8 - camera.position.x) * .04;
    camera.position.y += (2.4 - py * 1.3 - camera.position.y) * .04;
    camera.lookAt(0, 0, 0);
    if (controls) controls.update();
    renderer.render(scene, camera);
  }
  animate();

  // shift subject centre-right on desktop, clear of left-aligned hero text
  function applyView() {
    const w = innerWidth, h = innerHeight;
    renderer.setSize(w, h);
    camera.aspect = w / h;
    const shift = w > 980 ? -0.2 * w : 0;
    camera.setViewOffset(w, h, shift, 0, w, h);
    camera.updateProjectionMatrix();
  }
  applyView();
  addEventListener('resize', applyView);
})();
