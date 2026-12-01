"""FilterCriteria-based resource discovery (TS-0001 Section 8.1.2)."""

from .db import Database


def discover(db: Database, root_path: str, criteria: dict,
             tenant_id: str | None = None, role: str = "admin") -> list[str]:
    """
    Find resources under root_path matching filter criteria.

    Supported criteria:
        fu   - filterUsage (1=discovery, required)
        ty   - resourceType
        lbl  - label (substring match)
        cra  - createdAfter
        crb  - createdBefore
        lim  - limit (max results)
        ofst - offset
        lvl  - max depth from root

    Tenant scoping:
        If tenant_id is set and role != "admin", only resources belonging
        to that tenant (or with NULL tenant_id) are returned.
    """
    root_path = root_path.rstrip("/")
    if not root_path.startswith("/"):
        root_path = "/" + root_path

    conditions = ["path LIKE %s AND path != %s"]
    params: list = [f"{root_path}/%", root_path]

    # Tenant filtering
    if role != "admin" and tenant_id is not None:
        conditions.append("(tenant_id = %s OR tenant_id IS NULL)")
        params.append(tenant_id)

    ty = criteria.get("ty")
    if ty is not None:
        conditions.append("ty = %s")
        params.append(int(ty))

    lbl = criteria.get("lbl")
    if lbl:
        conditions.append("lbl LIKE %s")
        params.append(f"%{lbl}%")

    cra = criteria.get("cra")
    if cra:
        conditions.append("ct >= %s")
        params.append(cra)

    crb = criteria.get("crb")
    if crb:
        conditions.append("ct <= %s")
        params.append(crb)

    lvl = criteria.get("lvl")
    if lvl is not None:
        root_depth = root_path.count("/")
        max_depth = root_depth + int(lvl)
        # Filter by path segment count (parameterized for safety)
        conditions.append(
            "(LENGTH(path) - LENGTH(REPLACE(path, '/', ''))) <= %s"
        )
        params.append(max_depth)

    where = " AND ".join(conditions)

    lim = int(criteria.get("lim", 100))
    ofst = int(criteria.get("ofst", 0))

    sql = f"SELECT path FROM resources WHERE {where} ORDER BY ct DESC LIMIT %s OFFSET %s"
    params.extend([lim, ofst])

    rows = db.fetchall(sql, tuple(params))
    return [row["path"] for row in rows]
