#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""FRMCS AI Operations Console (stdlib, zero-pip).

    python3 console.py --spawn        # start bridges + console, one command
    python3 console.py                # console only (bridges already up)

The visual surface of the ai-side plane: live cards for the three AI
sidecars (cctv-analytics, voice-ai, wayside-ml) with detection
decisions, call transcripts (keyword badges), and anomaly scores
against the advisory threshold — polled from the bridges' own JSON
APIs. One-click demo replays drive the bundled reference captures and
datasets through the REAL /event seams (the same ones the engines and
the conformance tester use), entirely on CPU.

Same design rule as everything in ai-side: the console is an
operator-plane OBSERVER. It reads bridge state and injects replay
events; it never touches an FRMCS session.

  GET  /                 the console
  GET  /api/overview     aggregated /status of all three bridges
  GET  /api/transcripts[/<id>]   proxied from voice-ai
  GET  /api/anomalies    proxied from wayside-ml
  POST /api/demo/<name>  replay: lc-crossing | onboard | rec-call |
                         point-machine | hot-box | tcms-doors
"""
import argparse
import json
import os
import subprocess
import sys
import threading
import time
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
AI_SIDE = os.path.dirname(HERE)
DS = os.path.join(AI_SIDE, "services", "cctv-analytics", "deepstream")
RAPIDS = os.path.join(AI_SIDE, "services", "wayside-ml", "rapids")
GOLDEN = os.path.join(AI_SIDE, "eval", "golden")

BRIDGES = {"cctv": "http://127.0.0.1:8301",
           "voice": "http://127.0.0.1:8302",
           "wayside": "http://127.0.0.1:8303"}

_spawned = []


# ── bridge I/O ───────────────────────────────────────────────────────────
def get_json(url, timeout=3):
    try:
        with urllib.request.urlopen(url, timeout=timeout) as r:
            return json.loads(r.read())
    except OSError as e:
        return {"_error": str(e)}


def post_json(url, obj, timeout=5):
    req = urllib.request.Request(url, data=json.dumps(obj).encode(),
                                 headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read() or b"{}")


# ── demo replays (the bundled reference artifacts, real seams) ───────────
def replay_jsonl(path, bridge):
    n = 0
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line:
                continue
            obj = json.loads(line)
            dets = []
            if "camera" in obj:
                dets = [obj]
            elif "sensorId" in obj:
                for o in obj.get("objects", []):
                    parts = str(o).split("|")
                    if len(parts) >= 2:
                        try:
                            conf = float(parts[-1])
                            cls = parts[-2]
                        except ValueError:
                            cls, conf = parts[-1], 1.0
                        dets.append({"camera": obj["sensorId"], "class": cls,
                                     "confidence": conf,
                                     "tsMs": obj.get("timestamp", 0),
                                     "source": "deepstream:msgconv"})
            for d in dets:
                post_json(bridge + "/event", d)
                n += 1
    return n


def replay_rec_call(bridge):
    with open(os.path.join(GOLDEN, "rec-call-ref.txt"),
              encoding="utf-8") as f:
        lines = [ln.strip() for ln in f if ln.strip()]
    t = 0
    for ln in lines:
        post_json(bridge + "/event", {
            "callId": "rec-demo-001", "lang": "en", "text": ln,
            "beginMs": t, "endMs": t + 4000, "final": True,
            "source": "replay:reference-call"})
        t += 5000
    return len(lines)


def replay_engine(script, csv, features, kind, bridge):
    argv = [sys.executable, os.path.join(RAPIDS, script),
            "--csv", os.path.join(RAPIDS, "data", csv),
            "--engine", "pure", "--bridge", bridge]
    if features:
        argv += ["--features", features, "--kind", kind]
    proc = subprocess.run(argv, capture_output=True, text=True, timeout=120)
    if proc.returncode != 0:
        raise RuntimeError(proc.stderr or proc.stdout)
    return proc.stdout.count("posted")


DEMOS = {
    "lc-crossing": lambda: replay_jsonl(
        os.path.join(DS, "samples", "lc-cam-01.replay.jsonl"),
        BRIDGES["cctv"]),
    "onboard": lambda: replay_jsonl(
        os.path.join(DS, "samples", "ob-saloon-cam-02.replay.jsonl"),
        BRIDGES["cctv"]),
    "rec-call": lambda: replay_rec_call(BRIDGES["voice"]),
    "point-machine": lambda: replay_engine(
        "point_machine.py", "point_machine_current.csv", None, None,
        BRIDGES["wayside"]),
    "hot-box": lambda: replay_engine(
        "sensor_anomaly.py", "hotbox_bearings.csv",
        "bearing_c,ambient_c,delta_c", "hot-box-bearing",
        BRIDGES["wayside"]),
    "tcms-doors": lambda: replay_engine(
        "sensor_anomaly.py", "tcms_doors.csv",
        "cycle_ms,current_a,vibration_mm_s", "tcms-door-cycle",
        BRIDGES["wayside"]),
}


# ── --spawn: bring the bridges up (observe-only, forwarders off) ─────────
def spawn_bridges(tmpdir):
    dist = os.path.join(AI_SIDE, "dist")

    def binary(name):
        for cand in (name + ".exe", name):
            p = os.path.join(dist, cand)
            if os.path.isfile(p):
                return p
        raise SystemExit("%s not built — run `make build` in ai-side/"
                         % name)

    # merged trackside + on-board zones so every demo camera is armed
    zones = {"cameras": {}}
    for zf in ("zones.sample.json", "zones.onboard.sample.json"):
        with open(os.path.join(DS, zf), encoding="utf-8") as f:
            zones["cameras"].update(json.load(f)["cameras"])
    zpath = os.path.join(tmpdir, "zones.json")
    with open(zpath, "w", encoding="utf-8") as f:
        json.dump(zones, f)

    specs = [
        (binary("cctv-analytics"),
         ["-status-addr", "127.0.0.1:8301", "-zones", zpath,
          "-min-confidence", "0.5"]),
        (binary("voice-ai"), ["-status-addr", "127.0.0.1:8302"]),
        (binary("wayside-ml"),
         ["-status-addr", "127.0.0.1:8303", "-score-threshold", "0.8"]),
    ]
    for exe, args in specs:
        _spawned.append(subprocess.Popen([exe] + args))
    for name, base in BRIDGES.items():
        end = time.time() + 15
        while time.time() < end:
            if "_error" not in get_json(base + "/healthz" if False
                                        else base + "/status"):
                break
            time.sleep(0.3)
    print("bridges up: %s" % ", ".join(
        "%s %s" % (k, v) for k, v in BRIDGES.items()))


# ── the page ─────────────────────────────────────────────────────────────
PAGE = """<!doctype html><html><head><meta charset="utf-8">
<title>FRMCS·AI Operations Console</title>
<style>
:root{--bg:#0d1117;--card:#161b22;--line:#30363d;--fg:#e6edf3;
--dim:#8b949e;--green:#3fb950;--amber:#d29922;--red:#f85149;
--blue:#58a6ff;--mono:ui-monospace,SFMono-Regular,Consolas,monospace}
*{box-sizing:border-box;margin:0}
body{background:var(--bg);color:var(--fg);font:14px/1.45 system-ui,Segoe UI,sans-serif;padding:18px}
header{display:flex;align-items:baseline;gap:14px;margin-bottom:16px}
h1{font-size:19px;letter-spacing:.4px}
h1 b{color:var(--green)}
header .sub{color:var(--dim);font-size:12px}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(340px,1fr));gap:14px}
.card{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:14px}
.card h2{font-size:14px;display:flex;align-items:center;gap:8px;margin-bottom:2px}
.dot{width:9px;height:9px;border-radius:50%;background:var(--red);display:inline-block}
.dot.up{background:var(--green)}
.sub{color:var(--dim);font-size:11.5px;margin-bottom:10px}
.kpis{display:flex;gap:8px;margin-bottom:10px;flex-wrap:wrap}
.kpi{background:var(--bg);border:1px solid var(--line);border-radius:6px;
padding:6px 10px;text-align:center;min-width:74px}
.kpi .n{font:600 17px var(--mono)}
.kpi .l{color:var(--dim);font-size:10.5px;text-transform:uppercase;letter-spacing:.6px}
table{width:100%;border-collapse:collapse;font-size:12.5px}
th{color:var(--dim);text-align:left;font-weight:500;font-size:10.5px;
text-transform:uppercase;letter-spacing:.5px;padding:3px 6px}
td{padding:4px 6px;border-top:1px solid var(--line);font-family:var(--mono);font-size:12px}
.badge{display:inline-block;padding:1px 7px;border-radius:10px;font:600 10.5px var(--mono)}
.b-warn{background:#3d1d1d;color:var(--red)}
.b-ok{background:#132e1a;color:var(--green)}
.b-adv{background:#3b2c12;color:var(--amber)}
.b-kw{background:#132a45;color:var(--blue)}
.btns{display:flex;gap:6px;flex-wrap:wrap;margin-top:10px}
button{background:#21262d;border:1px solid var(--line);color:var(--fg);
border-radius:6px;padding:5px 11px;font-size:12px;cursor:pointer}
button:hover{border-color:var(--blue)}
button:disabled{opacity:.5;cursor:wait}
.bars{display:flex;align-items:flex-end;gap:2px;height:64px;margin:8px 0;
border-bottom:1px solid var(--line);position:relative}
.bars .thr{position:absolute;left:0;right:0;border-top:1px dashed var(--amber);
top:20%;}
.bars .thr span{position:absolute;right:2px;top:-14px;color:var(--amber);font:10px var(--mono)}
.bar{flex:1;min-width:3px;background:var(--green);opacity:.85;border-radius:1px 1px 0 0}
.bar.hot{background:var(--red)}
.tsel{display:flex;gap:6px;flex-wrap:wrap;margin-bottom:8px}
.tsel a{color:var(--blue);font:12px var(--mono);cursor:pointer;text-decoration:none}
.transcript{background:var(--bg);border:1px solid var(--line);border-radius:6px;
padding:9px;font:12px var(--mono);max-height:150px;overflow-y:auto;white-space:pre-wrap}
.transcript .kw{color:var(--red);font-weight:700}
footer{color:var(--dim);font-size:11px;margin-top:16px}
.muted{color:var(--dim)}
</style></head><body>
<header><h1>FRMCS·<b>AI</b> Operations Console</h1>
<span class="sub">operator-plane observer · sidecars emit only via conformant services · vital tier untouched</span></header>
<div class="grid">
<div class="card" id="c-cctv">
 <h2><span class="dot" id="d-cctv"></span>cctv-analytics <span class="muted" style="font-weight:400;font-size:11px">DeepStream seam</span></h2>
 <div class="sub">level crossings · platform edge · on-board saloon (FRS §12 → §11.7/§11.15)</div>
 <div class="kpis" id="k-cctv"></div>
 <table><thead><tr><th>action</th><th>where / reason</th><th>text</th></tr></thead>
 <tbody id="t-cctv"></tbody></table>
 <div class="btns">
  <button onclick="demo('lc-crossing',this)">▶ replay level-crossing capture</button>
  <button onclick="demo('onboard',this)">▶ replay on-board saloon</button></div>
</div>
<div class="card" id="c-voice">
 <h2><span class="dot" id="d-voice"></span>voice-ai <span class="muted" style="font-weight:400;font-size:11px">Riva/NIM ASR seam</span></h2>
 <div class="sub">REC &amp; voice transcripts — observation-only tap (FRS §10.11 → §11.15)</div>
 <div class="kpis" id="k-voice"></div>
 <div class="tsel" id="calls"></div>
 <div class="transcript" id="transcript"><span class="muted">no call selected</span></div>
 <div class="btns"><button onclick="demo('rec-call',this)">▶ replay REC emergency call</button></div>
</div>
<div class="card" id="c-wayside">
 <h2><span class="dot" id="d-wayside"></span>wayside-ml <span class="muted" style="font-weight:400;font-size:11px">RAPIDS seam</span></h2>
 <div class="sub">point machines · hot-box · TCMS doors (oneM2M → §11.15 advisories)</div>
 <div class="kpis" id="k-wayside"></div>
 <div class="bars" id="bars"><div class="thr" id="thr"><span id="thrlabel"></span></div></div>
 <table><thead><tr><th>sensor</th><th>kind</th><th>score</th><th>action</th></tr></thead>
 <tbody id="t-wayside"></tbody></table>
 <div class="btns">
  <button onclick="demo('point-machine',this)">▶ point machines</button>
  <button onclick="demo('hot-box',this)">▶ hot-box</button>
  <button onclick="demo('tcms-doors',this)">▶ TCMS doors</button></div>
</div>
</div>
<footer>Same /event seams as the engines and the conformance tester (aiapps suite) ·
tier 1+3 green on CPU · demo replays use the committed reference artifacts</footer>
<script>
const $=id=>document.getElementById(id);
let selCall=null;
function kpi(n,l){return `<div class="kpi"><div class="n">${n??0}</div><div class="l">${l}</div></div>`}
async function j(u,opt){const r=await fetch(u,opt);return r.json()}
function esc(s){return (s??"").toString().replace(/&/g,"&amp;").replace(/</g,"&lt;")}
async function refresh(){
 const o=await j('/api/overview');
 // cctv
 const c=o.cctv||{};
 $('d-cctv').className='dot'+(c._error?'':' up');
 const cc=c.counts||{};
 $('k-cctv').innerHTML=kpi(cc.events,'events')+kpi(cc.warned,'warned')+kpi(cc.suppressed,'suppressed')+kpi(c.cameras,'cameras');
 $('t-cctv').innerHTML=(c.recent||[]).slice(-7).reverse().map(d=>{
  const b=d.action==='warned'?'<span class="badge b-warn">WARNED</span>':'<span class="badge b-ok">suppressed</span>';
  return `<tr><td>${b}</td><td>${esc(d.location||d.reason||'')}</td><td>${esc((d.text||'').replace('AI CCTV: ',''))}</td></tr>`}).join('')
  ||'<tr><td colspan=3 class="muted">no detections yet — run a replay</td></tr>';
 // voice
 const v=o.voice||{};
 $('d-voice').className='dot'+(v._error?'':' up');
 const vc=v.counts||{};
 $('k-voice').innerHTML=kpi(vc.segments,'segments')+kpi(vc.advisories,'advisories')+kpi(v.calls,'calls');
 const calls=(o.calls&&o.calls.calls)||[];
 $('calls').innerHTML=calls.map(id=>`<a onclick="showCall('${id}')">${id}</a>`).join(' ')||'<span class="muted">no calls</span>';
 if(!selCall&&calls.length)showCall(calls[calls.length-1]);
 // wayside
 const w=o.wayside||{};
 $('d-wayside').className='dot'+(w._error?'':' up');
 const wc=w.counts||{};
 $('k-wayside').innerHTML=kpi(wc.events,'scored')+kpi(wc.advised,'advised')+kpi(w.scoreThreshold,'threshold');
 const an=(o.anomalies&&o.anomalies.anomalies)||[];
 const thr=w.scoreThreshold||0.8;
 $('thr').style.top=(100-thr*100)+'%';$('thrlabel').textContent='advise ≥ '+thr;
 $('bars').querySelectorAll('.bar').forEach(b=>b.remove());
 an.slice(-60).forEach(a=>{const b=document.createElement('div');
  b.className='bar'+(a.score>=thr?' hot':'');b.style.height=Math.max(2,a.score*100)+'%';
  b.title=`${a.sensor} ${a.kind} ${a.score}`;$('bars').appendChild(b)});
 $('t-wayside').innerHTML=an.filter(a=>a.score>=thr).slice(-6).reverse().map(a=>{
  const b=a.action==='advised'?'<span class="badge b-adv">ADVISED</span>'
                              :'<span class="badge b-warn">ANOMALY</span>';
  return `<tr><td>${esc(a.sensor)}</td><td>${esc(a.kind)}</td><td>${a.score.toFixed(2)}</td>
   <td>${b}</td></tr>`}).join('')
  ||'<tr><td colspan=4 class="muted">no anomalies yet — run an engine</td></tr>';
}
async function showCall(id){selCall=id;
 const r=await j('/api/transcripts/'+id);
 const kws=["emergency","fire","obstacle","collision","derail","person on track"];
 let t=esc(r.text||'');
 kws.forEach(k=>{t=t.replace(new RegExp('('+k+')','gi'),'<span class="kw">$1</span>')});
 $('transcript').innerHTML=`<b>${id}</b> <span class="badge b-kw">${(r.langs||[]).join(',')}</span>\\n\\n${t}`}
async function demo(name,btn){btn.disabled=true;
 try{await j('/api/demo/'+name,{method:'POST'})}finally{btn.disabled=false;refresh()}}
refresh();setInterval(refresh,2500);
</script></body></html>
"""


# ── http server ──────────────────────────────────────────────────────────
class Handler(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def _send(self, code, body, ctype="application/json"):
        data = body if isinstance(body, bytes) else \
            json.dumps(body).encode() if ctype == "application/json" \
            else body.encode()
        self.send_response(code)
        self.send_header("Content-Type", ctype + "; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == "/":
            return self._send(200, PAGE, "text/html")
        if self.path == "/api/overview":
            out = {k: get_json(v + "/status") for k, v in BRIDGES.items()}
            out["calls"] = get_json(BRIDGES["voice"] + "/transcripts")
            out["anomalies"] = get_json(BRIDGES["wayside"] + "/anomalies")
            return self._send(200, out)
        if self.path.startswith("/api/transcripts"):
            sub = self.path[len("/api/transcripts"):].lstrip("/")
            url = BRIDGES["voice"] + "/transcripts" + ("/" + sub if sub else "")
            return self._send(200, get_json(url))
        if self.path == "/api/anomalies":
            return self._send(200, get_json(BRIDGES["wayside"] + "/anomalies"))
        self._send(404, {"error": "not found"})

    def do_POST(self):
        # drain the request body before responding — an unread body on
        # a stdlib server resets the connection under the client
        n = int(self.headers.get("Content-Length") or 0)
        if n:
            self.rfile.read(n)
        if self.path.startswith("/api/demo/"):
            name = self.path[len("/api/demo/"):]
            fn = DEMOS.get(name)
            if not fn:
                return self._send(404, {"error": "unknown demo %s" % name})
            try:
                n = fn()
                return self._send(200, {"demo": name, "events": n})
            except Exception as e:                     # noqa: BLE001
                return self._send(500, {"error": str(e)})
        self._send(404, {"error": "not found"})


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--port", type=int, default=8399)
    ap.add_argument("--spawn", action="store_true",
                    help="also start the three bridge binaries "
                         "(observe-only: forwarders disabled)")
    ap.add_argument("--cctv", default=BRIDGES["cctv"])
    ap.add_argument("--voice", default=BRIDGES["voice"])
    ap.add_argument("--wayside", default=BRIDGES["wayside"])
    args = ap.parse_args()
    BRIDGES.update(cctv=args.cctv, voice=args.voice, wayside=args.wayside)

    if args.spawn:
        import tempfile
        spawn_bridges(tempfile.mkdtemp(prefix="frmcs-ai-console-"))

    srv = ThreadingHTTPServer(("127.0.0.1", args.port), Handler)
    print("FRMCS AI Operations Console -> http://127.0.0.1:%d" % args.port)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        for p in _spawned:
            p.terminate()


if __name__ == "__main__":
    main()
