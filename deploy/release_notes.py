"""Ссылки на исходники и файлы конкретного выпуска Сёмы."""

import os
from pathlib import Path
import sys
from urllib.parse import quote


ASSET_LABELS = {
    "sema-linux-amd64.tar.gz": "Linux x86-64",
    "sema-linux-arm64.tar.gz": "Linux ARM64 и Raspberry Pi",
    "sema-update.py": "Скрипт обновления",
    "SHA256SUMS": "Контрольные суммы SHA-256",
}


def release_files(repository, version, commit, assets):
    archive = f"{repository}/archive/refs/tags/{version}"
    lines = [
        "## Файлы выпуска",
        "",
        f"- Тег Git [`{version}`]({repository}/tree/{version})"
        f" · коммит [`{commit[:12]}`]({repository}/commit/{commit})",
        f"- Исходники [ZIP]({archive}.zip) · [tar.gz]({archive}.tar.gz)",
    ]
    for asset in assets:
        name = Path(asset).name
        label = ASSET_LABELS.get(name, name)
        lines.append(f"- [{label}]({repository}/releases/download/{version}/{quote(name)})")
    return "\n".join(lines)


if __name__ == "__main__":
    repository = os.environ["GITHUB_SERVER_URL"] + "/" + os.environ["GITHUB_REPOSITORY"]
    print(release_files(repository, os.environ["VERSION"], os.environ["GITHUB_SHA"], sys.argv[1:]))
