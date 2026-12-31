#!/bin/sh

set -e

cd "$(dirname "$0")"
. ../util.sh
current_test=$(basename $(pwd))

TMP_DIR=$(mktemp -d)

docker compose up -d --quiet-pull
sleep 5

# No region is set here, so the backup container has to detect the region of the bucket.
logs=$(docker compose exec -T backup backup 2>&1)
echo "$logs"
if echo "$logs" | grep -q "Could not look up the region"; then
  fail "Could not look up the region of the bucket."
fi

sleep 5

expect_running_containers "3"

docker compose exec -T storage mcli cat local/backup/test-hostnametoken.tar.gz > "$TMP_DIR/backup.tar.gz"
tar -xzf "$TMP_DIR/backup.tar.gz" -C "$TMP_DIR"
test -f "$TMP_DIR/backup/app_data/offen.db"

pass "Found relevant files in untared remote backups."

# Create a backup that is 14 days old through the replication API.
old_date=$(date -u -d "14 days ago" +%Y-%m-%dT%H:%M:%SZ)
docker compose exec -T -e OLD_DATE="$old_date" storage sh -c 'curl -fsS -o /dev/null \
  --aws-sigv4 "aws:amz:eu-central-1:s3" \
  --user "$MINIO_ROOT_USER:$MINIO_ROOT_PASSWORD" \
  -H "x-amz-content-sha256: UNSIGNED-PAYLOAD" \
  -H "X-Minio-Source-Replication-Request: true" \
  -H "X-Minio-Source-Mtime: $OLD_DATE" \
  -X PUT --data old-backup \
  http://127.0.0.1:9000/backup/test-hostnametoken-old.tar.gz'

docker compose exec -T storage mcli ls --json local/backup/test-hostnametoken-old.tar.gz | grep -q "$old_date"

# The second part of this test checks if backups get deleted when the retention
# is set to 0 days (which it should not as it would mean all backups get deleted)
BACKUP_RETENTION_DAYS="0" docker compose up -d
sleep 5

docker compose exec -T backup backup

docker compose exec -T storage mcli stat local/backup/test-hostnametoken.tar.gz > /dev/null
docker compose exec -T storage mcli stat local/backup/test-hostnametoken-old.tar.gz > /dev/null

pass "Remote backups have not been deleted."

# The third part of this test checks if old backups get deleted when the retention
# is set to 7 days (which it should)

BACKUP_RETENTION_DAYS="7" docker compose up -d
sleep 5

info "Create second backup and prune"
docker compose exec -T backup backup

objects=$(docker compose exec -T storage mcli ls --json local/backup/)
if [ "$(echo "$objects" | jq -r '.key')" != "test-hostnametoken.tar.gz" ]; then
  echo "$objects"
  fail "Old remote backup was not pruned or new one is missing."
fi

pass "Old remote backup has been pruned, new one is still present."
rm -rf "$TMP_DIR"
