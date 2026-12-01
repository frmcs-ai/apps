"""Pydantic models for authentication and tenant management."""

from pydantic import BaseModel, Field


class TenantCreate(BaseModel):
    name: str = Field(..., min_length=1, max_length=100)


class TenantResponse(BaseModel):
    id: str
    name: str
    active: bool = True


class UserCreate(BaseModel):
    username: str = Field(..., min_length=3, max_length=50)
    password: str = Field(..., min_length=6)
    tenant_id: str
    role: str = "user"  # "admin" or "user"


class UserResponse(BaseModel):
    id: str
    username: str
    tenant_id: str
    tenant_name: str = ""
    role: str
    active: bool = True


class LoginRequest(BaseModel):
    username: str
    password: str


class LoginResponse(BaseModel):
    token: str
    tenant_id: str
    tenant_name: str
    role: str
    username: str


class APIKeyCreate(BaseModel):
    tenant_id: str
    label: str = ""


class APIKeyResponse(BaseModel):
    key: str
    tenant_id: str
    tenant_name: str = ""
    label: str
    active: bool = True


class PurgeRequest(BaseModel):
    """Request body for bulk CIN purge."""
    container_paths: list[str] = Field(..., min_length=1)


class AuthContext(BaseModel):
    """Represents the authenticated identity extracted by middleware."""
    tenant_id: str | None = None
    user_id: str | None = None
    username: str | None = None
    role: str = "anonymous"  # "admin", "user", "gateway", "anonymous"
