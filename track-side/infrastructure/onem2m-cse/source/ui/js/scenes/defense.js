/**
 * Defense scene — top-down perimeter / forward operating base.
 *
 *   perimeter-fence     -> fence segment colored red on intrusion, zone shown
 *   thermal-camera      -> rotating FOV cone with target dot
 *   seismic-ground      -> concentric ripple from sensor point on event
 *   rf-spectrum         -> radar sweep + drone bogey
 *   uav-telemetry       -> UAV flying along waypoint path with trail
 *   ammo-depot          -> building with smoke alarm + door state
 *   soldier-monitor     -> soldier marker, HR pulse halo, status badge
 */
(function () {
  const SVG = "http://www.w3.org/2000/svg";
  const refs = {};
  const fenceSegments = []; // [{el, zone}]

  function el(name, attrs = {}, parent) {
    const node = document.createElementNS(SVG, name);
    for (const k in attrs) node.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(node);
    return node;
  }

  function build({ viewport }) {
    const svg = el("svg", { viewBox: "0 0 1200 700", preserveAspectRatio: "xMidYMid meet" });
    viewport.appendChild(svg);

    const defs = el("defs", {}, svg);
    defs.innerHTML = `
      <radialGradient id="defGround" cx="50%" cy="50%" r="70%">
        <stop offset="0%" stop-color="#2a2a1f"/>
        <stop offset="70%" stop-color="#181811"/>
        <stop offset="100%" stop-color="#0d0d08"/>
      </radialGradient>
      <linearGradient id="defThermalCone" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%"  stop-color="#f85149" stop-opacity="0.4"/>
        <stop offset="100%" stop-color="#f85149" stop-opacity="0"/>
      </linearGradient>
      <radialGradient id="defRadarSweep">
        <stop offset="0%" stop-color="#3fb950" stop-opacity="0.5"/>
        <stop offset="100%" stop-color="#3fb950" stop-opacity="0"/>
      </radialGradient>
      <radialGradient id="defAlertHalo">
        <stop offset="0%" stop-color="#f85149" stop-opacity="0.6"/>
        <stop offset="100%" stop-color="#f85149" stop-opacity="0"/>
      </radialGradient>
      <pattern id="defGrid" width="40" height="40" patternUnits="userSpaceOnUse">
        <path d="M 40 0 L 0 0 0 40" fill="none" stroke="#1d2935" stroke-width="0.5" opacity="0.6"/>
      </pattern>
    `;

    // Terrain
    el("rect", { x:0, y:0, width:1200, height:700, fill:"url(#defGround)" }, svg);
    el("rect", { x:0, y:0, width:1200, height:700, fill:"url(#defGrid)" }, svg);

    // Outer terrain decoration: distant trees, paths
    for (let i = 0; i < 35; i++) {
      const x = Math.random() * 1200;
      const y = Math.random() * 700;
      // Skip near compound
      if (x > 240 && x < 960 && y > 140 && y < 580) continue;
      el("circle", { cx:x, cy:y, r:2 + Math.random()*1.5, fill:"#2c3a22", opacity:0.7 }, svg);
    }

    // Compound (rectangle perimeter, 8 zones)
    const cx = 600, cy = 360, W = 700, Hh = 440;
    const left = cx - W/2, top = cy - Hh/2, right = cx + W/2, bottom = cy + Hh/2;

    // Inside compound (slightly different shade)
    el("rect", { x:left+6, y:top+6, width:W-12, height:Hh-12, fill:"#1a2a1a", opacity:0.7 }, svg);
    // Helipad
    el("circle", { cx:cx-180, cy:cy+80, r:40, fill:"none", stroke:"#a371f7", "stroke-width":1, "stroke-dasharray":"4 4", opacity:0.6 }, svg);
    el("text", { x:cx-180, y:cy+85, "text-anchor":"middle", "font-size":18, fill:"#a371f7", "font-weight":700, opacity:0.7 }, svg).textContent = "H";

    // Roads (paths inside compound)
    el("path", {
      d: `M ${left+20} ${cy} H ${right-20} M ${cx} ${top+20} V ${bottom-20}`,
      stroke: "#3a3520", "stroke-width": 4, opacity: 0.7,
    }, svg);

    // ── Perimeter fence (8 segments around the compound) ──────
    const segments = [
      // Top edge: 4 segments
      { x1:left, y1:top, x2:left + W/4, y2:top, zone:1 },
      { x1:left + W/4, y1:top, x2:left + W/2, y2:top, zone:2 },
      { x1:cx, y1:top, x2:left + 3*W/4, y2:top, zone:3 },
      { x1:left + 3*W/4, y1:top, x2:right, y2:top, zone:4 },
      // Right edge
      { x1:right, y1:top, x2:right, y2:bottom, zone:5 },
      // Bottom edge: 2 segments
      { x1:right, y1:bottom, x2:cx, y2:bottom, zone:6 },
      { x1:cx, y1:bottom, x2:left, y2:bottom, zone:7 },
      // Left edge
      { x1:left, y1:bottom, x2:left, y2:top, zone:8 },
    ];
    refs.fenceGroup = el("g", { id:"def-fence" }, svg);
    segments.forEach(s => {
      const line = el("line", {
        x1:s.x1, y1:s.y1, x2:s.x2, y2:s.y2,
        stroke:"#5a6e3a", "stroke-width":4, "stroke-dasharray":"6 3",
      }, refs.fenceGroup);
      fenceSegments.push({ el: line, zone: s.zone });
      // Zone label at midpoint
      const mx = (s.x1 + s.x2) / 2;
      const my = (s.y1 + s.y2) / 2;
      const labelOffset = s.x1 === s.x2 ? (s.x1 === left ? -16 : 16) :
                          (s.y1 === top ? -10 : 14);
      el("text", {
        x: s.x1 === s.x2 ? mx + labelOffset : mx,
        y: s.y1 === s.y2 ? my + labelOffset : my,
        "text-anchor": "middle", "font-size": 8,
        fill: "#8b949e",
      }, refs.fenceGroup).textContent = `Z${s.zone}`;
    });

    // Corner posts
    [[left, top], [right, top], [right, bottom], [left, bottom]].forEach(([x, y]) => {
      el("rect", { x:x-3, y:y-3, width:6, height:6, fill:"#3a3a2a", stroke:"#1a1a10" }, svg);
    });

    // ── Watch towers (corners + thermal camera) ───────────────
    function drawTower(x, y, color = "#a371f7") {
      const g = el("g", { transform: `translate(${x} ${y})` }, svg);
      el("rect", { x:-8, y:-8, width:16, height:16, fill:"#222", stroke:color, "stroke-width":1.5 }, g);
      el("rect", { x:-4, y:-4, width:8, height:8, fill:color, opacity:0.6 }, g);
      return g;
    }
    drawTower(left+20, top+20);
    drawTower(right-20, top+20);
    drawTower(right-20, bottom-20);
    drawTower(left+20, bottom-20);

    // ── Thermal camera at top center with rotating FOV cone ──
    const thermal = el("g", { id:"def-thermal", transform: `translate(${cx} ${top + 28})` }, svg);
    refs.thermalRotation = el("g", { transform: "rotate(0)" }, thermal);
    // FOV cone
    refs.thermalCone = el("polygon", {
      points: "-130,260 130,260 0,0",
      fill: "url(#defThermalCone)", opacity: 0.6,
    }, refs.thermalRotation);
    // Cone outline
    el("polygon", {
      points: "-130,260 130,260 0,0",
      fill:"none", stroke:"#f85149", "stroke-width":1, "stroke-dasharray":"4 3", opacity:0.5,
    }, refs.thermalRotation);
    // Camera body
    el("rect", { x:-8, y:-10, width:16, height:14, fill:"#222", stroke:"#f85149" }, thermal);
    el("circle", { cx:0, cy:-3, r:3, fill:"#000", stroke:"#f85149", "stroke-width":0.7 }, thermal);

    // Target dot (shown when target detected)
    refs.thermalTarget = el("g", { transform: "translate(0 130)", opacity: 0 }, refs.thermalRotation);
    el("circle", { cx:0, cy:0, r:18, fill:"url(#defAlertHalo)" }, refs.thermalTarget);
    el("circle", { cx:0, cy:0, r:5, fill:"#f85149", stroke:"#fff", "stroke-width":1 }, refs.thermalTarget);
    refs.thermalTargetLabel = el("text", {
      x:0, y:-12, "text-anchor":"middle", "font-size":9,
      fill:"#f85149", "font-weight":700,
    }, refs.thermalTarget);
    refs.thermalTargetLabel.textContent = "TARGET";

    // ── Seismic sensors (4 inside compound) ───────────────────
    const seismicPts = [
      { x: cx - 200, y: cy - 100, label: "S1" },
      { x: cx + 200, y: cy - 100, label: "S2" },
      { x: cx - 200, y: cy + 100, label: "S3" },
      { x: cx + 200, y: cy + 100, label: "S4" },
    ];
    refs.seismicGroup = el("g", { id:"def-seismic" }, svg);
    seismicPts.forEach(p => {
      const g = el("g", { transform: `translate(${p.x} ${p.y})` }, refs.seismicGroup);
      el("circle", { cx:0, cy:0, r:5, fill:"#5a8a3a", stroke:"#0d1117", "stroke-width":1 }, g);
      el("text", { x:0, y:-9, "text-anchor":"middle", "font-size":8, fill:"#8b949e" }, g).textContent = p.label;
    });
    refs.seismicWave = el("circle", { cx:0, cy:0, r:0, fill:"none", stroke:"#d29922", "stroke-width":1.5, opacity:0 }, svg);

    // ── Ammo depot building (inside compound) ─────────────────
    const depot = el("g", { id:"def-depot", transform: `translate(${cx + 140} ${cy - 60})` }, svg);
    el("rect", { x:-40, y:-30, width:80, height:60, rx:3, fill:"#2a2a1f", stroke:"#a371f7", "stroke-width":1.5 }, depot);
    el("rect", { x:-40, y:-30, width:80, height:14, fill:"#a371f7", opacity:0.3 }, depot);
    // Door (rotates on hinge)
    refs.depotDoor = el("g", { transform: "translate(-40 0)" }, depot);
    el("rect", { x:0, y:-12, width:18, height:24, fill:"#a371f7", stroke:"#1a1010" }, refs.depotDoor);
    el("text", { x:0, y:-36, "text-anchor":"middle", "font-size":9, fill:"#8b949e" }, depot).textContent = "DEPOT";
    // Smoke (hidden by default)
    refs.depotSmoke = el("g", { opacity:0 }, depot);
    [-15, 0, 15].forEach((x, i) => {
      el("circle", {
        cx:x, cy:-40 - i*8, r:6 + i,
        fill:"#8b949e", opacity:0.7,
      }, refs.depotSmoke);
    });

    // ── RF radar (top-left) sweep with drone detection ────────
    const radar = el("g", { id:"def-radar", transform: "translate(120 130)" }, svg);
    el("circle", { cx:0, cy:0, r:60, fill:"none", stroke:"#3fb950", "stroke-width":0.6, opacity:0.5 }, radar);
    el("circle", { cx:0, cy:0, r:40, fill:"none", stroke:"#3fb950", "stroke-width":0.6, opacity:0.5 }, radar);
    el("circle", { cx:0, cy:0, r:20, fill:"none", stroke:"#3fb950", "stroke-width":0.6, opacity:0.5 }, radar);
    el("line", { x1:-60, y1:0, x2:60, y2:0, stroke:"#3fb950", "stroke-width":0.5, opacity:0.4 }, radar);
    el("line", { x1:0, y1:-60, x2:0, y2:60, stroke:"#3fb950", "stroke-width":0.5, opacity:0.4 }, radar);
    refs.radarSweep = el("g", { transform: "rotate(0)" }, radar);
    refs.radarSweep.style.animation = "radar 3s linear infinite";
    refs.radarSweep.style.transformOrigin = "0 0";
    el("polygon", { points:"0,0 60,-40 60,40", fill:"url(#defRadarSweep)" }, refs.radarSweep);
    // Drone bogey
    refs.droneBogey = el("g", { transform: "translate(40 -30)", opacity: 0 }, radar);
    el("circle", { cx:0, cy:0, r:4, fill:"#f85149" }, refs.droneBogey);
    el("text", { x:0, y:-8, "text-anchor":"middle", "font-size":8, fill:"#f85149", "font-weight":700 }, refs.droneBogey).textContent = "DRONE";
    el("text", { x:0, y:80, "text-anchor":"middle", "font-size":9, fill:"#8b949e" }, radar).textContent = "RF / DRONE";

    // ── UAV (patrolling along path inside compound) ───────────
    refs.uavPath = el("path", {
      d: `M ${left + 80} ${top + 80} L ${right - 80} ${top + 80} L ${right - 80} ${bottom - 80} L ${left + 80} ${bottom - 80} Z`,
      fill:"none", stroke:"#a371f7", "stroke-width":1, "stroke-dasharray":"4 6", opacity:0.4,
    }, svg);
    refs.uav = el("g", { id:"def-uav" }, svg);
    refs.uav.setAttribute("transform", `translate(${left + 80} ${top + 80})`);
    el("polygon", { points:"0,-8 8,8 0,4 -8,8", fill:"#a371f7", stroke:"#0d1117" }, refs.uav);
    el("circle", { cx:0, cy:0, r:3, fill:"#fff" }, refs.uav);
    refs.uavBattery = el("rect", { x:-12, y:-16, width:24, height:3, fill:"#3fb950", rx:1 }, refs.uav);
    refs.uavLabel = el("text", { x:0, y:-22, "text-anchor":"middle", "font-size":9, fill:"#a371f7", "font-weight":700 }, refs.uav);
    refs.uavLabel.textContent = "UAV";

    // UAV trail (last few positions)
    refs.uavTrail = el("g", { opacity: 0.6 }, svg);

    // ── Soldier marker ────────────────────────────────────────
    refs.soldier = el("g", { id:"def-soldier", transform: `translate(${cx - 80} ${cy + 60})` }, svg);
    // HR halo
    refs.soldierHalo = el("circle", { cx:0, cy:0, r:16, fill:"url(#defAlertHalo)", opacity:0.3 }, refs.soldier);
    refs.soldierBody = el("circle", { cx:0, cy:0, r:6, fill:"#3fb950", stroke:"#fff", "stroke-width":1 }, refs.soldier);
    el("text", { x:0, y:-10, "text-anchor":"middle", "font-size":8, fill:"#8b949e" }, refs.soldier).textContent = "S-01";
    refs.soldierStatus = el("text", {
      x:0, y:18, "text-anchor":"middle", "font-size":9, fill:"#3fb950", "font-weight":700,
    }, refs.soldier);
    refs.soldierStatus.textContent = "ALERT";

    // ── Legend + meta ─────────────────────────────────────────
    document.getElementById("sceneLegend").innerHTML = `
      <div class="lg-item"><span class="lg-dot" style="background:#5a8a3a"></span>Perimeter OK</div>
      <div class="lg-item"><span class="lg-dot" style="background:#f85149"></span>Intrusion</div>
      <div class="lg-item"><span class="lg-dot" style="background:#a371f7"></span>UAV / depot</div>
      <div class="lg-item"><span class="lg-dot" style="background:#3fb950"></span>Soldier ok</div>
    `;
    document.getElementById("sceneMeta").innerHTML = `
      <div class="row"><span class="k">Fence</span> <span class="v" id="d-m-fence">--</span></div>
      <div class="row"><span class="k">Thermal</span> <span class="v" id="d-m-th">--</span></div>
      <div class="row"><span class="k">Seismic</span> <span class="v" id="d-m-se">--</span></div>
      <div class="row"><span class="k">UAV</span> <span class="v" id="d-m-uav">--</span></div>
      <div class="row"><span class="k">Soldier</span> <span class="v" id="d-m-sol">--</span></div>
      <div class="row"><span class="k">RF / drone</span> <span class="v" id="d-m-rf">--</span></div>
    `;

    refs.svg = svg;
  }

  const setMeta = (id, v) => { const e = document.getElementById(id); if (e) e.textContent = v; };

  function update(name, data) {
    if (!data) return;
    if (name === "perimeter-fence") {
      const z = data.intrusion_zone;
      const det = !!data.intrusion_detected;
      setMeta("d-m-fence",
        det ? `INTRUSION zone ${z}` :
        data.tamper_detected ? "TAMPER" :
        `${data.intrusions_total} events total`);
      fenceSegments.forEach(s => {
        const isBreached = det && s.zone === z;
        const isTamper = data.tamper_detected && s.zone === z;
        s.el.setAttribute("stroke",
          isBreached || isTamper ? "#f85149" :
          data.wire_continuity === false ? "#d29922" : "#5a8a3a");
        s.el.setAttribute("stroke-width", isBreached ? 6 : 4);
        s.el.classList.toggle("blink", isBreached || isTamper);
      });
    }
    else if (name === "thermal-camera") {
      const az = Number(data.azimuth_deg || 0);
      refs.thermalRotation.setAttribute("transform", `rotate(${az - 180})`);  // 180 = pointing down
      const detected = !!data.target_detected;
      refs.thermalTarget.setAttribute("opacity", detected ? 1 : 0);
      if (detected) {
        const rangeM = Number(data.range_m || 200);
        const k = Math.min(1, rangeM / 800);
        refs.thermalTarget.setAttribute("transform", `translate(0 ${50 + 200 * k})`);
        refs.thermalTargetLabel.textContent = data.target_kind || "TARGET";
      }
      setMeta("d-m-th",
        detected ? `${data.target_kind} @ ${data.range_m}m`
                 : `${data.scene_min_c}..${data.scene_max_c}°C`);
    }
    else if (name === "seismic-ground") {
      const kind = data.event_kind;
      setMeta("d-m-se", kind ? `${kind} (${data.rms_velocity_mm_s} mm/s)` : "quiet");
      if (data.event_active) {
        // Pick a random sensor and ripple from it
        const pts = refs.seismicGroup.querySelectorAll("g");
        const idx = Math.floor(Math.random() * pts.length);
        const p = pts[idx];
        const m = p.getAttribute("transform").match(/translate\(([\d.-]+) ([\d.-]+)\)/);
        if (m) {
          rippleFrom(Number(m[1]), Number(m[2]),
            kind === "DIGGING" ? "#f85149" : kind === "VEHICLE" ? "#d29922" : "#58a6ff");
        }
      }
    }
    else if (name === "rf-spectrum") {
      const det = !!data.drone_detected;
      setMeta("d-m-rf", det ? `${data.signature || "DRONE"} ~${data.estimated_range_m}m` : "no signal");
      refs.droneBogey.setAttribute("opacity", det ? 1 : 0);
      if (det) {
        // Random position within radar
        const ang = Math.random() * Math.PI * 2;
        const r = 20 + Math.random() * 35;
        const x = r * Math.cos(ang), y = r * Math.sin(ang);
        refs.droneBogey.setAttribute("transform", `translate(${x} ${y})`);
      }
    }
    else if (name === "uav-telemetry") {
      const lat = Number(data.lat || 0);
      const lng = Number(data.lng || 0);
      // Map UAV lat/lng range to the compound bounding box
      // Use a stable normalization based on the manifest's center
      // Simpler: drive UAV around the rectangular patrol path by mission progress
      const states = { PATROL: 0.4, INVESTIGATE: 0.7, RTB: 0.85, LANDED: 0 };
      // Move forward by a small step each tick
      uavStep();
      const bat = Math.max(0, Math.min(100, Number(data.battery_percent || 0)));
      refs.uavBattery.setAttribute("width", 24 * bat / 100);
      refs.uavBattery.setAttribute("fill", bat > 30 ? "#3fb950" : bat > 15 ? "#d29922" : "#f85149");
      refs.uavLabel.textContent = data.mission_state || "UAV";
      setMeta("d-m-uav", `${data.mission_state} · bat ${bat.toFixed(0)}%`);
    }
    else if (name === "ammo-depot") {
      const open = !!data.door_open;
      // Rotate door pivot
      refs.depotDoor.setAttribute("transform", `translate(-40 0) rotate(${open ? -65 : 0})`);
      refs.depotSmoke.setAttribute("opacity", data.smoke_detected ? 1 : 0);
      if (data.smoke_detected) refs.depotSmoke.classList.add("blink");
      else refs.depotSmoke.classList.remove("blink");
      setMeta("d-m-fence", document.getElementById("d-m-fence").textContent);
      setMeta("d-m-th", document.getElementById("d-m-th").textContent);
    }
    else if (name === "soldier-monitor") {
      const hr = Number(data.heart_rate_bpm || 70);
      const status = data.status || "ALERT";
      const color = status === "MEDICAL-ATTN" ? "#f85149"
                  : status === "RESTING" ? "#58a6ff" : "#3fb950";
      refs.soldierBody.setAttribute("fill", color);
      refs.soldierStatus.setAttribute("fill", color);
      refs.soldierStatus.textContent = status;
      // Halo scale pulses with HR (smaller r when HR high, etc.)
      const dur = Math.max(0.3, 60 / hr);  // seconds per heartbeat
      refs.soldierHalo.style.animation = `pulse ${dur}s ease-in-out infinite`;
      setMeta("d-m-sol", `${hr} bpm · ${status}`);
    }
  }

  function rippleFrom(x, y, color) {
    const r0 = 5, rMax = 80, dur = 1200;
    const start = performance.now();
    refs.seismicWave.setAttribute("cx", x);
    refs.seismicWave.setAttribute("cy", y);
    refs.seismicWave.setAttribute("stroke", color);
    function step(t) {
      const k = (t - start) / dur;
      if (k > 1) {
        refs.seismicWave.setAttribute("opacity", 0);
        return;
      }
      refs.seismicWave.setAttribute("r", r0 + (rMax - r0) * k);
      refs.seismicWave.setAttribute("opacity", 0.85 - k * 0.85);
      requestAnimationFrame(step);
    }
    requestAnimationFrame(step);
  }

  // UAV patrols a rectangle (clockwise)
  const uavPath = [
    [310, 200], [890, 200], [890, 520], [310, 520],
  ];
  let uavSeg = 0, uavT = 0;
  const trailPts = [];
  function uavStep() {
    const a = uavPath[uavSeg], b = uavPath[(uavSeg + 1) % uavPath.length];
    uavT += 0.04;
    if (uavT >= 1) { uavT = 0; uavSeg = (uavSeg + 1) % uavPath.length; }
    const x = a[0] + (b[0] - a[0]) * uavT;
    const y = a[1] + (b[1] - a[1]) * uavT;
    refs.uav.setAttribute("transform", `translate(${x} ${y})`);
    trailPts.push({ x, y, t: performance.now() });
    while (trailPts.length > 25) trailPts.shift();
    refs.uavTrail.innerHTML = "";
    trailPts.forEach((p, i) => {
      el("circle", {
        cx: p.x, cy: p.y, r: 1.5,
        fill: "#a371f7", opacity: i / trailPts.length * 0.6,
      }, refs.uavTrail);
    });
  }

  window.MMTScene = {
    title: "Forward Operating Base — Live View",
    description: "Perimeter, thermal, seismic, RF, UAV patrol, depot and soldier vitals.",
    build, update,
  };
})();
