/**
 * Healthcare scene — hospital ward room with a monitored patient.
 *
 *   heart-rate    -> pulsing heart (speed = bpm) + SpO2 readout
 *   body-temp     -> thermometer column + fever tint
 *   ecg           -> scrolling ECG trace, color by rhythm
 *   fall-detect   -> patient sprite drops to the floor + red flash
 *   room-air      -> vent halo color by AQI
 *   alert-buzzer  -> ringing bell + reason banner
 *   node-battery  -> bedside monitor battery bar
 */
(function () {
  const SVG = "http://www.w3.org/2000/svg";
  const refs = {};
  let metaEl = null;

  function el(name, attrs = {}, parent) {
    const node = document.createElementNS(SVG, name);
    for (const k in attrs) node.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(node);
    return node;
  }

  function txt(node, s) { node.textContent = s; }

  function setMeta(id, label, value, color) {
    if (!metaEl) return;
    let chip = document.getElementById(id);
    if (!chip) {
      chip = document.createElement("div");
      chip.id = id;
      chip.style.cssText = "background:rgba(22,27,34,0.9);border:1px solid #30363d;" +
        "border-radius:6px;padding:3px 9px;font-size:11px;color:#8b949e;margin:2px;display:inline-block;";
      metaEl.appendChild(chip);
    }
    chip.innerHTML = `${label}: <b style="color:${color || "#e6edf3"};">${value}</b>`;
  }

  function build({ viewport, legend }) {
    metaEl = document.getElementById("sceneMeta");
    const svg = el("svg", { viewBox: "0 0 1200 700", preserveAspectRatio: "xMidYMid meet" });
    viewport.appendChild(svg);

    const defs = el("defs", {}, svg);
    defs.innerHTML = `
      <linearGradient id="hcWall" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#1b2733"/>
        <stop offset="100%" stop-color="#141d26"/>
      </linearGradient>
      <linearGradient id="hcFloor" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="#2a2f38"/>
        <stop offset="100%" stop-color="#1b1f26"/>
      </linearGradient>
      <radialGradient id="hcAirGood">
        <stop offset="0%" stop-color="#3fb950" stop-opacity="0.5"/>
        <stop offset="100%" stop-color="#3fb950" stop-opacity="0"/>
      </radialGradient>
      <radialGradient id="hcAirBad">
        <stop offset="0%" stop-color="#f85149" stop-opacity="0.5"/>
        <stop offset="100%" stop-color="#f85149" stop-opacity="0"/>
      </radialGradient>
      <style>
        @keyframes hcBeat { 0%,100% { transform:scale(1); } 18% { transform:scale(1.25); } 36% { transform:scale(1); } }
        @keyframes hcRing { 0%,100% { transform:rotate(0deg); } 25% { transform:rotate(-18deg); } 75% { transform:rotate(18deg); } }
        @keyframes hcFlash { 0%,100% { opacity:0; } 50% { opacity:0.28; } }
        @keyframes hcScroll { from { transform:translateX(0); } to { transform:translateX(-300px); } }
      </style>
    `;

    // Room
    el("rect", { x:0, y:0, width:1200, height:480, fill:"url(#hcWall)" }, svg);
    el("rect", { x:0, y:480, width:1200, height:220, fill:"url(#hcFloor)" }, svg);
    el("line", { x1:0, y1:480, x2:1200, y2:480, stroke:"#3a424d", "stroke-width":2 }, svg);

    // Window (left)
    el("rect", { x:60, y:70, width:220, height:160, rx:6, fill:"#0d1b2a", stroke:"#3a424d", "stroke-width":2 }, svg);
    el("line", { x1:170, y1:70, x2:170, y2:230, stroke:"#3a424d", "stroke-width":2 }, svg);
    el("line", { x1:60, y1:150, x2:280, y2:150, stroke:"#3a424d", "stroke-width":2 }, svg);
    el("circle", { cx:110, cy:110, r:18, fill:"#d2992233" }, svg);

    // Air vent (top right) + halo
    refs.airHalo = el("circle", { cx:1030, cy:120, r:90, fill:"url(#hcAirGood)" }, svg);
    el("rect", { x:990, y:100, width:80, height:40, rx:6, fill:"#161b22", stroke:"#3a424d", "stroke-width":1.5 }, svg);
    for (let i = 0; i < 3; i++)
      el("line", { x1:1000, y1:110 + i*10, x2:1060, y2:110 + i*10, stroke:"#545d68", "stroke-width":2 }, svg);
    refs.airLabel = el("text", { x:1030, y:165, "text-anchor":"middle", fill:"#8b949e",
      "font-size":13, "font-family":"Segoe UI, sans-serif" }, svg);
    txt(refs.airLabel, "AQI --");

    // Hospital bed
    el("rect", { x:340, y:430, width:420, height:26, rx:6, fill:"#27313d", stroke:"#3a424d" }, svg);          // frame
    el("rect", { x:350, y:392, width:400, height:44, rx:10, fill:"#2f3a47", stroke:"#46505c" }, svg);         // mattress
    el("rect", { x:356, y:398, width:70, height:30, rx:8, fill:"#dde4ec", opacity:0.85 }, svg);               // pillow
    el("rect", { x:352, y:456, width:10, height:54, fill:"#3a424d" }, svg);                                   // legs
    el("rect", { x:740, y:456, width:10, height:54, fill:"#3a424d" }, svg);
    el("rect", { x:330, y:360, width:12, height:96, rx:4, fill:"#3a424d" }, svg);                             // headboard
    el("rect", { x:758, y:374, width:12, height:82, rx:4, fill:"#3a424d" }, svg);                             // footboard

    // Patient (in bed)
    refs.patientBed = el("g", {}, svg);
    el("circle", { cx:402, cy:402, r:16, fill:"#e3b58f" }, refs.patientBed);                                  // head
    el("rect", { x:418, y:390, width:310, height:26, rx:13, fill:"#2dd4bf", opacity:0.85 }, refs.patientBed); // blanket/body

    // Patient (fallen, hidden by default)
    refs.patientFloor = el("g", { opacity:0 }, svg);
    el("circle", { cx:880, cy:560, r:15, fill:"#e3b58f" }, refs.patientFloor);
    el("rect", { x:895, y:550, width:150, height:22, rx:11, fill:"#f0883e", opacity:0.9 }, refs.patientFloor);
    refs.fallTag = el("text", { x:960, y:535, "text-anchor":"middle", fill:"#f85149",
      "font-size":15, "font-weight":700, "font-family":"Segoe UI, sans-serif" }, refs.patientFloor);
    txt(refs.fallTag, "FALL DETECTED");

    // Red flash overlay on fall
    refs.flash = el("rect", { x:0, y:0, width:1200, height:700, fill:"#f85149", opacity:0 }, svg);

    // Bedside monitor (right of bed)
    el("rect", { x:830, y:300, width:230, height:160, rx:10, fill:"#10161d", stroke:"#3a424d", "stroke-width":2 }, svg);
    el("rect", { x:930, y:460, width:14, height:56, fill:"#3a424d" }, svg);                                   // stand
    el("rect", { x:896, y:514, width:84, height:10, rx:5, fill:"#3a424d" }, svg);

    // Pulsing heart + readouts inside the monitor
    refs.heart = el("text", { x:866, y:352, "text-anchor":"middle", "font-size":34 }, svg);
    txt(refs.heart, "❤️");
    refs.heart.style.transformOrigin = "866px 340px";
    refs.heart.style.animation = "hcBeat 0.9s ease-in-out infinite";
    refs.bpmLabel = el("text", { x:905, y:344, fill:"#f85149", "font-size":26, "font-weight":700,
      "font-family":"Segoe UI, sans-serif" }, svg);
    txt(refs.bpmLabel, "--");
    el("text", { x:905, y:360, fill:"#8b949e", "font-size":11, "font-family":"Segoe UI, sans-serif" }, svg)
      .textContent = "bpm";
    refs.spo2Label = el("text", { x:990, y:344, fill:"#58a6ff", "font-size":22, "font-weight":700,
      "font-family":"Segoe UI, sans-serif" }, svg);
    txt(refs.spo2Label, "--%");
    el("text", { x:990, y:360, fill:"#8b949e", "font-size":11, "font-family":"Segoe UI, sans-serif" }, svg)
      .textContent = "SpO₂";

    // ECG strip (clip + two copies of the waveform scrolling)
    const clip = el("clipPath", { id:"hcEcgClip" }, defs);
    el("rect", { x:845, y:374, width:200, height:46 }, clip);
    const strip = el("g", { "clip-path":"url(#hcEcgClip)" }, svg);
    refs.ecgGroup = el("g", {}, strip);
    const beat = "l8,0 l4,-6 l4,6 l5,0 l4,-26 l5,38 l4,-12 l8,0 l8,0";   // PQRST-ish, 50px wide
    let d = "M845,400";
    for (let i = 0; i < 12; i++) d += " " + beat;
    refs.ecgPath = el("path", { d, fill:"none", stroke:"#3fb950", "stroke-width":2 }, refs.ecgGroup);
    refs.ecgGroup.style.animation = "hcScroll 4s linear infinite";
    refs.rhythmLabel = el("text", { x:945, y:438, "text-anchor":"middle", fill:"#3fb950",
      "font-size":12, "font-family":"Segoe UI, sans-serif" }, svg);
    txt(refs.rhythmLabel, "rhythm: --");

    // Battery bar (bottom of monitor)
    el("rect", { x:848, y:446, width:120, height:8, rx:4, fill:"#21262d" }, svg);
    refs.batBar = el("rect", { x:848, y:446, width:0, height:8, rx:4, fill:"#3fb950" }, svg);
    refs.batLabel = el("text", { x:1040, y:454, "text-anchor":"end", fill:"#8b949e",
      "font-size":11, "font-family":"Segoe UI, sans-serif" }, svg);
    txt(refs.batLabel, "bat --%");

    // Thermometer (left of bed)
    el("rect", { x:200, y:330, width:14, height:120, rx:7, fill:"#21262d", stroke:"#3a424d" }, svg);
    refs.mercury = el("rect", { x:203, y:440, width:8, height:8, rx:4, fill:"#d29922" }, svg);
    el("circle", { cx:207, cy:458, r:13, fill:"#d29922" }, svg);
    refs.tempLabel = el("text", { x:207, y:316, "text-anchor":"middle", fill:"#d29922",
      "font-size":15, "font-weight":700, "font-family":"Segoe UI, sans-serif" }, svg);
    txt(refs.tempLabel, "--°C");

    // Buzzer (wall, above bed)
    refs.bell = el("text", { x:545, y:300, "text-anchor":"middle", "font-size":30, opacity:0.45 }, svg);
    txt(refs.bell, "🔔");
    refs.bell.style.transformOrigin = "545px 285px";
    refs.reasonBanner = el("text", { x:545, y:330, "text-anchor":"middle", fill:"#8b949e",
      "font-size":13, "font-family":"Segoe UI, sans-serif" }, svg);
    txt(refs.reasonBanner, "");

    // Activity tag near the bed
    refs.activityLabel = el("text", { x:550, y:380, "text-anchor":"middle", fill:"#2dd4bf",
      "font-size":14, "font-weight":600, "font-family":"Segoe UI, sans-serif" }, svg);
    txt(refs.activityLabel, "");

    if (legend) {
      legend.innerHTML = ["❤️ heart rate / SpO₂", "📈 ECG", "🌡️ body temp",
        "🛌 fall detection", "💨 room air", "🔋 wearable battery"]
        .map(s => `<span style="margin-right:14px;color:#8b949e;font-size:11px;">${s}</span>`).join("");
    }
  }

  function update(name, data) {
    if (name === "heart-rate") {
      const bpm = Number(data.bpm || 0);
      txt(refs.bpmLabel, bpm ? String(bpm) : "--");
      txt(refs.spo2Label, data.spo2_pct != null ? `${data.spo2_pct}%` : "--%");
      if (bpm > 0) refs.heart.style.animationDuration = `${(60 / bpm).toFixed(2)}s`;
      refs.spo2Label.setAttribute("fill", Number(data.spo2_pct) < 92 ? "#f85149" : "#58a6ff");
      setMeta("hc-m-hr", "HR", `${bpm} bpm · SpO₂ ${data.spo2_pct}%`,
        bpm > 120 || bpm < 50 ? "#f85149" : "#3fb950");
    }
    else if (name === "body-temp") {
      const t = Number(data.temp_c || 36.8);
      const pct = Math.max(0, Math.min(1, (t - 35) / 5));        // 35..40°C
      refs.mercury.setAttribute("y", 440 - pct * 104);
      refs.mercury.setAttribute("height", 8 + pct * 104);
      const col = t > 38 ? "#f85149" : "#d29922";
      refs.mercury.setAttribute("fill", col);
      refs.tempLabel.setAttribute("fill", col);
      txt(refs.tempLabel, `${t.toFixed(1)}°C`);
      setMeta("hc-m-temp", "Body temp", `${t.toFixed(1)} °C`, col);
    }
    else if (name === "ecg") {
      const hr = Number(data.hr_bpm || 70);
      // One waveform repeat is 50px; scroll 300px per cycle = 6 beats
      refs.ecgGroup.style.animationDuration = `${(6 * 60 / Math.max(40, hr)).toFixed(2)}s`;
      const abnormal = data.rhythm === "tachycardia" || data.rhythm === "bradycardia";
      const col = abnormal ? "#f85149" : (data.rhythm === "irregular" ? "#d29922" : "#3fb950");
      refs.ecgPath.setAttribute("stroke", col);
      refs.rhythmLabel.setAttribute("fill", col);
      txt(refs.rhythmLabel, `rhythm: ${data.rhythm || "--"}`);
      setMeta("hc-m-ecg", "ECG", `${hr} bpm · ${data.rhythm}`, col);
    }
    else if (name === "fall-detect") {
      const fallen = !!data.fall_detected;
      refs.patientFloor.setAttribute("opacity", fallen ? 1 : 0);
      refs.patientBed.setAttribute("opacity", fallen ? 0.25 : 1);
      refs.flash.style.animation = fallen ? "hcFlash 0.8s ease-in-out infinite" : "";
      if (!fallen) refs.flash.setAttribute("opacity", 0);
      txt(refs.activityLabel, fallen ? "" : (data.activity || ""));
      setMeta("hc-m-fall", "Activity", fallen ? "FALL!" : (data.activity || "--"),
        fallen ? "#f85149" : "#2dd4bf");
    }
    else if (name === "room-air") {
      const aqi = Number(data.aqi || 0);
      refs.airHalo.setAttribute("fill", aqi > 150 ? "url(#hcAirBad)" : "url(#hcAirGood)");
      refs.airLabel.setAttribute("fill", aqi > 150 ? "#f85149" : (aqi > 100 ? "#d29922" : "#8b949e"));
      txt(refs.airLabel, `AQI ${aqi}`);
      setMeta("hc-m-air", "Room air", `AQI ${aqi} · ${data.eco2_ppm} ppm`,
        aqi > 150 ? "#f85149" : "#3fb950");
    }
    else if (name === "alert-buzzer") {
      const on = !!data.buzzer_on;
      refs.bell.setAttribute("opacity", on ? 1 : 0.45);
      refs.bell.style.animation = on ? "hcRing 0.5s ease-in-out infinite" : "";
      refs.reasonBanner.setAttribute("fill", on ? "#f85149" : "#8b949e");
      txt(refs.reasonBanner, on ? `⚠ ${data.reason}` : "");
    }
    else if (name === "node-battery") {
      const p = Number(data.percent || 0);
      refs.batBar.setAttribute("width", Math.max(0, Math.min(120, p * 1.2)));
      refs.batBar.setAttribute("fill", p < 20 ? "#f85149" : (p < 40 ? "#d29922" : "#3fb950"));
      txt(refs.batLabel, `bat ${p.toFixed(0)}%${data.charging ? " ⚡" : ""}`);
      setMeta("hc-m-bat", "Battery", `${p.toFixed(0)}%${data.charging ? " charging" : ""}`,
        p < 20 ? "#f85149" : "#3fb950");
    }
  }

  window.MMTScene = {
    title: "Hospital Ward — Live Patient Monitor",
    description: "ESP32 wearable vitals, ECG, fall detection and room conditions — live.",
    build, update,
  };
})();
