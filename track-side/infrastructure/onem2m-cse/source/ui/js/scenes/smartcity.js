/**
 * Smart City scene — city block aerial-isometric.
 *
 *   air-quality       -> AQ station halo color by AQI
 *   street-light      -> street lamp glow (per lamp, brightness from duty)
 *   traffic-counter   -> moving car sprites along the road
 *   parking-bay       -> 24-bay parking lot fill state
 *   waste-bin         -> bin color by fill %, fire emoji on alarm
 *   city-weather      -> rain droplets / wind indicator
 *   flood-sensor      -> storm drain water rising
 */
(function () {
  const SVG = "http://www.w3.org/2000/svg";
  const refs = {};
  const cars = [];
  const lamps = [];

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
      <linearGradient id="scGround" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#3a3a44"/>
        <stop offset="100%" stop-color="#212429"/>
      </linearGradient>
      <linearGradient id="scAsphalt" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#1a1d22"/>
        <stop offset="50%" stop-color="#2a2d32"/>
        <stop offset="100%" stop-color="#1a1d22"/>
      </linearGradient>
      <radialGradient id="scLampGlow">
        <stop offset="0%" stop-color="#ffd66e" stop-opacity="0.6"/>
        <stop offset="100%" stop-color="#ffd66e" stop-opacity="0"/>
      </radialGradient>
      <radialGradient id="scAQGood">
        <stop offset="0%" stop-color="#3fb950" stop-opacity="0.55"/>
        <stop offset="100%" stop-color="#3fb950" stop-opacity="0"/>
      </radialGradient>
      <radialGradient id="scAQBad">
        <stop offset="0%" stop-color="#f85149" stop-opacity="0.55"/>
        <stop offset="100%" stop-color="#f85149" stop-opacity="0"/>
      </radialGradient>
    `;

    // Ground
    el("rect", { x:0, y:0, width:1200, height:700, fill:"url(#scGround)" }, svg);

    // Buildings (4 quadrants around a cross of roads)
    const buildings = [
      { x: 80,  y: 60,  w: 360, h: 200, c: "#1f5a8a" },
      { x: 760, y: 60,  w: 360, h: 200, c: "#7a4a8a" },
      { x: 80,  y: 440, w: 360, h: 200, c: "#3a6f5a" },
      { x: 760, y: 440, w: 360, h: 200, c: "#8a6a3a" },
    ];
    buildings.forEach(b => {
      el("rect", { x:b.x, y:b.y, width:b.w, height:b.h, fill:"#161b22", stroke:b.c, "stroke-width":1.5 }, svg);
      // Roof markings
      el("rect", { x:b.x+6, y:b.y+6, width:b.w-12, height:b.h-12, fill:"none", stroke:b.c, "stroke-width":0.5, "stroke-dasharray":"4 4", opacity:0.4 }, svg);
      // Windows / lights (grid of dots)
      for (let row = 0; row < 6; row++) {
        for (let col = 0; col < 10; col++) {
          if (Math.random() < 0.4) continue;
          el("rect", {
            x: b.x + 20 + col * (b.w - 40) / 9,
            y: b.y + 20 + row * (b.h - 40) / 5,
            width: 4, height: 4, fill: b.c, opacity: 0.5 + Math.random() * 0.5,
          }, svg);
        }
      }
    });

    // Horizontal road (mid)
    el("rect", { x:0, y:300, width:1200, height:100, fill:"url(#scAsphalt)" }, svg);
    // Vertical road (mid)
    el("rect", { x:540, y:0, width:120, height:700, fill:"url(#scAsphalt)" }, svg);
    // Road markings (dashed lines)
    for (let x = 20; x < 1200; x += 40) {
      el("rect", { x:x, y:348, width:20, height:4, fill:"#fff", opacity:0.5 }, svg);
    }
    for (let y = 20; y < 700; y += 40) {
      el("rect", { x:596, y:y, width:4, height:20, fill:"#fff", opacity:0.5 }, svg);
    }

    // ── Cars (animated) ──────────────────────────────────────
    refs.carsGroup = el("g", { id:"sc-cars" }, svg);
    // Pre-create 8 car slots, hidden
    for (let i = 0; i < 8; i++) {
      const g = el("g", { transform: "translate(-100 0)", opacity: 0 }, refs.carsGroup);
      el("rect", { x:0, y:0, width:30, height:14, rx:3,
        fill: ["#58a6ff", "#3fb950", "#d29922", "#a371f7"][i % 4],
      }, g);
      el("rect", { x:4, y:-4, width:22, height:6, rx:2, fill: "#0d1117", opacity:0.7 }, g);
      el("circle", { cx:6, cy:14, r:2.5, fill:"#161b22" }, g);
      el("circle", { cx:24, cy:14, r:2.5, fill:"#161b22" }, g);
      cars.push({ g, active: false, x: 0, lane: 0, dir: 1, speed: 1 });
    }

    // ── Street lights (along the roads) ──────────────────────
    const lampPositions = [
      ...[120, 280, 440, 740, 900, 1060].map(x => ({ x, y: 300, side: -1 })),    // top of horizontal road
      ...[120, 280, 440, 740, 900, 1060].map(x => ({ x, y: 400, side: 1 })),    // bottom of horizontal
      ...[120, 240, 460, 600].map(y => ({ x: 540, y, side: -1, vert: true })), // left of vertical
    ];
    refs.lampGroup = el("g", { id:"sc-lamps" }, svg);
    lampPositions.forEach(lp => {
      const g = el("g", { transform: `translate(${lp.x} ${lp.y})` }, refs.lampGroup);
      // Pole
      const pY = lp.side < 0 ? -22 : 22;
      el("line", { x1:0, y1:0, x2:0, y2:pY, stroke:"#6e7681", "stroke-width":1.5 }, g);
      // Lamp head
      el("rect", { x:-4, y:pY-3, width:8, height:3, fill:"#a0a4ad" }, g);
      const glow = el("circle", { cx:0, cy:pY-1, r:14, fill:"url(#scLampGlow)", opacity:0 }, g);
      lamps.push({ glow, lit: false });
    });

    // ── Parking lot (bottom-left, 24 bays in 2×12 grid) ─────
    const pk = el("g", { id:"sc-parking", transform: "translate(120 460)" }, svg);
    el("rect", { x:-10, y:-10, width:320, height:160, fill:"#1a1d22", stroke:"#3fb950", "stroke-width":1 }, pk);
    el("text", { x:155, y:-15, "text-anchor":"middle", "font-size":10, fill:"#3fb950", "font-weight":600 }, pk).textContent = "PARKING (24 BAYS)";
    refs.parkingBays = [];
    for (let i = 0; i < 24; i++) {
      const col = i % 12, row = Math.floor(i / 12);
      const x = col * 25, y = row * 70 + 4;
      const bay = el("rect", {
        x, y, width: 22, height: 60, rx: 2,
        fill: "#2a2f37", stroke: "#3fb950", "stroke-width": 0.6,
      }, pk);
      refs.parkingBays.push(bay);
    }

    // ── Waste bins ──────────────────────────────────────────
    const binPositions = [
      { x: 60,  y: 360, id: 1 },
      { x: 500, y: 280, id: 2 },
      { x: 720, y: 360, id: 3 },
      { x: 660, y: 420, id: 4 },
    ];
    refs.binGroup = el("g", { id:"sc-bins" }, svg);
    refs.bins = [];
    binPositions.forEach(p => {
      const g = el("g", { transform: `translate(${p.x} ${p.y})` }, refs.binGroup);
      const body = el("rect", {
        x:-8, y:-12, width:16, height:24, rx:2,
        fill:"#3a3a44", stroke:"#8b949e",
      }, g);
      el("rect", { x:-8, y:-12, width:16, height:3, fill:"#1a1d22" }, g);
      const fill = el("rect", {
        x:-7, y:8, width:14, height:0, fill:"#a371f7",
      }, g);
      refs.bins.push({ body, fill });
    });

    // ── AQ station ───────────────────────────────────────────
    const aq = el("g", { id:"sc-aq", transform: "translate(900 480)" }, svg);
    refs.aqHalo = el("circle", { cx:0, cy:0, r:50, fill:"url(#scAQGood)" }, aq);
    el("rect", { x:-12, y:-20, width:24, height:36, rx:3, fill:"#1a1d22", stroke:"#a371f7", "stroke-width":1.5 }, aq);
    el("rect", { x:-2, y:-32, width:4, height:14, fill:"#a371f7" }, aq);
    el("circle", { cx:0, cy:-32, r:3, fill:"#a371f7" }, aq);
    el("text", { x:0, y:30, "text-anchor":"middle", "font-size":10, fill:"#a371f7", "font-weight":700 }, aq).textContent = "AIR QUALITY";
    refs.aqLabel = el("text", { x:0, y:44, "text-anchor":"middle", "font-size":11, fill:"#e6edf3", "font-weight":700 }, aq);
    refs.aqLabel.textContent = "AQI --";

    // ── Storm drain (bottom-right) ──────────────────────────
    const drain = el("g", { id:"sc-flood", transform: "translate(1080 480)" }, svg);
    el("rect", { x:-20, y:0, width:40, height:60, fill:"#1a1d22", stroke:"#58a6ff", "stroke-width":1.5 }, drain);
    refs.drainWater = el("rect", { x:-19, y:60, width:38, height:0, fill:"#58a6ff", opacity:0.85 }, drain);
    // Bars
    for (let i = -2; i <= 2; i++) {
      el("line", { x1:i*7, y1:0, x2:i*7, y2:10, stroke:"#3a3a44", "stroke-width":1.5 }, drain);
    }
    el("text", { x:0, y:75, "text-anchor":"middle", "font-size":10, fill:"#58a6ff", "font-weight":700 }, drain).textContent = "STORM DRAIN";
    refs.drainLabel = el("text", { x:0, y:88, "text-anchor":"middle", "font-size":9, fill:"#8b949e" }, drain);
    refs.drainLabel.textContent = "Normal";

    // ── Weather station ────────────────────────────────────
    const wx = el("g", { id:"sc-wx", transform: "translate(900 80)" }, svg);
    el("circle", { cx:0, cy:0, r:24, fill:"#161b22", stroke:"#58a6ff", "stroke-width":1.5 }, wx);
    refs.wxIcon = el("text", { x:0, y:6, "text-anchor":"middle", "font-size":22 }, wx);
    refs.wxIcon.textContent = "☀";
    refs.wxLabel = el("text", { x:0, y:36, "text-anchor":"middle", "font-size":10, fill:"#58a6ff", "font-weight":600 }, wx);
    refs.wxLabel.textContent = "-- °C";
    // Rain layer
    refs.rain = el("g", { id:"sc-rain" }, svg);

    // ── Traffic counter chip ───────────────────────────────
    const tc = el("g", { transform: "translate(40 60)" }, svg);
    el("rect", { x:0, y:0, width:150, height:50, rx:8, fill:"#161b22", stroke:"#d29922" }, tc);
    el("text", { x:10, y:14, "font-size":9, fill:"#8b949e", "font-weight":600 }, tc).textContent = "TRAFFIC";
    refs.tcVpm = el("text", { x:10, y:30, "font-size":14, fill:"#d29922", "font-weight":700 }, tc);
    refs.tcVpm.textContent = "-- v/min";
    refs.tcSpeed = el("text", { x:10, y:44, "font-size":10, fill:"#8b949e" }, tc);
    refs.tcSpeed.textContent = "-- km/h";

    // ── Legend + meta ───────────────────────────────────────
    document.getElementById("sceneLegend").innerHTML = `
      <div class="lg-item"><span class="lg-dot" style="background:#3fb950"></span>Healthy AQI</div>
      <div class="lg-item"><span class="lg-dot" style="background:#f85149"></span>Unhealthy AQI</div>
      <div class="lg-item"><span class="lg-dot" style="background:#ffd66e"></span>Lit lamp</div>
      <div class="lg-item"><span class="lg-dot" style="background:#a371f7"></span>Bin pickup</div>
    `;
    document.getElementById("sceneMeta").innerHTML = `
      <div class="row"><span class="k">AQI</span> <span class="v" id="c-m-aqi">--</span></div>
      <div class="row"><span class="k">Traffic</span> <span class="v" id="c-m-traffic">--</span></div>
      <div class="row"><span class="k">Parking</span> <span class="v" id="c-m-park">--</span></div>
      <div class="row"><span class="k">Weather</span> <span class="v" id="c-m-wx">--</span></div>
      <div class="row"><span class="k">Flood</span> <span class="v" id="c-m-flood">--</span></div>
      <div class="row"><span class="k">Bins</span> <span class="v" id="c-m-bins">--</span></div>
    `;

    refs.svg = svg;
    // Start the car animation loop
    requestAnimationFrame(animateCars);
  }

  const setMeta = (id, v) => { const e = document.getElementById(id); if (e) e.textContent = v; };

  function update(name, data) {
    if (!data) return;
    if (name === "air-quality") {
      const aqi = Number(data.aqi || 0);
      refs.aqLabel.textContent = `AQI ${aqi} · ${data.category}`;
      // Color halo
      const fill = aqi > 150 ? "url(#scAQBad)" : "url(#scAQGood)";
      refs.aqHalo.setAttribute("fill", fill);
      refs.aqHalo.setAttribute("r", Math.min(80, 40 + aqi / 4));
      setMeta("c-m-aqi", `${aqi} (${data.category})`);
    }
    else if (name === "street-light") {
      const lit = !!data.is_lit;
      const duty = Number(data.duty_pct || 0) / 100;
      lamps.forEach(l => {
        l.lit = lit;
        l.glow.setAttribute("opacity", lit ? (0.4 + duty * 0.6) : 0);
      });
    }
    else if (name === "traffic-counter") {
      const vpm = Number(data.vehicles_per_min || 0);
      refs.tcVpm.textContent = `${vpm} v/min`;
      refs.tcSpeed.textContent = `${data.avg_speed_kmh ?? "--"} km/h`;
      refs.tcVpm.setAttribute("fill",
        data.congestion_level === "Heavy" ? "#f85149" :
        data.congestion_level === "Moderate" ? "#d29922" : "#3fb950");
      setMeta("c-m-traffic", `${vpm} v/min · ${data.congestion_level}`);
      // Spawn cars proportional to vpm
      const target = Math.min(cars.length, Math.max(1, Math.ceil(vpm / 6)));
      for (let i = 0; i < target; i++) {
        if (!cars[i].active) {
          cars[i].active = true;
          cars[i].lane = i % 4;  // 4 lanes (2 horizontal, 2 vertical-ish)
          cars[i].dir = i % 2 ? -1 : 1;
          cars[i].speed = 1 + Math.random() * 2;
          cars[i].x = cars[i].dir > 0 ? -50 : 1250;
          cars[i].g.setAttribute("opacity", 1);
        }
      }
    }
    else if (name === "parking-bay") {
      const bays = data.bays || [];
      bays.forEach((b, i) => {
        if (i >= refs.parkingBays.length) return;
        refs.parkingBays[i].setAttribute("fill",
          b.occupied ? "#d29922" : "#2a2f37");
      });
      setMeta("c-m-park",
        `${data.occupied}/${data.total_bays} (${data.occupancy_pct}%)`);
    }
    else if (name === "waste-bin") {
      const fill = Number(data.fill_pct || 0);
      const h = fill / 100 * 22;
      const color = fill > 85 ? "#f85149" : fill > 60 ? "#d29922" : "#3fb950";
      refs.bins.forEach(b => {
        b.fill.setAttribute("height", h);
        b.fill.setAttribute("y", 8 - h + 4);
        b.fill.setAttribute("fill", color);
        b.body.classList.toggle("blink", !!data.fire_alarm);
        b.body.setAttribute("stroke", data.fire_alarm ? "#f85149" : "#8b949e");
      });
      setMeta("c-m-bins", `fill ${fill.toFixed(0)}%${data.fire_alarm ? " FIRE" : ""}`);
    }
    else if (name === "city-weather") {
      const raining = !!data.raining;
      const t = Number(data.air_temp_c || 0);
      refs.wxLabel.textContent = `${t.toFixed(0)}°C`;
      refs.wxIcon.textContent = raining ? "🌧" : (t > 28 ? "☀" : "⛅");
      setMeta("c-m-wx", `${t.toFixed(0)}°C · wind ${data.wind_kmh} km/h`);
      // Rain drops
      refs.rain.innerHTML = "";
      if (raining) {
        const n = Math.min(60, 20 + Math.round(Number(data.rain_mm_h || 0) * 5));
        for (let i = 0; i < n; i++) {
          const x = Math.random() * 1200, y = Math.random() * 700;
          const drop = el("line", {
            x1:x, y1:y, x2:x-2, y2:y+12,
            stroke:"#7bbcff", "stroke-width":1.2, opacity:0.6,
          }, refs.rain);
          drop.style.animation = `drop ${1.0 + Math.random()}s linear ${Math.random() * 1.5}s infinite`;
        }
      }
    }
    else if (name === "flood-sensor") {
      const h = Number(data.water_height_cm || 0);
      const pct = Math.min(1, h / 150);
      const waterH = pct * 60;
      refs.drainWater.setAttribute("y", 60 - waterH);
      refs.drainWater.setAttribute("height", waterH);
      refs.drainLabel.textContent = `${data.level} (${h}cm)`;
      const color = { Normal:"#3fb950", Elevated:"#d29922", Warning:"#f85149", Flood:"#f85149" }[data.level] || "#58a6ff";
      refs.drainLabel.setAttribute("fill", color);
      refs.drainWater.setAttribute("fill", color);
      setMeta("c-m-flood", `${data.level} · ${h} cm`);
    }
  }

  // Car animation loop: move cars along the roads
  function animateCars() {
    cars.forEach(c => {
      if (!c.active) return;
      c.x += c.dir * c.speed;
      // Determine lane positions
      let x, y;
      if (c.lane < 2) {
        // Horizontal road
        y = c.lane === 0 ? 320 : 376;
        x = c.x;
      } else {
        // Vertical road
        x = c.lane === 2 ? 558 : 614;
        y = c.dir > 0 ? c.x : 700 - c.x;
      }
      c.g.setAttribute("transform",
        `translate(${x} ${y}) ${c.dir < 0 ? "scale(-1 1)" : ""}`);
      if (x < -100 || x > 1300) {
        c.active = false;
        c.g.setAttribute("opacity", 0);
      }
    });
    requestAnimationFrame(animateCars);
  }

  window.MMTScene = {
    title: "Smart City Block — Live View",
    description: "Air quality, traffic, lighting, parking, bins, weather and flood drains — live.",
    build, update,
  };
})();
