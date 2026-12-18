#!/bin/sh
set -eu

command=test
if [ "$#" -gt 0 ]; then command=$1; shift; fi
case "$command" in
  test)
    exec npm test -- "$@"
    ;;
  capture|lab|geometry)
    node --test screens.test.cjs
    if [ "$command" = geometry ]; then export SEMA_GEOMETRY=1; exec ./node_modules/.bin/playwright test -c capture.config.cjs geometry.cjs; fi
    if [ "$command" = lab ]; then export SEMA_LAB=1; fi
    export SEMA_CAPTURE_DIR="${SEMA_CAPTURE_DIR:-/reports/$command}"
    exec ./node_modules/.bin/playwright test -c capture.config.cjs capture.cjs
    ;;
  audit|lighthouse)
    if [ "$command" = lighthouse ]; then
      node --test lighthouse.test.cjs
      ui-audit-server -test.run='^TestLighthouse'
      export SEMA_UI_AUDIT_FIXTURE=lighthouse
    fi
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
    echo 'Укажите test, audit, lighthouse, capture, lab, geometry или live' >&2
    exit 2
    ;;
esac
