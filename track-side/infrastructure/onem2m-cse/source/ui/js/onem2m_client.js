/**
 * oneM2M HTTP client helper — wraps CRUD operations with proper headers.
 * Supports JWT auth token for multi-tenant access.
 */
class OneM2MClient {
  constructor(origin = "CAdmin") {
    this.origin = origin;
    this._ri = 0;
    this._token = null;
  }

  /** Set JWT auth token for authenticated requests. */
  setToken(token) {
    this._token = token;
  }

  /** Clear auth token (logout). */
  clearToken() {
    this._token = null;
  }

  _nextRI() {
    return `req_${++this._ri}_${Date.now()}`;
  }

  _headers(ty) {
    const h = {
      "X-M2M-Origin": this.origin,
      "X-M2M-RI": this._nextRI(),
      "X-M2M-RVI": "3",
    };
    if (ty != null) {
      h["Content-Type"] = `application/json; ty=${ty}`;
    } else {
      h["Content-Type"] = "application/json";
    }
    // Add auth token if available
    if (this._token) {
      h["Authorization"] = `Bearer ${this._token}`;
    }
    return h;
  }

  async create(parentPath, resource) {
    const ty = resource.ty;
    const res = await fetch(parentPath, {
      method: "POST",
      headers: this._headers(ty),
      body: JSON.stringify(resource),
    });
    return { rsc: parseInt(res.headers.get("X-M2M-RSC")), data: await res.json() };
  }

  async retrieve(path, filterCriteria) {
    let url = path;
    if (filterCriteria) {
      const params = new URLSearchParams(filterCriteria);
      url += "?" + params.toString();
    }
    const res = await fetch(url, { method: "GET", headers: this._headers() });
    return { rsc: parseInt(res.headers.get("X-M2M-RSC")), data: await res.json() };
  }

  async update(path, resource) {
    const res = await fetch(path, {
      method: "PUT",
      headers: this._headers(),
      body: JSON.stringify(resource),
    });
    return { rsc: parseInt(res.headers.get("X-M2M-RSC")), data: await res.json() };
  }

  async del(path) {
    const res = await fetch(path, { method: "DELETE", headers: this._headers() });
    return { rsc: parseInt(res.headers.get("X-M2M-RSC")), data: await res.json() };
  }

  /** Discover resources under rootPath matching criteria. */
  async discover(rootPath, criteria = {}) {
    criteria.fu = "1";
    return this.retrieve(rootPath, criteria);
  }

  /** Get the latest ContentInstance from a container. */
  async getLatest(containerPath) {
    const r = await this.retrieve(containerPath);
    if (r.rsc !== 2000 || !r.data.la) return null;
    return this.retrieve(`${containerPath}/${r.data.la}`);
  }

  /** Get recent CINs from a container. */
  async getHistory(containerPath, limit = 50) {
    return this.discover(containerPath, { ty: "4", lim: String(limit) });
  }
}
