/**
 * Industrial scene — factory floor side view.
 *
 *   machine-vibration  -> live waveform + bearing temp tint
 *   motor-current      -> rotating 3-phase motor + amperage chip
 *   thermal-monitor    -> heatmap circles at 6 points
 *   production-counter -> OEE dial + units counter + state badge
 *   compressed-air     -> pressure gauge needle
 *   conveyor-monitor   -> moving belt stripes, parts on belt
 *   energy-meter       -> kW digit + analog dial
 */
(function () {
  const SVG = "http://www.w3.org/2000/svg";
  const refs = {};
  let beltOffset = 0;
  let conveyorRunning = false;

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
      <linearGradient id="indWall" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#1a2530"/>
        <stop offset="100%" stop-color="#0d1117"/>
      </linearGradient>
      <linearGradient id="indFloor" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#2a3038"/>
        <stop offset="100%" stop-color="#181c22"/>
      </linearGradient>
      <linearGradient id="indMetal" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#9aa0aa"/>
        <stop offset="50%" stop-color="#6e7681"/>
        <stop offset="100%" stop-color="#3a4049"/>
      </linearGradient>
      <linearGradient id="indBelt" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#3a3a44"/>
        <stop offset="50%" stop-color="#525560"/>
        <stop offset="100%" stop-color="#2a2d32"/>
      </linearGradient>
      <radialGradient id="indHot">
        <stop offset="0%" stop-color="#f85149" stop-opacity="0.75"/>
        <stop offset="100%" stop-color="#f85149" stop-opacity="0"/>
      </radialGradient>
      <pattern id="indHash" width="14" height="14" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
        <line x1="0" y1="0" x2="0" y2="14" stroke="#1a1d22" stroke-width="3"/>
      </pattern>
    `;

    // Walls and floor
    el("rect", { x:0, y:0, width:1200, height:450, fill:"url(#indWall)" }, svg);
    el("rect", { x:0, y:450, width:1200, height:250, fill:"url(#indFloor)" }, svg);
    // Floor grid
    for (let x = 0; x < 1200; x += 60) {
      el("line", { x1:x, y1:450, x2:x - 30, y2:700, stroke:"#1a1d22", "stroke-width":0.5 }, svg);
    }
    // Pipes overhead
    el("rect", { x:0, y:30, width:1200, height:12, fill:"url(#indMetal)" }, svg);
    el("rect", { x:0, y:46, width:1200, height:4, fill:"#3a3a44" }, svg);
    for (let x = 80; x < 1200; x += 140) {
      el("rect", { x:x-3, y:42, width:6, height:8, fill:"#6e7681" }, svg);
    }

    // ── Conveyor (across middle) ─────────────────────────────
    const belt = el("g", { id:"ind-conveyor", transform: "translate(80 430)" }, svg);
    // Frame
    el("rect", { x:-10, y:0, width:780, height:36, fill:"#3a3a44", stroke:"#0d1117" }, belt);
    // Belt surface (with moving stripes via clipped scrolling group)
    refs.beltClip = el("clipPath", { id: "indBeltClip" }, defs);
    el("rect", { x:0, y:6, width:760, height:24 }, refs.beltClip);
    refs.beltScroll = el("g", { "clip-path":"url(#indBeltClip)" }, belt);
    el("rect", { x:0, y:6, width:760, height:24, fill:"url(#indBelt)" }, refs.beltScroll);
    refs.beltStripes = el("g", {}, refs.beltScroll);
    for (let i = -20; i < 80; i++) {
      el("rect", {
        x: i * 24, y: 6, width: 10, height: 24, fill: "#1a1d22", opacity: 0.5,
      }, refs.beltStripes);
    }
    // Rollers
    el("circle", { cx:0, cy:18, r:12, fill:"url(#indMetal)", stroke:"#0d1117" }, belt);
    el("circle", { cx:760, cy:18, r:12, fill:"url(#indMetal)", stroke:"#0d1117" }, belt);
    refs.rollerLeft = el("g", { transform: "translate(0 18)" }, belt);
    el("line", { x1:-8, y1:0, x2:8, y2:0, stroke:"#0d1117", "stroke-width":1.5 }, refs.rollerLeft);
    refs.rollerRight = el("g", { transform: "translate(760 18)" }, belt);
    el("line", { x1:-8, y1:0, x2:8, y2:0, stroke:"#0d1117", "stroke-width":1.5 }, refs.rollerRight);
    // Parts on belt (boxes)
    refs.beltParts = el("g", {}, refs.beltScroll);
    for (let i = 0; i < 6; i++) {
      const x = i * 130 + 20;
      el("rect", {
        x, y: 10, width: 20, height: 16, rx: 2,
        fill: "#d29922", stroke: "#5a3a00",
      }, refs.beltParts);
    }
    el("text", { x:370, y:54, "text-anchor":"middle", "font-size":10, fill:"#8b949e" }, belt).textContent = "CONVEYOR";
    refs.conveyorStateLabel = el("text", {
      x:760, y:54, "text-anchor":"end", "font-size":10, fill:"#3fb950", "font-weight":700,
    }, belt);
    refs.conveyorStateLabel.textContent = "RUNNING";

    // ── Motor (drives conveyor) ─────────────────────────────
    const motor = el("g", { id:"ind-motor", transform: "translate(60 420)" }, svg);
    el("rect", { x:-30, y:0, width:60, height:36, rx:4, fill:"url(#indMetal)", stroke:"#0d1117" }, motor);
    // Cooling fins
    for (let i = -25; i < 30; i += 5) {
      el("line", { x1:i, y1:4, x2:i, y2:32, stroke:"#3a3a44", "stroke-width":0.6 }, motor);
    }
    // Shaft (spins)
    refs.motorShaft = el("g", { transform: "translate(0 18)" }, motor);
    refs.motorShaft.style.transformOrigin = "center";
    refs.motorShaft.style.transformBox = "fill-box";
    el("circle", { cx:0, cy:0, r:11, fill:"#3a3a44", stroke:"#0d1117" }, refs.motorShaft);
    el("rect", { x:-1.5, y:-9, width:3, height:18, fill:"#c9d1d9" }, refs.motorShaft);
    el("rect", { x:-9, y:-1.5, width:18, height:3, fill:"#c9d1d9" }, refs.motorShaft);
    // Motor label
    el("text", { x:0, y:-6, "text-anchor":"middle", "font-size":9, fill:"#e6edf3", "font-weight":600 }, motor)
      .textContent = "M1";

    // ── Vibration sensor + waveform display ───────────────
    const vib = el("g", { id:"ind-vib", transform: "translate(60 250)" }, svg);
    el("rect", { x:0, y:0, width:300, height:140, rx:8, fill:"#161b22", stroke:"#58a6ff", "stroke-width":1.5 }, vib);
    el("text", { x:14, y:18, "font-size":9, fill:"#8b949e", "font-weight":600 }, vib).textContent = "VIBRATION (ADXL355)";
    refs.vibSeverity = el("text", { x:286, y:18, "text-anchor":"end", "font-size":11, fill:"#3fb950", "font-weight":700 }, vib);
    refs.vibSeverity.textContent = "Good";
    // Y axis
    el("line", { x1:24, y1:30, x2:24, y2:124, stroke:"#30363d", "stroke-width":0.5 }, vib);
    el("line", { x1:24, y1:78, x2:286, y2:78, stroke:"#30363d", "stroke-width":0.5 }, vib);
    refs.vibWave = el("path", {
      d: "M 24 78", stroke: "#58a6ff", "stroke-width": 1.5, fill: "none",
    }, vib);
    refs.vibStats = el("text", { x:14, y:130, "font-size":9, fill:"#8b949e" }, vib);
    refs.vibStats.textContent = "RMS -- · Peak -- · Bearing --°C";

    // ── Motor current chip ─────────────────────────────────
    const mc = el("g", { id:"ind-mc", transform: "translate(390 250)" }, svg);
    el("rect", { x:0, y:0, width:230, height:140, rx:8, fill:"#161b22", stroke:"#d29922", "stroke-width":1.5 }, mc);
    el("text", { x:14, y:18, "font-size":9, fill:"#8b949e", "font-weight":600 }, mc).textContent = "MOTOR CURRENT (3-φ)";
    // Phase bars
    refs.phaseBars = [];
    ["A", "B", "C"].forEach((p, i) => {
      el("text", { x:18, y:36 + i*32, "font-size":10, fill:"#8b949e" }, mc).textContent = p;
      el("rect", { x:30, y:25 + i*32, width:180, height:14, rx:2, fill:"#2a2f37" }, mc);
      const bar = el("rect", { x:30, y:25 + i*32, width:0, height:14, rx:2, fill:"#d29922" }, mc);
      const txt = el("text", { x:215, y:36 + i*32, "text-anchor":"end", "font-size":10, fill:"#e6edf3", "font-weight":600 }, mc);
      refs.phaseBars.push({ bar, txt });
    });
    refs.kwLabel = el("text", { x:14, y:130, "font-size":11, fill:"#d29922", "font-weight":700 }, mc);
    refs.kwLabel.textContent = "-- kW";

    // ── Thermal heatmap (6 points) ──────────────────────
    const tm = el("g", { id:"ind-thermal", transform: "translate(650 250)" }, svg);
    el("rect", { x:0, y:0, width:230, height:140, rx:8, fill:"#161b22", stroke:"#f85149", "stroke-width":1.5 }, tm);
    el("text", { x:14, y:18, "font-size":9, fill:"#8b949e", "font-weight":600 }, tm).textContent = "THERMAL POINTS";
    refs.thermalPoints = {};
    const pts = ["MOTOR-A","MOTOR-B","BEARING-1","BEARING-2","SWITCHGEAR","CONTACTOR"];
    pts.forEach((p, i) => {
      const col = i % 3, row = Math.floor(i / 3);
      const cx = 50 + col * 70, cy = 60 + row * 50;
      el("circle", { cx, cy, r:24, fill:"url(#indHot)", opacity:0 }, tm).setAttribute("data-pt", p);
      const halo = el("circle", { cx, cy, r:24, fill:"url(#indHot)", opacity:0 }, tm);
      const dot = el("circle", { cx, cy, r:8, fill:"#3fb950", stroke:"#0d1117" }, tm);
      const lbl = el("text", { x:cx, y:cy+30, "text-anchor":"middle", "font-size":8, fill:"#8b949e" }, tm);
      lbl.textContent = p;
      const v = el("text", { x:cx, y:cy+3, "text-anchor":"middle", "font-size":9, fill:"#e6edf3", "font-weight":700 }, tm);
      v.textContent = "--";
      refs.thermalPoints[p] = { halo, dot, v };
    });

    // ── OEE / production dial ───────────────────────────
    const oee = el("g", { id:"ind-oee", transform: "translate(900 250)" }, svg);
    el("rect", { x:0, y:0, width:230, height:140, rx:8, fill:"#161b22", stroke:"#3fb950", "stroke-width":1.5 }, oee);
    el("text", { x:14, y:18, "font-size":9, fill:"#8b949e", "font-weight":600 }, oee).textContent = "PRODUCTION OEE";
    // Donut
    const dCX = 70, dCY = 88, dR = 36;
    el("circle", { cx:dCX, cy:dCY, r:dR, fill:"none", stroke:"#2a2f37", "stroke-width":8 }, oee);
    refs.oeeArc = el("path", { d:"", stroke:"#3fb950", "stroke-width":8, fill:"none", "stroke-linecap":"round" }, oee);
    refs.oeeText = el("text", { x:dCX, y:dCY+4, "text-anchor":"middle", "font-size":18, fill:"#3fb950", "font-weight":700 }, oee);
    refs.oeeText.textContent = "--%";
    // Right column stats
    refs.oeeUnits = el("text", { x:120, y:50, "font-size":10, fill:"#8b949e" }, oee);
    refs.oeeUnits.textContent = "Units --";
    refs.oeeRejects = el("text", { x:120, y:68, "font-size":10, fill:"#8b949e" }, oee);
    refs.oeeRejects.textContent = "Rejects --";
    refs.oeeState = el("text", { x:120, y:90, "font-size":12, fill:"#3fb950", "font-weight":700 }, oee);
    refs.oeeState.textContent = "RUNNING";
    refs.oeeTarget = el("text", { x:120, y:108, "font-size":10, fill:"#8b949e" }, oee);
    refs.oeeTarget.textContent = "Target --%";

    // ── Compressed air gauge (bottom-left) ────────────────
    const air = el("g", { id:"ind-air", transform: "translate(180 520)" }, svg);
    el("circle", { cx:0, cy:0, r:50, fill:"#161b22", stroke:"#58a6ff", "stroke-width":1.5 }, air);
    el("circle", { cx:0, cy:0, r:42, fill:"none", stroke:"#30363d", "stroke-width":0.5 }, air);
    // Scale marks
    for (let i = 0; i <= 10; i++) {
      const ang = -Math.PI/2 - Math.PI*0.75 + (Math.PI * 1.5 * i / 10);
      const x1 = Math.cos(ang) * 36, y1 = Math.sin(ang) * 36;
      const x2 = Math.cos(ang) * 42, y2 = Math.sin(ang) * 42;
      el("line", { x1, y1, x2, y2, stroke:"#8b949e", "stroke-width":1 }, air);
    }
    refs.airNeedle = el("line", {
      x1:0, y1:0, x2:0, y2:-32,
      stroke:"#58a6ff", "stroke-width":2.5, "stroke-linecap":"round",
    }, air);
    refs.airNeedle.style.transformOrigin = "0 0";
    el("circle", { cx:0, cy:0, r:4, fill:"#58a6ff" }, air);
    el("text", { x:0, y:30, "text-anchor":"middle", "font-size":10, fill:"#58a6ff", "font-weight":700 }, air).textContent = "AIR (bar)";
    refs.airLabel = el("text", { x:0, y:18, "text-anchor":"middle", "font-size":11, fill:"#e6edf3", "font-weight":700 }, air);
    refs.airLabel.textContent = "--";

    // ── Energy meter dial (bottom-right) ────────────────
    const en = el("g", { id:"ind-energy", transform: "translate(960 520)" }, svg);
    el("rect", { x:-60, y:-50, width:120, height:100, rx:8, fill:"#161b22", stroke:"#a371f7", "stroke-width":1.5 }, en);
    el("text", { x:-50, y:-32, "font-size":9, fill:"#8b949e", "font-weight":600 }, en).textContent = "ENERGY";
    refs.energyKW = el("text", { x:0, y:-5, "text-anchor":"middle", "font-size":24, fill:"#a371f7", "font-weight":700 }, en);
    refs.energyKW.textContent = "--";
    el("text", { x:0, y:8, "text-anchor":"middle", "font-size":10, fill:"#8b949e" }, en).textContent = "kW";
    refs.energyKWh = el("text", { x:0, y:28, "text-anchor":"middle", "font-size":9, fill:"#a371f7" }, en);
    refs.energyKWh.textContent = "kWh --";
    refs.energyTariff = el("text", { x:0, y:42, "text-anchor":"middle", "font-size":8, fill:"#8b949e", "font-weight":600 }, en);
    refs.energyTariff.textContent = "--";

    // ── Vibration history buffer ─────────────────────────
    refs.vibBuf = [];

    document.getElementById("sceneLegend").innerHTML = `
      <div class="lg-item"><span class="lg-dot" style="background:#3fb950"></span>OEE / Healthy</div>
      <div class="lg-item"><span class="lg-dot" style="background:#d29922"></span>Warning</div>
      <div class="lg-item"><span class="lg-dot" style="background:#f85149"></span>Critical</div>
      <div class="lg-item"><span class="lg-dot" style="background:#a371f7"></span>Utilities</div>
    `;
    document.getElementById("sceneMeta").innerHTML = `
      <div class="row"><span class="k">Vibration</span> <span class="v" id="i-m-vib">--</span></div>
      <div class="row"><span class="k">Motor</span> <span class="v" id="i-m-mc">--</span></div>
      <div class="row"><span class="k">Thermal</span> <span class="v" id="i-m-th">--</span></div>
      <div class="row"><span class="k">OEE</span> <span class="v" id="i-m-oee">--</span></div>
      <div class="row"><span class="k">Air</span> <span class="v" id="i-m-air">--</span></div>
      <div class="row"><span class="k">Energy</span> <span class="v" id="i-m-en">--</span></div>
    `;

    refs.svg = svg;
    requestAnimationFrame(animateBelt);
  }

  const setMeta = (id, v) => { const e = document.getElementById(id); if (e) e.textContent = v; };

  function update(name, data) {
    if (!data) return;
    if (name === "machine-vibration") {
      const rms = Number(data.rms_g || 0);
      const peak = Number(data.peak_g || 0);
      const bear = Number(data.bearing_temp_c || 0);
      const sev = data.iso_10816 || "--";
      refs.vibStats.textContent = `RMS ${rms.toFixed(3)} g · Peak ${peak.toFixed(2)} g · Bearing ${bear.toFixed(0)}°C`;
      refs.vibSeverity.textContent = sev;
      refs.vibSeverity.setAttribute("fill",
        sev === "Good" ? "#3fb950" : sev === "Acceptable" ? "#d29922" :
        "#f85149");
      setMeta("i-m-vib", `${rms.toFixed(3)} g (${sev})`);
      // Append to waveform buffer
      refs.vibBuf.push(rms);
      if (refs.vibBuf.length > 80) refs.vibBuf.shift();
      // Build path
      const y0 = 78, h = 40, x0 = 24, dx = 262 / 80;
      let d = `M ${x0} ${y0}`;
      refs.vibBuf.forEach((v, i) => {
        const k = Math.min(1, v / 0.5);
        // Vibration waveform: oscillating around y0 with amplitude scaled to k
        const phase = i * 0.7;
        const yy = y0 - Math.sin(phase) * h * k - (k * 4);
        d += ` L ${x0 + i * dx} ${yy}`;
      });
      refs.vibWave.setAttribute("d", d);
      refs.vibWave.setAttribute("stroke",
        sev === "Unacceptable" ? "#f85149" : sev === "Unsatisfactory" ? "#d29922" : "#58a6ff");
    }
    else if (name === "motor-current") {
      const ia = Number(data.i_a || 0);
      const ib = Number(data.i_b || 0);
      const ic = Number(data.i_c || 0);
      const max = 60;  // amperes full-scale
      [ia, ib, ic].forEach((v, i) => {
        refs.phaseBars[i].bar.setAttribute("width", Math.min(180, (v / max) * 180));
        refs.phaseBars[i].txt.textContent = `${v.toFixed(1)} A`;
      });
      const kw = Number(data.kw || 0);
      refs.kwLabel.textContent = `${kw.toFixed(1)} kW · PF ${data.pf} · UB ${data.unbalance_pct}%`;
      setMeta("i-m-mc", `${kw.toFixed(1)} kW · UB ${data.unbalance_pct}%`);
      // Motor shaft spin speed roughly proportional to kW
      const dur = Math.max(0.2, 4 - kw * 0.08);
      refs.motorShaft.style.animation = `spin ${dur}s linear infinite`;
    }
    else if (name === "thermal-monitor") {
      const pts = data.points || {};
      const maxT = Number(data.max_temp_c || 0);
      Object.entries(pts).forEach(([k, v]) => {
        const ref = refs.thermalPoints[k];
        if (!ref) return;
        ref.v.textContent = `${Math.round(v)}°`;
        // Color: cool < 50, warm 50-80, hot 80-105, critical > 105
        const color = v < 50 ? "#3fb950" : v < 80 ? "#d29922" : v < 105 ? "#f0883e" : "#f85149";
        ref.dot.setAttribute("fill", color);
        ref.halo.setAttribute("opacity", v > 60 ? Math.min(0.9, (v - 60) / 50) : 0);
      });
      setMeta("i-m-th", `max ${maxT.toFixed(0)}°C @ ${data.max_point} (${data.severity})`);
    }
    else if (name === "production-counter") {
      const oee = Number(data.oee_pct || 0);
      refs.oeeText.textContent = `${oee.toFixed(0)}%`;
      // Arc from -90deg, sweeping clockwise
      const ang = Math.PI * 2 * (oee / 100);
      const cx = 70, cy = 88, r = 36;
      const ex = cx + r * Math.cos(-Math.PI/2 + ang);
      const ey = cy + r * Math.sin(-Math.PI/2 + ang);
      const large = ang > Math.PI ? 1 : 0;
      refs.oeeArc.setAttribute("d", `M ${cx} ${cy - r} A ${r} ${r} 0 ${large} 1 ${ex} ${ey}`);
      const color = oee > 75 ? "#3fb950" : oee > 60 ? "#d29922" : "#f85149";
      refs.oeeArc.setAttribute("stroke", color);
      refs.oeeText.setAttribute("fill", color);
      refs.oeeUnits.textContent = `Units ${data.units_today}`;
      refs.oeeRejects.textContent = `Rejects ${data.rejects_today}`;
      refs.oeeState.textContent = data.machine_state;
      refs.oeeState.setAttribute("fill",
        data.machine_state === "RUNNING" ? "#3fb950" : data.machine_state === "DOWN" ? "#f85149" : "#d29922");
      refs.oeeTarget.textContent = `Target ${data.to_target_pct}%`;
      setMeta("i-m-oee", `${oee.toFixed(0)}% · ${data.machine_state}`);
      conveyorRunning = data.machine_state === "RUNNING";
      refs.conveyorStateLabel.textContent = data.machine_state;
      refs.conveyorStateLabel.setAttribute("fill",
        data.machine_state === "RUNNING" ? "#3fb950" : data.machine_state === "DOWN" ? "#f85149" : "#d29922");
    }
    else if (name === "compressed-air") {
      const p = Number(data.pressure_bar || 0);
      // Map 0..10 bar to -135..+135 degrees
      const ang = -135 + (p / 10) * 270;
      refs.airNeedle.setAttribute("transform", `rotate(${ang})`);
      refs.airLabel.textContent = `${p.toFixed(2)} bar`;
      refs.airNeedle.setAttribute("stroke",
        data.pressure_below_spec ? "#f85149" : "#58a6ff");
      setMeta("i-m-air", `${p.toFixed(2)} bar · leak ${data.estimated_leak_lpm} L/min`);
    }
    else if (name === "conveyor-monitor") {
      conveyorRunning = data.state === "RUNNING";
      refs.conveyorStateLabel.textContent = data.state;
      refs.conveyorStateLabel.setAttribute("fill",
        data.state === "RUNNING" ? "#3fb950" : data.state === "JAM" ? "#f85149" : "#d29922");
      setMeta("i-m-en", document.getElementById("i-m-en").textContent);
    }
    else if (name === "energy-meter") {
      const kw = Number(data.kw || 0);
      refs.energyKW.textContent = kw.toFixed(0);
      refs.energyKWh.textContent = `kWh ${Number(data.kwh_total || 0).toLocaleString()}`;
      refs.energyTariff.textContent = `${data.tariff_period || ""} · PF ${data.pf}`;
      setMeta("i-m-en", `${kw.toFixed(0)} kW · peak ${data.peak_demand_kw}`);
    }
  }

  function animateBelt() {
    if (conveyorRunning) {
      beltOffset += 1.6;
      if (beltOffset > 24) beltOffset -= 24;
      refs.beltStripes.setAttribute("transform", `translate(${-beltOffset} 0)`);
      refs.beltParts.setAttribute("transform", `translate(${beltOffset * 1.5} 0)`);
      refs.motorShaft.style.animationPlayState = "running";
    } else {
      refs.motorShaft.style.animationPlayState = "paused";
    }
    requestAnimationFrame(animateBelt);
  }

  window.MMTScene = {
    title: "Smart Factory Floor — Live View",
    description: "Conveyor, motor, vibration, thermal, OEE, air and energy — driven by live sensors.",
    build, update,
  };
})();
