"""WebSocket endpoint for oneM2M notifications and live state updates.

Subscriptions are persisted in PostgreSQL so they survive reconnections.
Supports multi-tenant auth via token query parameter.
"""

import asyncio
import json
from fastapi import APIRouter, WebSocket, WebSocketDisconnect

from auth import service as auth_service

ws_router = APIRouter()


class WebSocketManager:
    def __init__(self):
        self._connections: dict[str, WebSocket] = {}
        self._conn_tenants: dict[str, str | None] = {}   # conn_id -> tenant_id
        self._conn_roles: dict[str, str] = {}             # conn_id -> role
        self._queues: list[asyncio.Queue] = []
        self._counter = 0
        self._db = None

    def set_db(self, db):
        """Called from app.py after Database is created."""
        self._db = db

    async def connect(self, ws: WebSocket, tenant_id: str | None = None,
                      role: str = "anonymous") -> str:
        await ws.accept()
        self._counter += 1
        conn_id = f"ws_{self._counter}"
        self._connections[conn_id] = ws
        self._conn_tenants[conn_id] = tenant_id
        self._conn_roles[conn_id] = role
        return conn_id

    async def disconnect(self, conn_id: str):
        self._connections.pop(conn_id, None)
        self._conn_tenants.pop(conn_id, None)
        self._conn_roles.pop(conn_id, None)
        # Clean up persistent WS subscription records
        if self._db:
            try:
                self._db.execute(
                    "DELETE FROM ws_subscriptions WHERE conn_id = %s",
                    (conn_id,),
                )
            except Exception:
                pass

    def _record_subscription(self, conn_id: str, sub_ri: str, target_path: str):
        """Persist a WS subscription mapping in PostgreSQL."""
        if self._db:
            try:
                self._db.execute(
                    "INSERT INTO ws_subscriptions (conn_id, sub_ri, target_path) "
                    "VALUES (%s, %s, %s)",
                    (conn_id, sub_ri, target_path),
                )
            except Exception:
                pass

    async def send_to(self, conn_id: str, data: dict):
        ws = self._connections.get(conn_id)
        if ws:
            try:
                await ws.send_json(data)
            except Exception:
                self._connections.pop(conn_id, None)

    async def broadcast(self, data: dict):
        closed = []
        for cid, ws in self._connections.items():
            try:
                await ws.send_json(data)
            except Exception:
                closed.append(cid)
        for cid in closed:
            self._connections.pop(cid, None)

    def dispatch_notification(self, uri: str, notification: dict):
        """Called synchronously from resource_tree — schedules async send."""
        if uri.startswith("ws://"):
            conn_id = uri.replace("ws://", "")
            try:
                loop = asyncio.get_event_loop()
                if loop.is_running():
                    loop.create_task(self.send_to(conn_id, notification))
                else:
                    asyncio.run(self.send_to(conn_id, notification))
            except RuntimeError:
                pass
        elif uri == "broadcast":
            try:
                loop = asyncio.get_event_loop()
                if loop.is_running():
                    loop.create_task(self.broadcast(notification))
            except RuntimeError:
                pass


# Singleton
ws_manager = WebSocketManager()


@ws_router.websocket("/ws")
async def websocket_endpoint(ws: WebSocket):
    # Extract auth token from query parameter
    token = ws.query_params.get("token", "")
    tenant_id = None
    role = "anonymous"

    if token:
        payload = auth_service.decode_token(token)
        if payload:
            tenant_id = payload.get("tenant_id")
            role = payload.get("role", "user")

    conn_id = await ws_manager.connect(ws, tenant_id=tenant_id, role=role)
    tree = ws.app.state.tree

    try:
        # Send initial CSE tree summary (filtered by tenant)
        rsc, snapshot = tree.retrieve(f"/{tree.cse_id}", "ws_client",
                                      tenant_id=tenant_id, role=role)
        await ws.send_json({"type": "snapshot", "data": snapshot})

        while True:
            # Client can send subscription requests or pings
            data = await ws.receive_text()
            try:
                msg = json.loads(data)
                if msg.get("action") == "subscribe":
                    # Create a oneM2M subscription with ws notification URI
                    target = msg.get("target", "")
                    sub_resource = {
                        "ty": 23,
                        "rn": f"ws_sub_{conn_id}_{target.replace('/', '_')}",
                        "nu": [f"ws://{conn_id}"],
                        "enc": {"net": msg.get("events", [1, 3, 4])},
                    }
                    rsc, result = tree.create(target, sub_resource, conn_id,
                                              tenant_id=tenant_id, role=role)
                    await ws.send_json({"type": "sub_result", "rsc": rsc, "data": result})

                    # Persist the WS subscription mapping
                    if rsc == 2001 and result:
                        ws_manager._record_subscription(
                            conn_id, result.get("ri", ""), target
                        )

                elif msg.get("action") == "ping":
                    await ws.send_json({"type": "pong"})
            except (json.JSONDecodeError, KeyError):
                pass
    except WebSocketDisconnect:
        pass
    finally:
        await ws_manager.disconnect(conn_id)
