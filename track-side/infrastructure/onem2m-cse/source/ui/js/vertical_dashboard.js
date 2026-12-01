/**
 * Generic manifest-driven dashboard.
 *
 * Reads /verticals/<id>/manifest.json (id from ?v= query param) and:
 *   - applies theme color
 *   - renders sensor cards grouped by section
 *   - subscribes via /ws to every container under the vertical's AE
 *   - polls /la as fallback if WS is silent or unsupported
 *   - renders Chart.js sparklines using chart_key
 *   - evaluates alert rules and rolls up to a global Alerts tab
 *   - renders a Leaflet map (markers placed in a circle around manifest center)
 *   - renders the CSE resource tree
 */

(() => {
  // ---------- Auth ----------
  const token = localStorage.getItem("mmt_token");
  if (!token) { window.location.href = "/ui/login.html"; return; }
  const username = localStorage.getItem("mmt_username");
  const tenantName = localStorage.getItem("mmt_tenant_name");
  if (username) {
    document.getElementById("userDisplay").textContent = username;
    document.getElementById("logoutBtn").style.display = "inline-block";
  }
  if (tenantName) {
    const b = document.getElementById("tenantBadge");
    b.textContent = tenantName; b.style.display = "inline-block";
  }
  window.logout = () => {
    ["mmt_token","mmt_username","mmt_tenant_id","mmt_tenant_name","mmt_role"]
      .forEach(k => localStorage.removeItem(k));
    window.location.href = "/ui/login.html";
  };

  // ---------- Vertical id ----------
  const qp = new URLSearchParams(window.location.search);
  const vid = qp.get("v") || "agriculture";

  // ---------- State ----------
  let manifest = null;
  let cseId = "id-in";
  const cards = {};            // container -> card state {el, fields, chartKey, chartMap, chartInstance, history, alerts, last}
  const activeAlerts = [];     // [{container, level, message, ts}]
  const mapMarkers = {};       // container -> Leaflet marker
  let leafletMap = null;
  let chartRangeSeconds = 3600;
  let scene = null;            // active scene module ({build, update})
  let sceneBuilt = false;
  const sceneBuffer = {};      // container -> last data, replayed after scene builds

  const client = new OneM2MClient("CDash");
  client.setToken(token);

  // ---------- Boot ----------
  fetch(`/verticals/${vid}/manifest.json`)
    .then(r => { if (!r.ok) throw new Error("manifest not found"); return r.json(); })
    .then(m => { manifest = m; init(); })
    .catch(err => {
      document.getElementById("vName").textContent = `Unknown vertical: ${vid}`;
      document.getElementById("sensorCards").innerHTML =
        `<div style="padding:30px;color:#f85149;">Manifest load failed: ${err.message}</div>`;
    });

  function init() {
    applyTheme();
    fillHeader();
    renderCards();
    setupTabs();
    setupTimeRange();
    fetchCseAndTree();
    connectWebSocket();
    loadScene();
    // Initial load + a fallback poll loop in case WS notifications don't fire
    setTimeout(() => primeLatest(), 200);
    setInterval(() => primeLatest(), 15000);
  }

  function loadScene() {
    const sc = document.createElement("script");
    sc.src = `/ui/js/scenes/${manifest.id}.js`;
    sc.async = true;
    sc.onload = () => {
      scene = window.MMTScene || null;
      window.MMTScene = null;  // reset for safety
      buildSceneIfReady();
    };
    sc.onerror = () => {
      document.getElementById("sceneViewport").insertAdjacentHTML("beforeend",
        `<div style="position:absolute;inset:0;display:flex;align-items:center;justify-content:center;color:#8b949e;font-size:13px;">
          No scene available for "${manifest.id}".
        </div>`);
    };
    document.head.appendChild(sc);
  }

  function buildSceneIfReady() {
    if (sceneBuilt || !scene) return;
    const viewport = document.getElementById("sceneViewport");
    document.getElementById("sceneTitle").textContent = scene.title || manifest.name;
    document.getElementById("sceneDesc").textContent = scene.description || "Live SVG diorama driven by sensor data.";
    try {
      scene.build({
        viewport,
        accent: manifest.accent_color,
        manifest,
        meta: document.getElementById("sceneMeta"),
        legend: document.getElementById("sceneLegend"),
      });
      sceneBuilt = true;
      // Replay any buffered updates
      for (const [name, data] of Object.entries(sceneBuffer)) {
        try { scene.update(name, data); } catch (e) { console.warn(e); }
      }
    } catch (e) {
      console.error("scene build failed:", e);
    }
  }

  // ---------- Theme & header ----------
  function applyTheme() {
    document.documentElement.style.setProperty("--accent", manifest.accent_color || "#58a6ff");
    document.title = `${manifest.name} — MMT IoT`;
  }

  function fillHeader() {
    document.getElementById("vEmoji").textContent = ({
      agriculture: "🌾", railways: "🛤️", defense: "🛡️",
      smartcity: "🏙️", industrial: "🏭", healthcare: "🏥"
    })[manifest.id] || "📡";
    document.getElementById("vName").textContent = manifest.name;
    document.getElementById("vSub").textContent = manifest.subtitle || "";
    document.getElementById("sum-ae").textContent = manifest.app_ae;
  }

  // ---------- Card rendering ----------
  function renderCards() {
    const root = document.getElementById("sensorCards");
    root.innerHTML = "";
    let total = 0;
    for (const section of manifest.sections || []) {
      const sec = document.createElement("div");
      sec.className = "section-label";
      sec.innerHTML = `<span class="ic">${section.icon || ""}</span>${section.title}`;
      root.appendChild(sec);

      for (const card of section.cards) {
        const id = `card-${card.container.replace(/[^a-zA-Z0-9_-]/g, "_")}`;
        const el = document.createElement("div");
        el.className = "sensor-card";
        el.id = id;
        el.innerHTML = `
          <h3><span class="dot"></span><span class="ic">${card.icon || ""}</span>${card.title}</h3>
          <div class="meta" id="${id}-meta">${card.container}</div>
          <div class="readings" id="${id}-readings">
            ${(card.fields || []).map(f => `
              <div class="reading">
                <span class="r-label">${f.label}</span>
                <span class="r-val" data-key="${f.key}" data-type="${f.type || ''}" data-unit="${f.unit || ''}">--</span>
              </div>`).join("")}
          </div>
          <div class="chart-wrap"><canvas id="${id}-chart"></canvas></div>
          <div class="card-alerts" id="${id}-alerts"></div>
          <div class="ts" id="${id}-ts">--</div>
        `;
        root.appendChild(el);
        cards[card.container] = {
          spec: card,
          el,
          chartEl: el.querySelector(`#${id}-chart`),
          metaEl: el.querySelector(`#${id}-meta`),
          tsEl: el.querySelector(`#${id}-ts`),
          alertsEl: el.querySelector(`#${id}-alerts`),
          chartInstance: null,
          history: [],
          lastData: null,
          activeAlerts: [],
        };
        total++;
      }
    }
    document.getElementById("sum-containers").textContent = total;
    // Init charts
    requestAnimationFrame(() => {
      for (const c of Object.values(cards)) {
        c.chartInstance = createChart(c.chartEl);
      }
    });
  }

  function createChart(canvas) {
    if (!canvas) return null;
    return new Chart(canvas.getContext("2d"), {
      type: "line",
      data: { datasets: [{ data: [], borderColor: getCssVar("--accent") || "#58a6ff",
        borderWidth: 1.5, borderDash: [3, 3], pointRadius: 0, fill: false, tension: 0,
        spanGaps: true }] },
      options: {
        responsive: true, maintainAspectRatio: false, animation: false,
        layout: { padding: { left: 0, right: 0, top: 2, bottom: 0 } },
        scales: {
          x: { type: "time", display: false, time: { unit: "minute" } },
          y: { display: false },
        },
        plugins: {
          legend: { display: false },
          tooltip: { mode: "nearest", intersect: false,
            callbacks: { label: ctx => ctx.parsed.y != null ? String(ctx.parsed.y) : "" },
            bodyFont: { size: 10 }, displayColors: false },
        },
        interaction: { mode: "nearest", intersect: false },
      }
    });
  }

  function getCssVar(name) {
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  }

  // ---------- Live data ----------
  function primeLatest() {
    // Fetch /la for each container via discovery
    const ae = manifest.app_ae;
    for (const containerName of Object.keys(cards)) {
      const path = `/${cseId}/${ae}/${containerName}/data/la`;
      client.retrieve(path).then(({ rsc, data }) => {
        if (rsc !== 2000 || !data) return;
        const cin = data["m2m:cin"] || data;
        const con = cin.con || cin.content;
        const ts = cin.ct || cin.timestamp;
        if (con) updateCard(containerName, con, ts);
      }).catch(() => {});
    }
  }

  function updateCard(containerName, payload, ts) {
    const card = cards[containerName];
    if (!card) return;
    // Payload format from gateway: { sensor, data, node_id, gateway, ts, ... }
    // For new vertical nodes that emit { "<container>": {...} }, we may get the inner dict directly.
    let data = payload;
    if (payload && typeof payload === "object" && "data" in payload && "sensor" in payload) {
      data = payload.data;
      ts = payload.ts || ts;
    }
    if (data == null) return;
    card.lastData = data;

    // Render fields
    for (const valEl of card.el.querySelectorAll(".r-val")) {
      const key = valEl.dataset.key;
      const type = valEl.dataset.type;
      const unit = valEl.dataset.unit;
      const v = data[key];
      valEl.classList.remove("val-on", "val-off", "val-warn", "val-crit");
      if (v == null) { valEl.textContent = "--"; continue; }
      if (type === "bool") {
        valEl.textContent = v ? "YES" : "no";
        valEl.classList.add(v ? "val-on" : "val-off");
      } else if (type === "onoff") {
        const on = (typeof v === "string" ? v.toUpperCase() === "ON" : !!v);
        valEl.textContent = on ? "ON" : "OFF";
        valEl.classList.add(on ? "val-on" : "val-off");
      } else if (typeof v === "number") {
        valEl.textContent = formatNumber(v) + (unit ? " " + unit : "");
      } else if (typeof v === "object") {
        valEl.textContent = JSON.stringify(v).slice(0, 32);
      } else {
        valEl.textContent = String(v) + (unit ? " " + unit : "");
      }
    }

    card.el.classList.add("live");
    if (card.metaEl) {
      const sensor = data.sensor || (payload && payload.sensor);
      if (sensor) card.metaEl.textContent = `${containerName} · ${sensor}`;
    }
    if (card.tsEl) {
      const d = ts ? new Date(ts) : new Date();
      card.tsEl.textContent = d.toLocaleTimeString();
    }

    // Chart
    pushChartPoint(card, data, ts);

    // Alerts
    evaluateAlerts(containerName, card, data, ts);

    // Map marker
    updateMarker(containerName, data, card);

    // Scene update (buffer if not yet built)
    sceneBuffer[containerName] = data;
    if (sceneBuilt && scene && scene.update) {
      try { scene.update(containerName, data); } catch (e) { console.warn("scene update", containerName, e); }
    }

    // Summary
    document.getElementById("sum-live").textContent =
      Object.values(cards).filter(c => c.lastData).length;
  }

  function formatNumber(v) {
    if (Number.isInteger(v)) return v.toLocaleString();
    if (Math.abs(v) >= 1000) return v.toLocaleString(undefined, { maximumFractionDigits: 1 });
    if (Math.abs(v) >= 10) return v.toFixed(1);
    if (Math.abs(v) >= 1) return v.toFixed(2);
    return v.toFixed(3);
  }

  function pushChartPoint(card, data, ts) {
    const key = card.spec.chart_key;
    if (!key || !card.chartInstance) return;
    let v = data[key];
    if (typeof v === "string" && card.spec.chart_map) {
      const m = card.spec.chart_map;
      v = m[v] != null ? m[v] : (m[v.toLowerCase()] != null ? m[v.toLowerCase()] : null);
    } else if (typeof v === "boolean") {
      v = v ? 1 : 0;
    }
    if (v == null || isNaN(v)) return;
    const t = ts ? new Date(ts) : new Date();
    card.history.push({ x: t, y: Number(v) });
    // Trim to chartRangeSeconds
    const cutoff = Date.now() - chartRangeSeconds * 1000;
    while (card.history.length && card.history[0].x.getTime() < cutoff) {
      card.history.shift();
    }
    card.chartInstance.data.datasets[0].data = card.history;
    card.chartInstance.update("none");
  }

  // ---------- Alert evaluation ----------
  function evaluateAlerts(containerName, card, data, ts) {
    const rules = card.spec.alerts || [];
    const newActive = [];
    for (const rule of rules) {
      let fired = false;
      try {
        fired = !!evalExpr(rule.when, data);
      } catch (e) { /* ignore */ }
      if (fired) newActive.push({ ...rule, container: containerName, ts: ts || new Date().toISOString() });
    }
    card.activeAlerts = newActive;
    // Update card border
    card.el.classList.remove("alert-warn", "alert-crit");
    if (newActive.some(a => a.level === "critical")) card.el.classList.add("alert-crit");
    else if (newActive.some(a => a.level === "warning")) card.el.classList.add("alert-warn");

    // Render badges on card
    card.alertsEl.innerHTML = newActive.map(a => {
      const cls = a.level === "critical" ? "crit" : a.level === "warning" ? "warn" : "info";
      return `<span class="card-alert ${cls}">${a.message}</span>`;
    }).join("");

    refreshGlobalAlerts();
  }

  // Minimal & safe expression evaluator for alert rules.
  // Supports: identifiers (data keys), numbers, strings, comparison ops,
  // logical and/or/not, parentheses.
  function evalExpr(expr, data) {
    if (!expr) return false;
    // Build a function with data keys bound; reject dangerous patterns.
    if (/[\;\{\}]/.test(expr)) return false;
    // Disallow likely-dangerous tokens
    const banned = /\b(window|document|alert|fetch|eval|Function|require|import|globalThis|process)\b/;
    if (banned.test(expr)) return false;
    // Replace true/false strings literal-style; the JS parser handles 'and'/'or' if we map them
    const norm = expr
      .replace(/\bAND\b/gi, "&&")
      .replace(/\bOR\b/gi, "||")
      .replace(/\bNOT\b/gi, "!");
    const dataKeys = Object.keys(data);
    const params = dataKeys.map(k => safeIdent(k)).join(",");
    // Replace bare identifiers that are data keys (already valid JS-ish for our keys with underscores).
    // We expose them via the function argument list.
    let body;
    try {
      // Wrap to allow `key` references to be ambient values
      body = `with (__d) { return (${norm}); }`;
    } catch (_) { return false; }
    try {
      // eslint-disable-next-line no-new-func
      const fn = new Function("__d", body);
      // Build a safe data view: stringify booleans as themselves, etc.
      const view = Object.fromEntries(Object.entries(data).map(([k, v]) => [k, v]));
      return fn(view);
    } catch (_) {
      return false;
    }
  }

  function safeIdent(k) {
    return k.replace(/[^a-zA-Z0-9_]/g, "_");
  }

  function refreshGlobalAlerts() {
    activeAlerts.length = 0;
    for (const c of Object.values(cards)) {
      for (const a of c.activeAlerts) activeAlerts.push(a);
    }
    activeAlerts.sort((a, b) => (b.ts || "").localeCompare(a.ts || ""));
    document.getElementById("sum-alerts").textContent = activeAlerts.length;
    const badge = document.getElementById("alertCountBadge");
    if (activeAlerts.length > 0) { badge.style.display = "inline"; badge.textContent = activeAlerts.length; }
    else badge.style.display = "none";
    renderAlertsList();
  }

  function renderAlertsList() {
    const root = document.getElementById("alertsList");
    if (activeAlerts.length === 0) {
      root.innerHTML = `<div class="alert-empty">No active alerts.</div>`;
      return;
    }
    root.innerHTML = activeAlerts.map(a => {
      const cls = a.level === "critical" ? "crit" : a.level === "warning" ? "warn" : "info";
      const ts = a.ts ? new Date(a.ts).toLocaleTimeString() : "";
      return `
        <div class="alert-row ${cls}">
          <span class="lvl ${cls}">${a.level}</span>
          <div style="flex:1;">
            <div>${a.message}</div>
            <div class="container-name">${a.container}</div>
          </div>
          <span class="ts">${ts}</span>
        </div>`;
    }).join("");
  }

  // ---------- Map ----------
  function ensureMap() {
    if (leafletMap) return leafletMap;
    const c = manifest.map?.center || [12.97, 77.59];
    const z = manifest.map?.zoom || 14;
    leafletMap = L.map("verticalMap", { zoomControl: true }).setView(c, z);
    const useSat = manifest.map?.tile_layer === "satellite";
    const url = useSat
      ? "https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}"
      : "https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png";
    L.tileLayer(url, { maxZoom: 19, attribution: useSat ? "© Esri" : "© OpenStreetMap" })
      .addTo(leafletMap);
    return leafletMap;
  }

  function updateMarker(containerName, data, card) {
    // Don't show markers until the user opens the map tab to avoid layout glitches
    if (!leafletMap) return;
    const markerSpec = (manifest.markers || []).find(m => m.container === containerName);
    if (!markerSpec) return;
    // Use GPS data if present, otherwise scatter around center
    let lat = data.lat, lng = data.lng;
    if (lat == null || lng == null) {
      // Deterministic offset per container
      const idx = (manifest.markers || []).findIndex(m => m.container === containerName);
      const count = (manifest.markers || []).length || 1;
      const ang = (idx / count) * Math.PI * 2;
      const r = 0.004;
      lat = (manifest.map?.center?.[0] || 12.97) + r * Math.sin(ang);
      lng = (manifest.map?.center?.[1] || 77.59) + r * Math.cos(ang);
    }
    let m = mapMarkers[containerName];
    if (!m) {
      m = L.marker([lat, lng], {
        icon: L.divIcon({
          className: "",
          html: `<div class="marker-icon live">${markerSpec.icon}</div>`,
          iconSize: [34, 34], iconAnchor: [17, 17],
        })
      }).addTo(leafletMap);
      mapMarkers[containerName] = m;
    } else {
      m.setLatLng([lat, lng]);
    }
    // Build popup
    const alertClass = card.activeAlerts.some(a => a.level === "critical") ? "crit"
                     : card.activeAlerts.some(a => a.level === "warning") ? "warn" : "live";
    m.setIcon(L.divIcon({
      className: "",
      html: `<div class="marker-icon ${alertClass}">${markerSpec.icon}</div>`,
      iconSize: [34, 34], iconAnchor: [17, 17],
    }));
    const fields = card.spec.fields || [];
    const rows = fields.slice(0, 6).map(f => {
      const v = data[f.key];
      if (v == null) return "";
      return `<div><span style="color:#8b949e;">${f.label}:</span> <b>${v}${f.unit ? " " + f.unit : ""}</b></div>`;
    }).join("");
    m.bindPopup(`
      <div style="font-size:12px;">
        <div style="color:${manifest.accent_color || '#58a6ff'};font-weight:600;margin-bottom:4px;">
          ${markerSpec.label}
        </div>
        ${rows}
      </div>`);
  }

  // ---------- Tabs ----------
  function setupTabs() {
    document.querySelectorAll(".tab").forEach(t => {
      t.addEventListener("click", () => {
        document.querySelectorAll(".tab").forEach(x => x.classList.remove("active"));
        document.querySelectorAll(".panel").forEach(x => x.classList.remove("active"));
        t.classList.add("active");
        const id = "panel-" + t.dataset.tab;
        document.getElementById(id).classList.add("active");
        if (t.dataset.tab === "map") {
          setTimeout(() => {
            ensureMap();
            for (const [cn, card] of Object.entries(cards)) {
              if (card.lastData) updateMarker(cn, card.lastData, card);
            }
            leafletMap.invalidateSize();
          }, 50);
        }
        if (t.dataset.tab === "tree") fetchCseAndTree(true);
      });
    });
  }

  function setupTimeRange() {
    document.querySelectorAll(".tr-btn").forEach(b => {
      b.addEventListener("click", () => {
        document.querySelectorAll(".tr-btn").forEach(x => x.classList.remove("active"));
        b.classList.add("active");
        chartRangeSeconds = Number(b.dataset.range);
        // Trim all histories
        const cutoff = Date.now() - chartRangeSeconds * 1000;
        for (const c of Object.values(cards)) {
          c.history = c.history.filter(p => p.x.getTime() >= cutoff);
          if (c.chartInstance) {
            c.chartInstance.data.datasets[0].data = c.history;
            c.chartInstance.update("none");
          }
        }
      });
    });
  }

  // ---------- WebSocket ----------
  function connectWebSocket() {
    const wsUrl = `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws?token=${encodeURIComponent(token)}`;
    const ws = new WSClient(wsUrl);
    ws.onStatusChange = (ok) => {
      document.getElementById("wsLed").classList.toggle("connected", ok);
      if (ok) {
        for (const cn of Object.keys(cards)) {
          const path = `/${cseId}/${manifest.app_ae}/${cn}/data`;
          ws.subscribe(path, [3]);  // create-of-child
        }
      }
    };
    ws.on("snapshot", (snap) => {
      renderTree(snap);
    });
    ws.on("*", (rep) => {
      if (!rep || !rep.path) return;
      const cn = extractContainerFromPath(rep.path);
      if (cn && cards[cn]) {
        const con = rep.content?.con || rep.con;
        const ts = rep.content?.ct || rep.ct;
        if (con) updateCard(cn, con, ts);
      }
    });
    ws.connect();
  }

  function extractContainerFromPath(path) {
    // /{cse_id}/{app_ae}/{container}/data/cin_xxx
    const parts = path.replace(/^\//, "").split("/");
    // Expect [cse_id, app_ae, container, "data", ...]
    if (parts.length >= 3) return parts[2];
    return null;
  }

  // ---------- CSE / Tree ----------
  function fetchCseAndTree(force) {
    fetch(`/${cseId}`, { headers: m2mHeaders() })
      .then(r => r.json())
      .then(j => {
        const csb = j["m2m:csb"] || j;
        cseId = csb.csi || cseId;
        document.getElementById("cseInfo").textContent = `CSE: ${cseId}`;
      })
      .catch(() => {});
    // Fetch AE subtree for the resource tree panel
    const ae = manifest.app_ae;
    client.retrieve(`/${cseId}/${ae}`, { fu: "1", lvl: "5" })
      .then(({ rsc, data }) => {
        if (rsc === 2000 && data) {
          renderTree(data);
        }
      })
      .catch(() => {});
  }

  function m2mHeaders() {
    return {
      "X-M2M-Origin": "CDash",
      "X-M2M-RI": "ri_" + Date.now(),
      "X-M2M-RVI": "3",
      "Authorization": `Bearer ${token}`,
    };
  }

  function renderTree(data) {
    const root = document.getElementById("treeList");
    if (!data) { root.textContent = "(no data)"; return; }
    root.innerHTML = "";
    // Show a simple flat list of URIs
    const list = data["m2m:uril"] || data["m2m:rrl"]?.rrf || [];
    if (Array.isArray(list) && list.length) {
      root.innerHTML = list.map(u => {
        const name = typeof u === "string" ? u : u.val || JSON.stringify(u);
        return `<div class="tree-node">📄 ${name}</div>`;
      }).join("");
      return;
    }
    // Fallback: dump the JSON
    root.innerHTML = `<pre style="white-space:pre-wrap;font-size:11px;color:#8b949e;">${
      JSON.stringify(data, null, 2).replace(/[<>]/g, c => ({"<":"&lt;",">":"&gt;"}[c]))
    }</pre>`;
  }
})();
