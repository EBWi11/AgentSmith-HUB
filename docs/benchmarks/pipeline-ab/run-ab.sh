#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
trial_dir="$root/${1:?trial directory required}"
profile="${2:?scenario required}"
shift 2
oracle="$root/golden.ndjson"
case "$profile" in
  passthrough|mask|timestamp|detect) ;;
  lists) oracle="$root/golden-lists.ndjson" ;;
  combo) oracle="$root/golden-combo.ndjson" ;;
  *) echo "Unknown scenario $profile"; exit 2 ;;
esac
mkdir -p "$trial_dir"
subject_handle=""
cleanup() {
  if [[ "$subject_handle" == "hub-"* ]]; then
    systemctl stop "$subject_handle" >/dev/null 2>&1 || true
  elif [[ "$subject_handle" == "cribl-"* ]]; then
    docker rm -fv "$subject_handle" >/dev/null 2>&1 || true
  fi
  subject_handle=""
}
trap cleanup EXIT
{
  date --iso-8601=seconds
  lscpu | grep -E '^(Architecture|CPU\(s\)|Model name|Hypervisor vendor|Thread\(s\) per core):'
  docker image inspect cribl/cribl:4.17.0 --format '{{join .RepoDigests "\n"}}'
  sha256sum "$root/ab.test" "$root/ab_tcp_test.go" "$oracle" "$root/scenarios/$profile/hub.xml" "$root/scenarios/$profile/cribl.yml"
  if [[ "$profile" == lists ]]; then
    sha256sum "$root/scenarios/lists/lists.json"
  fi
} > "$trial_dir/host.txt"
n=0
for subject in "$@"; do
  n=$((n+1))
  tag="$n-$subject"
  if ss -Hln '( sport = :29160 or sport = :29161 or sport = :29162 )' | grep -q .; then
    echo "Benchmark ports are occupied."
    exit 3
  fi
  if [[ "$subject" == "hub" ]]; then
    subject_handle="hub-ab-49120b1-$$-$n.service"
    systemd-run --quiet --collect --unit="$subject_handle" \
      --property=AllowedCPUs=4,5 --property=CPUQuota=200% --property=MemoryMax=4G \
      --setenv=GOMAXPROCS=2 --setenv=GOGC=100 --setenv=HUB_AB_MODE=subject --setenv="HUB_AB_PROFILE=$profile" \
      --setenv="HUB_AB_RULES=$root/scenarios/$profile/hub.xml" \
      "$root/ab.test" -test.run=^TestABHUBSubject$ -test.v -test.timeout=0
    for attempt in $(seq 1 80); do
      pid=$(systemctl show -p MainPID --value "$subject_handle")
      [[ "$pid" != "0" && -r "/proc/$pid/cgroup" ]] && break
      sleep 0.1
    done
  elif [[ "$subject" == "cribl" ]]; then
    subject_handle="cribl-hub-ab-49120b1-$$-$n"
    mkdir -p "$trial_dir/$tag-config"
    cp -a "$root/cribl/." "$trial_dir/$tag-config/"
    mkdir -p "$trial_dir/$tag-config/pipelines/ab_shift"
    cp "$root/scenarios/$profile/cribl.yml" "$trial_dir/$tag-config/pipelines/ab_shift/conf.yml"
    docker run -d --name "$subject_handle" \
      --network host --cpuset-cpus=4,5 --cpus=2 --memory=4g \
      -e TZ=UTC \
      --mount "type=bind,src=$trial_dir/$tag-config,dst=/opt/cribl/local/cribl" \
      cribl/cribl@sha256:968a5d3e315b69a0276fcb35eed368750272f6fcdd234ce768aa564f26fea359 > "$trial_dir/$tag.container"
    pid=$(docker inspect --format '{{.State.Pid}}' "$subject_handle")
  else
    echo "Unknown subject $subject"
    exit 3
  fi
  cg="/sys/fs/cgroup$(cut -d: -f3 "/proc/$pid/cgroup")"
  cat "$cg/cpuset.cpus.effective" "$cg/cpu.max" "$cg/memory.max" > "$trial_dir/$tag.limits"
  if [[ "$(sed -n '1p' "$trial_dir/$tag.limits")" != "4-5" || "$(sed -n '2p' "$trial_dir/$tag.limits")" != "200000 100000" ]]; then
    echo "Unexpected CPU limits"
    exit 3
  fi
  grep -E "^cpu[014567] " /proc/stat > "$trial_dir/$tag.host-before"
  status=0
  HUB_AB_MODE=driver HUB_AB_SUBJECT="$subject" HUB_AB_PROFILE="$profile" \
    HUB_AB_COUNT="${HUB_AB_COUNT:-2000000}" HUB_AB_WARMUP="${HUB_AB_WARMUP:-200000}" \
    HUB_AB_ORACLE="$oracle" HUB_AB_CGROUP="$cg" GOMAXPROCS=4 \
    taskset -c 0,1,6,7 "$root/ab.test" -test.run=^TestABDriver$ -test.v -test.timeout=165s \
    | tee "$trial_dir/$tag.txt" || status=$?
  if [[ "$subject" == "hub" ]]; then
    journalctl -q -u "$subject_handle" -n 40 --no-pager > "$trial_dir/$tag.subject.log"
  else
    docker logs --tail 40 "$subject_handle" > "$trial_dir/$tag.subject.log" 2>&1
  fi
  grep -E "^cpu[014567] " /proc/stat > "$trial_dir/$tag.host-after"
  cleanup
  [[ "$status" == 0 ]] || exit "$status"
done
