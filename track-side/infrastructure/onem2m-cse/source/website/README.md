# MMT IoT — Marketing Website

A static, multi-page marketing site for the **MMT IoT** oneM2M gateway platform, served at
[www.mmt-iot.com](https://www.mmt-iot.com).

Built as plain HTML / CSS / vanilla JS — no build step, no framework. Drop the folder on any
static host (GitHub Pages, S3, Nginx) and it works.

## Pages

| Page | File | Purpose |
|------|------|---------|
| Home | `index.html` | Hero, platform highlights, verticals teaser, CTA |
| Platform | `platform.html` | The full stack, layer by layer (CSE → gateways → DB → UI) |
| Verticals | `verticals.html` | The six end-to-end scenarios + how a vertical is built |
| Technology | `technology.html` | oneM2M resource tree, TS-0009 binding, data flow, stack |
| Specs | `specs.html` | Standards, radios, ports, security, ESP32 BOMs |
| Developers | `developers.html` | Docker quick start, HTTP API, adding a vertical, going live |
| Contact | `contact.html` | Contact form + direct addresses |

## Structure

```
website/
├── index.html  platform.html  verticals.html
├── technology.html  specs.html  developers.html  contact.html
├── css/style.css        # all styling + theme tokens
└── js/
    ├── mesh.js          # Three.js sensor-mesh → gateway → CSE background
    └── ui.js            # scroll reveal, nav state, animated counters, active link
```

## Design

- **Theme:** cyan `#22d3ee` + emerald `#34d399` + violet `#8b5cf6` on a near-black ground —
  an IoT identity in the MMT product family (sibling to mmt-drone).
- **3D background:** an interactive Three.js scene (`mesh.js`) — a central CSE hub, a ring of
  field gateways and an outer cloud of sensor nodes, with data packets flowing inward along the
  links. Drag to orbit; falls back gracefully and respects `prefers-reduced-motion`.
- **Content** is drawn directly from the project (`../README.md`, the verticals and the design
  docs), so it stays accurate to what the platform actually does.

## Local preview

Any static server works, e.g.:

```bash
cd website
python -m http.server 8080
# open http://localhost:8080
```

Three.js loads from the jsDelivr CDN; everything else is local.

## Notes

- Contact forms use `mailto:` actions as a no-backend default — wire them to a form handler
  (Formspree, a Lambda, etc.) before launch.
- Update the `https://github.com/Makemytechnology/mmt-iot.git` clone URL on `developers.html`
  if the public repo path differs.
