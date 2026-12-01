"""Core oneM2M resource tree engine — CRUD operations backed by PostgreSQL.

Supports multi-tenancy: each resource has an optional tenant_id that is
inherited from parent resources. Non-admin users can only access resources
belonging to their tenant.
"""

import json
import uuid
from datetime import datetime, timezone

from psycopg2.extras import Json

from .constants import (
    ResourceType, ResponseCode, Operation,
    ALLOWED_CHILDREN, REQUIRED_CREATE_ATTRS, RN_REQUIRED, IMMUTABLE_TYPES,
    RESOURCE_WRAPPER,
)
from .db import Database

# Attributes stored in named columns (not in attrs JSON)
UNIVERSAL_ATTRS = {"ri", "rn", "ty", "pi", "ct", "lt", "et", "lbl", "acpi", "path", "tenant_id"}


class ResourceTree:
    def __init__(self, db: Database, cse_id: str, cse_name: str, poa: list[str] | None = None):
        self.db = db
        self.cse_id = cse_id
        self.cse_name = cse_name
        self.poa = poa or []
        self._notification_cb = None
        self._init_cse_base()

    def set_notification_callback(self, cb):
        self._notification_cb = cb

    # ------------------------------------------------------------------
    # Bootstrap
    # ------------------------------------------------------------------

    def _init_cse_base(self):
        existing = self.db.fetchone("SELECT ri FROM resources WHERE ty=%s", (ResourceType.CSE_BASE,))
        if existing:
            return
        now = self._now()
        attrs = {
            "csi": f"/{self.cse_id}",
            "cst": 1,
            # Supported resource types — TS-0001 srt list. 16 = remoteCSE,
            # required for Mcc (CSE↔CSE federation) and discovery by
            # registering ASN/MN CSEs.
            "srt": [1, 2, 3, 4, 5, 9, 16, 23],
            "poa": self.poa,
        }
        self.db.execute(
            "INSERT INTO resources (ri, rn, ty, pi, ct, lt, path, attrs) VALUES (%s,%s,%s,%s,%s,%s,%s,%s)",
            ("cb0", self.cse_id, ResourceType.CSE_BASE, None, now, now, f"/{self.cse_id}", Json(attrs)),
        )

    # ------------------------------------------------------------------
    # Access control
    # ------------------------------------------------------------------

    @staticmethod
    def _check_access(row: dict, tenant_id: str | None, role: str) -> bool:
        """Check if the given tenant/role can access a resource.

        - admin role: access everything
        - tenant_id match: access resources owned by the same tenant
        - tenant_id is None on resource (CSEBase): accessible to everyone
        - gateway role: same as user (uses tenant_id matching)
        """
        if role == "admin":
            return True
        resource_tenant = row.get("tenant_id")
        # Resources with no tenant (CSEBase) are accessible to all
        if resource_tenant is None:
            return True
        # Tenant match
        return resource_tenant == tenant_id

    # ------------------------------------------------------------------
    # CREATE
    # ------------------------------------------------------------------

    def create(self, parent_path: str, resource: dict, originator: str,
               tenant_id: str | None = None, role: str = "admin") -> tuple[int, dict | None]:
        parent = self._resolve(parent_path)
        if parent is None:
            return ResponseCode.NOT_FOUND, {"error": f"parent not found: {parent_path}"}

        # Tenant access check: can the caller create under this parent?
        if not self._check_access(parent, tenant_id, role):
            return ResponseCode.FORBIDDEN, {"error": "access denied: not your resource"}

        ty = resource.get("ty")
        if ty is None:
            return ResponseCode.BAD_REQUEST, {"error": "missing ty (resourceType)"}

        # Validate child type allowed
        allowed = ALLOWED_CHILDREN.get(parent["ty"], [])
        if ty not in allowed:
            return ResponseCode.OPERATION_NOT_ALLOWED, {
                "error": f"ty={ty} not allowed under ty={parent['ty']}"
            }

        # Validate required attributes
        for attr in REQUIRED_CREATE_ATTRS.get(ty, []):
            if attr not in resource:
                return ResponseCode.BAD_REQUEST, {"error": f"missing required attribute: {attr}"}

        # Resource name
        rn = resource.get("rn")
        if rn is None:
            if ty in RN_REQUIRED:
                return ResponseCode.BAD_REQUEST, {"error": "rn is required"}
            rn = f"cin_{uuid.uuid4().hex[:8]}"

        # Check for duplicate name under parent
        child_path = f"{parent['path']}/{rn}"
        existing = self.db.fetchone("SELECT ri FROM resources WHERE path=%s", (child_path,))
        if existing:
            return ResponseCode.CONFLICT, {"error": f"resource already exists: {child_path}"}

        now = self._now()
        ri = self._gen_ri()

        # Build type-specific attrs
        type_attrs = self._extract_type_attrs(ty, resource)

        # AE: generate aei
        if ty == ResourceType.AE:
            type_attrs.setdefault("aei", f"CAE_{rn}")

        # CIN: compute content size
        if ty == ResourceType.CIN:
            con = resource.get("con", "")
            con_str = json.dumps(con) if not isinstance(con, str) else con
            type_attrs["cs"] = len(con_str.encode("utf-8"))
            type_attrs.setdefault("cnf", "application/json:0")

        lbl = json.dumps(resource.get("lbl")) if resource.get("lbl") else None
        acpi = json.dumps(resource.get("acpi")) if resource.get("acpi") else None

        # Determine tenant_id for the new resource
        # AE: use the caller's tenant_id (this assigns ownership)
        # Children: inherit from parent
        if ty == ResourceType.AE:
            resource_tenant_id = tenant_id
        else:
            resource_tenant_id = parent.get("tenant_id") or tenant_id

        # Atomic: insert resource + update container counters + insert subscription
        with self.db.transaction() as tx:
            tx.execute(
                "INSERT INTO resources (ri, rn, ty, pi, ct, lt, et, lbl, acpi, path, attrs, tenant_id) "
                "VALUES (%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s)",
                (ri, rn, ty, parent["ri"], now, now,
                 resource.get("et"), lbl, acpi, child_path, Json(type_attrs), resource_tenant_id),
            )

            # CIN: update parent container counters
            if ty == ResourceType.CIN:
                self._update_container_on_cin_add_tx(tx, parent["ri"], ri, type_attrs.get("cs", 0))

            # Subscription: add to subscriptions table
            if ty == ResourceType.SUB:
                enc = resource.get("enc", {})
                enc_net = json.dumps(enc.get("net", [1, 3, 4]))
                nu = json.dumps(resource.get("nu", []))
                tx.execute(
                    "INSERT INTO subscriptions (ri, target_ri, nu, nct, enc_net, creator) "
                    "VALUES (%s,%s,%s,%s,%s,%s)",
                    (ri, parent["ri"], nu, resource.get("nct", 1), enc_net, originator),
                )

        # Build response
        created = self._build_resource_dict(ri, rn, ty, parent["ri"], now, now,
                                            resource.get("et"), lbl, acpi, child_path, type_attrs)

        # Notify
        self._notify(parent["ri"], Operation.CREATE, created)

        return ResponseCode.CREATED, created

    # ------------------------------------------------------------------
    # RETRIEVE
    # ------------------------------------------------------------------

    def retrieve(self, path: str, originator: str,
                 filter_criteria: dict | None = None,
                 tenant_id: str | None = None, role: str = "admin") -> tuple[int, dict | None]:
        if filter_criteria and str(filter_criteria.get("fu")) == "1":
            from .discovery import discover
            results = discover(self.db, path, filter_criteria, tenant_id=tenant_id, role=role)
            return ResponseCode.OK, {"m2m:uril": results}

        # Virtual resources (TS-0001 §9.6.27): <container>/la → latest CIN,
        # <container>/ol → oldest CIN. The container keeps la/ol pointers.
        norm = path.rstrip("/")
        if norm.endswith("/la") or norm.endswith("/ol"):
            parent_path, leaf = norm.rsplit("/", 1)
            parent = self._resolve(parent_path)
            if parent is not None and parent["ty"] == ResourceType.CNT:
                if not self._check_access(parent, tenant_id, role):
                    return ResponseCode.NOT_FOUND, {"error": f"not found: {path}"}
                cin_ri = self._parse_attrs(parent["attrs"]).get(leaf)
                row = None
                if cin_ri:
                    row = self.db.fetchone("SELECT * FROM resources WHERE ri=%s", (cin_ri,))
                if row is None:
                    return ResponseCode.NOT_FOUND, {"error": f"no content instance: {path}"}
                return ResponseCode.OK, self._row_to_dict(dict(row))

        row = self._resolve(path)
        if row is None:
            return ResponseCode.NOT_FOUND, {"error": f"not found: {path}"}

        # Tenant access check
        if not self._check_access(row, tenant_id, role):
            return ResponseCode.NOT_FOUND, {"error": f"not found: {path}"}

        resource = self._row_to_dict(row)

        # Include child resource references (filtered by tenant)
        if role == "admin" or tenant_id is None:
            children = self.db.fetchall(
                "SELECT ri, rn, ty FROM resources WHERE pi=%s ORDER BY ct", (row["ri"],)
            )
        else:
            children = self.db.fetchall(
                "SELECT ri, rn, ty FROM resources WHERE pi=%s AND (tenant_id=%s OR tenant_id IS NULL) ORDER BY ct",
                (row["ri"], tenant_id),
            )
        if children:
            child_refs = [{"rn": c["rn"], "ty": c["ty"], "ri": c["ri"]} for c in children]
            resource["ch"] = child_refs

        return ResponseCode.OK, resource

    # ------------------------------------------------------------------
    # UPDATE
    # ------------------------------------------------------------------

    def update(self, path: str, resource: dict, originator: str,
               tenant_id: str | None = None, role: str = "admin") -> tuple[int, dict | None]:
        row = self._resolve(path)
        if row is None:
            return ResponseCode.NOT_FOUND, {"error": f"not found: {path}"}

        # Tenant access check
        if not self._check_access(row, tenant_id, role):
            return ResponseCode.FORBIDDEN, {"error": "access denied: not your resource"}

        ty = row["ty"]
        if ty in IMMUTABLE_TYPES:
            return ResponseCode.OPERATION_NOT_ALLOWED, {"error": "CIN is immutable"}

        now = self._now()
        existing_attrs = self._parse_attrs(row["attrs"])

        # Merge type-specific updates
        new_type_attrs = self._extract_type_attrs(ty, resource)
        existing_attrs.update(new_type_attrs)

        # Update universal mutable attrs
        lbl = json.dumps(resource["lbl"]) if "lbl" in resource else row["lbl"]
        et = resource.get("et", row["et"])

        self.db.execute(
            "UPDATE resources SET lt=%s, et=%s, lbl=%s, attrs=%s WHERE ri=%s",
            (now, et, lbl, Json(existing_attrs), row["ri"]),
        )

        updated = self._row_to_dict(
            self.db.fetchone("SELECT * FROM resources WHERE ri=%s", (row["ri"],))
        )

        self._notify(row["ri"], Operation.UPDATE, updated)

        return ResponseCode.UPDATED, updated

    # ------------------------------------------------------------------
    # DELETE
    # ------------------------------------------------------------------

    def delete(self, path: str, originator: str,
               tenant_id: str | None = None, role: str = "admin") -> tuple[int, dict | None]:
        row = self._resolve(path)
        if row is None:
            return ResponseCode.NOT_FOUND, {"error": f"not found: {path}"}

        # Tenant access check
        if not self._check_access(row, tenant_id, role):
            return ResponseCode.FORBIDDEN, {"error": "access denied: not your resource"}

        if row["ty"] == ResourceType.CSE_BASE:
            return ResponseCode.OPERATION_NOT_ALLOWED, {"error": "cannot delete CSEBase"}

        ri = row["ri"]
        pi = row["pi"]
        ty = row["ty"]
        deleted_dict = self._row_to_dict(row)

        # Atomic: update parent container counters + delete resource
        with self.db.transaction() as tx:
            if ty == ResourceType.CIN:
                attrs = self._parse_attrs(row["attrs"])
                self._update_container_on_cin_delete_tx(tx, pi, attrs.get("cs", 0))

            tx.execute("DELETE FROM resources WHERE ri=%s", (ri,))

        self._notify(pi, Operation.DELETE, deleted_dict)

        return ResponseCode.DELETED, None

    # ------------------------------------------------------------------
    # PURGE (bulk CIN deletion)
    # ------------------------------------------------------------------

    def purge_container_data(self, container_path: str, originator: str,
                             tenant_id: str | None = None, role: str = "admin") -> tuple[int, dict]:
        """Purge all CIN children from a container, resetting counters.

        The container itself is preserved.  Only CINs (ty=4) that are
        direct children are deleted.  Returns (rsc, {deleted_count, …}).
        """
        row = self._resolve(container_path)
        if row is None:
            return ResponseCode.NOT_FOUND, {"error": f"not found: {container_path}"}

        if row["ty"] != ResourceType.CNT:
            return ResponseCode.BAD_REQUEST, {"error": "target must be a container (ty=3)"}

        if not self._check_access(row, tenant_id, role):
            return ResponseCode.FORBIDDEN, {"error": "access denied: not your resource"}

        cnt_ri = row["ri"]

        with self.db.transaction() as tx:
            # Count before delete
            count_row = tx.fetchone(
                "SELECT COUNT(*) AS cnt FROM resources WHERE pi=%s AND ty=%s",
                (cnt_ri, ResourceType.CIN),
            )
            deleted_count = count_row["cnt"] if count_row else 0

            # Bulk delete all CINs under this container
            tx.execute(
                "DELETE FROM resources WHERE pi=%s AND ty=%s",
                (cnt_ri, ResourceType.CIN),
            )

            # Re-count remaining CINs (handles race with concurrent inserts)
            remaining = tx.fetchone(
                "SELECT COUNT(*) AS cnt, COALESCE(SUM((attrs->>'cs')::int), 0) AS total_bytes "
                "FROM resources WHERE pi=%s AND ty=%s",
                (cnt_ri, ResourceType.CIN),
            )

            attrs = self._parse_attrs(row["attrs"])
            attrs["cni"] = remaining["cnt"] if remaining else 0
            attrs["cbs"] = remaining["total_bytes"] if remaining else 0
            attrs["ol"] = None
            attrs["la"] = None

            # If there are still CINs (from race), fix ol/la pointers
            if attrs["cni"] > 0:
                oldest = tx.fetchone(
                    "SELECT ri FROM resources WHERE pi=%s AND ty=%s ORDER BY ct ASC LIMIT 1",
                    (cnt_ri, ResourceType.CIN),
                )
                latest = tx.fetchone(
                    "SELECT ri FROM resources WHERE pi=%s AND ty=%s ORDER BY ct DESC LIMIT 1",
                    (cnt_ri, ResourceType.CIN),
                )
                attrs["ol"] = oldest["ri"] if oldest else None
                attrs["la"] = latest["ri"] if latest else None

            tx.execute(
                "UPDATE resources SET lt=%s, attrs=%s WHERE ri=%s",
                (self._now(), Json(attrs), cnt_ri),
            )

        return ResponseCode.OK, {
            "deleted_count": deleted_count,
            "container_path": container_path,
        }

    # ------------------------------------------------------------------
    # Container CIN management (transaction-aware)
    # ------------------------------------------------------------------

    def _update_container_on_cin_add_tx(self, tx, cnt_ri: str, cin_ri: str, cin_size: int):
        cnt = tx.fetchone("SELECT * FROM resources WHERE ri=%s", (cnt_ri,))
        if cnt is None:
            return
        attrs = self._parse_attrs(cnt["attrs"])
        cni = attrs.get("cni", 0) + 1
        cbs = attrs.get("cbs", 0) + cin_size
        attrs["cni"] = cni
        attrs["cbs"] = cbs
        attrs["la"] = cin_ri
        if attrs.get("ol") is None:
            attrs["ol"] = cin_ri

        # Enforce mni
        mni = attrs.get("mni", 200)
        if cni > mni:
            self._delete_oldest_cin_tx(tx, cnt_ri, attrs)

        tx.execute(
            "UPDATE resources SET lt=%s, attrs=%s WHERE ri=%s",
            (self._now(), Json(attrs), cnt_ri),
        )

    def _update_container_on_cin_delete_tx(self, tx, cnt_ri: str, cin_size: int):
        cnt = tx.fetchone("SELECT * FROM resources WHERE ri=%s", (cnt_ri,))
        if cnt is None:
            return
        attrs = self._parse_attrs(cnt["attrs"])
        attrs["cni"] = max(0, attrs.get("cni", 0) - 1)
        attrs["cbs"] = max(0, attrs.get("cbs", 0) - cin_size)

        # Update ol/la pointers
        oldest = tx.fetchone(
            "SELECT ri FROM resources WHERE pi=%s AND ty=%s ORDER BY ct ASC LIMIT 1",
            (cnt_ri, ResourceType.CIN),
        )
        latest = tx.fetchone(
            "SELECT ri FROM resources WHERE pi=%s AND ty=%s ORDER BY ct DESC LIMIT 1",
            (cnt_ri, ResourceType.CIN),
        )
        attrs["ol"] = oldest["ri"] if oldest else None
        attrs["la"] = latest["ri"] if latest else None

        tx.execute(
            "UPDATE resources SET lt=%s, attrs=%s WHERE ri=%s",
            (self._now(), Json(attrs), cnt_ri),
        )

    def _delete_oldest_cin_tx(self, tx, cnt_ri: str, cnt_attrs: dict):
        oldest = tx.fetchone(
            "SELECT ri, attrs FROM resources WHERE pi=%s AND ty=%s ORDER BY ct ASC LIMIT 1",
            (cnt_ri, ResourceType.CIN),
        )
        if oldest is None:
            return
        cin_attrs = self._parse_attrs(oldest["attrs"])
        cnt_attrs["cni"] = max(0, cnt_attrs.get("cni", 0) - 1)
        cnt_attrs["cbs"] = max(0, cnt_attrs.get("cbs", 0) - cin_attrs.get("cs", 0))
        tx.execute("DELETE FROM resources WHERE ri=%s", (oldest["ri"],))

        # Update ol pointer
        new_oldest = tx.fetchone(
            "SELECT ri FROM resources WHERE pi=%s AND ty=%s ORDER BY ct ASC LIMIT 1",
            (cnt_ri, ResourceType.CIN),
        )
        cnt_attrs["ol"] = new_oldest["ri"] if new_oldest else None

    # ------------------------------------------------------------------
    # Notifications
    # ------------------------------------------------------------------

    # Internal Operation code → oneM2M notificationEventType (TS-0001 §9.6.8):
    # net 1 = update of resource, 2 = delete of resource,
    # net 3 = create of direct child, 4 = delete of direct child.
    # _notify is invoked with the parent ri for child create/delete, and
    # with the resource's own ri for updates — hence this mapping.
    _OP_TO_NET = {Operation.CREATE: 3, Operation.UPDATE: 1, Operation.DELETE: 4}

    def _notify(self, target_ri: str, operation: int, resource: dict):
        if self._notification_cb is None:
            return
        net = self._OP_TO_NET.get(operation, operation)
        subs = self.db.fetchall(
            "SELECT s.*, r.path AS subscription_path "
            "FROM subscriptions s JOIN resources r ON r.ri=s.ri "
            "WHERE s.target_ri=%s", (target_ri,)
        )
        for sub in subs:
            enc_net = json.loads(sub["enc_net"]) if sub["enc_net"] else [1, 3, 4]
            # Accept the oneM2M net code; keep matching the raw operation
            # code too for subscriptions created before this mapping existed.
            if net not in enc_net and operation not in enc_net:
                continue
            nu_list = json.loads(sub["nu"]) if sub["nu"] else []
            wrapper = RESOURCE_WRAPPER.get(resource.get("ty"))
            representation = ({wrapper: resource} if wrapper
                              else resource)
            notification = {
                "m2m:sgn": {
                    "sur": sub.get("subscription_path") or sub["ri"],
                    "nev": {
                        "rep": representation,
                        "net": net,
                    },
                }
            }
            for uri in nu_list:
                try:
                    self._notification_cb(uri, notification)
                except Exception:
                    pass

    # ------------------------------------------------------------------
    # Helpers
    # ------------------------------------------------------------------

    @staticmethod
    def _parse_attrs(raw) -> dict:
        """Handle attrs that may be a dict (JSONB auto-conversion) or str (legacy)."""
        if isinstance(raw, dict):
            return raw
        if isinstance(raw, str):
            return json.loads(raw)
        return {}

    def _resolve(self, path: str) -> dict | None:
        path = path.rstrip("/")
        if not path.startswith("/"):
            path = "/" + path
        row = self.db.fetchone("SELECT * FROM resources WHERE path=%s", (path,))
        if row:
            return dict(row)
        # Try unstructured: path might be a resource ID
        row = self.db.fetchone("SELECT * FROM resources WHERE ri=%s", (path.split("/")[-1],))
        return dict(row) if row else None

    def _row_to_dict(self, row) -> dict:
        if row is None:
            return {}
        d = dict(row)
        attrs = self._parse_attrs(d.pop("attrs", {}))
        # Remove tenant_id from response (internal column)
        d.pop("tenant_id", None)
        lbl = d.get("lbl")
        if lbl:
            d["lbl"] = json.loads(lbl) if isinstance(lbl, str) else lbl
        acpi = d.get("acpi")
        if acpi:
            d["acpi"] = json.loads(acpi) if isinstance(acpi, str) else acpi
        d.update(attrs)
        return d

    def _extract_type_attrs(self, ty: int, resource: dict) -> dict:
        attrs = {}
        skip = UNIVERSAL_ATTRS | {"ty"}
        for k, v in resource.items():
            if k not in skip:
                attrs[k] = v
        return attrs

    def _build_resource_dict(self, ri, rn, ty, pi, ct, lt, et, lbl, acpi, path, type_attrs):
        d = {"ri": ri, "rn": rn, "ty": ty, "pi": pi, "ct": ct, "lt": lt, "path": path}
        if et:
            d["et"] = et
        if lbl:
            d["lbl"] = json.loads(lbl) if isinstance(lbl, str) else lbl
        if acpi:
            d["acpi"] = json.loads(acpi) if isinstance(acpi, str) else acpi
        d.update(type_attrs)
        return d

    @staticmethod
    def _gen_ri() -> str:
        return f"ri_{uuid.uuid4().hex[:10]}"

    @staticmethod
    def _now() -> str:
        return datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S")
