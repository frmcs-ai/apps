"""FastAPI application factory for the oneM2M CSE."""

import os
from fastapi import FastAPI
from fastapi.staticfiles import StaticFiles
from fastapi.middleware.cors import CORSMiddleware

from onem2m.db import Database
from onem2m.resource_tree import ResourceTree
from httpbinding.routes import router
from httpbinding.websocket_handler import ws_router, ws_manager
from httpbinding.notifier import CompoundNotifier
from ae.bootstrap import bootstrap
from auth.middleware import AuthMiddleware
from auth.routes import auth_router, admin_router, utils_router
import config


def create_app() -> FastAPI:
    app = FastAPI(title="oneM2M CSE — MakeMyTechnology (MMT) IoT Gateway")

    # Core CSE — PostgreSQL-backed
    db = Database(
        config.DATABASE_URL,
        min_conn=config.DB_MIN_CONN,
        max_conn=config.DB_MAX_CONN,
    )
    tree = ResourceTree(db, config.CSE_ID, config.CSE_NAME,
                        poa=[f"http://{config.HTTP_HOST}:{config.HTTP_PORT}"])

    # Compound notifier routes subscription notifications to the right
    # transport based on the nu URI scheme: ws:// → WebSocket manager,
    # http(s):// → outbound POST with store-and-forward retry.
    notifier = CompoundNotifier(ws_manager, db,
                                enable_http=True,
                                store_and_forward=True)
    tree.set_notification_callback(notifier.dispatch)

    # Give WebSocket manager access to DB for persistent subscriptions
    ws_manager.set_db(db)

    app.state.tree = tree
    app.state.db = db
    app.state.ws_manager = ws_manager
    app.state.notifier = notifier

    # Middleware — order matters: CORS outermost, then auth
    app.add_middleware(AuthMiddleware, db=db)
    app.add_middleware(
        CORSMiddleware,
        allow_origins=["*"],
        allow_methods=["*"],
        allow_headers=["*"],
    )

    # Auth routes (login, admin management)
    app.include_router(auth_router)
    app.include_router(admin_router)

    # Utils routes (must be before oneM2M catch-all)
    app.include_router(utils_router)

    # Mount WebSocket and oneM2M routes
    app.include_router(ws_router)

    # Serve UI static files
    ui_dir = os.path.join(os.path.dirname(__file__), "..", "ui")
    if os.path.isdir(ui_dir):
        app.mount("/ui", StaticFiles(directory=ui_dir, html=True), name="ui")

    # Serve layout JSON files (farm maps, sensor positions)
    layouts_dir = os.path.join(os.path.dirname(__file__), "..", "layouts")
    if os.path.isdir(layouts_dir):
        app.mount("/layouts", StaticFiles(directory=layouts_dir), name="layouts")

    # Serve vertical manifests + READMEs (manifest-driven dashboards fetch these)
    verticals_dir = os.path.join(os.path.dirname(__file__), "..", "verticals")
    if os.path.isdir(verticals_dir):
        app.mount("/verticals", StaticFiles(directory=verticals_dir), name="verticals")

    # oneM2M CRUD routes (catch-all — handles / and all resource paths)
    app.include_router(router)

    @app.on_event("startup")
    def startup():
        bootstrap(tree)
        # Drain the notifications_queue on a background coroutine.
        notifier.start_worker()

    @app.on_event("shutdown")
    async def shutdown():
        await notifier.stop_worker()
        db.close()

    return app
