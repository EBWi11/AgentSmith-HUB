#!/usr/bin/env bash
# Send demo events to the Kafka topic the demo project consumes.
#
#   ./demo/produce.sh        # 20 events
#   ./demo/produce.sh 200    # 200 events
set -euo pipefail

count=${1:-20}
cd "$(dirname "$0")/.."

for i in $(seq 1 "$count"); do
    minute=$(( (i / 60) % 60 ))
    second=$(( i % 60 ))
    octet=$(( (i % 200) + 10 ))
    if (( i % 4 == 0 )); then
        msg="Accepted publickey for deploy from 10.0.0.${octet} port $((40000 + i)) ssh2"
    elif (( i % 3 == 0 )); then
        msg="kernel: eth0 link up, 1000 Mbps"
    else
        msg="Failed password for invalid user admin from 203.0.113.${octet} port $((30000 + i)) ssh2"
    fi
    printf '{"message":"Jun  9 06:%02d:%02d web01 sshd[%d]: %s","src_ip":"203.0.113.%d","host":"web01"}\n' \
        "$minute" "$second" "$((1000 + i))" "$msg" "$octet"
done | docker compose exec -T kafka /opt/kafka/bin/kafka-console-producer.sh \
    --bootstrap-server kafka:9092 --topic hub-demo-logs
