#!/bin/sh
# End-to-end test through the same public endpoints as the browser.
set -eu
cd "$(dirname "$0")/.."
base=${1:-http://127.0.0.1:8080}
assignment=${2:-smoke-$(date +%s)}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for file in vyshkat-go readme-only undefined-variable bad-printf; do
  status=$(curl -sS --max-time 150 -o "$tmp/result" -w '%{http_code}' \
    -F "assignment=$assignment" -F "student=Демо" -F "file=@examples/$file.zip" "$base/submissions")
  if [ "$status" != 201 ]; then cat "$tmp/result"; exit 1; fi
  id=$(python3 - "$tmp/result" "$file" <<'PY'
import json, sys
data = json.load(open(sys.argv[1]))
report = data["report"]
steps = [s["status"] for s in report["steps"]]
first_failure = {"vyshkat-go": 5, "readme-only": 1, "undefined-variable": 3, "bad-printf": 4}[sys.argv[2]]
expected = ["passed"] * first_failure
if first_failure < 5:
    expected += ["failed"] + ["skipped"] * (4 - first_failure)
assert steps == expected, report
assert report["built"] == (first_failure >= 4), report
assert report["success"] == (first_failure == 5), report
assert report["submission_id"] == data["submission"]["id"]
print(report["submission_id"])
PY
)
  curl -fsS "$base/reports/$id" > "$tmp/get"
  curl -fsS -X POST "$base/submissions/$id/analyze" > "$tmp/retry"
  python3 - "$tmp" <<'PY'
import json, pathlib, sys
read = lambda name: json.loads((pathlib.Path(sys.argv[1]) / name).read_bytes())
assert read("result")["report"] == read("get") == read("retry")
PY
  echo "$file: OK ($id)"
  echo "$id" >> "$tmp/ids"
done
path=$(python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$assignment")
curl -fsS "$base/assignments/$path/reports" > "$tmp/summary"
python3 - "$tmp" <<'PY'
import json, pathlib, sys
tmp = pathlib.Path(sys.argv[1])
rows = {row["id"]: row for row in json.loads((tmp / "summary").read_bytes())}
for id, status in zip((tmp / "ids").read_text().splitlines(), ["passed", "failed", "failed", "failed"]):
    assert rows[id]["status"] == status, rows[id]
print("Assignment summary: OK")
PY
