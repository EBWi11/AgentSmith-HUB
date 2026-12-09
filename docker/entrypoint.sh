#!/bin/bash
# Container entrypoint: nginx for the UI on :80, the hub backend on :8080.
set -eu

export LD_LIBRARY_PATH="/opt/agentsmith-hub/lib:${LD_LIBRARY_PATH:-}"

# The application writes JSON logs to /var/log/hub_logs/hub.log. Mirror them on
# stdout so `docker compose logs` shows rule hits without exec'ing into the
# container.
LOG_FILE=/var/log/hub_logs/hub.log
mkdir -p /var/log/hub_logs
touch "$LOG_FILE"
tail -F "$LOG_FILE" &
log_pid=$!

# nginx from the Debian package runs in the foreground with daemon off and
# writes its pid under /tmp, so it works as the unprivileged `agentsmith` user.
nginx -t
nginx -g 'daemon off;' &
nginx_pid=$!

hub_args=(-config_root "$CONFIG_ROOT")
if [ "${MODE:-leader}" != "follower" ]; then
    hub_args+=(-leader)
fi
/opt/agentsmith-hub/agentsmith-hub "${hub_args[@]}" &
hub_pid=$!

stop_children() {
    trap '' TERM INT
    kill -TERM "$hub_pid" "$nginx_pid" "$log_pid" 2>/dev/null || true
    wait "$hub_pid" "$nginx_pid" "$log_pid" 2>/dev/null || true
}

trap 'stop_children; exit 0' TERM INT
status=0
wait -n || status=$?
stop_children
# An unsolicited exit of either server should let the container restart policy run.
if [ "$status" -eq 0 ]; then
    status=1
fi
exit "$status"
