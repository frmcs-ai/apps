# Railway oneM2M CSE

This directory makes the MMT-IoT oneM2M Common Services Entity a pinned
trackside infrastructure dependency of the Railway application estate.

- `source/` is the exact `mmt-iot` Git revision used by the build.
- `compose.yaml` builds that source and runs it with PostgreSQL.
- `bootstrap.py` creates the canonical Railway AE/container hierarchy.
- `railway-rules.json` maps a point-machine CIN to the real trackside
  Advisory Messaging application through `frmcs-bridge`.

The normal `deploy/aws/apps-bench.sh` workflow owns the complete lifecycle:
build, start, credentials, bootstrap, bridge wiring, evidence and teardown.
No API key is stored in Git; each fresh estate generates an ephemeral key.

For an isolated development start:

```bash
docker compose -f compose.yaml up -d --build
docker compose -f compose.yaml exec -T cse \
  python scripts/create_admin.py --username frmcs-bench \
  --password local-only --tenant FRMCS-Railway
```

Use the emitted API key with `bootstrap.py --token ...`. Stop the isolated
stack with `docker compose -f compose.yaml down --volumes`.

