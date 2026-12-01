#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BINARY="${1:-$ROOT/bin/shendu}"
[ -x "$BINARY" ] || { echo "missing executable: $BINARY" >&2; exit 2; }
tmp="$(mktemp -d)"
server_pid=""
cleanup() {
  if [ -n "$server_pid" ]; then kill "$server_pid" 2>/dev/null || true; wait "$server_pid" 2>/dev/null || true; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
mkdir -p "$tmp/home" "$tmp/config" "$tmp/xdg"
export HOME="$tmp/home"
export XDG_CONFIG_HOME="$tmp/xdg"
export SHENDU_CONFIG_DIR="$tmp/config"
export SHENDU_DB="$tmp/config/shendu.db"
"$BINARY" version >/dev/null
"$BINARY" help >/dev/null
"$BINARY" init --help >/dev/null 2>&1
"$BINARY" init --auto --dry-run --json --url http://127.0.0.1:1 --no-start --cwd "$tmp" > "$tmp/dry-run.json"
python3 - "$tmp/dry-run.json" <<'PY'
import json, sys
with open(sys.argv[1], encoding='utf-8') as f:
    report = json.load(f)
assert report['dry_run'] is True
assert report['status'] in {'identity_required','wrapped_process_required','manual_mcp_required','verification_required'}
assert report['verification']['credential_issued'] is False
assert report['verification']['write_probe_ok'] is False
PY
port="$(python3 - <<'PY'
import socket
s=socket.socket(); s.bind(('127.0.0.1',0)); print(s.getsockname()[1]); s.close()
PY
)"
"$BINARY" serve --addr "127.0.0.1:${port}" --db "$tmp/config/smoke.db" --backup-interval 0 >"$tmp/serve.log" 2>&1 &
server_pid=$!
python3 - "$port" <<'PY'
import json, sys, time, urllib.request
port=sys.argv[1]
url=f'http://127.0.0.1:{port}/healthz'
for _ in range(80):
    try:
        with urllib.request.urlopen(url, timeout=.3) as response:
            health=json.load(response)
        assert health['service']=='shendu'
        assert health['local_only'] is True
        assert health['protocol_version']=='1'
        with urllib.request.urlopen(f'http://127.0.0.1:{port}/', timeout=1) as response:
            body=response.read().decode('utf-8', 'replace')
        assert '<div id="root">' in body or '<div id="root" class=' in body
        break
    except Exception:
        time.sleep(.1)
else:
    raise SystemExit('clean-home server/Web smoke did not become ready')
PY
kill "$server_pid"
wait "$server_pid" 2>/dev/null || true
server_pid=""
printf 'clean-home smoke passed: %s\n' "$BINARY"
