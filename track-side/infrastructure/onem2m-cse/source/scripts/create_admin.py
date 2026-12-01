"""
Create the admin tenant and admin user for the MMT IoT CSE.

Run this once after starting the CSE for the first time.

Usage:
    python scripts/create_admin.py
    python scripts/create_admin.py --username admin --password admin123
    python scripts/create_admin.py --username admin --password secret --tenant "MMT Admin"
"""

import argparse
import sys
import os

# Add parent directory to path so we can import project modules
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import config
from onem2m.db import Database
from auth import service as auth_service


def create_admin(db: Database, username: str, password: str, tenant_name: str):
    """Create admin tenant, user, and optionally an API key."""

    print(f"[create-admin] Creating admin tenant: '{tenant_name}'")

    # Check if tenant already exists
    existing = auth_service.get_tenant_by_name(db, tenant_name)
    if existing:
        tenant = existing
        print(f"[create-admin] Tenant already exists: {tenant['id']}")
    else:
        tenant = auth_service.create_tenant(db, tenant_name)
        print(f"[create-admin] Tenant created: {tenant['id']}")

    # Check if user already exists
    existing_users = db.fetchall(
        "SELECT id, username FROM users WHERE username = %s", (username,)
    )
    if existing_users:
        print(f"[create-admin] User '{username}' already exists (id={existing_users[0]['id']})")
        print(f"[create-admin] Skipping user creation.")
    else:
        user = auth_service.create_user(db, username, password, tenant["id"], role="admin")
        print(f"[create-admin] Admin user created: {user['id']}")

    # Create a default API key for testing
    api_key = auth_service.create_api_key(db, tenant["id"], label="Admin default key")
    print(f"[create-admin] API key created: {api_key['key']}")

    print()
    print("=" * 60)
    print("  Admin Setup Complete!")
    print("=" * 60)
    print()
    print(f"  Tenant:    {tenant_name} (id: {tenant['id']})")
    print(f"  Username:  {username}")
    print(f"  Password:  {'*' * len(password)}")
    print(f"  Role:      admin")
    print(f"  API Key:   {api_key['key']}")
    print()
    print(f"  Login at:  {config.CSE_BASE_URL}/ui/login.html")
    print()
    print("  To create more tenants and users, use the admin API:")
    print(f"    POST /auth/login  {{\"username\":\"{username}\",\"password\":\"...\"}}")
    print(f"    POST /admin/tenants  {{\"name\":\"FarmCo\"}}")
    print(f"    POST /admin/users  {{\"username\":\"john\",\"password\":\"...\",\"tenant_id\":\"t_xxxx\"}}")
    print(f"    POST /admin/api-keys  {{\"tenant_id\":\"t_xxxx\",\"label\":\"RPi Gateway gw01\"}}")
    print()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Create admin tenant and user for MMT IoT CSE")
    parser.add_argument("--username", default="admin",
                        help="Admin username (default: admin)")
    parser.add_argument("--password", default="admin123",
                        help="Admin password (default: admin123)")
    parser.add_argument("--tenant", default="MMT Admin",
                        help="Admin tenant name (default: 'MMT Admin')")
    args = parser.parse_args()

    if args.password == "admin123":
        print("[create-admin] WARNING: Using default password 'admin123' — change in production!")
        print()

    print(f"[create-admin] Connecting to PostgreSQL: {config.DATABASE_URL}")
    try:
        db = Database(config.DATABASE_URL, min_conn=1, max_conn=2)
    except Exception as e:
        print(f"[create-admin] ERROR: Cannot connect to database: {e}")
        print(f"[create-admin] Make sure PostgreSQL is running and the database exists.")
        print(f"[create-admin] Run 'python scripts/init_db.py' first if needed.")
        sys.exit(1)

    try:
        create_admin(db, args.username, args.password, args.tenant)
    finally:
        db.close()
