#!/usr/bin/env bash
# Apply sql/0*.sql in order inside the postgres container, each exactly once.
# Applied versions are tracked in a schema_migrations table, so re-running is a
# no-op (four files don't justify a migration tool; the pattern is the same).
#
# Files live on the host, so we pipe their contents into the container's psql
# over stdin rather than referencing a path the container can't see.
set -euo pipefail

cd "$(dirname "$0")/.."

PSQL=(docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U flux -d flux)

# Bootstrap the ledger.
"${PSQL[@]}" -q -c "CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());"

applied_any=0
for f in sql/0*.sql; do
  version="$(basename "$f")"
  already="$("${PSQL[@]}" -tAc "SELECT 1 FROM schema_migrations WHERE version = '${version}'")"
  if [ "${already}" = "1" ]; then
    echo "skip  ${version} (already applied)"
    continue
  fi
  echo "apply ${version}"
  # ON_ERROR_STOP + set -e: a failed file aborts before it is recorded, so a
  # re-run retries it.
  "${PSQL[@]}" -q < "${f}"
  "${PSQL[@]}" -q -c "INSERT INTO schema_migrations (version) VALUES ('${version}')"
  applied_any=1
done

if [ "${applied_any}" -eq 0 ]; then
  echo "nothing to apply"
fi
