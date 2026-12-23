#!/usr/bin/env python3
"""SD-04 и T42. Проверка двух поколений ядра без доступа к рабочему профилю."""

from contextlib import closing
from hashlib import sha256
import os
from pathlib import Path
import sqlite3
import subprocess
import tempfile


BASE = "e390d8a518416d0f8ba47774b43285f4d112cdf8"
ROOT = Path(__file__).resolve().parents[2]
DATA = b"synthetic attachment"
FLAGS = {"queue.cloud_help": "0", "future.fixture.revision": "keep"}


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def initialize(folder):
    files = folder / "files"
    files.mkdir(exist_ok=True)
    (files / "test.txt").write_bytes(DATA)
    with closing(sqlite3.connect(folder / "sema.db")) as db, db:
        require(not db.execute("SELECT 1 FROM sqlite_master WHERE name='workspace'").fetchone(),
                "Ожидалась прежняя схема")
        db.executemany("INSERT OR REPLACE INTO settings(key,value) VALUES (?,?)", FLAGS.items())
        db.execute("""INSERT INTO attachments
            (message_id,filename,mime,size,path,extracted,kind,sha256,storage,key)
            VALUES (0,'test.txt','text/plain',?,'','example','document',?,'local','test.txt')""",
                   (len(DATA), sha256(DATA).hexdigest()))
        db.execute("""INSERT INTO file_sources(file_id,kind,ref,added)
                      VALUES (1,'upload','synthetic','2026-01-01')""")


def check(folder, sealed):
    url = (folder / "sema.db").as_uri() + "?mode=ro&immutable=1"
    with closing(sqlite3.connect(url, uri=True)) as db:
        require(db.execute("PRAGMA integrity_check").fetchall() == [("ok",)], "Целостность базы")
        marker = db.execute("SELECT 1 FROM sqlite_master WHERE name='workspace_source'").fetchone()
        require(bool(marker) == sealed, "Ошибочный статус копии")
        for key, value in FLAGS.items():
            require(db.execute("SELECT value FROM settings WHERE key=?", (key,)).fetchone() == (value,),
                    "Настройка изменилась при переносе или откате")
        linked = db.execute("""SELECT count(*) FROM attachments a JOIN file_sources f
                               ON f.file_id=a.id WHERE f.ref='synthetic'""").fetchone()
        require(linked == (1,), "Утрачена связь с вложением")
    require((folder / "files/test.txt").read_bytes() == DATA, "Содержимое файла изменилось")
    print(folder.name, "OK · SQLite, связи, файл, запрет облачного резерва, неизвестный ключ")


def exercise(tmp):
    old, origin, restore = tmp / "old", tmp / "origin", tmp / "restore"
    home = tmp / "home"
    for folder in (old, origin, restore, home):
        folder.mkdir(mode=0o700)
    env = dict(PATH=os.environ["PATH"], HOME=str(home), TMPDIR=str(tmp), CGO_ENABLED="0",
               GOPROXY="off", GOWORK="off")
    for key in ("GOCACHE", "GOMODCACHE"):
        env[key] = subprocess.check_output(["go", "env", key], text=True, cwd=ROOT / "server",
                                           env={**os.environ, "GOPROXY": "off"}).strip()
    archive = tmp / "base.tar"
    subprocess.run(["git", "archive", "-o", archive, BASE, "server"], cwd=ROOT, check=True)
    subprocess.run(["tar", "-xf", archive, "-C", old], check=True)
    for name, root in (("previous", old), ("current", ROOT)):
        subprocess.run(["go", "build", "-o", tmp / name, "./cmd/sema"], cwd=root / "server",
                       env=env, check=True)

    def run(name, profile, *args):
        # Ключи и параметры окружения пользователя не наследуются. Вывод
        # одноразового сброса авторизации не попадает в отчёт.
        subprocess.run([tmp / name, "-data", profile, "-config", tmp / "empty.yaml", *args],
                       env=env, cwd=tmp, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                       check=True)

    run("previous", origin, "-reset-auth")
    initialize(origin)
    digest = sha256((origin / "sema.db").read_bytes()).digest()
    migrated = tmp / "import"
    run("current", origin, "-workspace-plan")
    for _ in range(2):
        run("current", origin, "-workspace-migrate", migrated)
    require(sha256((origin / "sema.db").read_bytes()).digest() == digest, "Исходная база изменилась")
    run("previous", restore, "-restore", migrated / "original.tgz")
    check(origin, False)
    check(migrated / "source", True)
    check(restore, False)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="sema-upgrade-") as work:
        exercise(Path(work).resolve())
