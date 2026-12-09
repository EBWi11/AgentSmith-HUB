#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")" && pwd)
repo=$(git -C "$root" rev-parse --show-toplevel)
revision=${HUB_AB_REVISION:-$(git -C "$repo" rev-parse HEAD)}
destination=$(mkdir -p "$1" && cd "$1" && pwd)
if [[ -e "$destination/source" ]]; then
  echo "Use a fresh benchmark directory." >&2
  exit 2
fi

cp "$root/"{ab_tcp_test.go,make_combo_fixture.py,make_fixture.py,make_list_fixture.py,render_rules.py,run-ab.sh,review.py} "$destination/"
cp -a "$root/cribl" "$root/scenarios" "$destination/"
python3 -B "$destination/render_rules.py" --check
printf '%s\n' "$revision" > "$destination/revision.txt"
mkdir -p "$destination/source"
git -C "$repo" archive "$revision" src lib/linux/amd64 VERSION | tar -x -C "$destination/source"

curl --fail --location --silent --show-error --retry 2 \
  'https://zenodo.org/records/8196385/files/Linux.tar.gz?download=1' \
  -o "$destination/Linux.tar.gz"
printf '%s  %s\n' 7e1f820d8d45ae086032e515d9ce8d079a102a9b37dcff5b41a8e60b1f857820 \
  "$destination/Linux.tar.gz" | sha256sum -c -
tar -xOf "$destination/Linux.tar.gz" Linux.log > "$destination/Linux.log"
python3 "$destination/make_fixture.py" "$destination/Linux.log" "$destination/golden.ndjson" \
  | tee "$destination/fixture.json"
python3 -B "$destination/make_list_fixture.py" "$destination/Linux.log" "$destination/golden-lists.ndjson" \
  --sample "$destination/sample-lists.ndjson" \
  | tee "$destination/fixture-lists.json"
python3 -B "$destination/make_combo_fixture.py" "$destination/Linux.log" "$destination/golden-combo.ndjson" \
  --sample "$destination/sample-combo.ndjson" \
  | tee "$destination/fixture-combo.json"
cmp "$destination/sample-lists.ndjson" "$destination/scenarios/lists/sample.ndjson"

(
  cd "$destination/source"
  git -C "$repo" ls-tree -rz --name-only "$revision" -- src lib/linux/amd64 VERSION \
    | xargs -0 sha256sum > "$destination/source-manifest.sha256"
  sha256sum --check --quiet "$destination/source-manifest.sha256"
  cp "$destination/ab_tcp_test.go" src/project/
  cd src
  export CGO_ENABLED=1
  export CGO_LDFLAGS="-L$destination/source/lib/linux/amd64 -lrure -Wl,-rpath,$destination/source/lib/linux/amd64"
  go version
  go test -p 4 -c -o "$destination/ab.test" ./project
)
docker pull cribl/cribl:4.17.0
