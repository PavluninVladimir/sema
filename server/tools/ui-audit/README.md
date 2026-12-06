# E2E и карта интерфейса Сёмы

Короткий набор Playwright запускается в Firefox на отдельном стенде с временной SQLite. Стенд начинает с пустой базы, тестового почтового ящика и локальных заглушек моделей. Сценарии создают черновик и событие, проверяют ошибки формы, сохранение настроек и бюджет повторных запросов.

Из корня репозитория запустите

~~~sh
docker build -f server/tools/ui-audit/Dockerfile -t sema-e2e server
mkdir -p reports
docker run --rm --init --network none -v "$PWD/reports:/reports" sema-e2e
~~~

В GitHub Actions задача запускается на PR и при push в main. Её статус входит в условие выпуска. HTML-отчёт, ошибки и трассы сохраняются в артефакте `sema-playwright-e2e`.

В том же образе Google Lighthouse проверяет 11 основных экранов в мобильном и настольном профилях. Для каждого сохраняются HTML и JSON. Успешный прогон требует загрузки нужного экрана и прохождения трёх порогов: LCP ≤ 2,5 с, CLS ≤ 0,1 и TBT ≤ 200 мс. TBT измеряется в лаборатории; полевой INP собирается на реальных устройствах.

~~~sh
docker run --rm --init --network none -v "$PWD/reports:/reports" sema-e2e lighthouse
~~~

Расширенный обход тестового стенда запускается отдельной командой

~~~sh
docker run --rm --init --network none -v "$PWD/reports:/reports" -e SEMA_UI_AUDIT_FIXTURE=populated \
  sema-e2e audit --out /reports/fixture.jsonl --engine chromium --device phone
~~~

Режим live использует токен с правом чтения экранов. Для запуска укажите HTTPS-адрес Сёмы, подключите файл токена только для чтения и запишите отчёт в отдельный каталог. Запускайте live только для своей Сёмы. Контейнер блокирует запросы записи и передачи на посторонние сайты. Экраны, которые помечают письма и чаты прочитанными, проверяются на стенде.

~~~sh
docker run --rm --init -v "$PWD/reports:/reports" \
  -v "$SEMA_AUDIT_TOKEN_FILE:/run/sema-token:ro" \
  sema-e2e live --base https://sema.pavlunin.com --token /run/sema-token \
  --engine chromium --out /reports/live.jsonl --max 500
python3 server/tools/ui-audit/report.py --out reports/click-map.html reports/live.jsonl reports/fixture.jsonl
~~~

JSONL содержит фактические клики, элементы с ограничениями, адреса до и после, сетевое время, замер до показа и видимые сообщения об ошибках. Повторяющееся главное меню проверяется один раз в пределах прогона. Страница карты показывает каждый зафиксированный случай. При лимите обхода в записи end перечислены оставшиеся экраны.

Отчёт показывает лабораторные данные Playwright. Event Timing Chrome применяется к отдельному клику с доступной записью, а LCP относится к начальной загрузке документа. У Firefox и Chromium разные доступные наблюдатели. Телефонный профиль задаёт размер экрана и не является измерением физического Xiaomi. Порог тёплого запроса в контейнере равен 200 мс, а результат от 100 мс помечается предупреждением.
