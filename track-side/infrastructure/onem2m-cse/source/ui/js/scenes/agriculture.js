/**
 * Agriculture scene — 3D smart-farm digital twin (Three.js / WebGL).
 *
 * A fully 3D farm rendered in real time. Drag to orbit, scroll to zoom.
 * Every model reacts to live sensor data:
 *
 *   soil-moisture     -> soil + crop color (dry brown -> lush green)
 *   light             -> sun position, sky color, day/night lighting, stars
 *   pump-motor        -> pump status lamp + water moving through the pipe
 *   water-flow        -> droplets animating along the pipe
 *   tank-level        -> water column inside the 3D tank
 *   drone-mission     -> drone flies a survey path, rotors spin, spray cone
 *   drone-battery     -> battery readout on the drone label
 *   motion-detection  -> camera pole flashes red
 *   weather           -> anemometer spin speed + falling rain particles
 *   greenhouse        -> glass house glow (grow light) + CO2 label
 *   field-moisture/ph -> ESP32 field-node stake label
 */
(function () {
  let THREE = null;
  let renderer = null, scene = null, camera = null, clock = null;
  const refs = {};
  const labels = {};

  // Live state written by update(); the render loop reads from here.
  const state = {
    moisture: 50, lux: 40000, temp: null,
    pumpOn: false, flowRate: 0, tankPct: 50, wellDepth: null,
    droneState: "STANDBY", droneProgress: 0, droneBat: 100, sprayPct: 0,
    motion: false, wind: 8, raining: false, rainMm: 0,
    co2: 600, ventPct: 20, growLight: false,
    npk: null, espMoist: null, espPh: null,
  };

  // ---------------------------------------------------------------------
  // Layout (ground plane, x = east, z = south)
  // ---------------------------------------------------------------------
  const L = {
    f1: { x: -28, z: 12, w: 36, d: 24 },
    f2: { x: 16, z: 12, w: 40, d: 24 },
    tank: { x: -4, z: -10 },
    pump: { x: -48, z: 20 },
    weather: { x: 40, z: 30 },
    greenhouse: { x: 52, z: -14 },
    campole: { x: -16, z: -26 },
    esp32: { x: -30, z: 14 },
    pad: { x: 44, z: 18 },
  };

  // Drone lawnmower survey path over field F2 (y = altitude)
  const DRONE_PATH = [];
  (function () {
    const { x, z, w, d } = L.f2;
    const x0 = x - w / 2 + 3, x1 = x + w / 2 - 3;
    const rows = 5;
    for (let i = 0; i < rows; i++) {
      const zz = z - d / 2 + 3 + (i * (d - 6)) / (rows - 1);
      DRONE_PATH.push([i % 2 ? x1 : x0, 10, zz], [i % 2 ? x0 : x1, 10, zz]);
    }
  })();

  function pathAt(pct) {
    const n = DRONE_PATH.length - 1;
    const f = Math.max(0, Math.min(0.9999, pct)) * n;
    const i = Math.floor(f), t = f - i;
    const a = DRONE_PATH[i], b = DRONE_PATH[i + 1];
    return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t];
  }

  // ---------------------------------------------------------------------
  // Meta panel + legend (same ids as before so the summary keeps working)
  // ---------------------------------------------------------------------
  function metaInit() {
    const el = document.getElementById("sceneMeta");
    if (!el) return;
    el.innerHTML = `
      <div class="row"><span class="k">Air temp</span> <span class="v" id="ag-m-temp">--</span></div>
      <div class="row"><span class="k">Soil moisture</span> <span class="v" id="ag-m-moist">--</span></div>
      <div class="row"><span class="k">Pump</span> <span class="v" id="ag-m-pump">--</span></div>
      <div class="row"><span class="k">Tank</span> <span class="v" id="ag-m-tank">--</span></div>
      <div class="row"><span class="k">Drone</span> <span class="v" id="ag-m-drone">--</span></div>
      <div class="row"><span class="k">Weather</span> <span class="v" id="ag-m-weather">--</span></div>
    `;
  }
  const setMeta = (id, v) => { const e = document.getElementById(id); if (e) e.textContent = v; };

  function legendInit(legend) {
    if (!legend) return;
    legend.innerHTML = [
      ["#3fb950", "Pump running"], ["#58a6ff", "Active flow"],
      ["#d29922", "Drone mission"], ["#f85149", "Motion alert"],
    ].map(([c, t]) =>
      `<div class="lg-item"><span class="lg-dot" style="background:${c};"></span>${t}</div>`
    ).join("") +
    `<div class="lg-item">🖱️ drag to orbit · scroll to zoom</div>`;
  }

  // ---------------------------------------------------------------------
  // Floating text labels (canvas-backed sprites)
  // ---------------------------------------------------------------------
  function makeLabel(key, w = 13, h = 3.3) {
    const canvas = document.createElement("canvas");
    canvas.width = 512; canvas.height = 130;
    const ctx = canvas.getContext("2d");
    const tex = new THREE.CanvasTexture(canvas);
    tex.anisotropy = 4;
    const sprite = new THREE.Sprite(new THREE.SpriteMaterial({
      map: tex, transparent: true, depthWrite: false }));
    sprite.scale.set(w, h, 1);
    const api = {
      sprite,
      set(line1, line2, accent = "#e6edf3") {
        ctx.clearRect(0, 0, 512, 130);
        ctx.fillStyle = "rgba(13,17,23,0.82)";
        ctx.strokeStyle = "rgba(88,110,130,0.8)";
        ctx.lineWidth = 3;
        roundRect(ctx, 6, 6, 500, 118, 22);
        ctx.fill(); ctx.stroke();
        ctx.textAlign = "center";
        ctx.fillStyle = accent;
        ctx.font = "bold 46px 'Segoe UI', sans-serif";
        ctx.fillText(line1, 256, line2 ? 58 : 78, 480);
        if (line2) {
          ctx.fillStyle = "#9fb0c0";
          ctx.font = "38px 'Segoe UI', sans-serif";
          ctx.fillText(line2, 256, 106, 480);
        }
        tex.needsUpdate = true;
      },
    };
    labels[key] = api;
    return api;
  }

  function roundRect(ctx, x, y, w, h, r) {
    ctx.beginPath();
    ctx.moveTo(x + r, y);
    ctx.arcTo(x + w, y, x + w, y + h, r);
    ctx.arcTo(x + w, y + h, x, y + h, r);
    ctx.arcTo(x, y + h, x, y, r);
    ctx.arcTo(x, y, x + w, y, r);
    ctx.closePath();
  }

  // ---------------------------------------------------------------------
  // Build
  // ---------------------------------------------------------------------
  function build({ viewport, legend }) {
    metaInit();
    legendInit(legend);
    import("https://cdn.jsdelivr.net/npm/three@0.160.0/build/three.module.js")
      .then((mod) => { THREE = mod; init(viewport); })
      .catch(() => {
        viewport.insertAdjacentHTML("beforeend",
          `<div style="position:absolute;inset:0;display:flex;align-items:center;justify-content:center;color:#8b949e;font-size:13px;">
             Could not load the 3D engine (offline?). Sensor cards on the Dashboard tab still work.
           </div>`);
      });
  }

  function mat(color, rough = 0.85, metal = 0.05) {
    return new THREE.MeshStandardMaterial({ color, roughness: rough, metalness: metal });
  }

  function init(viewport) {
    renderer = new THREE.WebGLRenderer({ antialias: true });
    renderer.setPixelRatio(Math.min(2, window.devicePixelRatio || 1));
    renderer.shadowMap.enabled = true;
    renderer.shadowMap.type = THREE.PCFSoftShadowMap;
    renderer.domElement.style.cssText = "position:absolute;inset:0;display:block;";
    viewport.appendChild(renderer.domElement);

    scene = new THREE.Scene();
    scene.fog = new THREE.Fog(0x87b5e8, 160, 420);
    clock = new THREE.Clock();

    camera = new THREE.PerspectiveCamera(50, 16 / 9, 0.1, 1500);

    // --- Lights -------------------------------------------------------
    refs.hemi = new THREE.HemisphereLight(0xbfd8ff, 0x4a3a22, 0.9);
    scene.add(refs.hemi);
    refs.sun = new THREE.DirectionalLight(0xfff2cc, 1.2);
    refs.sun.castShadow = true;
    refs.sun.shadow.mapSize.set(2048, 2048);
    refs.sun.shadow.camera.left = -90; refs.sun.shadow.camera.right = 90;
    refs.sun.shadow.camera.top = 90; refs.sun.shadow.camera.bottom = -90;
    refs.sun.shadow.camera.far = 500;
    scene.add(refs.sun);
    scene.add(refs.sun.target);

    // Visible sun disc + glow
    refs.sunBall = new THREE.Mesh(new THREE.SphereGeometry(7, 24, 24),
      new THREE.MeshBasicMaterial({ color: 0xffd66e }));
    scene.add(refs.sunBall);

    // Stars (visible at night)
    {
      const g = new THREE.BufferGeometry();
      const pos = new Float32Array(400 * 3);
      for (let i = 0; i < 400; i++) {
        const a = Math.random() * Math.PI * 2, r = 180 + Math.random() * 160;
        pos[i * 3] = Math.cos(a) * r;
        pos[i * 3 + 1] = 40 + Math.random() * 160;
        pos[i * 3 + 2] = Math.sin(a) * r;
      }
      g.setAttribute("position", new THREE.BufferAttribute(pos, 3));
      refs.starMat = new THREE.PointsMaterial({ color: 0xcfe2ff, size: 0.9,
        transparent: true, opacity: 0 });
      scene.add(new THREE.Points(g, refs.starMat));
    }

    // --- Ground -------------------------------------------------------
    const ground = new THREE.Mesh(new THREE.PlaneGeometry(700, 700), mat(0x55703a, 1));
    ground.rotation.x = -Math.PI / 2;
    ground.receiveShadow = true;
    scene.add(ground);

    // Dirt road between the fields
    const road = new THREE.Mesh(new THREE.PlaneGeometry(7, 220), mat(0x7d6a4a, 1));
    road.rotation.x = -Math.PI / 2;
    road.position.set(-6, 0.02, 0);
    road.receiveShadow = true;
    scene.add(road);

    // --- Field plots with instanced crops ------------------------------
    refs.soils = []; refs.crops = [];
    for (const f of [L.f1, L.f2]) {
      const soil = new THREE.Mesh(new THREE.BoxGeometry(f.w, 0.6, f.d), mat(0x6b5026, 1));
      soil.position.set(f.x, 0.3, f.z);
      soil.receiveShadow = true;
      scene.add(soil);
      refs.soils.push(soil);

      const cols = Math.floor(f.w / 2.4), rows = Math.floor(f.d / 2.6);
      const crop = new THREE.InstancedMesh(
        new THREE.ConeGeometry(0.7, 1.7, 7), mat(0x3f7d2e, 0.9), cols * rows);
      crop.castShadow = true;
      const m4 = new THREE.Matrix4();
      let i = 0;
      for (let r = 0; r < rows; r++)
        for (let c = 0; c < cols; c++) {
          const px = f.x - f.w / 2 + 1.6 + c * 2.4 + (Math.random() - 0.5) * 0.5;
          const pz = f.z - f.d / 2 + 1.6 + r * 2.6 + (Math.random() - 0.5) * 0.5;
          const s = 0.8 + Math.random() * 0.45;
          m4.makeScale(s, s, s).setPosition(px, 0.6 + 0.85 * s, pz);
          crop.setMatrixAt(i++, m4);
        }
      scene.add(crop);
      refs.crops.push(crop);
    }
    makeLabel("f1").set("Field F1", ""); labels.f1.sprite.position.set(L.f1.x, 7.5, L.f1.z - L.f1.d / 2 - 1);
    scene.add(labels.f1.sprite);
    makeLabel("f2").set("Field F2", ""); labels.f2.sprite.position.set(L.f2.x, 7.5, L.f2.z - L.f2.d / 2 - 1);
    scene.add(labels.f2.sprite);

    // Scattered trees
    for (const [tx, tz] of [[-60, -20], [-55, 35], [70, 8], [62, 32], [-20, -38], [30, -34]]) {
      const trunk = new THREE.Mesh(new THREE.CylinderGeometry(0.5, 0.7, 4), mat(0x6e4f2e, 1));
      trunk.position.set(tx, 2, tz); trunk.castShadow = true; scene.add(trunk);
      const fol = new THREE.Mesh(new THREE.SphereGeometry(3.2, 12, 10), mat(0x2f6b2a, 0.95));
      fol.position.set(tx, 5.6, tz); fol.castShadow = true; scene.add(fol);
    }

    // --- Water tank ----------------------------------------------------
    {
      const { x, z } = L.tank;
      for (const [lx, lz] of [[-1.8, -1.8], [1.8, -1.8], [-1.8, 1.8], [1.8, 1.8]]) {
        const leg = new THREE.Mesh(new THREE.CylinderGeometry(0.22, 0.22, 7), mat(0x9aa4ad, 0.5, 0.7));
        leg.position.set(x + lx, 3.5, z + lz); leg.castShadow = true; scene.add(leg);
      }
      const shell = new THREE.Mesh(new THREE.CylinderGeometry(3.1, 3.1, 6, 24, 1, true),
        new THREE.MeshStandardMaterial({ color: 0xb9c4cd, roughness: 0.4, metalness: 0.6,
          side: THREE.DoubleSide, transparent: true, opacity: 0.55 }));
      shell.position.set(x, 10, z); shell.castShadow = true; scene.add(shell);
      const lid = new THREE.Mesh(new THREE.CylinderGeometry(3.25, 3.25, 0.35, 24), mat(0x8a949d, 0.5, 0.6));
      lid.position.set(x, 13.2, z); scene.add(lid);
      refs.tankWater = new THREE.Mesh(new THREE.CylinderGeometry(2.85, 2.85, 6, 20),
        new THREE.MeshStandardMaterial({ color: 0x3d9df2, roughness: 0.15, transparent: true, opacity: 0.85 }));
      refs.tankWater.scale.y = 0.5;
      refs.tankWater.position.set(x, 8.5, z);
      scene.add(refs.tankWater);
      makeLabel("tank").set("Tank", "--%");
      labels.tank.sprite.position.set(x, 17, z);
      scene.add(labels.tank.sprite);
    }

    // --- Pump house + pipe ----------------------------------------------
    {
      const { x, z } = L.pump;
      const house = new THREE.Mesh(new THREE.BoxGeometry(4.6, 3.2, 3.6), mat(0x8d6e4a, 0.9));
      house.position.set(x, 1.6, z); house.castShadow = true; scene.add(house);
      const roof = new THREE.Mesh(new THREE.ConeGeometry(3.6, 1.8, 4), mat(0x5d4631, 0.9));
      roof.position.set(x, 4.1, z); roof.rotation.y = Math.PI / 4; scene.add(roof);
      refs.pumpLamp = new THREE.Mesh(new THREE.SphereGeometry(0.45, 12, 12),
        new THREE.MeshStandardMaterial({ color: 0x30363d, emissive: 0x000000 }));
      refs.pumpLamp.position.set(x, 5.4, z);
      scene.add(refs.pumpLamp);
      makeLabel("pump").set("Pump", "--");
      labels.pump.sprite.position.set(x, 8.6, z);
      scene.add(labels.pump.sprite);

      // Pipe: pump -> tank (tube) + droplets that move when flowing
      refs.pipeCurve = new THREE.CatmullRomCurve3([
        new THREE.Vector3(x, 1.2, z),
        new THREE.Vector3((x + L.tank.x) / 2, 1.0, (z + L.tank.z) / 2 + 4),
        new THREE.Vector3(L.tank.x, 1.0, L.tank.z + 3.4),
        new THREE.Vector3(L.tank.x, 13.6, L.tank.z + 1.2),
      ]);
      const pipe = new THREE.Mesh(new THREE.TubeGeometry(refs.pipeCurve, 40, 0.28, 8),
        mat(0x6e7681, 0.5, 0.6));
      pipe.castShadow = true;
      scene.add(pipe);
      refs.drops = [];
      const dropMat = new THREE.MeshBasicMaterial({ color: 0x58c6ff });
      for (let i = 0; i < 7; i++) {
        const d = new THREE.Mesh(new THREE.SphereGeometry(0.34, 10, 10), dropMat);
        d.visible = false;
        scene.add(d);
        refs.drops.push(d);
      }
      refs.flowOffset = 0;
    }

    // --- Weather station -------------------------------------------------
    {
      const { x, z } = L.weather;
      const pole = new THREE.Mesh(new THREE.CylinderGeometry(0.16, 0.2, 7), mat(0xc6ccd2, 0.4, 0.7));
      pole.position.set(x, 3.5, z); pole.castShadow = true; scene.add(pole);
      refs.anemo = new THREE.Group();
      for (let i = 0; i < 3; i++) {
        const arm = new THREE.Mesh(new THREE.BoxGeometry(2.0, 0.09, 0.09), mat(0xdde4ec, 0.4, 0.6));
        arm.rotation.y = (i * Math.PI * 2) / 3;
        arm.position.x = 0; refs.anemo.add(arm);
        const cup = new THREE.Mesh(new THREE.SphereGeometry(0.36, 10, 10,
          0, Math.PI * 2, 0, Math.PI / 2), mat(0xdde4ec, 0.4, 0.5));
        cup.position.set(Math.cos((i * Math.PI * 2) / 3) * 1.0, 0,
          Math.sin((i * Math.PI * 2) / 3) * 1.0);
        cup.rotation.z = Math.PI / 2;
        refs.anemo.add(cup);
      }
      refs.anemo.position.set(x, 7.1, z);
      scene.add(refs.anemo);
      makeLabel("weather").set("Weather", "--");
      labels.weather.sprite.position.set(x, 10.4, z);
      scene.add(labels.weather.sprite);
    }

    // --- Greenhouse ------------------------------------------------------
    {
      const { x, z } = L.greenhouse;
      const glass = new THREE.Mesh(new THREE.BoxGeometry(12, 5, 8),
        new THREE.MeshPhysicalMaterial({ color: 0x9fd8ff, transmission: 0.55, roughness: 0.1,
          transparent: true, opacity: 0.4, metalness: 0 }));
      glass.position.set(x, 2.5, z);
      scene.add(glass);
      const ridge = new THREE.Mesh(new THREE.CylinderGeometry(0.16, 0.16, 12.4), mat(0xdde4ec, 0.4, 0.7));
      ridge.rotation.z = Math.PI / 2;
      ridge.position.set(x, 5.4, z);
      scene.add(ridge);
      // Plant rows inside
      for (let i = 0; i < 4; i++) {
        const row = new THREE.Mesh(new THREE.BoxGeometry(10, 0.5, 0.8), mat(0x2f8a3a, 0.9));
        row.position.set(x, 0.7, z - 3 + i * 2);
        scene.add(row);
      }
      refs.ghLight = new THREE.PointLight(0xb37ff0, 0, 22);
      refs.ghLight.position.set(x, 3.4, z);
      scene.add(refs.ghLight);
      makeLabel("gh").set("Greenhouse", "--");
      labels.gh.sprite.position.set(x, 9.0, z);
      scene.add(labels.gh.sprite);
    }

    // --- Camera pole ------------------------------------------------------
    {
      const { x, z } = L.campole;
      const pole = new THREE.Mesh(new THREE.CylinderGeometry(0.16, 0.22, 8), mat(0x6e7681, 0.6, 0.5));
      pole.position.set(x, 4, z); pole.castShadow = true; scene.add(pole);
      const head = new THREE.Mesh(new THREE.BoxGeometry(1.5, 0.8, 0.8), mat(0x21262d, 0.6));
      head.position.set(x + 0.5, 8, z); head.castShadow = true; scene.add(head);
      refs.camLamp = new THREE.Mesh(new THREE.SphereGeometry(0.32, 10, 10),
        new THREE.MeshStandardMaterial({ color: 0x30363d, emissive: 0x000000 }));
      refs.camLamp.position.set(x, 8.8, z);
      scene.add(refs.camLamp);
      makeLabel("cam").set("Camera", "idle");
      labels.cam.sprite.position.set(x, 11.4, z);
      scene.add(labels.cam.sprite);
    }

    // --- ESP32 field node ---------------------------------------------------
    {
      const { x, z } = L.esp32;
      const stake = new THREE.Mesh(new THREE.CylinderGeometry(0.12, 0.12, 3.4), mat(0x9aa4ad, 0.5, 0.6));
      stake.position.set(x, 1.7, z); scene.add(stake);
      const panel = new THREE.Mesh(new THREE.BoxGeometry(1.7, 0.1, 1.2),
        new THREE.MeshStandardMaterial({ color: 0x1c3f7a, roughness: 0.25, metalness: 0.6 }));
      panel.position.set(x, 3.5, z);
      panel.rotation.x = -0.5;
      scene.add(panel);
      makeLabel("esp").set("ESP32", "--");
      labels.esp.sprite.position.set(x, 6.4, z);
      scene.add(labels.esp.sprite);
    }

    // --- Drone + landing pad --------------------------------------------------
    {
      const pad = new THREE.Mesh(new THREE.CylinderGeometry(3.4, 3.4, 0.25, 24), mat(0x39414b, 0.9));
      pad.position.set(L.pad.x, 0.13, L.pad.z);
      pad.receiveShadow = true;
      scene.add(pad);
      const padH = new THREE.Mesh(new THREE.RingGeometry(2.2, 2.7, 24),
        new THREE.MeshBasicMaterial({ color: 0xd29922, side: THREE.DoubleSide }));
      padH.rotation.x = -Math.PI / 2; padH.position.set(L.pad.x, 0.27, L.pad.z);
      scene.add(padH);

      refs.drone = new THREE.Group();
      const body = new THREE.Mesh(new THREE.BoxGeometry(1.6, 0.55, 1.6), mat(0xd29922, 0.5, 0.4));
      body.castShadow = true;
      refs.drone.add(body);
      refs.rotors = [];
      for (const [ax, az] of [[-1.25, -1.25], [1.25, -1.25], [-1.25, 1.25], [1.25, 1.25]]) {
        const arm = new THREE.Mesh(new THREE.BoxGeometry(Math.abs(ax) * 2, 0.12, 0.12), mat(0x30363d, 0.6));
        arm.rotation.y = Math.atan2(az, ax);
        arm.scale.x = 0.9;
        refs.drone.add(arm);
        const rotor = new THREE.Mesh(new THREE.CylinderGeometry(0.85, 0.85, 0.05, 16),
          new THREE.MeshStandardMaterial({ color: 0x8b949e, transparent: true, opacity: 0.55 }));
        rotor.position.set(ax, 0.18, az);
        refs.drone.add(rotor);
        refs.rotors.push(rotor);
      }
      refs.spray = new THREE.Mesh(new THREE.ConeGeometry(2.6, 5.5, 18, 1, true),
        new THREE.MeshBasicMaterial({ color: 0x6fe08a, transparent: true, opacity: 0.0,
          side: THREE.DoubleSide, depthWrite: false }));
      refs.spray.position.y = -3.0;
      refs.drone.add(refs.spray);
      refs.drone.position.set(L.pad.x, 0.7, L.pad.z);
      scene.add(refs.drone);
      makeLabel("drone").set("Drone", "STANDBY");
      labels.drone.sprite.position.y = 3.4;
      refs.drone.add(labels.drone.sprite);
    }

    // --- Rain particles ----------------------------------------------------
    {
      const g = new THREE.BufferGeometry();
      const N = 1400;
      const pos = new Float32Array(N * 3);
      for (let i = 0; i < N; i++) {
        pos[i * 3] = (Math.random() - 0.5) * 260;
        pos[i * 3 + 1] = Math.random() * 80;
        pos[i * 3 + 2] = (Math.random() - 0.5) * 260;
      }
      g.setAttribute("position", new THREE.BufferAttribute(pos, 3));
      refs.rainGeo = g;
      refs.rainMat = new THREE.PointsMaterial({ color: 0x9ecbff, size: 0.35,
        transparent: true, opacity: 0.7 });
      refs.rainPts = new THREE.Points(g, refs.rainMat);
      refs.rainPts.visible = false;
      scene.add(refs.rainPts);
    }

    // --- Camera orbit controls (custom, no extra deps) ----------------------
    const target = new THREE.Vector3(0, 3, 0);
    const orbit = { theta: -0.55, phi: 1.08, radius: 92, auto: true };
    function applyCam() {
      camera.position.set(
        target.x + orbit.radius * Math.sin(orbit.phi) * Math.cos(orbit.theta),
        target.y + orbit.radius * Math.cos(orbit.phi),
        target.z + orbit.radius * Math.sin(orbit.phi) * Math.sin(orbit.theta));
      camera.lookAt(target);
    }
    applyCam();
    let dragging = false, lx = 0, ly = 0;
    const dom = renderer.domElement;
    dom.style.touchAction = "none";
    dom.addEventListener("pointerdown", (e) => {
      dragging = true; orbit.auto = false; lx = e.clientX; ly = e.clientY;
      dom.setPointerCapture(e.pointerId);
    });
    dom.addEventListener("pointermove", (e) => {
      if (!dragging) return;
      orbit.theta += (e.clientX - lx) * 0.005;
      orbit.phi = Math.max(0.35, Math.min(1.45, orbit.phi + (e.clientY - ly) * 0.004));
      lx = e.clientX; ly = e.clientY;
      applyCam();
    });
    dom.addEventListener("pointerup", () => { dragging = false; });
    dom.addEventListener("wheel", (e) => {
      e.preventDefault();
      orbit.auto = false;
      orbit.radius = Math.max(34, Math.min(220, orbit.radius + e.deltaY * 0.08));
      applyCam();
    }, { passive: false });

    // --- Resize -------------------------------------------------------------
    function resize() {
      const w = viewport.clientWidth || 800, h = viewport.clientHeight || 450;
      renderer.setSize(w, h);
      camera.aspect = w / h;
      camera.updateProjectionMatrix();
    }
    resize();
    new ResizeObserver(resize).observe(viewport);

    // --- Render loop ----------------------------------------------------------
    const dayC = new THREE.Color(0x87b5e8), duskC = new THREE.Color(0xc97f4e),
          nightC = new THREE.Color(0x070e1d), bg = new THREE.Color();
    const dryC = new THREE.Color(0x8a6a30), wetSoilC = new THREE.Color(0x4d3b1e);
    const dryCropC = new THREE.Color(0x9a8d3a), wetCropC = new THREE.Color(0x2f7d26);
    let labelTimer = 0;

    function animate() {
      requestAnimationFrame(animate);
      if (!viewport.offsetParent) return;        // tab hidden — skip rendering
      const dt = Math.min(0.1, clock.getDelta());
      const t = clock.elapsedTime;

      // Day/night from light sensor
      const k = Math.max(0, Math.min(1, state.lux / 80000));
      if (k < 0.45) bg.lerpColors(nightC, duskC, k / 0.45);
      else bg.lerpColors(duskC, dayC, (k - 0.45) / 0.55);
      scene.background = bg;
      scene.fog.color.copy(bg);
      refs.hemi.intensity = 0.18 + k * 0.85;
      refs.sun.intensity = 0.1 + k * 1.5;
      refs.starMat.opacity = Math.max(0, 0.9 - k * 2.2);
      const el = 0.12 + k * 1.15, az = -0.7;
      refs.sun.position.set(Math.cos(az) * Math.cos(el) * 160, Math.sin(el) * 160,
        Math.sin(az) * Math.cos(el) * 160);
      refs.sunBall.position.copy(refs.sun.position).multiplyScalar(1.4);
      refs.sunBall.visible = k > 0.03;

      // Soil + crop color by moisture
      const m = Math.max(0, Math.min(1, state.moisture / 80));
      refs.soils.forEach(s => s.material.color.lerpColors(dryC, wetSoilC, m));
      refs.crops.forEach((c, i) => {
        c.material.color.lerpColors(dryCropC, wetCropC, m);
        c.rotation.z = Math.sin(t * 1.3 + i) * 0.012 * (1 + state.wind / 18);
      });

      // Pump lamp + droplets in the pipe
      const flowing = state.pumpOn || state.flowRate > 0;
      refs.pumpLamp.material.emissive.setHex(state.pumpOn ? 0x2fbf4e : 0x000000);
      refs.pumpLamp.material.color.setHex(state.pumpOn ? 0x3fb950 : 0x30363d);
      if (flowing) refs.flowOffset = (refs.flowOffset + dt * 0.25) % 1;
      refs.drops.forEach((d, i) => {
        d.visible = flowing;
        if (flowing) {
          const u = (refs.flowOffset + i / refs.drops.length) % 1;
          refs.pipeCurve.getPointAt(u, d.position);
        }
      });

      // Tank water level
      const tp = Math.max(0.03, state.tankPct / 100);
      refs.tankWater.scale.y = tp;
      refs.tankWater.position.y = 7.2 + 3 * tp;

      // Anemometer spin by wind
      refs.anemo.rotation.y += dt * (0.6 + state.wind * 0.45);

      // Drone flight
      const st = state.droneState || "STANDBY";
      const flying = !["STANDBY", "LANDED", "CHARGING", "IDLE"].includes(st);
      const returning = ["RTL", "LANDING", "RETURN"].includes(st);
      if (flying && !returning) {
        const [px, py, pz] = pathAt(state.droneProgress / 100);
        refs.drone.position.lerp(new THREE.Vector3(px, py + Math.sin(t * 2.2) * 0.25, pz), 0.06);
      } else if (returning) {
        refs.drone.position.lerp(new THREE.Vector3(L.pad.x, 6, L.pad.z), 0.02);
      } else {
        refs.drone.position.lerp(new THREE.Vector3(L.pad.x, 0.7, L.pad.z), 0.05);
      }
      const rotorSpeed = flying || returning ? 28 : 0;
      refs.rotors.forEach(r => { r.rotation.y += dt * rotorSpeed; });
      const spraying = st === "SPRAYING" && state.sprayPct > 0;
      refs.spray.material.opacity += ((spraying ? 0.30 : 0) - refs.spray.material.opacity) * 0.1;

      // Camera motion alert
      const blink = state.motion ? (Math.sin(t * 9) > 0 ? 0xf85149 : 0x30363d) : 0x30363d;
      refs.camLamp.material.emissive.setHex(state.motion ? blink : 0x000000);
      refs.camLamp.material.color.setHex(blink);

      // Greenhouse grow light
      refs.ghLight.intensity += ((state.growLight ? 14 : 0) - refs.ghLight.intensity) * 0.08;

      // Rain
      refs.rainPts.visible = state.raining;
      if (state.raining) {
        const p = refs.rainGeo.attributes.position;
        const speed = 38 + state.rainMm * 2;
        for (let i = 0; i < p.count; i++) {
          let y = p.getY(i) - speed * dt;
          if (y < 0) y += 80;
          p.setY(i, y);
        }
        p.needsUpdate = true;
      }

      // Auto-orbit until the user grabs the scene
      if (orbit.auto) { orbit.theta += dt * 0.05; applyCam(); }

      // Refresh labels at ~2 Hz
      labelTimer += dt;
      if (labelTimer > 0.5) {
        labelTimer = 0;
        labels.tank.set("Tank", `${Math.round(state.tankPct)}%`, "#58c6ff");
        labels.pump.set("Pump", `${state.pumpOn ? "ON" : "OFF"}${state.wellDepth != null ? " · well " + state.wellDepth + " m" : ""}`,
          state.pumpOn ? "#3fb950" : "#9fb0c0");
        labels.weather.set("Weather", `${state.wind} km/h${state.raining ? " · rain" : ""}`);
        labels.gh.set("Greenhouse", `CO₂ ${state.co2} ppm · vent ${state.ventPct}%`,
          state.co2 > 1400 ? "#f85149" : "#e6edf3");
        labels.cam.set("Camera", state.motion ? "MOTION!" : "idle",
          state.motion ? "#f85149" : "#9fb0c0");
        labels.esp.set("ESP32", `${state.espMoist != null ? state.espMoist + "%" : "--"}${state.espPh != null ? " · pH " + state.espPh : ""}`,
          "#2dd4bf");
        labels.drone.set(st, `bat ${Math.round(state.droneBat)}%`,
          flying || returning ? "#d29922" : "#9fb0c0");
        labels.f1.set("Field F1", `${state.moisture}% moisture`);
        labels.f2.set("Field F2", state.npk ? `NPK ${state.npk}` : "");
      }

      renderer.render(scene, camera);
    }
    animate();
  }

  // ---------------------------------------------------------------------
  // Live data -> state (render loop picks it up)
  // ---------------------------------------------------------------------
  function update(name, data) {
    if (!data) return;
    if (name === "temperature") {
      state.temp = data.value;
      setMeta("ag-m-temp", `${data.value} °C`);
    }
    else if (name === "soil-moisture") {
      state.moisture = Number(data.value) || 0;
      setMeta("ag-m-moist", `${data.value} %`);
    }
    else if (name === "light") {
      state.lux = Number(data.value) || 0;
    }
    else if (name === "npk") {
      state.npk = `${data.nitrogen}·${data.phosphorus}·${data.potassium}`;
    }
    else if (name === "water-level") {
      state.wellDepth = data.depth_m;
    }
    else if (name === "pump-motor") {
      state.pumpOn = data.state === "ON";
      setMeta("ag-m-pump", state.pumpOn ? "ON" : "OFF");
    }
    else if (name === "water-flow") {
      state.flowRate = Number(data.rate_lpm) || 0;
    }
    else if (name === "tank-level") {
      state.tankPct = Number(data.level_pct) || 0;
      setMeta("ag-m-tank", `${Math.round(state.tankPct)}%`);
    }
    else if (name === "drone-mission") {
      state.droneState = data.state || "STANDBY";
      state.droneProgress = Number(data.progress_pct) || 0;
      setMeta("ag-m-drone", state.droneState +
        (data.progress_pct != null ? ` (${data.progress_pct}%)` : ""));
    }
    else if (name === "drone-battery") {
      state.droneBat = Number(data.percent) || 0;
    }
    else if (name === "drone-spray") {
      state.sprayPct = Number(data.tank_percent) || 0;
    }
    else if (name === "motion-detection") {
      state.motion = !!data.detected;
    }
    else if (name === "weather") {
      state.wind = Number(data.wind_kmh) || 0;
      state.raining = !!data.raining;
      state.rainMm = Number(data.rain_mm_h) || 0;
      setMeta("ag-m-weather", `wind ${state.wind} km/h, RH ${data.humidity_pct ?? "--"}%`);
    }
    else if (name === "greenhouse") {
      state.co2 = Number(data.co2_ppm) || 0;
      state.ventPct = Number(data.vent_open_pct) || 0;
      state.growLight = data.grow_light === "ON";
    }
    else if (name === "field-moisture") {
      state.espMoist = data.moisture_pct;
    }
    else if (name === "ph") {
      state.espPh = data.ph;
    }
  }

  window.MMTScene = {
    title: "Smart Farm — 3D Live View",
    description: "Real-time 3D digital twin — drag to orbit, scroll to zoom. Crops, pump, tank, drone, weather and greenhouse react to live sensor data.",
    build, update,
  };
})();
