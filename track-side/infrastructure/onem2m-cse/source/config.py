import os

# CSE identity
CSE_ID = os.getenv("CSE_ID", "id-in")
CSE_NAME = os.getenv("CSE_NAME", "MMT-IoT-CSE")
CSE_TYPE = 1  # IN-CSE (Infrastructure Node)

# Gateway identity (unique per physical gateway)
GATEWAY_ID = os.getenv("GATEWAY_ID", "gw01")

# PostgreSQL connection
DB_HOST = os.getenv("DB_HOST", "127.0.0.1")
DB_PORT = int(os.getenv("DB_PORT", "5432"))
DB_NAME = os.getenv("DB_NAME", "onem2m_cse")
DB_USER = os.getenv("DB_USER", "onem2m")
DB_PASSWORD = os.getenv("DB_PASSWORD", "onem2m")
DB_MIN_CONN = int(os.getenv("DB_MIN_CONN", "2"))
DB_MAX_CONN = int(os.getenv("DB_MAX_CONN", "10"))

# Computed DSN — can also be overridden directly
DATABASE_URL = os.getenv(
    "DATABASE_URL",
    f"postgresql://{DB_USER}:{DB_PASSWORD}@{DB_HOST}:{DB_PORT}/{DB_NAME}",
)

# HTTP binding
# Production: m2m.makemytechnology.com (port 80/443 behind reverse proxy)
# Local dev:  0.0.0.0:8000
HTTP_HOST = os.getenv("HTTP_HOST", "0.0.0.0")
HTTP_PORT = int(os.getenv("HTTP_PORT", "8000"))

# Public base URL — used by gateway and external clients
# Production: https://m2m.makemytechnology.com
# Local dev:  http://localhost:8000
CSE_BASE_URL = os.getenv("CSE_BASE_URL", f"http://localhost:{HTTP_PORT}")

# Resource defaults
DEFAULT_MNI = 200
DEFAULT_MBS = 10240

# Bootstrap: legacy flag (no longer used — AEs register dynamically via gateway)
BOOTSTRAP_EXAMPLES = os.getenv("BOOTSTRAP_EXAMPLES", "false").lower() == "true"

# Authentication
JWT_SECRET = os.getenv("JWT_SECRET", "change-me-in-production")
JWT_EXPIRY_HOURS = int(os.getenv("JWT_EXPIRY_HOURS", "24"))
