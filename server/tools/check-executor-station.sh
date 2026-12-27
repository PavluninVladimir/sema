#!/bin/sh
# Из каталога server запустить sh tools/check-executor-station.sh /путь/к/sema-agent
set -eu
server=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
agent=$(CDPATH= cd -- "${1:?Укажите папку sema-agent}" && pwd)
test -f "$agent/cmd/semaagent/main.go"
: "${IMAGE:=node:24-bookworm}"
arch=$(docker image inspect --format '{{.Architecture}}' "$IMAGE")
out=$(mktemp -d "${TMPDIR:-/tmp}/sema-executors.XXXXXXXX")
trap 'rm -f "$out/api.test" "$out/semaagent"; rmdir "$out"' EXIT
export GOOS=linux GOARCH="$arch" CGO_ENABLED=0 GOPROXY=off
(cd "$agent" && go build -o "$out/semaagent" ./cmd/semaagent)
(cd "$server" && go test -c -o "$out/api.test" ./internal/api)
chmod 755 "$out/semaagent" "$out/api.test"
set --
if [ -n "${SEMA_TEST_PI_DIR:-}" ]; then
 test -f "$SEMA_TEST_PI_DIR/dist/cli.js"
 set -- --mount "type=bind,src=$SEMA_TEST_PI_DIR,dst=/pi,readonly" -e SEMA_TEST_PI=1
fi
if [ -n "${SEMA_TEST_NATIVE_DIR:-}" ]; then
 test -x "$SEMA_TEST_NATIVE_DIR/claude/claude"
 test -f "$SEMA_TEST_NATIVE_DIR/qwen/cli.js"
 test -x "$SEMA_TEST_NATIVE_DIR/codex/vendor/aarch64-unknown-linux-musl/bin/codex"
 set -- "$@" --mount "type=bind,src=$SEMA_TEST_NATIVE_DIR,dst=/native,readonly" -e SEMA_TEST_NATIVE=1 \
  --mount "type=bind,src=$server/internal/api/testdata/executor-console.cjs,dst=/fixture-console.cjs,readonly" \
  --mount "type=bind,src=$server/internal/api/testdata/executor-hook.cjs,dst=/fixture-hook.cjs,readonly" \
  --mount "type=bind,src=$server/internal/api/testdata/executor-hooks.json,dst=/etc/codex/hooks.json,readonly" \
  --mount "type=bind,src=$server/internal/api/testdata/managed-native.cjs,dst=/fixture-native.cjs,readonly"
fi
docker run "$@" --rm --pull=never --network none --read-only --cap-drop=ALL \
 --security-opt=no-new-privileges --tmpfs /tmp:rw,nosuid,nodev,size=512m --user 65534:65534 \
 -e HOME=/tmp -e SEMA_TEST_STATION=/semaagent -w /tmp \
 --mount "type=bind,src=$out/semaagent,dst=/semaagent,readonly" \
 --mount "type=bind,src=$out/api.test,dst=/api.test,readonly" \
 --mount "type=bind,src=$server/internal/api/testdata/workspaces.json,dst=/fixtures/workspaces.json,readonly" \
 --mount "type=bind,src=$server/internal/api/testdata/workspace_settings.tsv,dst=/fixtures/workspace_settings.tsv,readonly" \
 --mount "type=bind,src=$server/internal/api/testdata/managed-cli.cjs,dst=/fixture.cjs,readonly" \
 --mount "type=bind,src=$server/internal/api/testdata/managed-pi.cjs,dst=/fixture-pi.cjs,readonly" \
 --entrypoint /bin/sh "$IMAGE" -c 'ln -s /fixtures testdata && exec /api.test -test.run="^TestExecutorStation$" -test.v -test.timeout=220s'
