#!/bin/sh
set -eu

command=test
if [ "$#" -gt 0 ]; then command=$1; shift; fi
case "$command" in
  test)
    exec npm test -- "$@"
    ;;
  audit|lighthouse)
    SEMA_UI_AUDIT_STAND=127.0.0.1:18766 ui-audit-server \
      -test.run='^TestBrowserUIAuditStand$' -test.v -test.timeout=1h &
    fixture_pid=$!
    trap 'kill "$fixture_pid" 2>/dev/null || true' EXIT INT TERM
    node -e '
      (async () => {
        for (let i = 0; i < 50; i++) {
          try { if ((await fetch("http://127.0.0.1:18766/api/health")).ok) return; } catch {}
          await new Promise(resolve => setTimeout(resolve, 200));
        }
        throw new Error("Стенд не запустился");
      })().catch(error => { console.error(error.message); process.exitCode = 1; });
    '
    if [ "$command" = lighthouse ]; then
      node lighthouse.cjs
    else
      node audit.cjs "$@"
    fi
    ;;
  live)
    exec node audit.cjs --live "$@"
    ;;
  *)
    echo 'Укажите test, audit, lighthouse или live' >&2
    exit 2
    ;;
esac
