"""oneM2M HTTP binding routes — catch-all CRUD handler (TS-0009).

Tenant context is extracted from request.state.auth (set by AuthMiddleware)
and passed to the resource tree for access control.
"""

from fastapi import APIRouter, Request
from .headers import parse_request_headers, extract_resource_type
from .responses import build_response
from onem2m.constants import RESOURCE_WRAPPER, ResponseCode

router = APIRouter()

_WRAPPER_TYPE = {wrapper: ty for ty, wrapper in RESOURCE_WRAPPER.items()}


def unwrap_resource(body: dict, header_ty: int | None = None) -> tuple[dict, int | None]:
    """Accept canonical oneM2M wrappers and the legacy flat JSON form.

    TS-0009 clients send ``{"m2m:ae": {...}}`` with the resource type in
    Content-Type.  Older MMT-IoT gateways send the attributes directly.
    Keeping both forms lets existing verticals continue to work while the
    CSE interoperates with standards-shaped clients such as frmcs-bridge.
    """
    if not isinstance(body, dict):
        raise ValueError("request body must be a JSON object")

    wrapped = [(key, value) for key, value in body.items()
               if key in _WRAPPER_TYPE]
    if not wrapped:
        return dict(body), header_ty or body.get("ty")
    if len(body) != 1 or len(wrapped) != 1:
        raise ValueError("a oneM2M wrapper must be the only top-level member")

    wrapper, resource = wrapped[0]
    if not isinstance(resource, dict):
        raise ValueError("%s must contain a JSON object" % wrapper)
    wrapper_ty = _WRAPPER_TYPE[wrapper]
    if header_ty is not None and int(header_ty) != wrapper_ty:
        raise ValueError("Content-Type ty=%s conflicts with %s (ty=%s)"
                         % (header_ty, wrapper, wrapper_ty))
    out = dict(resource)
    out["ty"] = wrapper_ty
    return out, wrapper_ty


def _filter_criteria(params) -> dict | None:
    """Extract oneM2M FilterCriteria from query parameters."""
    keys = {"fu", "ty", "lbl", "cra", "crb", "lim", "ofst", "lvl"}
    fc = {k: params[k] for k in keys if k in params}
    if not fc or fc.get("fu") != "1":
        return None
    return fc


def _tenant_context(request: Request) -> tuple[str | None, str]:
    """Extract tenant_id and role from the auth middleware context.

    Returns (tenant_id, role). Defaults to (None, "admin") when no
    auth middleware is present (e.g., internal calls).
    """
    auth = getattr(request.state, "auth", None)
    if auth is None:
        return None, "admin"
    return auth.tenant_id, auth.role


@router.api_route("/{resource_path:path}", methods=["GET", "POST", "PUT", "DELETE"])
async def onem2m_crud(request: Request, resource_path: str):
    # Root path: browsers get sent to the UI; API clients get CSE info
    if not resource_path or resource_path == "/":
        import config
        if "text/html" in request.headers.get("accept", ""):
            from fastapi.responses import RedirectResponse
            return RedirectResponse("/ui/login.html")
        return {
            "cse": config.CSE_NAME,
            "csi": f"/{config.CSE_ID}",
            "gateway_id": config.GATEWAY_ID,
            "ui": "/ui",
            "api": f"/{config.CSE_ID}",
        }

    tree = request.app.state.tree
    hdrs = parse_request_headers(request)
    path = "/" + resource_path.strip("/")
    tenant_id, role = _tenant_context(request)

    if request.method == "POST":
        # Anonymous users cannot create resources
        if role == "anonymous":
            return build_response(4101, {"error": "authentication required"}, hdrs.ri)

        raw = await request.json()
        try:
            body, ty = unwrap_resource(raw, extract_resource_type(request))
        except (TypeError, ValueError) as exc:
            return build_response(ResponseCode.BAD_REQUEST,
                                  {"error": str(exc)}, hdrs.ri)
        # Resource type: canonical wrapper or Content-Type, with the flat
        # body's historical ``ty`` member retained as a final fallback.
        ty = ty or body.get("ty")
        if ty is not None:
            body["ty"] = int(ty)
        rsc, result = tree.create(path, body, hdrs.origin,
                                  tenant_id=tenant_id, role=role)
        return build_response(rsc, result, hdrs.ri)

    if request.method == "GET":
        fc = _filter_criteria(request.query_params)
        rsc, result = tree.retrieve(path, hdrs.origin, fc,
                                    tenant_id=tenant_id, role=role)
        return build_response(rsc, result, hdrs.ri)

    if request.method == "PUT":
        if role == "anonymous":
            return build_response(4101, {"error": "authentication required"}, hdrs.ri)

        try:
            body, _ty = unwrap_resource(await request.json(), None)
        except (TypeError, ValueError) as exc:
            return build_response(ResponseCode.BAD_REQUEST,
                                  {"error": str(exc)}, hdrs.ri)
        rsc, result = tree.update(path, body, hdrs.origin,
                                  tenant_id=tenant_id, role=role)
        return build_response(rsc, result, hdrs.ri)

    if request.method == "DELETE":
        if role == "anonymous":
            return build_response(4101, {"error": "authentication required"}, hdrs.ri)

        rsc, result = tree.delete(path, hdrs.origin,
                                  tenant_id=tenant_id, role=role)
        return build_response(rsc, result, hdrs.ri)
