#!/usr/bin/env sh
# Starts a hermes binary with an in-memory queue and checks that it serves its health
# endpoint. This catches binaries that build but can't run, e.g. sqlite compiled without cgo.
set -eu

bin="$1"
port="${SMOKE_PORT:-18090}"
dir=$(mktemp -d)
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$dir"' EXIT

cat > "$dir/config.yaml" <<CONF
events_impl: [http]
http:
  address: 127.0.0.1:${port}
metrics_addr: 127.0.0.1:$((port + 1))
awtrix:
  - uri: smoke
    addr: http://127.0.0.1:1
CONF

"$bin" -config "$dir/config.yaml" > "$dir/log" 2>&1 &
pid=$!

for _ in $(seq 1 50); do
  if curl -fsS "http://127.0.0.1:${port}/health" > /dev/null 2>&1; then
    echo "ok: $bin"
    exit 0
  fi
  if ! kill -0 "$pid" 2>/dev/null; then
    break
  fi
  sleep 0.2
done

echo "FAILED: $bin"
cat "$dir/log"
exit 1
