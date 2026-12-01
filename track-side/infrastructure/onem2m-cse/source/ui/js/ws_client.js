/**
 * WebSocket client for oneM2M notifications.
 */
class WSClient {
  constructor(url) {
    this.url = url;
    this.ws = null;
    this.handlers = {};
    this._reconnectDelay = 2000;
    this.onStatusChange = null;
  }

  connect() {
    this.ws = new WebSocket(this.url);

    this.ws.onopen = () => {
      console.log("[ws] connected");
      if (this.onStatusChange) this.onStatusChange(true);
    };

    this.ws.onclose = () => {
      console.log("[ws] disconnected, reconnecting...");
      if (this.onStatusChange) this.onStatusChange(false);
      setTimeout(() => this.connect(), this._reconnectDelay);
    };

    this.ws.onerror = (e) => {
      console.error("[ws] error", e);
    };

    this.ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        this._dispatch(msg);
      } catch (e) {
        console.error("[ws] parse error", e);
      }
    };
  }

  /** Subscribe to notifications on a container. */
  subscribe(targetPath, events = [1, 3, 4]) {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({
        action: "subscribe",
        target: targetPath,
        events: events,
      }));
    }
  }

  /** Register a handler for notifications matching a path pattern. */
  on(pathPattern, callback) {
    this.handlers[pathPattern] = callback;
  }

  _dispatch(msg) {
    // Snapshot message
    if (msg.type === "snapshot") {
      if (this.handlers["snapshot"]) this.handlers["snapshot"](msg.data);
      return;
    }

    // Subscription result
    if (msg.type === "sub_result") {
      console.log("[ws] sub result:", msg.rsc);
      return;
    }

    // oneM2M notification: m2m:sgn
    const sgn = msg["m2m:sgn"];
    if (sgn) {
      const rep = sgn.nev?.rep;
      if (!rep) return;
      const path = rep.path || "";
      // Try to match handlers by path prefix
      for (const [pattern, cb] of Object.entries(this.handlers)) {
        if (pattern === "snapshot") continue;
        if (path.includes(pattern)) {
          cb(rep, sgn.nev.net);
        }
      }
      // Also fire wildcard handler
      if (this.handlers["*"]) {
        this.handlers["*"](rep, sgn.nev?.net, sgn.sur);
      }
    }
  }

  ping() {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ action: "ping" }));
    }
  }
}
