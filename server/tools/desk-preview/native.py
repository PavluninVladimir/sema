#!/usr/bin/env python3
"""Open a disposable macOS Desk window with the same records as the PWA fixture."""

import argparse
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile


def verify_seed(path):
    # A user profile must never be treated as a preview database.
    db = sqlite3.connect(path.as_uri() + "?immutable=1&mode=ro", uri=True)
    try:
        if db.execute("PRAGMA integrity_check").fetchall() != [("ok",)] or db.execute("PRAGMA foreign_key_check").fetchone():
            raise ValueError("Повреждён тестовый набор")
        for table in ("sessions", "secrets", "agents", "api_tokens", "passkeys", "work_queue", "workspace_devices"):
            if db.execute(f"SELECT 1 FROM {table} LIMIT 1").fetchone():
                raise ValueError("Для запуска нужен отдельный вымышленный профиль")
        ids = {row[0] for row in db.execute("SELECT message_id FROM messages")}
        if ids != {f"<fixture-{i}@example.test>" for i in (1, 2, 3)}:
            raise ValueError("Выбран другой набор писем")
        settings = dict(db.execute("SELECT key, value FROM settings WHERE key IN ('auth.local_open', 'auth.local_scope', 'accounts.json')"))
        accounts = json.loads(settings["accounts.json"])
        if settings["auth.local_open"] != "false" or settings["auth.local_scope"] != "loopback":
            raise ValueError("Требуется закрытый тестовый профиль")
        if len(accounts) != 1 or accounts[0]["host"] != "127.0.0.1" or accounts[0].get("password"):
            raise ValueError("Подключения к почте недопустимы")
    finally:
        db.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("fixture", type=Path)
    parser.add_argument("desk", type=Path)
    parser.add_argument("server", type=Path)
    parser.add_argument("--screen", default="calendar:week")
    parser.add_argument("--size", choices=("1680x914", "1291x915"), default="1680x914",
                        help="Logical window size for the GPUI reference")
    parser.add_argument("--screenshot", type=Path, help="PNG from a debug build with gpui-kit/driver")
    args = parser.parse_args()
    if sys.platform != "darwin" or not Path("/usr/bin/sandbox-exec").is_file():
        parser.error("Нужна изоляция исходящих соединений macOS")
    os.umask(0o077)
    seed = (args.fixture / "desk-seed.sqlite").resolve(strict=True)
    desk = args.desk.resolve(strict=True)
    server = args.server.resolve(strict=True)
    policy = ('(version 1)(allow default)(deny network-outbound (remote ip "*:*"))'
              '(allow network-outbound (remote ip "localhost:*"))')
    with tempfile.TemporaryDirectory(dir="/private/tmp", prefix="smgp-") as home:
        data = Path(home) / "profile"
        data.mkdir()
        shutil.copyfile(seed, data / "sema.db")
        verify_seed(data / "sema.db")
        env = {
            "HOME": home, "TMPDIR": home, "PATH": "/usr/bin:/bin",
            "SEMA_DESK_DATA": str(data), "SEMA_DESK_KEY": "ключ-для-тестов",
            "SEMA_DESK_SERVER": str(server), "SEMA_DESK_SCREEN": "calendar:week" if args.screen == "agenda" else args.screen,
            "SEMA_DESK_LINK": "socket", "SEMA_DESK_AUTO_UPDATE": "0",
            "SEMA_DESK_UPDATE_URL": "http://127.0.0.1:1/",
        }
        command = ["/usr/bin/sandbox-exec", "-p", policy, str(desk)]
        if not args.screenshot:
            return subprocess.run(command, cwd=home, env=env).returncode
        env.update(GPUI_KIT_DRIVER="stdin", GPUI_KIT_DRIVER_SIZE=args.size)
        png = Path(home) / "reference.png"
        # Общая повестка открывается переключателем пространств поверх документа.
        commands = ["wait 2350", "windows"]
        if args.screen == "agenda":
            commands.extend(["click id:space-switcher", "wait 320", "click id:space-overview", "wait 1400"])
        commands.extend([f"screenshot {png}", "quit"])
        result = subprocess.run(command, cwd=home, env=env, text=True, timeout=40, check=True,
                                input="\n".join(commands) + "\n", stdout=subprocess.PIPE)
        replies = [json.loads(line) for line in result.stdout.splitlines()]
        if len(replies) != len(commands) or not all(item.get("ok") for item in replies) or not png.is_file():
            raise RuntimeError("GPUI не подтвердил снимок " + str([r for r in replies if not r.get("ok")]))
        shot = replies[-2]
        actual = (shot["width"] / shot["scale"], shot["height"] / shot["scale"])
        if actual != tuple(map(int, args.size.split("x"))):
            raise RuntimeError(f"Окно Desk имеет размер {actual[0]:g}x{actual[1]:g}, ожидался {args.size}")
        with args.screenshot.open("xb") as target, png.open("rb") as source:
            shutil.copyfileobj(source, target)
        print(args.screenshot, shot["width"], shot["height"], shot["scale"])
    return 0


if __name__ == "__main__":
    sys.exit(main())
