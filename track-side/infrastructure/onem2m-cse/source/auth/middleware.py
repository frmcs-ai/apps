"""FastAPI middleware for authentication.

Extracts identity from Authorization header (JWT token or API key) and
sets request.state.auth with the tenant context. Does NOT block requests —
individual routes decide what to do with anonymous users.
"""

from starlette.middleware.base import BaseHTTPMiddleware
from starlette.requests import Request

from .models import AuthContext
from . import service


# Paths that should be completely exempt from auth processing
# (Auth header is NOT read — always anonymous context)
_EXEMPT_PREFIXES = ("/ui/", "/ws")
_EXEMPT_EXACT = ("/", "/auth/login", "/docs", "/openapi.json")


class AuthMiddleware(BaseHTTPMiddleware):
    """Extract auth context from every request and store in request.state.auth."""

    def __init__(self, app, db):
        super().__init__(app)
        self.db = db

    async def dispatch(self, request: Request, call_next):
        # Default: anonymous
        auth = AuthContext()

        path = request.url.path

        # Skip auth processing for exempt paths (but still set anonymous context)
        is_exempt = path in _EXEMPT_EXACT or any(path.startswith(p) for p in _EXEMPT_PREFIXES)

        if not is_exempt:
            auth = self._extract_auth(request)

        request.state.auth = auth
        response = await call_next(request)
        return response

    def _extract_auth(self, request: Request) -> AuthContext:
        """Try to extract auth from Authorization header."""
        auth_header = request.headers.get("Authorization", "")

        if not auth_header.startswith("Bearer "):
            return AuthContext()

        token = auth_header[7:].strip()
        if not token:
            return AuthContext()

        # API key (starts with "mmt_")
        if token.startswith("mmt_"):
            result = service.authenticate_api_key(self.db, token)
            if result:
                return AuthContext(
                    tenant_id=result["tenant_id"],
                    role="gateway",
                )
            return AuthContext()

        # JWT token
        payload = service.decode_token(token)
        if payload:
            return AuthContext(
                tenant_id=payload.get("tenant_id"),
                user_id=payload.get("sub"),
                username=payload.get("username"),
                role=payload.get("role", "user"),
            )

        return AuthContext()
