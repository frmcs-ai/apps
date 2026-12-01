/**
 * MMT IoT Gateway Platform — Architecture deck
 *
 * Theme: dark "instrument cockpit" matching the dashboard UI
 * Palette:
 *   bg            #0D1117  (deep)
 *   surface       #161B22  (card)
 *   border        #30363D
 *   text          #E6EDF3
 *   muted         #8B949E
 *   accent-blue   #58A6FF
 *   accent-green  #3FB950
 *   accent-amber  #D29922
 *   accent-red    #F85149
 *   accent-purple #A371F7
 *   accent-orange #F0883E
 *
 * Motif: rounded card blocks with a 4 px vertical accent bar on the left.
 */

const pptxgen = require("pptxgenjs");

const C = {
  bg:        "0D1117",
  surface:   "161B22",
  surface2:  "1C2330",
  border:    "30363D",
  text:      "E6EDF3",
  muted:     "8B949E",
  dim:       "484F58",
  blue:      "58A6FF",
  green:     "3FB950",
  amber:     "D29922",
  red:       "F85149",
  purple:    "A371F7",
  orange:    "F0883E",
};

const FONT_H = "Calibri";
const FONT_B = "Calibri";

const pres = new pptxgen();
pres.layout = "LAYOUT_WIDE";   // 13.3 × 7.5 in
pres.author = "MakeMyTechnology";
pres.title  = "MMT IoT Gateway Platform — Architecture";

const W = 13.3, H = 7.5;

// Logo (PNG with transparent background)
const path = require("path");
const LOGO = path.join(__dirname, "assets", "mmt-logo.png");

// -------- helpers --------

function bg(slide) {
  slide.background = { color: C.bg };
}

function chrome(slide, opts = {}) {
  // Top strip
  slide.addShape(pres.shapes.RECTANGLE, {
    x: 0, y: 0, w: W, h: 0.08,
    fill: { color: opts.topColor || C.blue }, line: { color: opts.topColor || C.blue, width: 0 },
  });
  // Small MMT logo in bottom-left
  slide.addImage({ path: LOGO, x: 0.3, y: H - 0.55, w: 0.4, h: 0.4 });
  // Footer text
  slide.addText("MakeMyTechnology · MMT IoT Gateway Platform · oneM2M CSE", {
    x: 0.8, y: H - 0.4, w: W - 2.0, h: 0.3,
    fontSize: 9, fontFace: FONT_B, color: C.dim, align: "left",
  });
  // Page number
  if (opts.page) {
    slide.addText(`${opts.page} / ${opts.total}`, {
      x: W - 1.5, y: H - 0.4, w: 1, h: 0.3,
      fontSize: 9, fontFace: FONT_B, color: C.dim, align: "right",
    });
  }
}

function slideTitle(slide, text, color = C.blue, y = 0.4) {
  slide.addText(text, {
    x: 0.6, y, w: W - 1.2, h: 0.7,
    fontSize: 30, fontFace: FONT_H, color, bold: true, valign: "middle", margin: 0,
  });
}

function subtitle(slide, text, y = 1.1) {
  slide.addText(text, {
    x: 0.6, y, w: W - 1.2, h: 0.4,
    fontSize: 14, fontFace: FONT_B, color: C.muted, valign: "middle", margin: 0,
  });
}

/** Card with a 4-px vertical accent bar on the left. */
function card(slide, { x, y, w, h, accent, title, body, footer, titleSize = 16, bodySize = 12 }) {
  slide.addShape(pres.shapes.RECTANGLE, {
    x, y, w, h,
    fill: { color: C.surface }, line: { color: C.border, width: 0.5 },
    shadow: { type: "outer", blur: 6, offset: 2, color: "000000", opacity: 0.35, angle: 90 },
  });
  if (accent) {
    slide.addShape(pres.shapes.RECTANGLE, {
      x, y, w: 0.06, h, fill: { color: accent }, line: { color: accent, width: 0 },
    });
  }
  if (title) {
    slide.addText(title, {
      x: x + 0.22, y: y + 0.12, w: w - 0.32, h: 0.4,
      fontSize: titleSize, fontFace: FONT_H, color: accent || C.text, bold: true,
      valign: "middle", margin: 0,
    });
  }
  if (body) {
    slide.addText(body, {
      x: x + 0.22, y: y + 0.55, w: w - 0.32, h: h - 0.7 - (footer ? 0.3 : 0),
      fontSize: bodySize, fontFace: FONT_B, color: C.text, valign: "top",
      paraSpaceAfter: 4, margin: 0,
    });
  }
  if (footer) {
    slide.addText(footer, {
      x: x + 0.22, y: y + h - 0.4, w: w - 0.32, h: 0.3,
      fontSize: 10, fontFace: FONT_B, color: C.muted, valign: "bottom", margin: 0,
    });
  }
}

/** Pill chip. */
function chip(slide, { x, y, text, color }) {
  const len = text.length;
  const w = Math.max(0.6, 0.10 * len + 0.2);
  slide.addShape(pres.shapes.ROUNDED_RECTANGLE, {
    x, y, w, h: 0.28, rectRadius: 0.14,
    fill: { color: C.surface }, line: { color: color, width: 0.75 },
  });
  slide.addText(text, {
    x, y, w, h: 0.28, fontSize: 9, fontFace: FONT_B, color, align: "center", valign: "middle", margin: 0,
  });
  return w;
}

/** Big stat callout */
function bigStat(slide, { x, y, w, h, value, label, color }) {
  slide.addShape(pres.shapes.RECTANGLE, {
    x, y, w, h, fill: { color: C.surface }, line: { color: C.border, width: 0.5 },
  });
  slide.addShape(pres.shapes.RECTANGLE, {
    x, y, w: 0.06, h, fill: { color }, line: { color, width: 0 },
  });
  slide.addText(value, {
    x: x + 0.1, y: y + 0.1, w: w - 0.2, h: h * 0.6,
    fontSize: 48, fontFace: FONT_H, color, bold: true, align: "center", valign: "middle", margin: 0,
  });
  slide.addText(label, {
    x: x + 0.1, y: y + h * 0.65, w: w - 0.2, h: h * 0.3,
    fontSize: 11, fontFace: FONT_B, color: C.muted, align: "center", valign: "top", margin: 0,
  });
}

/** Simple connector arrow. */
function arrow(slide, { x1, y1, x2, y2, color = C.dim }) {
  slide.addShape(pres.shapes.LINE, {
    x: x1, y: y1, w: x2 - x1, h: y2 - y1,
    line: { color, width: 1.5, endArrowType: "triangle" },
  });
}

// ─────────────────────────────────────────────────────────────
// Slide 1 — Title
// ─────────────────────────────────────────────────────────────
let s = pres.addSlide(); bg(s);
// Big decorative accents (right column)
s.addShape(pres.shapes.RECTANGLE, { x: W - 0.5, y: 0, w: 0.5, h: H, fill: { color: C.blue }, line: { color: C.blue, width: 0 } });
s.addShape(pres.shapes.RECTANGLE, { x: W - 1.0, y: 0, w: 0.06, h: H, fill: { color: C.amber }, line: { color: C.amber, width: 0 } });

// Top brand badge + logo
s.addImage({ path: LOGO, x: 0.55, y: 0.45, w: 0.95, h: 0.95 });
s.addText("MMT", {
  x: 1.65, y: 0.55, w: 2, h: 0.4,
  fontSize: 14, fontFace: FONT_B, color: C.amber, bold: true, charSpacing: 8, margin: 0,
});
s.addText("MakeMyTechnology", {
  x: 1.65, y: 0.95, w: 4, h: 0.3,
  fontSize: 11, fontFace: FONT_B, color: C.muted, margin: 0,
});

// Large logo as a watermark on the right of the title slide
s.addImage({ path: LOGO, x: 8.5, y: 2.0, w: 3.3, h: 3.3, transparency: 18 });

// Title
s.addText("IoT Gateway Platform", {
  x: 0.6, y: 2.0, w: W - 1.5, h: 1.0,
  fontSize: 54, fontFace: FONT_H, color: C.text, bold: true, margin: 0,
});
s.addText("Five verticals · one oneM2M CSE", {
  x: 0.6, y: 3.0, w: W - 1.5, h: 0.6,
  fontSize: 26, fontFace: FONT_H, color: C.blue, margin: 0,
});
// Tagline
s.addText("Standards-compliant middleware for sensor ingestion, normalisation, and live distribution — across Agriculture, Railways, Defense, Smart City and Smart Factory.", {
  x: 0.6, y: 4.0, w: W - 2.5, h: 1.2,
  fontSize: 14, fontFace: FONT_B, color: C.muted, valign: "top", paraSpaceAfter: 4, margin: 0,
});
// Five vertical chips
const vChips = [
  { text: "🌾 Agriculture", color: C.green },
  { text: "🛤  Railways",   color: C.amber },
  { text: "🛡  Defense",    color: C.red   },
  { text: "🏙  Smart City", color: C.purple},
  { text: "🏭 Industrial",  color: C.blue  },
];
let cx = 0.6;
for (const v of vChips) {
  const w = chip(s, { x: cx, y: 5.6, text: v.text, color: v.color });
  cx += w + 0.15;
}

s.addText("Architecture Overview", {
  x: 0.6, y: H - 1.0, w: 6, h: 0.4,
  fontSize: 12, fontFace: FONT_B, color: C.dim, bold: true, charSpacing: 3, margin: 0,
});

// ─────────────────────────────────────────────────────────────
// Slide 2 — The problem
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 2, total: 19 });
slideTitle(s, "The IoT integration problem", C.red);
subtitle(s, "Every vertical reinvents the same plumbing");

const probs = [
  {
    title: "Heterogeneous devices",
    body: "Each domain ships its own sensors, protocols, payload shapes. Custom integrations don't compose.",
    accent: C.red,
  },
  {
    title: "Vendor-locked dashboards",
    body: "Per-product UIs that can't show two scenarios in one screen and can't be re-themed without redevelopment.",
    accent: C.amber,
  },
  {
    title: "Inconsistent data semantics",
    body: "No standard naming, no shared idea of a sensor reading. Building cross-domain analytics is greenfield every time.",
    accent: C.purple,
  },
  {
    title: "Hardware-bound demos",
    body: "Showing 'what it will look like' usually requires shipping kit. Sales and integration cycles stretch by weeks.",
    accent: C.blue,
  },
];
const padX = 0.6, gapX = 0.3;
const cw = (W - 2 * padX - gapX) / 2;
const ch = 2.2;
let yy = 1.7;
for (let i = 0; i < probs.length; i++) {
  const col = i % 2, row = Math.floor(i / 2);
  card(s, {
    x: padX + col * (cw + gapX),
    y: yy + row * (ch + 0.25),
    w: cw, h: ch,
    accent: probs[i].accent,
    title: probs[i].title,
    body: probs[i].body,
    titleSize: 18, bodySize: 13,
  });
}

// ─────────────────────────────────────────────────────────────
// Slide 3 — Our approach
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 3, total: 19 });
slideTitle(s, "Our approach", C.green);
subtitle(s, "Pick a standard, decouple every layer, drive the UI from JSON");

const approach = [
  { num: "01", title: "oneM2M as the contract",
    body: "Sensor data lives in a standard resource tree. Any oneM2M client can read it. No proprietary protocol on top.",
    accent: C.blue },
  { num: "02", title: "One gateway image",
    body: "Same Raspberry Pi gateway code per site; AE_NAME and port pick the vertical. LoRa, HaLow and HTTP receivers are pluggable.",
    accent: C.amber },
  { num: "03", title: "Manifest-driven UI",
    body: "One generic SPA reads a per-vertical JSON manifest and renders sections, cards, charts, alerts and map markers.",
    accent: C.purple },
  { num: "04", title: "Simulated sensors ship today",
    body: "30 realistic node simulators (diurnal, state-machine, GPS-path, vibration) so the entire pipeline runs without hardware.",
    accent: C.green },
];

yy = 1.7;
for (let i = 0; i < approach.length; i++) {
  const col = i % 2, row = Math.floor(i / 2);
  const xx = padX + col * (cw + gapX);
  const yyy = yy + row * (ch + 0.25);
  card(s, {
    x: xx, y: yyy, w: cw, h: ch,
    accent: approach[i].accent,
    title: approach[i].title,
    body: approach[i].body,
    titleSize: 18, bodySize: 13,
  });
  // Big numeral overlay
  s.addText(approach[i].num, {
    x: xx + cw - 1.2, y: yyy + 0.15, w: 1.0, h: 1.0,
    fontSize: 56, fontFace: FONT_H, color: approach[i].accent, bold: true,
    align: "right", valign: "top", margin: 0, transparency: 70,
  });
}

// ─────────────────────────────────────────────────────────────
// Slide 4 — Architecture (block diagram)
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 4, total: 19 });
slideTitle(s, "Four-layer architecture", C.blue);
subtitle(s, "Each layer talks only to its neighbours — swap one without touching the others");

// Layer rows
const layers = [
  { title: "Web UI",        body: "/ui/launcher.html · /ui/vertical.html · WebSocket subscriptions · Chart.js · Leaflet",       accent: C.purple },
  { title: "oneM2M CSE",    body: "FastAPI + Uvicorn · PostgreSQL JSONB · TS-0009 HTTP binding · WS notifier · JWT auth", accent: C.blue   },
  { title: "Gateways",      body: "rpi-gateway/ · one per vertical/site · LoRa SX1276 SPI · Wi-Fi HaLow UDP · HTTP receiver", accent: C.amber  },
  { title: "Sensor Nodes",  body: "Real or simulated · BaseNode lifecycle · simlib primitives · LoRa/HaLow over the air",  accent: C.green  },
];
const lH = 1.0, lYStart = 1.7, lGap = 0.18;
for (let i = 0; i < layers.length; i++) {
  const ly = lYStart + i * (lH + lGap);
  card(s, {
    x: 0.6, y: ly, w: W - 1.2, h: lH,
    accent: layers[i].accent,
    title: `Layer ${4 - i} — ${layers[i].title}`,
    body: layers[i].body,
    titleSize: 16, bodySize: 12,
  });
  if (i < layers.length - 1) {
    // Arrow between
    const ax = W / 2;
    const ay1 = ly + lH;
    const ay2 = ly + lH + lGap;
    s.addShape(pres.shapes.LINE, {
      x: ax, y: ay1, w: 0, h: lGap,
      line: { color: C.dim, width: 1.5, endArrowType: "triangle" },
    });
  }
}

// ─────────────────────────────────────────────────────────────
// Slide 5 — Five verticals at a glance
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 5, total: 19 });
slideTitle(s, "Five verticals at a glance", C.blue);
subtitle(s, "Same backbone, five product surfaces. Add a sixth in half a day.");

const verts = [
  { emoji: "🌾", name: "Agriculture",   ae: "CSmartAgri",     port: 5680, nodes: 6, accent: C.green,
    sub: "Field sensors, borewell, drone, camera, weather, greenhouse" },
  { emoji: "🛤",  name: "Railways",      ae: "CSmartRail",     port: 5681, nodes: 7, accent: C.amber,
    sub: "Track, signals, crossings, axle, catenary, bridge, PdM" },
  { emoji: "🛡",  name: "Defense",       ae: "CSmartDefense",  port: 5682, nodes: 7, accent: C.red,
    sub: "Fence, thermal, seismic, RF, UAV, depot, soldier" },
  { emoji: "🏙",  name: "Smart City",    ae: "CSmartCity",     port: 5683, nodes: 7, accent: C.purple,
    sub: "AQ, lighting, traffic, parking, waste, weather, flood" },
  { emoji: "🏭", name: "Smart Factory", ae: "CSmartFactory",  port: 5684, nodes: 7, accent: C.blue,
    sub: "Vibration, motor, thermal, OEE, conveyor, air, energy" },
];
const vRowGap = 0.18;
const vH = (H - 2.0 - 4 * vRowGap) / 5;
for (let i = 0; i < verts.length; i++) {
  const v = verts[i];
  const y = 1.7 + i * (vH + vRowGap);
  // Card
  s.addShape(pres.shapes.RECTANGLE, {
    x: 0.6, y, w: W - 1.2, h: vH,
    fill: { color: C.surface }, line: { color: C.border, width: 0.5 },
  });
  s.addShape(pres.shapes.RECTANGLE, {
    x: 0.6, y, w: 0.06, h: vH, fill: { color: v.accent }, line: { color: v.accent, width: 0 },
  });
  // Emoji
  s.addText(v.emoji, {
    x: 0.75, y: y + 0.08, w: 0.7, h: vH - 0.16,
    fontSize: 28, align: "center", valign: "middle", margin: 0,
  });
  // Name
  s.addText(v.name, {
    x: 1.55, y: y + 0.08, w: 3.2, h: 0.4,
    fontSize: 18, fontFace: FONT_H, color: v.accent, bold: true, valign: "middle", margin: 0,
  });
  // Sub
  s.addText(v.sub, {
    x: 1.55, y: y + 0.5, w: 6.5, h: vH - 0.55,
    fontSize: 11, fontFace: FONT_B, color: C.muted, valign: "top", margin: 0,
  });
  // Right-side stats
  s.addText([
    { text: "AE\n", options: { fontSize: 9, color: C.dim } },
    { text: v.ae,    options: { fontSize: 13, color: C.text, bold: true } },
  ], {
    x: 8.5, y: y + 0.1, w: 2.0, h: vH - 0.2,
    fontFace: FONT_B, valign: "middle", margin: 0,
  });
  s.addText([
    { text: "Port\n", options: { fontSize: 9, color: C.dim } },
    { text: String(v.port), options: { fontSize: 13, color: C.text, bold: true } },
  ], {
    x: 10.6, y: y + 0.1, w: 1.0, h: vH - 0.2,
    fontFace: FONT_B, valign: "middle", margin: 0,
  });
  s.addText([
    { text: "Nodes\n", options: { fontSize: 9, color: C.dim } },
    { text: String(v.nodes), options: { fontSize: 13, color: v.accent, bold: true } },
  ], {
    x: 11.7, y: y + 0.1, w: 1.0, h: vH - 0.2,
    fontFace: FONT_B, valign: "middle", margin: 0,
  });
}

// ─────────────────────────────────────────────────────────────
// Per-vertical detail slide template
// ─────────────────────────────────────────────────────────────
function verticalSlide({ idx, total, emoji, name, ae, accent, subtitle: sub, nodes, alerts }) {
  const s = pres.addSlide(); bg(s); chrome(s, { page: idx, total, topColor: accent });
  // Title row
  s.addText(emoji, {
    x: 0.6, y: 0.3, w: 0.8, h: 0.9, fontSize: 44, align: "center", valign: "middle", margin: 0,
  });
  s.addText(name, {
    x: 1.45, y: 0.35, w: 8, h: 0.6,
    fontSize: 28, fontFace: FONT_H, color: accent, bold: true, valign: "middle", margin: 0,
  });
  s.addText(sub, {
    x: 1.45, y: 0.85, w: 9, h: 0.35,
    fontSize: 12, fontFace: FONT_B, color: C.muted, valign: "middle", margin: 0,
  });
  // AE chip top-right
  s.addShape(pres.shapes.ROUNDED_RECTANGLE, {
    x: W - 2.3, y: 0.4, w: 1.7, h: 0.5, rectRadius: 0.08,
    fill: { color: C.surface }, line: { color: accent, width: 0.75 },
  });
  s.addText([
    { text: "AE  ", options: { fontSize: 10, color: C.dim } },
    { text: ae,    options: { fontSize: 14, color: accent, bold: true } },
  ], { x: W - 2.3, y: 0.4, w: 1.7, h: 0.5, fontFace: FONT_B, align: "center", valign: "middle", margin: 0 });

  // "Node types" header
  s.addText("NODE TYPES", {
    x: 0.6, y: 1.5, w: 6, h: 0.3,
    fontSize: 10, fontFace: FONT_B, color: C.dim, bold: true, charSpacing: 3, margin: 0,
  });

  // Node grid (2 columns × up to 4 rows)
  const colW = (W - 1.2 - 0.3) / 2;
  const rowH = 0.7;
  const startY = 1.85;
  for (let i = 0; i < nodes.length; i++) {
    const col = i % 2, row = Math.floor(i / 2);
    const xx = 0.6 + col * (colW + 0.3);
    const yyy = startY + row * (rowH + 0.15);
    // Card
    s.addShape(pres.shapes.RECTANGLE, {
      x: xx, y: yyy, w: colW, h: rowH,
      fill: { color: C.surface }, line: { color: C.border, width: 0.4 },
    });
    s.addShape(pres.shapes.RECTANGLE, {
      x: xx, y: yyy, w: 0.05, h: rowH, fill: { color: accent }, line: { color: accent, width: 0 },
    });
    // Radio chip
    s.addText(nodes[i].radio, {
      x: xx + 0.15, y: yyy + 0.08, w: 0.7, h: 0.22,
      fontSize: 9, fontFace: FONT_B, color: accent, bold: true, valign: "middle", margin: 0,
    });
    // Container name
    s.addText(nodes[i].name, {
      x: xx + 0.15, y: yyy + 0.3, w: colW - 0.25, h: 0.3,
      fontSize: 13, fontFace: FONT_H, color: C.text, bold: true, valign: "middle", margin: 0,
    });
    // Sub
    s.addText(nodes[i].desc, {
      x: xx + 0.85, y: yyy + 0.08, w: colW - 0.95, h: rowH - 0.16,
      fontSize: 10, fontFace: FONT_B, color: C.muted, valign: "middle", margin: 0,
    });
  }

  // Alerts panel (right side - actually below)
  const alertY = startY + Math.ceil(nodes.length / 2) * (rowH + 0.15) + 0.15;
  if (alertY < H - 1.0) {
    s.addText("ALERT RULES (representative)", {
      x: 0.6, y: alertY, w: 6, h: 0.3,
      fontSize: 10, fontFace: FONT_B, color: C.dim, bold: true, charSpacing: 3, margin: 0,
    });
    const aH = Math.min(H - 0.5 - alertY - 0.4, 1.5);
    s.addShape(pres.shapes.RECTANGLE, {
      x: 0.6, y: alertY + 0.3, w: W - 1.2, h: aH,
      fill: { color: C.surface2 }, line: { color: C.border, width: 0.4 },
    });
    const bullets = alerts.slice(0, 4).map((a, i) => ({
      text: a,
      options: { bullet: true, color: C.text, fontSize: 11, breakLine: i < Math.min(alerts.length, 4) - 1 },
    }));
    s.addText(bullets, {
      x: 0.85, y: alertY + 0.4, w: W - 1.45, h: aH - 0.2,
      fontFace: FONT_B, valign: "top", paraSpaceAfter: 3, margin: 0,
    });
  }
}

// Slide 6 — Agriculture
verticalSlide({
  idx: 6, total: 19, emoji: "🌾",
  name: "Smart Agriculture", ae: "CSmartAgri", accent: C.green,
  subtitle: "Field sensors · borewell automation · spray drone · surveillance · weather · greenhouse",
  nodes: [
    { radio: "LoRa",  name: "field-sensor",  desc: "DHT22, capacitive moisture, BH1750 lux, RS485 NPK" },
    { radio: "LoRa",  name: "borewell",      desc: "Ultrasonic water level, 3-φ pump, flow, tank" },
    { radio: "LoRa",  name: "drone",         desc: "Spray mission FSM, GPS path, battery, tank" },
    { radio: "HaLow", name: "camera",        desc: "Motion classify, IR, network RSSI, solar power" },
    { radio: "LoRa",  name: "weather",       desc: "Wind, rain, RH, pressure, dynamic storm model" },
    { radio: "HaLow", name: "greenhouse",    desc: "Closed-loop CO₂ / vent / irrigation / grow lights" },
  ],
  alerts: [
    "value > 38 °C  →  heat stress risk on temperature card",
    "value < 25 %  →  irrigation needed on soil-moisture card",
    "level_pct < 15  →  tank low on tank-level card",
    "co2_ppm > 1400  →  vent the greenhouse",
  ],
});

// Slide 7 — Railways
verticalSlide({
  idx: 7, total: 19, emoji: "🛤",
  name: "Smart Railways", ae: "CSmartRail", accent: C.amber,
  subtitle: "Track vibration · signal aspects · level crossings · axle counters · catenary · bridge · PdM",
  nodes: [
    { radio: "LoRa",  name: "track-vibration", desc: "3-axis MEMS + strain + rail temp + train pass" },
    { radio: "LoRa",  name: "level-crossing",  desc: "Barrier FSM, motor current, vehicle counter" },
    { radio: "LoRa",  name: "signal-light",    desc: "Aspect cycle, lamp I/V/T, fault, hour-meter" },
    { radio: "LoRa",  name: "axle-counter",    desc: "Section occupancy, axles, speed, direction" },
    { radio: "HaLow", name: "catenary",        desc: "25 kV V/I, tension, contact wear, arc detect" },
    { radio: "LoRa",  name: "bridge-strain",   desc: "3-gauge cluster, tilt, displacement, train load" },
    { radio: "HaLow", name: "predictive-maint.", desc: "Bearing T, gearbox oil, wheel flat → health" },
  ],
  alerts: [
    "rail_temp_c > 55  →  rail buckling risk (track-vibration)",
    "fault  →  critical signal lamp fault (signal-light)",
    "wear_pct > 80  →  catenary contact wire end-of-life",
    "alarm  →  bogie health degraded — inspect",
  ],
});

// Slide 8 — Defense
verticalSlide({
  idx: 8, total: 19, emoji: "🛡",
  name: "Border / Defense", ae: "CSmartDefense", accent: C.red,
  subtitle: "Perimeter intrusion · thermal targets · seismic events · RF & drones · UAV · depot · soldier",
  nodes: [
    { radio: "LoRa",  name: "perimeter-fence", desc: "PVDF vibration, zone classifier, tamper, continuity" },
    { radio: "HaLow", name: "thermal-camera",  desc: "Scene min/max, PERSON/VEHICLE/ANIMAL classify" },
    { radio: "LoRa",  name: "seismic-ground",  desc: "Geophone RMS, FOOTSTEP/VEHICLE/DIGGING classify" },
    { radio: "HaLow", name: "rf-spectrum",     desc: "Multi-band scan, drone signature DB, range" },
    { radio: "HaLow", name: "uav-telemetry",   desc: "Patrol UAV FSM, waypoint GPS, battery RTL" },
    { radio: "LoRa",  name: "ammo-depot",      desc: "Env, smoke, door, access logging" },
    { radio: "HaLow", name: "soldier-monitor", desc: "HR, body T, SpO₂, fall, GPS, comms" },
  ],
  alerts: [
    "intrusion_detected  →  critical perimeter intrusion",
    "target_kind == 'PERSON'  →  person on thermal",
    "event_kind == 'DIGGING'  →  possible tunnelling (seismic)",
    "status == 'MEDICAL-ATTN'  →  soldier medic alert",
  ],
});

// Slide 9 — Smart City
verticalSlide({
  idx: 9, total: 19, emoji: "🏙",
  name: "Smart City", ae: "CSmartCity", accent: C.purple,
  subtitle: "Air quality · adaptive lighting · traffic counters · parking · smart bins · weather · flood",
  nodes: [
    { radio: "LoRa",  name: "air-quality",     desc: "PM2.5, PM10, NO₂, O₃, CO₂ → US-EPA AQI" },
    { radio: "LoRa",  name: "street-light",    desc: "Adaptive dim, lamp hours, current, fault" },
    { radio: "LoRa",  name: "traffic-counter", desc: "Vehicles/min, classify, avg speed, congestion" },
    { radio: "LoRa",  name: "parking-bay",     desc: "24-bay block, per-bay occupancy curve" },
    { radio: "LoRa",  name: "waste-bin",       desc: "Fill, weight, T, lid, fire alarm, pickup" },
    { radio: "HaLow", name: "city-weather",    desc: "T, RH, wind, rain, pressure, UV" },
    { radio: "LoRa",  name: "flood-sensor",    desc: "Storm-drain level, rate, flood FSM" },
  ],
  alerts: [
    "aqi > 200  →  Very Unhealthy air quality",
    "congestion_level == 'Heavy'  →  traffic alert",
    "fire_alarm  →  bin fire — dispatch crew",
    "level == 'Flood'  →  flooding active",
  ],
});

// Slide 10 — Industrial
verticalSlide({
  idx: 10, total: 19, emoji: "🏭",
  name: "Smart Factory", ae: "CSmartFactory", accent: C.blue,
  subtitle: "Vibration · 3-phase motor · thermal · OEE · conveyor · compressed air · energy",
  nodes: [
    { radio: "HaLow", name: "machine-vibration", desc: "ADXL355 3-axis · ISO 10816 severity bands" },
    { radio: "LoRa",  name: "motor-current",     desc: "3-φ V/I, kW, PF, THD, phase unbalance" },
    { radio: "LoRa",  name: "thermal-monitor",   desc: "6-point cluster, hottest spot, gradient" },
    { radio: "HaLow", name: "production-counter",desc: "PLC tag → OEE = A × P × Q · rejects" },
    { radio: "LoRa",  name: "compressed-air",    desc: "Pressure, flow, leak detect, dew point" },
    { radio: "LoRa",  name: "conveyor-monitor",  desc: "Speed, load, slip, tension, JAM state" },
    { radio: "HaLow", name: "energy-meter",      desc: "kW, kWh, peak demand, harmonics, tariff" },
  ],
  alerts: [
    "iso_10816 == 'Unacceptable'  →  stop machine",
    "unbalance_pct > 5  →  phase imbalance",
    "state == 'JAM'  →  conveyor jammed (critical)",
    "leak_pct_of_flow > 10  →  compressed-air leak",
  ],
});

// ─────────────────────────────────────────────────────────────
// Slide 11 — End-to-end data flow
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 11, total: 19 });
slideTitle(s, "End-to-end data flow", C.blue);
subtitle(s, "From a sensor read to a live dashboard tick — eight steps, < 1 second");

const flowSteps = [
  { num: "1", title: "Read",        body: "Node's read_sensors() returns a JSON dict.",                     accent: C.green },
  { num: "2", title: "Transport",   body: "POST to gateway HTTP (dev) — or LoRa/HaLow RF in production.",   accent: C.green },
  { num: "3", title: "Parse",       body: "Gateway packet parser normalises into a sensor reading.",        accent: C.amber },
  { num: "4", title: "Split",       body: "Each top-level key maps to its own CSE container.",              accent: C.amber },
  { num: "5", title: "CIN push",    body: "POST a ContentInstance under /{cse}/{ae}/{container}/data.",     accent: C.blue  },
  { num: "6", title: "Notify",      body: "CSE evaluates subscriptions; dispatches via WS or outbound HTTP.", accent: C.blue },
  { num: "7", title: "Render",      body: "Dashboard updates card, pushes Chart.js point, evaluates rules.", accent: C.purple },
  { num: "8", title: "Alert",       body: "If a rule fires, card / map marker / Alerts tab light up.",       accent: C.red   },
];

// 4 cols × 2 rows
const fCols = 4;
const fW = (W - 1.2 - (fCols - 1) * 0.25) / fCols;
const fH = 1.7;
for (let i = 0; i < flowSteps.length; i++) {
  const col = i % fCols, row = Math.floor(i / fCols);
  const xx = 0.6 + col * (fW + 0.25);
  const yyy = 1.7 + row * (fH + 0.3);
  card(s, {
    x: xx, y: yyy, w: fW, h: fH,
    accent: flowSteps[i].accent,
    title: flowSteps[i].title,
    body: flowSteps[i].body,
    titleSize: 14, bodySize: 11,
  });
  // Step number circle
  s.addShape(pres.shapes.OVAL, {
    x: xx + fW - 0.55, y: yyy + 0.12, w: 0.45, h: 0.45,
    fill: { color: flowSteps[i].accent }, line: { color: flowSteps[i].accent, width: 0 },
  });
  s.addText(flowSteps[i].num, {
    x: xx + fW - 0.55, y: yyy + 0.12, w: 0.45, h: 0.45,
    fontSize: 16, fontFace: FONT_H, color: C.bg, bold: true, align: "center", valign: "middle", margin: 0,
  });
}

// Latency footer
s.addText("Typical end-to-end latency: 80–250 ms on local network · 300–800 ms over WAN", {
  x: 0.6, y: H - 1.0, w: W - 1.2, h: 0.3,
  fontSize: 11, fontFace: FONT_B, color: C.muted, italic: true, align: "center", valign: "middle", margin: 0,
});

// ─────────────────────────────────────────────────────────────
// Slide 12 — oneM2M resource tree
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 12, total: 19 });
slideTitle(s, "oneM2M resource tree", C.blue);
subtitle(s, "Every sensor reading is addressable at a deterministic path");

// Tree on left as monospace
const tree = `/id-in                                     CSEBase  (ty=5)
├── CSmartAgri/                            AE       (ty=2)
│   ├── temperature/                       Container (ty=3)
│   │   └── data/                          Container (ty=3)
│   │       ├── cin_8af72…                 ContentInstance (ty=4)
│   │       └── la                         → latest CIN
│   ├── soil-moisture/data/…
│   ├── water-level/data/…
│   └── greenhouse/data/…
├── CSmartRail/
│   ├── track-vibration/data/…
│   ├── level-crossing/data/…
│   ├── catenary/data/…
│   └── predictive-maintenance/data/…
├── CSmartDefense/   …
├── CSmartCity/      …
└── CSmartFactory/   …`;

s.addShape(pres.shapes.RECTANGLE, {
  x: 0.6, y: 1.65, w: 7.5, h: 5.1,
  fill: { color: C.surface }, line: { color: C.border, width: 0.5 },
});
s.addShape(pres.shapes.RECTANGLE, {
  x: 0.6, y: 1.65, w: 0.06, h: 5.1, fill: { color: C.blue }, line: { color: C.blue, width: 0 },
});
s.addText(tree, {
  x: 0.8, y: 1.75, w: 7.2, h: 4.9,
  fontSize: 10.5, fontFace: "Consolas", color: C.text, valign: "top", margin: 0,
});

// Right column — naming conventions
const conv = [
  { l: "CSE-ID",      v: "id-in (configurable)" },
  { l: "AE",          v: "C<Vertical> — admin-created" },
  { l: "Container",   v: "sensor type, slug-style" },
  { l: "Data path",   v: "/.../<sensor>/data" },
  { l: "Latest",      v: "/.../<sensor>/data/la" },
  { l: "Retention",   v: "FIFO via mni cap per container" },
];
let convY = 1.75;
for (const c of conv) {
  s.addShape(pres.shapes.RECTANGLE, {
    x: 8.4, y: convY, w: 4.3, h: 0.7,
    fill: { color: C.surface }, line: { color: C.border, width: 0.4 },
  });
  s.addShape(pres.shapes.RECTANGLE, {
    x: 8.4, y: convY, w: 0.05, h: 0.7, fill: { color: C.amber }, line: { color: C.amber, width: 0 },
  });
  s.addText(c.l, {
    x: 8.55, y: convY + 0.08, w: 4.0, h: 0.25,
    fontSize: 9, fontFace: FONT_B, color: C.dim, bold: true, charSpacing: 3, margin: 0,
  });
  s.addText(c.v, {
    x: 8.55, y: convY + 0.32, w: 4.0, h: 0.3,
    fontSize: 12, fontFace: FONT_H, color: C.text, valign: "middle", margin: 0,
  });
  convY += 0.78;
}

// ─────────────────────────────────────────────────────────────
// Slide 13 — Manifest-driven dashboard
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 13, total: 19 });
slideTitle(s, "Manifest-driven dashboard", C.purple);
subtitle(s, "One SPA · one JS file · five JSON files · zero per-vertical UI code");

const manifest = `{
  "id": "railways",
  "name": "MMT Smart Railways",
  "theme_color": "#D29922",
  "app_ae": "CSmartRail",
  "sections": [
    {
      "title": "Track Health",
      "cards": [{
        "container": "track-vibration",
        "title": "Track Vibration",
        "fields": [
          { "key": "rms_g",       "label": "RMS",   "unit": "g" },
          { "key": "rail_temp_c", "label": "Rail T","unit": "°C" }
        ],
        "chart_key": "rms_g",
        "alerts": [{
          "when": "rail_temp_c > 55",
          "level": "warning",
          "message": "Rail buckling risk"
        }]
      }]
    }
  ]
}`;

// Code on left
s.addShape(pres.shapes.RECTANGLE, {
  x: 0.6, y: 1.65, w: 6.4, h: 5.2,
  fill: { color: C.surface }, line: { color: C.border, width: 0.5 },
});
s.addShape(pres.shapes.RECTANGLE, {
  x: 0.6, y: 1.65, w: 0.06, h: 5.2, fill: { color: C.purple }, line: { color: C.purple, width: 0 },
});
s.addText("manifest.json", {
  x: 0.8, y: 1.75, w: 6.0, h: 0.3,
  fontSize: 10, fontFace: FONT_B, color: C.dim, bold: true, charSpacing: 3, margin: 0,
});
s.addText(manifest, {
  x: 0.8, y: 2.05, w: 6.1, h: 4.7,
  fontSize: 10, fontFace: "Consolas", color: C.text, valign: "top", margin: 0,
});

// What it drives on right
s.addText("WHAT THE MANIFEST DRIVES", {
  x: 7.3, y: 1.75, w: 5.5, h: 0.3,
  fontSize: 10, fontFace: FONT_B, color: C.dim, bold: true, charSpacing: 3, margin: 0,
});
const drives = [
  { i: "🎨", t: "Theme color", d: "CSS variable --accent" },
  { i: "📦", t: "Sections & cards", d: "DOM rebuild from sections[]" },
  { i: "📊", t: "Sparkline data", d: "chart_key + optional chart_map" },
  { i: "📡", t: "Live updates", d: "WS subscribe to /<ae>/<container>/data" },
  { i: "🚨", t: "Alerts", d: "Sandboxed when expression + level + msg" },
  { i: "🗺", t: "Map markers", d: "markers[] with auto-radial layout" },
  { i: "🌳", t: "Resource tree", d: "Discovery under the AE root" },
];
let dY = 2.10;
for (const d of drives) {
  s.addShape(pres.shapes.OVAL, {
    x: 7.3, y: dY, w: 0.4, h: 0.4,
    fill: { color: C.surface }, line: { color: C.purple, width: 0.75 },
  });
  s.addText(d.i, { x: 7.3, y: dY, w: 0.4, h: 0.4, fontSize: 14, align: "center", valign: "middle", margin: 0 });
  s.addText(d.t, {
    x: 7.85, y: dY, w: 5, h: 0.22,
    fontSize: 12, fontFace: FONT_H, color: C.text, bold: true, valign: "middle", margin: 0,
  });
  s.addText(d.d, {
    x: 7.85, y: dY + 0.22, w: 5, h: 0.2,
    fontSize: 10, fontFace: FONT_B, color: C.muted, valign: "middle", margin: 0,
  });
  dY += 0.62;
}

// ─────────────────────────────────────────────────────────────
// Slide 14 — Shared simulation library
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 14, total: 19 });
slideTitle(s, "Shared simulation library", C.green);
subtitle(s, "Reusable primitives turn 30 sensor types into ~50 lines of code each");

const prims = [
  { name: "Diurnal",       use: "Sun-cycle bell curve — temperature, light, irradiance, rush hour" },
  { name: "RandomWalk",    use: "Bounded drift — bearing temp, NPK, baselines" },
  { name: "StateMachine",  use: "Pump, signal aspect, barrier, UAV mission with weighted transitions" },
  { name: "EventSeries",   use: "Sparse Poisson events — train pass, intrusion, drone detect" },
  { name: "GeoPath",       use: "Smoothed GPS with waypoints — UAV, drone, soldier" },
  { name: "Vibration",     use: "3-axis RMS / peak / dom-freq + spike injection" },
  { name: "Battery",       use: "Charge/discharge with voltage estimation" },
  { name: "coin · gauss · clamp", use: "Helper primitives for randomness and bounds" },
];

const pCols = 2;
const pW = (W - 1.2 - (pCols - 1) * 0.3) / pCols;
const pH = 1.05;
for (let i = 0; i < prims.length; i++) {
  const col = i % pCols, row = Math.floor(i / pCols);
  const xx = 0.6 + col * (pW + 0.3);
  const yyy = 1.7 + row * (pH + 0.15);
  card(s, {
    x: xx, y: yyy, w: pW, h: pH,
    accent: C.green,
    title: prims[i].name,
    body: prims[i].use,
    titleSize: 14, bodySize: 11,
  });
}

// ─────────────────────────────────────────────────────────────
// Slide 15 — Security / multi-tenancy
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 15, total: 19 });
slideTitle(s, "Multi-tenancy & security", C.red);
subtitle(s, "Tenants isolated at the resource tree; roles enforced at every read and write");

const sec = [
  { t: "JWT for browsers",      d: "Login → bearer token. Token rides every REST call and the /ws upgrade." },
  { t: "API keys for gateways", d: "One key per gateway, scoped to the tenant that owns the AE." },
  { t: "Tenant-owned resources",d: "Every CSE resource carries tenant_id. Reads are filtered before they leave the DB." },
  { t: "Admin role",            d: "Cross-tenant operations: create AEs, mint API keys, purge containers." },
  { t: "Per-vertical AE",       d: "Each gateway only sees its own AE — a railway operator can't see a defense feed." },
  { t: "Audit-friendly logs",   d: "Subscriptions, CIN creates and admin actions are all timestamped and traceable." },
];

const sCols = 2;
const sW = (W - 1.2 - 0.3) / sCols;
const sH = 1.4;
for (let i = 0; i < sec.length; i++) {
  const col = i % sCols, row = Math.floor(i / sCols);
  card(s, {
    x: 0.6 + col * (sW + 0.3),
    y: 1.7 + row * (sH + 0.15),
    w: sW, h: sH,
    accent: C.red,
    title: sec[i].t,
    body: sec[i].d,
    titleSize: 15, bodySize: 12,
  });
}

// ─────────────────────────────────────────────────────────────
// Slide 16 — Sim → Real hardware
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 16, total: 19 });
slideTitle(s, "From simulation to real hardware", C.amber);
subtitle(s, "Only the sensor driver changes. Everything above is unchanged.");

// Two-column header
s.addText("TODAY (SIMULATED)", {
  x: 0.6, y: 1.6, w: 5.7, h: 0.4,
  fontSize: 12, fontFace: FONT_B, color: C.green, bold: true, charSpacing: 3, margin: 0,
});
s.addText("PRODUCTION (HARDWARE)", {
  x: 7.0, y: 1.6, w: 5.7, h: 0.4,
  fontSize: 12, fontFace: FONT_B, color: C.amber, bold: true, charSpacing: 3, margin: 0,
});

const pairs = [
  ["simlib.RandomWalk returns a temperature",       "i2c_dev driver reads a DS18B20"],
  ["EventSeries.step() fires an intrusion event",   "PVDF cable analog input crosses threshold"],
  ["GeoPath.step() returns synthesised GPS",         "RTK GPS module returns NMEA"],
  ["Node POSTs JSON to gateway over HTTP (dev)",     "Node transmits CBOR over LoRa / HaLow RF"],
  ["Gateway HTTP receiver enqueues a packet",        "LoRaReceiver / HaLowReceiver enqueues the same"],
  ["Forwarder, CSE, dashboard — unchanged",          "Forwarder, CSE, dashboard — unchanged"],
];
let pY = 2.05;
for (const [a, b] of pairs) {
  // Left
  s.addShape(pres.shapes.RECTANGLE, {
    x: 0.6, y: pY, w: 5.7, h: 0.65,
    fill: { color: C.surface }, line: { color: C.border, width: 0.4 },
  });
  s.addShape(pres.shapes.RECTANGLE, { x: 0.6, y: pY, w: 0.05, h: 0.65, fill: { color: C.green }, line: { color: C.green, width: 0 } });
  s.addText(a, { x: 0.8, y: pY, w: 5.4, h: 0.65, fontSize: 11, fontFace: FONT_B, color: C.text, valign: "middle", margin: 0 });
  // Arrow
  s.addShape(pres.shapes.LINE, {
    x: 6.35, y: pY + 0.32, w: 0.55, h: 0,
    line: { color: C.dim, width: 1.5, endArrowType: "triangle" },
  });
  // Right
  s.addShape(pres.shapes.RECTANGLE, {
    x: 7.0, y: pY, w: 5.7, h: 0.65,
    fill: { color: C.surface }, line: { color: C.border, width: 0.4 },
  });
  s.addShape(pres.shapes.RECTANGLE, { x: 7.0, y: pY, w: 0.05, h: 0.65, fill: { color: C.amber }, line: { color: C.amber, width: 0 } });
  s.addText(b, { x: 7.2, y: pY, w: 5.4, h: 0.65, fontSize: 11, fontFace: FONT_B, color: C.text, valign: "middle", margin: 0 });
  pY += 0.78;
}

// ─────────────────────────────────────────────────────────────
// Slide 17 — Numbers
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 17, total: 19 });
slideTitle(s, "By the numbers", C.blue);
subtitle(s, "Where the platform is today");

const stats = [
  { v: "5",   l: "Verticals shipped",        c: C.blue   },
  { v: "30",  l: "Sensor node types",        c: C.green  },
  { v: "41",  l: "Dashboard cards",          c: C.amber  },
  { v: "52",  l: "Alert rules",              c: C.red    },
  { v: "1",   l: "Generic dashboard HTML",   c: C.purple },
  { v: "~½ day",l: "Time to add a vertical", c: C.orange },
];
const statCols = 3;
const statW = (W - 1.2 - (statCols - 1) * 0.3) / statCols;
const statH = 2.2;
for (let i = 0; i < stats.length; i++) {
  const col = i % statCols, row = Math.floor(i / statCols);
  bigStat(s, {
    x: 0.6 + col * (statW + 0.3),
    y: 1.7 + row * (statH + 0.3),
    w: statW, h: statH,
    value: stats[i].v,
    label: stats[i].l,
    color: stats[i].c,
  });
}

// ─────────────────────────────────────────────────────────────
// Slide 18 — Roadmap
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s); chrome(s, { page: 18, total: 19 });
slideTitle(s, "Roadmap", C.purple);
subtitle(s, "What's next on the platform");

const road = [
  { phase: "NEAR",   t: "Real hardware drivers",  d: "Drop-in driver classes alongside each simulator, per-vertical.", c: C.green },
  { phase: "NEAR",   t: "AlertManager bridge",    d: "Forward critical alerts to PagerDuty / Opsgenie / Slack.",       c: C.green },
  { phase: "MID",    t: "Edge inference",         d: "ONNX models on the gateway — classify vibration spikes locally.", c: C.amber },
  { phase: "MID",    t: "Time-series store",      d: "TimescaleDB / ClickHouse alongside PostgreSQL for long-range analytics.", c: C.amber },
  { phase: "FAR",    t: "Vertical marketplace",   d: "Package manifest + sensors + drivers as installable extensions.", c: C.blue  },
  { phase: "FAR",    t: "Mobile companion app",   d: "Same WS feed, optimised for field operators on the move.",        c: C.blue  },
];

const rCols = 2;
const rW = (W - 1.2 - 0.3) / rCols;
const rH = 1.5;
for (let i = 0; i < road.length; i++) {
  const col = i % rCols, row = Math.floor(i / rCols);
  const xx = 0.6 + col * (rW + 0.3);
  const yyy = 1.7 + row * (rH + 0.15);
  card(s, {
    x: xx, y: yyy, w: rW, h: rH,
    accent: road[i].c,
    title: road[i].t,
    body: road[i].d,
    titleSize: 15, bodySize: 12,
  });
  // Phase chip in top-right
  s.addShape(pres.shapes.ROUNDED_RECTANGLE, {
    x: xx + rW - 0.85, y: yyy + 0.15, w: 0.7, h: 0.3, rectRadius: 0.06,
    fill: { color: C.bg }, line: { color: road[i].c, width: 0.75 },
  });
  s.addText(road[i].phase, {
    x: xx + rW - 0.85, y: yyy + 0.15, w: 0.7, h: 0.3,
    fontSize: 9, fontFace: FONT_B, color: road[i].c, bold: true, align: "center", valign: "middle", margin: 0,
  });
}

// ─────────────────────────────────────────────────────────────
// Slide 19 — Closing
// ─────────────────────────────────────────────────────────────
s = pres.addSlide(); bg(s);
// Big accent right strip
s.addShape(pres.shapes.RECTANGLE, { x: W - 0.5, y: 0, w: 0.5, h: H, fill: { color: C.amber }, line: { color: C.amber, width: 0 } });
s.addShape(pres.shapes.RECTANGLE, { x: W - 1.0, y: 0, w: 0.06, h: H, fill: { color: C.blue }, line: { color: C.blue, width: 0 } });

// Watermark logo on the right
s.addImage({ path: LOGO, x: 7.5, y: 0.7, w: 4.5, h: 4.5, transparency: 20 });
// Small crisp logo top-left
s.addImage({ path: LOGO, x: 0.7, y: 0.55, w: 0.7, h: 0.7 });

s.addText("One backbone.", {
  x: 0.7, y: 1.8, w: W - 2, h: 0.9,
  fontSize: 52, fontFace: FONT_H, color: C.text, bold: true, margin: 0,
});
s.addText("Many verticals.", {
  x: 0.7, y: 2.7, w: W - 2, h: 0.9,
  fontSize: 52, fontFace: FONT_H, color: C.blue, bold: true, margin: 0,
});
s.addText("Ready today.", {
  x: 0.7, y: 3.6, w: W - 2, h: 0.9,
  fontSize: 52, fontFace: FONT_H, color: C.amber, bold: true, margin: 0,
});

s.addText("MMT IoT Gateway Platform — built on oneM2M.\nSimulated end-to-end now, hardware-swappable when you are.", {
  x: 0.7, y: 5.0, w: W - 2, h: 1.0,
  fontSize: 16, fontFace: FONT_B, color: C.muted, italic: true, valign: "top", paraSpaceAfter: 4, margin: 0,
});

s.addText("MakeMyTechnology · makemytechnology.com", {
  x: 0.7, y: H - 0.7, w: 8, h: 0.4,
  fontSize: 11, fontFace: FONT_B, color: C.dim, bold: true, charSpacing: 3, margin: 0,
});

// ─────────────────────────────────────────────────────────────
pres.writeFile({ fileName: "docs/MMT_IoT_Architecture.pptx" })
  .then(name => console.log("Wrote " + name));
