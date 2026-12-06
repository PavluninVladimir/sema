# Выпуск и обновление Сёмы

Pull request и основная ветка проходят сборку, vet, Go-тесты, браузерные проверки
и сканирование секретов. Из проверенного коммита `main` создаётся выпуск
`build-<SHA>`. В GitHub Releases доступны пакеты Linux amd64 и arm64,
`SHA256SUMS` и скрипт обновления. GitHub Actions публикует эти артефакты.

На Docker-хосте скачайте `sema-update.py` из релиза и сверьте его SHA256 по
`SHA256SUMS`. Команда `python3 sema-update.py` проверяет наличие нового
выпуска. Команда с `--apply` устанавливает его. Для другого контейнера или
адреса здоровья передайте `--container` и `--health-url`.

Установщик проверяет контрольную сумму пакета, сохраняет тома и параметры
контейнера и проверяет его версию через health. При сбое он восстанавливает
предыдущий контейнер.

## Проверка на хосте по расписанию

Установите `deploy/sema-update.service` и `deploy/sema-update.timer`
в `/etc/systemd/system/`. Подставьте `@UPDATER_USER@` и `@UPDATER@` в
службе. Пользователь должен иметь доступ к Docker. Затем выполните
`systemctl daemon-reload` и `systemctl enable --now sema-update.timer`.

Таймер запускает установщик раз в минуту. Запрос к GitHub выполняется по
выбранному интервалу, который по умолчанию составляет 15 минут. Для установки
с cron используется тот же режим. На хосте достаточно одного расписания.

```cron
* * * * * /usr/bin/python3 /opt/sema/sema-update.py --apply --from-schedule
```

В «Настройки → Работа Сёмы → Обновления» переключатель «Проверять
обновления по расписанию» управляет запусками с `--from-schedule`.
Поле «Интервал проверки» принимает от 1 до 1440 минут. Следующий
запуск по таймеру учитывает выбранное значение и время последней
плановой попытки. Владелец меняет оба параметра из Сёмы.

## Webhook репозитория

В GitHub откройте **Settings → Webhooks → Add webhook** в репозитории Сёмы.
В качестве Payload URL укажите HTTPS-адрес Сёмы с путём
`/api/webhooks/github-release`. Выберите `application/json` и событие
**Releases**, оставьте проверку TLS включённой. В поле **Secret** задайте
тот же случайный ключ, который установщик получает из локального файла
`--webhook-secret-file` и передаёт серверу Сёмы через окружение. Ключ
хранится на хосте и в настройках webhook репозитория.

Для сигнала создайте каталог
`docker exec sema mkdir -p -m 700 /data/.release-webhook`. Установите
`deploy/sema-update-webhook.path` и `.service` в `/etc/systemd/system/`.
В `.path` подставьте `@VOLUME@` из поля `Source` тома `/data` в
`docker inspect sema`. В `.service` задайте `@UPDATER_USER@`,
`@UPDATER@` и `@KEY@`. Затем выполните `systemctl daemon-reload` и
`systemctl enable --now sema-update-webhook.path`.

Сёма проверяет подпись, репозиторий и время события `release.published`.
Переключатель «Проверять обновление сразу по webhook» управляет немедленным
запуском. Расписание и webhook используют одну блокировку установщика. В
GitHub проверьте доставку **Ping** после того, как на Pi запущена версия с
этим обработчиком. Для проверки хоста используйте
`systemctl list-timers sema-update.timer` и
`journalctl -u sema-update.service -u sema-update-webhook.service`.

При переходе на штатный webhook сначала установите обновлённый установщик
и расписание на Pi. После успешной доставки события можно убрать прежние
`SEMA_RELEASE_WEBHOOK_URL` и `SEMA_RELEASE_WEBHOOK_SECRET` из настроек
GitHub Actions.
