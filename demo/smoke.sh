#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
: "${HUB_IMAGE:?Set HUB_IMAGE to the candidate image tag}"
export HUB_TOKEN=hub-smoke-token
export HUB_HTTP_PORT=${HUB_HTTP_PORT:-18080}
export HUB_API_PORT=${HUB_API_PORT:-18081}
export HUB_KAFKA_PORT=${HUB_KAFKA_PORT:-39092}

project="hub-smoke-$$-$RANDOM"
compose=(docker compose -p "$project" -f compose.yaml)
cleanup() {
    local status=$?
    if (( status != 0 )); then
        "${compose[@]}" ps -a >&2 || true
        "${compose[@]}" logs --tail=100 >&2 || true
    fi
    "${compose[@]}" down -v >&2 || true
}
trap cleanup EXIT

api="http://127.0.0.1:$HUB_HTTP_PORT/api"
request() {
    curl --noproxy '*' --fail --silent --show-error --max-time 45 \
        -H "token: $HUB_TOKEN" "$@"
}

wait_for_demo_start() {
    local container_id exit_code
    # A recreated demo-start can exit before Compose's wait finds it.
    container_id=$("${compose[@]}" ps --all --quiet demo-start)
    exit_code=$(docker wait "$container_id")
    if [[ "$exit_code" != 0 ]]; then
        echo "demo-start exited with code $exit_code" >&2
        return 1
    fi
}

"${compose[@]}" up -d --no-build
wait_for_demo_start
request "http://127.0.0.1:$HUB_HTTP_PORT/" | grep -q 'type="module"'
test "$(curl --noproxy '*' --silent --output /dev/null --write-out '%{http_code}' "$api/token-check")" = 401
request "$api/token-check" | grep -q 'Authentication successful'
request "$api/projects/demo" | python3 -c 'import json,sys; assert json.load(sys.stdin)["status"] == "running"'

for attempt in {1..30}; do
    logs=$("${compose[@]}" logs --no-log-prefix hub)
    if [ "$(grep -c '\[Print Output\]' <<< "$logs" || true)" -ge 6 ]; then break; fi
    sleep 1
done
python3 -c '
import collections, json, sys
rows = [json.loads(json.loads(line)["data"]) for line in sys.stdin if "[Print Output]" in line]
assert collections.Counter(row["signal"] for row in rows) == {"auth_failure": 3, "auth_success": 1, "other": 2}
assert sum("[IP]" in row["message"] for row in rows) == 4
print("Six seed events produced the expected decisions and masks.")
' <<< "$logs"

request -H 'Content-Type: application/json' \
    -d '{"id":".smoke-output","raw":"type: print"}' "$api/outputs" >/dev/null
request -H 'Content-Type: application/json' \
    -d '{"project_id":"demo"}' "$api/stop-project" >/dev/null
"${compose[@]}" down
"${compose[@]}" up -d --no-build
wait_for_demo_start
request "$api/outputs/.smoke-output" >/dev/null
request "$api/projects/demo" | python3 -c 'import json,sys; assert json.load(sys.stdin)["status"] == "stopped"'
test "$("${compose[@]}" exec -T kafka /opt/kafka/bin/kafka-get-offsets.sh \
    --bootstrap-server kafka:9092 --topic hub-demo-logs)" = 'hub-demo-logs:0:6'
echo 'Recreating the stack preserved the saved draft, stopped project and seed offsets.'
