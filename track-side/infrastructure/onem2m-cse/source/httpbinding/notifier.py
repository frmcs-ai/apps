"""Compound subscription-notification dispatcher.

The CSE has a single notification callback (set via
``ResourceTree.set_notification_callback``). This module owns that callback
and routes each ``nu`` URI to the right transport:

  - ``ws://<conn-id>``       → WebSocketManager (already wired)
  - ``broadcast``            → WebSocketManager broadcast
  - ``http://`` / ``https://`` → HTTP POST to the URI, with store-and-forward
                                  retry on failure (TS-0001 §7.5.5
                                  ``notificationStoreAndForward``)

Store-and-forward queues failed deliveries in the ``notifications_queue``
table (see ``onem2m/db.py``). A background asyncio worker drains the queue
with exponential backoff (5s, 15s, 45s, … up to 1h, capped). Deliveries
that exceed ``MAX_ATTEMPTS`` are dropped with a final log line.

References:
  - oneM2M TS-0001 §7.5 — subscription / notification.
  - TS-0001 §7.5.5 — Notification storing & forwarding.
  - TS-0009 §6.4   — HTTP binding for notifications (POST body with
                      ``m2m:sgn`` wrapper).
"""

from __future__ import annotations

import asyncio
import json
import logging
import urllib.error
import urllib.request
from datetime import datetime, timedelta, timezone
from typing import Any


def _utcnow() -> datetime:
    """Timezone-aware UTC 'now' — replaces deprecated _utcnow()."""
    return datetime.now(timezone.utc).replace(tzinfo=None)

from psycopg2.extras import Json

log = logging.getLogger("mmt-iot.notifier")

# Retry policy.
MAX_ATTEMPTS = 8                  # ~ 5+15+45+135+405+1215+3600+3600 s of attempts
RETRY_BASE_S = 5
RETRY_MAX_S = 3600                # cap per-step retry at 1 h
WORKER_TICK_S = 5                 # how often the drain worker wakes
HTTP_TIMEOUT_S = 5                # per-attempt POST timeout


class CompoundNotifier:
    """Dispatches notifications to the right transport based on URI scheme.

    Construct one per CSE and pass ``dispatch`` to
    ``ResourceTree.set_notification_callback``.
    """

    def __init__(self, ws_manager, db, *, enable_http: bool = True,
                 store_and_forward: bool = True):
        self._ws = ws_manager
        self._db = db
        self._enable_http = enable_http
        self._sf = store_and_forward
        self._worker_task: asyncio.Task | None = None
        self._shutdown = asyncio.Event()

    # ------------------------------------------------------------------
    # Synchronous entry point (called from ResourceTree._notify).
    # ------------------------------------------------------------------

    def dispatch(self, uri: str, notification: dict[str, Any]) -> None:
        try:
            if uri.startswith("ws://") or uri == "broadcast":
                self._ws.dispatch_notification(uri, notification)
                return
            if self._enable_http and (uri.startswith("http://") or uri.startswith("https://")):
                self._dispatch_http(uri, notification)
                return
            log.debug("notifier: unsupported uri scheme: %s", uri)
        except Exception as e:
            log.warning("notifier: dispatch failed uri=%s: %s", uri, e)

    # ------------------------------------------------------------------
    # HTTP transport.
    # ------------------------------------------------------------------

    def _dispatch_http(self, uri: str, notification: dict[str, Any]) -> None:
        ok, err = _http_post(uri, notification)
        if ok:
            return
        if not self._sf:
            log.info("notifier: http POST %s failed (no S&F): %s", uri, err)
            return
        self._enqueue(uri, notification, err)

    def _enqueue(self, uri: str, body: dict[str, Any], last_error: str) -> None:
        try:
            self._db.execute(
                "INSERT INTO notifications_queue (nu, body, attempts, next_retry_at, last_error) "
                "VALUES (%s, %s, %s, %s, %s)",
                (uri, Json(body), 1, _utcnow() + timedelta(seconds=RETRY_BASE_S), last_error),
            )
        except Exception as e:
            log.error("notifier: failed to enqueue (uri=%s): %s", uri, e)

    # ------------------------------------------------------------------
    # Background drain worker.
    # ------------------------------------------------------------------

    def start_worker(self) -> None:
        """Launch the S&F drain coroutine inside the running event loop."""
        if not self._sf:
            return
        try:
            loop = asyncio.get_event_loop()
        except RuntimeError:
            log.warning("notifier: no running loop — S&F worker not started")
            return
        if self._worker_task is not None and not self._worker_task.done():
            return
        self._worker_task = loop.create_task(self._drain_loop())

    async def stop_worker(self) -> None:
        self._shutdown.set()
        if self._worker_task is not None:
            try:
                await asyncio.wait_for(self._worker_task, timeout=2.0)
            except asyncio.TimeoutError:
                self._worker_task.cancel()

    async def _drain_loop(self) -> None:
        log.info("notifier: S&F worker started (tick=%ds, max_attempts=%d)",
                 WORKER_TICK_S, MAX_ATTEMPTS)
        while not self._shutdown.is_set():
            try:
                self._drain_once()
            except Exception as e:
                log.error("notifier: drain error: %s", e)
            try:
                await asyncio.wait_for(self._shutdown.wait(), timeout=WORKER_TICK_S)
            except asyncio.TimeoutError:
                pass
        log.info("notifier: S&F worker stopped")

    def _drain_once(self) -> None:
        # Pull a batch of due rows. Run delivery + bookkeeping in the
        # worker thread (urllib.request is blocking) — psycopg2 calls
        # release the GIL during socket I/O so this is fine.
        rows = self._db.fetchall(
            "SELECT id, nu, body, attempts FROM notifications_queue "
            "WHERE next_retry_at <= NOW() ORDER BY next_retry_at ASC LIMIT 50"
        )
        for row in rows:
            ok, err = _http_post(row["nu"], _coerce_body(row["body"]))
            if ok:
                self._db.execute("DELETE FROM notifications_queue WHERE id=%s", (row["id"],))
                continue
            new_attempts = row["attempts"] + 1
            if new_attempts >= MAX_ATTEMPTS:
                log.warning("notifier: giving up uri=%s after %d attempts (last=%s)",
                            row["nu"], new_attempts, err)
                self._db.execute("DELETE FROM notifications_queue WHERE id=%s", (row["id"],))
                continue
            delay = min(RETRY_BASE_S * (3 ** (new_attempts - 1)), RETRY_MAX_S)
            self._db.execute(
                "UPDATE notifications_queue SET attempts=%s, next_retry_at=%s, last_error=%s WHERE id=%s",
                (new_attempts, _utcnow() + timedelta(seconds=delay), err, row["id"]),
            )


# ────────────────────────────────────────────────────────────────────────
# HTTP transport helper (module-level so it's easily testable).
# ────────────────────────────────────────────────────────────────────────

def _http_post(uri: str, notification: dict[str, Any]) -> tuple[bool, str]:
    """POST a notification body to uri. Returns (success, error-or-empty).

    Uses urllib.request (stdlib) so the CSE keeps no extra dependency.
    A 2xx response is treated as success regardless of body shape; the
    receiver is not expected to echo anything by TS-0001.
    """
    try:
        data = json.dumps(notification).encode("utf-8")
        req = urllib.request.Request(
            uri,
            data=data,
            method="POST",
            headers={
                "Content-Type": "application/json",
                "X-M2M-RVI": "3",
            },
        )
        with urllib.request.urlopen(req, timeout=HTTP_TIMEOUT_S) as resp:
            code = resp.getcode()
            if 200 <= code < 300:
                return True, ""
            return False, f"HTTP {code}"
    except urllib.error.HTTPError as e:
        return False, f"HTTP {e.code}: {e.reason}"
    except urllib.error.URLError as e:
        return False, f"URL error: {e.reason}"
    except Exception as e:  # noqa: BLE001  — must not propagate; the queue handles retries
        return False, f"{type(e).__name__}: {e}"


def _coerce_body(raw: Any) -> dict:
    """Body column may come back as a dict (JSONB) or str (legacy)."""
    if isinstance(raw, dict):
        return raw
    if isinstance(raw, str):
        return json.loads(raw)
    return {}
