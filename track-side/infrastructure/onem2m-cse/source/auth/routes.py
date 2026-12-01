"""Auth API routes — login, logout, admin tenant/user/key management, utils."""

import csv
import io
import json

from fastapi import APIRouter, Request
from fastapi.responses import JSONResponse, StreamingResponse

from . import service
from .models import LoginRequest, TenantCreate, UserCreate, APIKeyCreate, PurgeRequest

auth_router = APIRouter(prefix="/auth", tags=["auth"])
admin_router = APIRouter(prefix="/admin", tags=["admin"])
utils_router = APIRouter(prefix="/api/utils", tags=["utils"])


# ---------------------------------------------------------------------------
# Helper: get DB from app state
# ---------------------------------------------------------------------------

def _db(request: Request):
    return request.app.state.db


def _auth(request: Request):
    return getattr(request.state, "auth", None)


def _require_admin(request: Request):
    """Check if the current user is an admin. Returns error response or None."""
    auth = _auth(request)
    if auth is None or auth.role != "admin":
        return JSONResponse(
            status_code=403,
            content={"error": "admin access required"},
        )
    return None


# ---------------------------------------------------------------------------
# Auth endpoints
# ---------------------------------------------------------------------------

@auth_router.post("/login")
async def login(request: Request, body: LoginRequest):
    """Authenticate with username + password, receive JWT token."""
    db = _db(request)
    user = service.authenticate_user(db, body.username, body.password)
    if user is None:
        return JSONResponse(status_code=401, content={"error": "invalid credentials"})

    token = service.create_token(
        user_id=user["id"],
        username=user["username"],
        tenant_id=user["tenant_id"],
        role=user["role"],
    )
    return {
        "token": token,
        "tenant_id": user["tenant_id"],
        "tenant_name": user["tenant_name"],
        "role": user["role"],
        "username": user["username"],
    }


@auth_router.get("/me")
async def me(request: Request):
    """Return current authenticated user info."""
    auth = _auth(request)
    if auth is None or auth.role == "anonymous":
        return JSONResponse(status_code=401, content={"error": "not authenticated"})

    result = {
        "tenant_id": auth.tenant_id,
        "user_id": auth.user_id,
        "username": auth.username,
        "role": auth.role,
    }

    # Enrich with tenant name
    if auth.tenant_id:
        tenant = service.get_tenant(_db(request), auth.tenant_id)
        if tenant:
            result["tenant_name"] = tenant["name"]

    return result


# ---------------------------------------------------------------------------
# Admin: Tenant management
# ---------------------------------------------------------------------------

@admin_router.post("/tenants")
async def create_tenant(request: Request, body: TenantCreate):
    """Create a new tenant (admin only)."""
    err = _require_admin(request)
    if err:
        return err

    db = _db(request)
    # Check for duplicate
    existing = service.get_tenant_by_name(db, body.name)
    if existing:
        return JSONResponse(status_code=409, content={"error": f"tenant '{body.name}' already exists"})

    tenant = service.create_tenant(db, body.name)
    return JSONResponse(status_code=201, content=tenant)


@admin_router.get("/tenants")
async def list_tenants(request: Request):
    """List all tenants (admin only)."""
    err = _require_admin(request)
    if err:
        return err
    tenants = service.list_tenants(_db(request))
    # Convert datetime to string for JSON serialization
    for t in tenants:
        if "created_at" in t and t["created_at"]:
            t["created_at"] = str(t["created_at"])
    return tenants


# ---------------------------------------------------------------------------
# Admin: User management
# ---------------------------------------------------------------------------

@admin_router.post("/users")
async def create_user(request: Request, body: UserCreate):
    """Create a new user (admin only)."""
    err = _require_admin(request)
    if err:
        return err

    db = _db(request)

    # Validate tenant exists
    tenant = service.get_tenant(db, body.tenant_id)
    if tenant is None:
        return JSONResponse(status_code=404, content={"error": f"tenant '{body.tenant_id}' not found"})

    # Validate role
    if body.role not in ("admin", "user"):
        return JSONResponse(status_code=400, content={"error": "role must be 'admin' or 'user'"})

    try:
        user = service.create_user(db, body.username, body.password, body.tenant_id, body.role)
    except Exception as e:
        if "unique" in str(e).lower() or "duplicate" in str(e).lower():
            return JSONResponse(status_code=409, content={"error": f"username '{body.username}' already exists"})
        raise

    return JSONResponse(status_code=201, content=user)


@admin_router.get("/users")
async def list_users(request: Request):
    """List all users (admin only)."""
    err = _require_admin(request)
    if err:
        return err
    users = service.list_users(_db(request))
    for u in users:
        if "created_at" in u and u["created_at"]:
            u["created_at"] = str(u["created_at"])
    return users


# ---------------------------------------------------------------------------
# Admin: API key management
# ---------------------------------------------------------------------------

@admin_router.post("/api-keys")
async def create_api_key(request: Request, body: APIKeyCreate):
    """Create a new API key for a tenant (admin only)."""
    err = _require_admin(request)
    if err:
        return err

    db = _db(request)

    # Validate tenant exists
    tenant = service.get_tenant(db, body.tenant_id)
    if tenant is None:
        return JSONResponse(status_code=404, content={"error": f"tenant '{body.tenant_id}' not found"})

    key = service.create_api_key(db, body.tenant_id, body.label)
    return JSONResponse(status_code=201, content=key)


@admin_router.get("/api-keys")
async def list_api_keys(request: Request):
    """List all API keys (admin only)."""
    err = _require_admin(request)
    if err:
        return err
    keys = service.list_api_keys(_db(request))
    for k in keys:
        if "created_at" in k and k["created_at"]:
            k["created_at"] = str(k["created_at"])
    return keys


@admin_router.delete("/api-keys/{key}")
async def revoke_api_key(request: Request, key: str):
    """Revoke an API key (admin only)."""
    err = _require_admin(request)
    if err:
        return err

    revoked = service.revoke_api_key(_db(request), key)
    if not revoked:
        return JSONResponse(status_code=404, content={"error": "API key not found"})
    return {"status": "revoked", "key": key}


# ---------------------------------------------------------------------------
# Utils: authenticated (admin + tenant user) utilities
# ---------------------------------------------------------------------------

def _require_authenticated(request: Request):
    """Return error response if user is not authenticated, else None."""
    auth = _auth(request)
    if auth is None or auth.role == "anonymous":
        return JSONResponse(status_code=401, content={"error": "authentication required"})
    return None


@utils_router.get("/applications")
async def list_applications(request: Request):
    """List AEs visible to the current user with container data counts.

    Admin sees all AEs; tenant user sees only their own.
    """
    err = _require_authenticated(request)
    if err:
        return err

    auth = _auth(request)
    db = _db(request)

    if auth.role == "admin":
        aes = db.fetchall(
            "SELECT ri, rn, path, tenant_id, ct, attrs FROM resources WHERE ty=2 ORDER BY ct"
        )
    else:
        aes = db.fetchall(
            "SELECT ri, rn, path, tenant_id, ct, attrs FROM resources "
            "WHERE ty=2 AND tenant_id=%s ORDER BY ct",
            (auth.tenant_id,),
        )

    result = []
    for ae in aes:
        # Find all data containers under this AE (supports both 1-level and 2-level nesting)
        containers = db.fetchall(
            "SELECT ri, rn, path, attrs FROM resources WHERE ty=3 AND ("
            "  pi=%s OR pi IN (SELECT ri FROM resources WHERE pi=%s AND ty=3)"
            ") ORDER BY path",
            (ae["ri"], ae["ri"]),
        )

        container_info = []
        total_cins = 0
        for cnt in containers:
            attrs = cnt["attrs"] if isinstance(cnt["attrs"], dict) else {}
            cni = attrs.get("cni", 0) or 0
            total_cins += cni
            container_info.append({
                "rn": cnt["rn"],
                "path": cnt["path"],
                "cni": cni,
                "cbs": attrs.get("cbs", 0) or 0,
            })

        result.append({
            "rn": ae["rn"],
            "path": ae["path"],
            "tenant_id": ae.get("tenant_id"),
            "container_count": len(container_info),
            "total_cins": total_cins,
            "containers": container_info,
        })

    return result


@utils_router.post("/purge-data")
async def purge_sensor_data(request: Request, body: PurgeRequest):
    """Purge CINs from one or more containers.

    Admin can purge any container; tenant user can only purge their own.
    """
    err = _require_authenticated(request)
    if err:
        return err

    auth = _auth(request)
    tree = request.app.state.tree

    results = []
    for path in body.container_paths:
        rsc, data = tree.purge_container_data(
            path,
            originator=auth.username or "utils",
            tenant_id=auth.tenant_id,
            role=auth.role,
        )
        results.append({"path": path, "rsc": rsc, "detail": data})

    return {"results": results}


@utils_router.get("/system-overview")
async def system_overview(request: Request):
    """Return resource counts grouped by type.

    Admin sees global counts; tenant sees own counts.
    """
    err = _require_authenticated(request)
    if err:
        return err

    auth = _auth(request)
    db = _db(request)

    if auth.role == "admin":
        counts = db.fetchall(
            "SELECT ty, COUNT(*) AS cnt FROM resources GROUP BY ty ORDER BY ty"
        )
        total = db.fetchone("SELECT COUNT(*) AS cnt FROM resources")
    else:
        counts = db.fetchall(
            "SELECT ty, COUNT(*) AS cnt FROM resources "
            "WHERE tenant_id=%s OR tenant_id IS NULL GROUP BY ty ORDER BY ty",
            (auth.tenant_id,),
        )
        total = db.fetchone(
            "SELECT COUNT(*) AS cnt FROM resources WHERE tenant_id=%s OR tenant_id IS NULL",
            (auth.tenant_id,),
        )

    type_names = {
        1: "ACP", 2: "AE", 3: "Container", 4: "CIN",
        5: "CSEBase", 9: "Group", 23: "Subscription",
    }

    return {
        "total_resources": total["cnt"] if total else 0,
        "by_type": [
            {"ty": c["ty"], "name": type_names.get(c["ty"], str(c["ty"])), "count": c["cnt"]}
            for c in counts
        ],
    }


@utils_router.get("/export-data")
async def export_sensor_data(request: Request, container_path: str, limit: int = 1000):
    """Export CINs from a container as CSV download."""
    err = _require_authenticated(request)
    if err:
        return err

    auth = _auth(request)
    tree = request.app.state.tree

    # Verify access to the container
    rsc, _data = tree.retrieve(
        container_path,
        originator=auth.username or "export",
        tenant_id=auth.tenant_id,
        role=auth.role,
    )
    if rsc != 2000:
        return JSONResponse(status_code=404, content={"error": "container not found or access denied"})

    db = _db(request)
    container_row = db.fetchone("SELECT ri FROM resources WHERE path=%s", (container_path,))
    if not container_row:
        return JSONResponse(status_code=404, content={"error": "container not found"})

    limit = min(max(limit, 1), 50000)
    cins = db.fetchall(
        "SELECT rn, ct, attrs FROM resources WHERE pi=%s AND ty=4 ORDER BY ct DESC LIMIT %s",
        (container_row["ri"], limit),
    )

    output = io.StringIO()
    writer = csv.writer(output)
    writer.writerow(["resource_name", "created_time", "content"])

    for cin in cins:
        attrs = cin["attrs"] if isinstance(cin["attrs"], dict) else {}
        con = attrs.get("con", "")
        writer.writerow([
            cin["rn"],
            cin["ct"],
            json.dumps(con) if isinstance(con, dict) else str(con),
        ])

    output.seek(0)
    container_name = container_path.rstrip("/").split("/")[-1]
    filename = f"{container_name}_export.csv"

    return StreamingResponse(
        iter([output.getvalue()]),
        media_type="text/csv",
        headers={"Content-Disposition": f'attachment; filename="{filename}"'},
    )
