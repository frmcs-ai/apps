"""Core authentication service — password hashing, JWT tokens, CRUD for tenants/users/keys."""

import secrets
import uuid
from datetime import datetime, timezone, timedelta

import bcrypt
import jwt

import config
from onem2m.db import Database


# ---------------------------------------------------------------------------
# Password hashing
# ---------------------------------------------------------------------------

def hash_password(password: str) -> str:
    """Hash a plaintext password with bcrypt."""
    return bcrypt.hashpw(password.encode("utf-8"), bcrypt.gensalt()).decode("utf-8")


def verify_password(password: str, hashed: str) -> bool:
    """Verify a plaintext password against a bcrypt hash."""
    return bcrypt.checkpw(password.encode("utf-8"), hashed.encode("utf-8"))


# ---------------------------------------------------------------------------
# JWT tokens
# ---------------------------------------------------------------------------

def create_token(user_id: str, username: str, tenant_id: str, role: str) -> str:
    """Create a JWT token for a logged-in user."""
    payload = {
        "sub": user_id,
        "username": username,
        "tenant_id": tenant_id,
        "role": role,
        "exp": datetime.now(timezone.utc) + timedelta(hours=config.JWT_EXPIRY_HOURS),
        "iat": datetime.now(timezone.utc),
    }
    return jwt.encode(payload, config.JWT_SECRET, algorithm="HS256")


def decode_token(token: str) -> dict | None:
    """Decode and validate a JWT token. Returns payload dict or None."""
    try:
        payload = jwt.decode(token, config.JWT_SECRET, algorithms=["HS256"])
        return payload
    except (jwt.ExpiredSignatureError, jwt.InvalidTokenError):
        return None


# ---------------------------------------------------------------------------
# Tenant CRUD
# ---------------------------------------------------------------------------

def create_tenant(db: Database, name: str) -> dict:
    """Create a new tenant. Returns {id, name}."""
    tenant_id = f"t_{uuid.uuid4().hex[:8]}"
    db.execute(
        "INSERT INTO tenants (id, name) VALUES (%s, %s)",
        (tenant_id, name),
    )
    return {"id": tenant_id, "name": name, "active": True}


def list_tenants(db: Database) -> list[dict]:
    """List all tenants."""
    return db.fetchall("SELECT id, name, active, created_at FROM tenants ORDER BY created_at")


def get_tenant(db: Database, tenant_id: str) -> dict | None:
    """Get a tenant by ID."""
    return db.fetchone("SELECT id, name, active FROM tenants WHERE id = %s", (tenant_id,))


def get_tenant_by_name(db: Database, name: str) -> dict | None:
    """Get a tenant by name."""
    return db.fetchone("SELECT id, name, active FROM tenants WHERE name = %s", (name,))


# ---------------------------------------------------------------------------
# User CRUD
# ---------------------------------------------------------------------------

def create_user(db: Database, username: str, password: str,
                tenant_id: str, role: str = "user") -> dict:
    """Create a new user. Returns user dict (without password)."""
    user_id = f"u_{uuid.uuid4().hex[:8]}"
    pw_hash = hash_password(password)
    db.execute(
        "INSERT INTO users (id, tenant_id, username, password, role) VALUES (%s, %s, %s, %s, %s)",
        (user_id, tenant_id, username, pw_hash, role),
    )
    return {"id": user_id, "username": username, "tenant_id": tenant_id, "role": role, "active": True}


def list_users(db: Database) -> list[dict]:
    """List all users (without passwords)."""
    return db.fetchall(
        "SELECT u.id, u.username, u.tenant_id, t.name AS tenant_name, u.role, u.active, u.created_at "
        "FROM users u JOIN tenants t ON u.tenant_id = t.id ORDER BY u.created_at"
    )


def authenticate_user(db: Database, username: str, password: str) -> dict | None:
    """Authenticate a user by username and password.

    Returns user dict (with tenant_name) on success, None on failure.
    """
    row = db.fetchone(
        "SELECT u.id, u.username, u.tenant_id, t.name AS tenant_name, u.password, u.role, u.active "
        "FROM users u JOIN tenants t ON u.tenant_id = t.id "
        "WHERE u.username = %s",
        (username,),
    )
    if row is None:
        return None
    if not row.get("active", True):
        return None
    if not verify_password(password, row["password"]):
        return None
    # Don't return the password hash
    return {
        "id": row["id"],
        "username": row["username"],
        "tenant_id": row["tenant_id"],
        "tenant_name": row["tenant_name"],
        "role": row["role"],
    }


# ---------------------------------------------------------------------------
# API key CRUD
# ---------------------------------------------------------------------------

def create_api_key(db: Database, tenant_id: str, label: str = "") -> dict:
    """Create a new API key for a tenant. Returns key dict."""
    key = f"mmt_{secrets.token_urlsafe(24)}"
    db.execute(
        "INSERT INTO api_keys (key, tenant_id, label) VALUES (%s, %s, %s)",
        (key, tenant_id, label),
    )
    tenant = get_tenant(db, tenant_id)
    return {
        "key": key,
        "tenant_id": tenant_id,
        "tenant_name": tenant["name"] if tenant else "",
        "label": label,
        "active": True,
    }


def list_api_keys(db: Database) -> list[dict]:
    """List all API keys."""
    return db.fetchall(
        "SELECT k.key, k.tenant_id, t.name AS tenant_name, k.label, k.active, k.created_at "
        "FROM api_keys k JOIN tenants t ON k.tenant_id = t.id ORDER BY k.created_at"
    )


def revoke_api_key(db: Database, key: str) -> bool:
    """Revoke (deactivate) an API key. Returns True if key existed."""
    row = db.fetchone("SELECT key FROM api_keys WHERE key = %s", (key,))
    if row is None:
        return False
    db.execute("UPDATE api_keys SET active = FALSE WHERE key = %s", (key,))
    return True


def authenticate_api_key(db: Database, key: str) -> dict | None:
    """Authenticate an API key.

    Returns {tenant_id, label} on success, None if invalid/inactive.
    """
    row = db.fetchone(
        "SELECT k.tenant_id, k.label, t.name AS tenant_name "
        "FROM api_keys k JOIN tenants t ON k.tenant_id = t.id "
        "WHERE k.key = %s AND k.active = TRUE",
        (key,),
    )
    return dict(row) if row else None
