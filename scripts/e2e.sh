#!/bin/sh
# make e2e: the browser tests (internal/e2e, the e2e tag) in E2E_SHARDS
# processes at once (default 4), each with its own Chrome, so the suite
# takes a fraction of its serial time (VAQ-317). The tests are built once,
# listed, and dealt to the shards in turn; inside a shard they run one after
# another, as go test runs them. Any arguments go to every shard's test
# binary (such as -test.v). A shard's output is printed when it fails, or
# always with -test.v; the exit status is the first failing shard's. For
# one test, run go test -tags e2e -run NAME ./internal/e2e/ instead.
set -eu
SHARDS=${E2E_SHARDS:-4}
case $SHARDS in '' | *[!0-9]* | 0) echo "e2e: E2E_SHARDS must be a whole number from 1" >&2; exit 2 ;; esac
WORK=$(mktemp -d "${TMPDIR:-/tmp}/vaquero-e2e-XXXXXX")
trap 'rm -rf "$WORK"' EXIT
CGO_ENABLED=0 go test -c -tags e2e -o "$WORK/e2e.test" ./internal/e2e/
cd internal/e2e
"$WORK/e2e.test" -test.list '.*' | grep '^Test' >"$WORK/list" || true
if [ ! -s "$WORK/list" ]; then
  echo "e2e: no tests listed" >&2
  exit 1
fi
# Deal the tests out: shard i gets tests i, i+SHARDS, i+2*SHARDS, …
awk -v n="$SHARDS" -v dir="$WORK" '{ f = dir "/shard" (NR - 1) % n; printf "%s%s", (seen[f]++ ? "|" : ""), $0 > f }' "$WORK/list"
verbose=no
for a in "$@"; do case $a in -test.v | -test.v=true | -v) verbose=yes ;; esac; done
pids=""
for f in "$WORK"/shard*; do
  (
    code=0
    "$WORK/e2e.test" -test.timeout=10m -test.run "^($(cat "$f"))\$" "$@" >"$f.out" 2>&1 || code=$?
    echo $code >"$f.code"
  ) &
  pids="$pids $!"
done
for p in $pids; do wait "$p" || true; done
status=0
for f in "$WORK"/shard*.out; do
  code=$(cat "${f%.out}.code")
  if [ "$code" != 0 ] || [ $verbose = yes ]; then
    cat "$f"
  fi
  if [ "$code" != 0 ] && [ $status = 0 ]; then
    status=$code
  fi
done
total=$(wc -l <"$WORK/list" | tr -d ' ')
if [ $status = 0 ]; then
  echo "ok  	browser tests: $total tests in $SHARDS shards"
else
  echo "FAIL	browser tests (shard exit $status)" >&2
fi
exit $status
