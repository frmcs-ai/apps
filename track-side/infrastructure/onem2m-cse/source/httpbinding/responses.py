"""Build oneM2M HTTP response envelopes (TS-0009)."""

from fastapi.responses import JSONResponse

STATUS_MAP = {
    2000: 200,
    2001: 201,
    2002: 200,
    2004: 200,
    4000: 400,
    4101: 401,
    4103: 403,
    4004: 404,
    4005: 405,
    4105: 409,
    5000: 500,
}


def build_response(rsc: int, body: dict | None, request_id: str) -> JSONResponse:
    http_status = STATUS_MAP.get(rsc, 500)
    headers = {
        "X-M2M-RSC": str(rsc),
        "X-M2M-RI": request_id,
    }
    return JSONResponse(
        content=body if body else {},
        status_code=http_status,
        headers=headers,
    )
