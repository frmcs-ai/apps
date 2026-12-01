"""
PostgreSQL database initialization helper.

Creates the onem2m_cse database and user if they don't exist.
Requires a PostgreSQL superuser connection (e.g., postgres).

Usage:
    python scripts/init_db.py
    python scripts/init_db.py --admin-user postgres --admin-password secret
    python scripts/init_db.py --db-host 192.168.1.100
"""

import argparse
import sys

import psycopg2
from psycopg2.extensions import ISOLATION_LEVEL_AUTOCOMMIT


def init_db(admin_user: str, admin_password: str, host: str, port: int,
            db_name: str, db_user: str, db_password: str):
    """Create the database and role for the oneM2M CSE."""

    # Connect as admin to the default 'postgres' database
    print(f"[init-db] Connecting to PostgreSQL at {host}:{port} as {admin_user}...")
    try:
        conn = psycopg2.connect(
            host=host, port=port,
            user=admin_user, password=admin_password,
            dbname="postgres",
        )
        conn.set_isolation_level(ISOLATION_LEVEL_AUTOCOMMIT)
        cur = conn.cursor()
    except psycopg2.OperationalError as e:
        print(f"[init-db] ERROR: Could not connect to PostgreSQL: {e}")
        sys.exit(1)

    # Create role (user)
    cur.execute("SELECT 1 FROM pg_roles WHERE rolname = %s", (db_user,))
    if cur.fetchone() is None:
        cur.execute(
            f"CREATE ROLE {db_user} WITH LOGIN PASSWORD %s",
            (db_password,),
        )
        print(f"[init-db] Created role: {db_user}")
    else:
        print(f"[init-db] Role already exists: {db_user}")

    # Create database
    cur.execute("SELECT 1 FROM pg_database WHERE datname = %s", (db_name,))
    if cur.fetchone() is None:
        cur.execute(f"CREATE DATABASE {db_name} OWNER {db_user}")
        print(f"[init-db] Created database: {db_name}")
    else:
        print(f"[init-db] Database already exists: {db_name}")

    # Grant privileges
    cur.execute(f"GRANT ALL PRIVILEGES ON DATABASE {db_name} TO {db_user}")
    print(f"[init-db] Granted privileges on {db_name} to {db_user}")

    cur.close()
    conn.close()

    dsn = f"postgresql://{db_user}:{db_password}@{host}:{port}/{db_name}"
    print(f"\n[init-db] Done! Connection string:")
    print(f"  DATABASE_URL={dsn}")
    print(f"\n[init-db] Start the CSE with:")
    print(f"  DATABASE_URL={dsn} python run.py")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Initialize PostgreSQL for oneM2M CSE")
    parser.add_argument("--admin-user", default="postgres",
                        help="PostgreSQL admin user (default: postgres)")
    parser.add_argument("--admin-password", default="",
                        help="PostgreSQL admin password")
    parser.add_argument("--db-host", default="127.0.0.1",
                        help="PostgreSQL host (default: 127.0.0.1)")
    parser.add_argument("--db-port", type=int, default=5432,
                        help="PostgreSQL port (default: 5432)")
    parser.add_argument("--db-name", default="onem2m_cse",
                        help="Database name (default: onem2m_cse)")
    parser.add_argument("--db-user", default="onem2m",
                        help="Application user (default: onem2m)")
    parser.add_argument("--db-password", default="onem2m",
                        help="Application password (default: onem2m)")
    args = parser.parse_args()

    init_db(
        args.admin_user, args.admin_password,
        args.db_host, args.db_port,
        args.db_name, args.db_user, args.db_password,
    )
