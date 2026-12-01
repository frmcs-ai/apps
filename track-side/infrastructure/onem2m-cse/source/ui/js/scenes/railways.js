/**
 * Railways scene — track side-view.
 *
 *   track-vibration   -> animated vibration ripple + train pass
 *   level-crossing    -> barrier UP/DOWN/LOWERING animation, signal lamps
 *   signal-light      -> signal mast lamp color (GREEN/YELLOW/RED)
 *   axle-counter      -> section occupancy band, scrolling train
 *   catenary          -> overhead wire sag + voltage chip + arc flash
 *   bridge-strain     -> bridge deflection, gauge tint
 *   predictive-maintenance -> bogie bearing heat indicators
 */
(function () {
  const SVG = "http://www.w3.org/2000/svg";
  const refs = {};
  let trainOnScreen = false, trainAnim = null;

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
      <linearGradient id="rwSky" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#0e1c30"/>
        <stop offset="60%" stop-color="#1c3454"/>
        <stop offset="100%" stop-color="#4a6076"/>
      </linearGradient>
      <linearGradient id="rwGround" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#3a3422"/>
        <stop offset="100%" stop-color="#1a160c"/>
      </linearGradient>
      <linearGradient id="rwRail" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#7d7a72"/>
        <stop offset="50%" stop-color="#bcb5a5"/>
        <stop offset="100%" stop-color="#5e5a4f"/>
      </linearGradient>
      <linearGradient id="rwTrain" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#d29922"/>
        <stop offset="50%" stop-color="#a36b00"/>
        <stop offset="100%" stop-color="#5d3d00"/>
      </linearGradient>
      <filter id="rwArc" x="-50%" y="-50%" width="200%" height="200%">
        <feGaussianBlur stdDeviation="3"/>
      </filter>
    `;

    // Sky
    el("rect", { x:0, y:0, width:1200, height:420, fill:"url(#rwSky)" }, svg);
    // Distant hills
    el("path", { d:"M 0 360 Q 200 290 400 340 T 800 320 T 1200 350 V 420 H 0 Z",
      fill:"#172a40", opacity:0.85 }, svg);
    el("path", { d:"M 0 380 Q 220 330 420 370 T 820 360 T 1200 380 V 420 H 0 Z",
      fill:"#0c1827", opacity:0.95 }, svg);

    // Ground / ballast
    el("rect", { x:0, y:420, width:1200, height:280, fill:"url(#rwGround)" }, svg);
    // Ballast stones row
    for (let i = 0; i < 60; i++) {
      const x = i * 20 + Math.random() * 8;
      el("circle", { cx:x, cy:455 + Math.random()*4, r:1.5,
        fill:"#6e6750", opacity:0.7 }, svg);
    }

    // Sleepers (cross ties)
    for (let i = 0; i < 24; i++) {
      el("rect", { x:i*52, y:466, width:36, height:9, fill:"#4a3520", stroke:"#1d1408" }, svg);
    }

    // Rails (two parallel)
    refs.railTop = el("rect", { x:0, y:460, width:1200, height:5, fill:"url(#rwRail)" }, svg);
    refs.railBot = el("rect", { x:0, y:476, width:1200, height:5, fill:"url(#rwRail)" }, svg);

    // Catenary masts & wire
    const masts = [120, 360, 600, 840, 1080];
    masts.forEach(x => {
      // Mast pole
      el("line", { x1:x, y1:240, x2:x, y2:460, stroke:"#6e7681", "stroke-width":3 }, svg);
      // Cross arm
      el("line", { x1:x-22, y1:240, x2:x+22, y2:240, stroke:"#6e7681", "stroke-width":3 }, svg);
      el("rect", { x:x-3, y:235, width:6, height:8, fill:"#6e7681" }, svg);
    });
    // Catenary wire (top messenger + contact)
    refs.catenaryMessenger = el("path", {
      d: "M 100 240 Q 360 260 600 240 T 1100 240",
      fill:"none", stroke:"#bcb5a5", "stroke-width":1.5,
    }, svg);
    refs.catenaryContact = el("line", {
      x1:0, y1:264, x2:1200, y2:264,
      stroke:"#dfd7c2", "stroke-width":2,
    }, svg);
    // Arc flash (hidden)
    refs.arcFlash = el("circle", {
      cx:600, cy:264, r:14, fill:"#ffe066", filter:"url(#rwArc)", opacity:0,
    }, svg);

    // Catenary voltage chip
    const vChip = el("g", { transform: "translate(36 22)" }, svg);
    el("rect", { x:0, y:0, width:140, height:38, rx:8, fill:"#161b22", stroke:"#d29922" }, vChip);
    el("text", { x:14, y:14, "font-size":9, fill:"#8b949e", "font-weight":600 }, vChip).textContent = "CATENARY";
    refs.catVoltage = el("text", { x:14, y:30, "font-size":13, fill:"#d29922", "font-weight":700 }, vChip);
    refs.catVoltage.textContent = "-- kV";
    refs.catWear = el("text", { x:80, y:30, "font-size":10, fill:"#8b949e" }, vChip);
    refs.catWear.textContent = "wear --%";

    // ── Signal mast (left) ────────────────────────────────────
    const sig = el("g", { id: "rw-signal", transform: "translate(80 360)" }, svg);
    el("line", { x1:0, y1:0, x2:0, y2:100, stroke:"#6e7681", "stroke-width":4 }, sig);
    el("rect", { x:-3, y:0, width:6, height:6, fill:"#6e7681" }, sig);
    // 3 lamps stacked
    refs.lampRed = el("circle", { cx:0, cy:-15, r:8, fill:"#3a1d1d", stroke:"#1d1010" }, sig);
    refs.lampYellow = el("circle", { cx:0, cy:5, r:8, fill:"#3a2c12", stroke:"#1d1010" }, sig);
    refs.lampGreen = el("circle", { cx:0, cy:25, r:8, fill:"#15301a", stroke:"#1d1010" }, sig);
    // Housing
    el("rect", { x:-12, y:-26, width:24, height:62, fill:"none", stroke:"#3a3a3a", "stroke-width":1, rx:4 }, sig);
    el("text", { x:18, y:35, "font-size":9, fill:"#8b949e" }, sig).textContent = "SIGNAL";

    // ── Level crossing (right of mid) ─────────────────────────
    const lx = el("g", { id: "rw-crossing", transform: "translate(760 460)" }, svg);
    // Posts
    el("rect", { x:-3, y:-100, width:6, height:100, fill:"#c9a042" }, lx);
    el("rect", { x:-3, y:-100, width:6, height:6, fill:"#c9a042" }, lx);
    // Barrier pivot
    refs.barrier = el("g", { id:"rw-barrier", transform: "rotate(-90 0 -98)" }, lx);
    el("rect", { x:0, y:-101, width:140, height:6, fill:"#c9a042", stroke:"#5a3a00" }, refs.barrier);
    // Stripes
    for (let i = 0; i < 7; i++) {
      el("rect", { x:i*20+4, y:-101, width:10, height:6, fill:"#c0392b" }, refs.barrier);
    }
    // Approach signal (small lamp on post)
    refs.crossingLamp = el("circle", { cx:-12, cy:-92, r:5, fill:"#3a1d1d", stroke:"#1d1010" }, lx);
    el("text", { x:0, y:18, "text-anchor":"middle", "font-size":9, fill:"#8b949e" }, lx).textContent = "LEVEL CROSSING";

    // Vehicle waiting at crossing (when barrier down)
    refs.vehicle = el("g", { transform: "translate(150 -25)", opacity: 0 }, lx);
    el("rect", { x:0, y:0, width:48, height:18, rx:3, fill:"#58a6ff" }, refs.vehicle);
    el("rect", { x:6, y:-7, width:32, height:9, rx:2, fill:"#58a6ff" }, refs.vehicle);
    el("circle", { cx:10, cy:18, r:4, fill:"#161b22" }, refs.vehicle);
    el("circle", { cx:38, cy:18, r:4, fill:"#161b22" }, refs.vehicle);

    // ── Bridge (right end) ────────────────────────────────────
    const br = el("g", { id: "rw-bridge", transform: "translate(940 410)" }, svg);
    // River cut-out
    el("path", { d:"M 0 60 Q 40 50 80 60 T 160 60 V 90 H 0 Z", fill:"#1a3050", opacity:0.7 }, br);
    // Truss arch (deflects under load)
    refs.bridgeArch = el("path", {
      d: "M 0 60 Q 80 30 160 60",
      fill: "none", stroke:"#8b949e", "stroke-width":4, "stroke-linecap":"round",
    }, br);
    // Deck
    el("rect", { x:0, y:60, width:160, height:5, fill:"#6e6e6e" }, br);
    // Cables
    for (let i = 0; i < 5; i++) {
      const x = 20 + i*30;
      el("line", { x1:x, y1:60, x2:x, y2:38 + Math.abs(2-i)*6,
        stroke:"#a0a4ad", "stroke-width":0.8 }, br);
    }
    el("text", { x:80, y:88, "text-anchor":"middle", "font-size":9, fill:"#8b949e" }, br).textContent = "BRIDGE";

    // ── Train (animated; appears on track when occupied) ──────
    refs.train = el("g", { id: "rw-train" }, svg);
    refs.train.setAttribute("transform", "translate(-300 0)");
    refs.train.setAttribute("opacity", 0);
    drawTrain(refs.train);

    // ── Vibration ripple over track ─────────────────────────
    refs.vibRipple = el("g", { id: "rw-vibration", transform: "translate(0 470)" }, svg);

    // ── PdM bogie panel (top-right) ─────────────────────────
    const pdm = el("g", { transform: "translate(1010 24)" }, svg);
    el("rect", { x:0, y:0, width:155, height:50, rx:8, fill:"#161b22", stroke:"#a371f7" }, pdm);
    el("text", { x:10, y:14, "font-size":9, fill:"#8b949e", "font-weight":600 }, pdm).textContent = "BOGIE HEALTH";
    refs.pdmHealth = el("text", { x:10, y:30, "font-size":14, fill:"#a371f7", "font-weight":700 }, pdm);
    refs.pdmHealth.textContent = "--";
    refs.pdmDetail = el("text", { x:10, y:43, "font-size":9, fill:"#8b949e" }, pdm);
    refs.pdmDetail.textContent = "bearings --";

    // ── Axle counter chip (top-mid) ─────────────────────────
    const ax = el("g", { transform: "translate(540 22)" }, svg);
    el("rect", { x:0, y:0, width:140, height:38, rx:8, fill:"#161b22", stroke:"#3fb950" }, ax);
    el("text", { x:14, y:14, "font-size":9, fill:"#8b949e", "font-weight":600 }, ax).textContent = "AXLE COUNTER";
    refs.axleStatus = el("text", { x:14, y:30, "font-size":13, fill:"#3fb950", "font-weight":700 }, ax);
    refs.axleStatus.textContent = "FREE";

    legendInit();
    metaInit();
    refs.svg = svg;
  }

  function drawTrain(g) {
    // 3-car train
    const carW = 180, gap = 10;
    // Loco
    el("rect", { x:0, y:415, width:carW, height:55, rx:6, fill:"url(#rwTrain)", stroke:"#0d1117" }, g);
    el("rect", { x:8, y:425, width:30, height:30, rx:3, fill:"#0a1320", stroke:"#0d1117" }, g);
    el("rect", { x:carW-46, y:430, width:36, height:22, rx:2, fill:"#0a1320" }, g);
    // Lights
    el("circle", { cx:carW-4, cy:430, r:3, fill:"#fff" }, g);
    el("circle", { cx:carW-4, cy:455, r:3, fill:"#fff" }, g);
    // Wheels
    [20, 50, carW-60, carW-30].forEach(x => {
      el("circle", { cx:x, cy:475, r:8, fill:"#2a2f37", stroke:"#0d1117" }, g);
      el("circle", { cx:x, cy:475, r:3, fill:"#8b949e" }, g);
    });

    // Cars
    for (let c = 1; c < 3; c++) {
      const offset = c * (carW + gap);
      el("rect", { x:offset, y:415, width:carW, height:55, rx:4,
        fill: c % 2 ? "#a76a1a" : "#7a4f12", stroke:"#0d1117" }, g);
      // Windows
      for (let w = 0; w < 5; w++) {
        el("rect", { x:offset + 14 + w*32, y:425, width:22, height:18, rx:1,
          fill:"#0a1320", stroke:"#bf8c2a", "stroke-width":0.5 }, g);
      }
      [20, carW-30].forEach(x => {
        el("circle", { cx:offset + x, cy:475, r:8, fill:"#2a2f37", stroke:"#0d1117" }, g);
        el("circle", { cx:offset + x, cy:475, r:3, fill:"#8b949e" }, g);
      });
    }
  }

  function legendInit() {
    document.getElementById("sceneLegend").innerHTML = `
      <div class="lg-item"><span class="lg-dot" style="background:#3fb950"></span>Section free</div>
      <div class="lg-item"><span class="lg-dot" style="background:#f85149"></span>Section occupied</div>
      <div class="lg-item"><span class="lg-dot" style="background:#d29922"></span>Barrier moving</div>
      <div class="lg-item"><span class="lg-dot" style="background:#ffe066"></span>Catenary arc</div>
    `;
  }
  function metaInit() {
    document.getElementById("sceneMeta").innerHTML = `
      <div class="row"><span class="k">Signal aspect</span> <span class="v" id="rw-m-sig">--</span></div>
      <div class="row"><span class="k">Barrier</span> <span class="v" id="rw-m-bar">--</span></div>
      <div class="row"><span class="k">Section</span> <span class="v" id="rw-m-sec">--</span></div>
      <div class="row"><span class="k">Catenary</span> <span class="v" id="rw-m-cat">--</span></div>
      <div class="row"><span class="k">Bridge load</span> <span class="v" id="rw-m-br">--</span></div>
      <div class="row"><span class="k">Bogie health</span> <span class="v" id="rw-m-pdm">--</span></div>
    `;
  }
  const setMeta = (id, v) => { const e = document.getElementById(id); if (e) e.textContent = v; };

  function update(name, data) {
    if (!data) return;
    if (name === "signal-light") {
      const ap = data.aspect;
      setMeta("rw-m-sig", ap + (data.fault ? " (FAULT)" : ""));
      const dim = "#3a2c12", dimRed = "#3a1d1d", dimGreen = "#15301a";
      refs.lampRed.setAttribute("fill", ap === "RED" ? "#f85149" : dimRed);
      refs.lampYellow.setAttribute("fill", ap === "YELLOW" ? "#ffd64d" : dim);
      refs.lampGreen.setAttribute("fill", ap === "GREEN" ? "#3fb950" : dimGreen);
      // Fault → blink the lit lamp
      [refs.lampRed, refs.lampYellow, refs.lampGreen].forEach(l => l.classList.remove("blink"));
      if (data.fault) {
        ({RED: refs.lampRed, YELLOW: refs.lampYellow, GREEN: refs.lampGreen})[ap]?.classList.add("blink");
      }
    }
    else if (name === "level-crossing") {
      setMeta("rw-m-bar", data.barrier_state);
      const angles = { UP: -90, LOWERING: -45, DOWN: 0, RAISING: -45 };
      const ang = angles[data.barrier_state] ?? -90;
      refs.barrier.setAttribute("transform", `rotate(${ang} 0 -98)`);
      refs.crossingLamp.setAttribute("fill", data.approach_signal === "RED" ? "#f85149" : "#3fb950");
      // Vehicle visibility
      refs.vehicle.setAttribute("opacity", data.barrier_state !== "UP" ? 0.95 : 0);
    }
    else if (name === "axle-counter") {
      const occ = !!data.section_occupied;
      setMeta("rw-m-sec", occ ? "OCCUPIED" : "FREE");
      refs.axleStatus.textContent = occ ? "OCCUPIED" : "FREE";
      refs.axleStatus.setAttribute("fill", occ ? "#f85149" : "#3fb950");
      // When a train arrives, animate it across
      if (occ && !trainOnScreen) {
        runTrainAcross(data.last_speed_kmh || 80, data.last_train_direction || "UP");
      }
    }
    else if (name === "track-vibration") {
      // Vibration ripple frequency
      const passing = data.train_passing;
      refs.vibRipple.innerHTML = "";
      if (passing || data.rms_g > 0.2) {
        const amp = Math.min(8, (data.rms_g || 0.1) * 8);
        for (let i = 0; i < 20; i++) {
          const x = 50 + i * 60;
          el("path", {
            d: `M ${x} 0 q 15 -${amp} 30 0 t 30 0`,
            stroke: passing ? "#f85149" : "#d29922",
            "stroke-width": 1, fill: "none", opacity: 0.6,
          }, refs.vibRipple);
        }
      }
    }
    else if (name === "catenary") {
      const v = Number(data.voltage_kv || 0);
      const wear = Number(data.wear_pct || 0);
      refs.catVoltage.textContent = `${v.toFixed(1)} kV`;
      refs.catWear.textContent = `wear ${wear.toFixed(0)}%`;
      setMeta("rw-m-cat", `${v.toFixed(1)} kV · ${data.current_a ?? "--"} A`);
      refs.catVoltage.setAttribute("fill",
        v < 22 || v > 27.5 ? "#f85149" : "#d29922");
      // Sag: more current → more sag
      const sag = Math.min(20, (data.current_a || 0) / 100);
      refs.catenaryMessenger.setAttribute("d",
        `M 100 240 Q 360 ${260 + sag} 600 ${240 + sag} T 1100 240`);
      // Arc flash
      if (data.arc_event) {
        refs.arcFlash.setAttribute("cx", 200 + Math.random() * 800);
        refs.arcFlash.setAttribute("opacity", 1);
        setTimeout(() => refs.arcFlash.setAttribute("opacity", 0), 400);
      }
    }
    else if (name === "bridge-strain") {
      const disp = Number(data.displacement_mm || 0);
      const sagPx = Math.max(-12, Math.min(12, disp * 1.2));
      refs.bridgeArch.setAttribute("d", `M 0 60 Q 80 ${30 + sagPx} 160 60`);
      setMeta("rw-m-br", data.train_load ? "LOADED" : "idle");
      refs.bridgeArch.setAttribute("stroke",
        Math.abs(disp) > 8 ? "#f85149" : "#8b949e");
    }
    else if (name === "predictive-maintenance") {
      const h = Number(data.health_score || 0);
      refs.pdmHealth.textContent = `${h.toFixed(0)} / 100`;
      refs.pdmHealth.setAttribute("fill", h > 75 ? "#3fb950" : h > 50 ? "#d29922" : "#f85149");
      refs.pdmDetail.textContent =
        `bearings L${data.bearing_left_c ?? "--"}° R${data.bearing_right_c ?? "--"}°`;
      setMeta("rw-m-pdm", `${h.toFixed(0)} / 100`);
    }
  }

  function runTrainAcross(speedKmh, direction) {
    trainOnScreen = true;
    const dur = Math.max(4, 18 - speedKmh / 10);  // seconds
    refs.train.setAttribute("opacity", 1);
    const dir = direction === "UP" ? 1 : -1;
    const start = dir > 0 ? -700 : 1400;
    const end = dir > 0 ? 1400 : -700;
    const t0 = performance.now();
    function step(t) {
      const k = Math.min(1, (t - t0) / (dur * 1000));
      const x = start + (end - start) * k;
      refs.train.setAttribute("transform",
        `translate(${x} 0)${dir < 0 ? " scale(-1 1) translate(-540 0)" : ""}`);
      if (k < 1 && trainOnScreen) trainAnim = requestAnimationFrame(step);
      else {
        refs.train.setAttribute("opacity", 0);
        trainOnScreen = false;
      }
    }
    cancelAnimationFrame(trainAnim);
    trainAnim = requestAnimationFrame(step);
  }

  window.MMTScene = {
    title: "Railway Section — Live View",
    description: "Track, signals, level crossing, catenary, bridge and PdM driven by sensors.",
    build, update,
  };
})();
