"""PostgreSQL database layer for the oneM2M resource tree.

Uses psycopg2 with a ThreadedConnectionPool for safe multi-threaded access.
The attrs column is stored as JSONB for native JSON querying.
"""

import psycopg2
import psycopg2.pool
import psycopg2.extras
from contextlib import contextmanager


class _TxHelper:
    """Transaction-scoped database accessor — keeps all operations on one connection."""

    def __init__(self, conn):
        self._conn = conn

    def execute(self, sql: str, params: tuple = ()):
        with self._conn.cursor() as cur:
            cur.execute(sql, params)

    def fetchone(self, sql: str, params: tuple = ()) -> dict | None:
        with self._conn.cursor(cursor_factory=psycopg2.extras.RealDictCursor) as cur:
            cur.execute(sql, params)
            row = cur.fetchone()
            return dict(row) if row else None

    def fetchall(self, sql: str, params: tuple = ()) -> list[dict]:
        with self._conn.cursor(cursor_factory=psycopg2.extras.RealDictCursor) as cur:
            cur.execute(sql, params)
            return [dict(r) for r in cur.fetchall()]


class Database:
    """PostgreSQL-backed persistence with connection pooling."""

    def __init__(self, dsn: str, min_conn: int = 2, max_conn: int = 10):
        self._pool = psycopg2.pool.ThreadedConnectionPool(min_conn, max_conn, dsn)
        self._init_schema()

    # ------------------------------------------------------------------
    # Schema
    # ------------------------------------------------------------------

    def _init_schema(self):
        with self.connection() as conn:
            with conn.cursor() as cur:
                # --- Multi-tenancy tables (must come first — resources.tenant_id references tenants) ---
                cur.execute("""
                    CREATE TABLE IF NOT EXISTS tenants (
                        id          TEXT PRIMARY KEY,
                        name        TEXT NOT NULL UNIQUE,
                        created_at  TIMESTAMP DEFAULT NOW(),
                        active      BOOLEAN DEFAULT TRUE
                    );

                    CREATE TABLE IF NOT EXISTS users (
                        id          TEXT PRIMARY KEY,
                        tenant_id   TEXT NOT NULL REFERENCES tenants(id),
                        username    TEXT NOT NULL UNIQUE,
                        password    TEXT NOT NULL,
                        role        TEXT NOT NULL DEFAULT 'user',
                        created_at  TIMESTAMP DEFAULT NOW(),
                        active      BOOLEAN DEFAULT TRUE
                    );

                    CREATE TABLE IF NOT EXISTS api_keys (
                        key         TEXT PRIMARY KEY,
                        tenant_id   TEXT NOT NULL REFERENCES tenants(id),
                        label       TEXT,
                        created_at  TIMESTAMP DEFAULT NOW(),
                        active      BOOLEAN DEFAULT TRUE
                    );
                """)
                conn.commit()

                # --- oneM2M resource tables (without tenant_id initially for compat) ---
                cur.execute("""
                    CREATE TABLE IF NOT EXISTS resources (
                        ri      TEXT PRIMARY KEY,
                        rn      TEXT NOT NULL,
                        ty      INTEGER NOT NULL,
                        pi      TEXT,
                        ct      TEXT NOT NULL,
                        lt      TEXT NOT NULL,
                        et      TEXT,
                        lbl     TEXT,
                        acpi    TEXT,
                        path    TEXT NOT NULL UNIQUE,
                        attrs   JSONB NOT NULL DEFAULT '{}',
                        FOREIGN KEY (pi) REFERENCES resources(ri) ON DELETE CASCADE
                    );

                    CREATE INDEX IF NOT EXISTS idx_res_pi     ON resources(pi);
                    CREATE INDEX IF NOT EXISTS idx_res_ty     ON resources(ty);
                    CREATE INDEX IF NOT EXISTS idx_res_path   ON resources(path);
                    CREATE INDEX IF NOT EXISTS idx_res_pity   ON resources(pi, ty);
                    CREATE INDEX IF NOT EXISTS idx_res_ct     ON resources(ct);

                    CREATE TABLE IF NOT EXISTS subscriptions (
                        ri          TEXT PRIMARY KEY,
                        target_ri   TEXT NOT NULL,
                        nu          TEXT NOT NULL,
                        nct         INTEGER DEFAULT 1,
                        enc_net     TEXT,
                        creator     TEXT,
                        FOREIGN KEY (ri) REFERENCES resources(ri) ON DELETE CASCADE,
                        FOREIGN KEY (target_ri) REFERENCES resources(ri) ON DELETE CASCADE
                    );

                    CREATE INDEX IF NOT EXISTS idx_sub_target ON subscriptions(target_ri);

                    CREATE TABLE IF NOT EXISTS ws_subscriptions (
                        id          SERIAL PRIMARY KEY,
                        conn_id     TEXT NOT NULL,
                        sub_ri      TEXT NOT NULL,
                        target_path TEXT NOT NULL,
                        created_at  TIMESTAMP DEFAULT NOW(),
                        FOREIGN KEY (sub_ri) REFERENCES resources(ri) ON DELETE CASCADE
                    );

                    CREATE INDEX IF NOT EXISTS idx_wssub_conn ON ws_subscriptions(conn_id);

                    -- Store-and-forward queue for notifications that
                    -- failed first-time delivery. Drained by a
                    -- background worker with exponential backoff.
                    -- See httpbinding/notifier.py.
                    CREATE TABLE IF NOT EXISTS notifications_queue (
                        id            SERIAL PRIMARY KEY,
                        nu            TEXT NOT NULL,
                        body          JSONB NOT NULL,
                        attempts      INTEGER NOT NULL DEFAULT 0,
                        next_retry_at TIMESTAMP NOT NULL DEFAULT NOW(),
                        last_error    TEXT,
                        created_at    TIMESTAMP NOT NULL DEFAULT NOW()
                    );

                    CREATE INDEX IF NOT EXISTS idx_notq_next ON notifications_queue(next_retry_at);
                """)
                conn.commit()

                # --- Migration: add tenant_id column to existing resources table ---
                cur.execute("""
                    DO $$
                    BEGIN
                        IF NOT EXISTS (
                            SELECT 1 FROM information_schema.columns
                            WHERE table_name = 'resources' AND column_name = 'tenant_id'
                        ) THEN
                            ALTER TABLE resources ADD COLUMN tenant_id TEXT REFERENCES tenants(id);
                        END IF;
                    END $$;
                """)
                cur.execute("CREATE INDEX IF NOT EXISTS idx_res_tenant ON resources(tenant_id)")
            conn.commit()

    # ------------------------------------------------------------------
    # Connection helpers
    # ------------------------------------------------------------------

    @contextmanager
    def connection(self):
        """Get a raw connection from the pool (auto-returned on exit)."""
        conn = self._pool.getconn()
        try:
            yield conn
        finally:
            self._pool.putconn(conn)

    @contextmanager
    def transaction(self):
        """
        Yield a _TxHelper that batches all operations on a single connection.
        Auto-commits on success, rolls back on exception.
        """
        conn = self._pool.getconn()
        try:
            conn.autocommit = False
            helper = _TxHelper(conn)
            yield helper
            conn.commit()
        except Exception:
            conn.rollback()
            raise
        finally:
            self._pool.putconn(conn)

    # ------------------------------------------------------------------
    # Convenience methods (each call gets & returns its own connection)
    # ------------------------------------------------------------------

    def execute(self, sql: str, params: tuple = ()):
        """Execute a single statement and commit immediately."""
        with self.connection() as conn:
            with conn.cursor() as cur:
                cur.execute(sql, params)
            conn.commit()

    def fetchone(self, sql: str, params: tuple = ()) -> dict | None:
        """Execute a query and return the first row as a dict, or None."""
        with self.connection() as conn:
            with conn.cursor(cursor_factory=psycopg2.extras.RealDictCursor) as cur:
                cur.execute(sql, params)
                row = cur.fetchone()
                return dict(row) if row else None

    def fetchall(self, sql: str, params: tuple = ()) -> list[dict]:
        """Execute a query and return all rows as a list of dicts."""
        with self.connection() as conn:
            with conn.cursor(cursor_factory=psycopg2.extras.RealDictCursor) as cur:
                cur.execute(sql, params)
                return [dict(r) for r in cur.fetchall()]

    def commit(self):
        """No-op — kept for backward compatibility.

        With connection pooling, each execute() auto-commits.
        For multi-statement atomicity, use the transaction() context manager.
        """
        pass

    # ------------------------------------------------------------------
    # Lifecycle
    # ------------------------------------------------------------------

    def close(self):
        """Close all connections in the pool."""
        self._pool.closeall()
