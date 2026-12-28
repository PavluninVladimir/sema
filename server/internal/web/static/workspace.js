'use strict';

// Одна вкладка — одно членство. Авторизация установки и пропуска другого
// сервера не участвуют. Любой переход с этой страницы забывает удостоверение.
(() => {
  const $ = id => document.getElementById(id);
  const identity = $('identify'), secret = identity.querySelector('input');
  const lookup = $('lookup'), query = lookup.querySelector('input');
  const profile = $('profile'), info = $('notice'), accept = $('accept');
  const catalog = $('catalog'), models = $('models'), choices = $('choices');
  const searchButton = lookup.querySelector('button');
  const modelInfo = $('model-info');
  let activeCatalog = false;
  const roles = new Map([['owner','Владелец'], ['admin','Администратор'], ['member','Участник'],
    ['reviewer','Проверяющий'], ['external','Внешний участник']]);
  let key = '', member, active, expiry;
  $('origin').textContent = location.origin;
  if (location.protocol !== 'https:' && !['127.0.0.1','[::1]','localhost'].includes(location.hostname)) {
    info.textContent = 'Для подключения нужен защищённый адрес HTTPS. Запросите его у администратора.';
    return;
  }
  function reset(message) {
    active?.abort();
    active = null;
    clearTimeout(expiry);
    activeCatalog = false;
    modelInfo.textContent = '';
    key = secret.value = query.value = '';
    member = null;
    $('shared-work').hidden = true;
    clearWork();
    profile.hidden = lookup.hidden = catalog.hidden = true;
    models.disabled = false;
    models.textContent = 'Показать модели';
    choices.replaceChildren();
    profile.querySelector('h2').textContent = 'Проверьте профиль';
    lookup.querySelector('button').disabled = false;
    identity.hidden = accept.hidden = false;
    secret.disabled = identity.querySelector('button').disabled = accept.disabled = false;
    $('results').replaceChildren();
    for (const id of ['space','account','role','expires']) $(id).textContent = '';
    info.textContent = message;
  }
  const denied = 'Доступ закрыт. Проверьте пропуск, срок доступа и разрешение на это устройство.';
  function checkTime() {
    if (!member?.expires) return;
    const left = Date.parse(member.expires) - Date.now();
    if (!(left > 0)) { reset('Срок доступа истёк. Запросите новый пропуск.'); return; }
    expiry = setTimeout(checkTime, Math.min(left, 2147483647));
  }
  async function send(path, button, onSuccess, body, method = body ? 'POST' : 'GET') {
    const saving = method === 'PUT';
    activeCatalog = button === models || saving;
    active?.abort();
    const req = active = new AbortController();
    // Обрыв сети не всегда немедленно закрывает TCP-соединение.
    const timeout = setTimeout(() => req.abort(), 15000);
    button.disabled = true;
    if (member && !lookup.hidden) searchButton.disabled = models.disabled = true;
    for (const choice of choices.querySelectorAll('button')) choice.disabled = true;
    if (activeCatalog) modelInfo.textContent = saving ? 'Сохраняю ваш порядок…' : 'Проверяю доступные модели…';
    else info.textContent =
      body ? 'Ищу разрешённые записи…' : 'Проверяю доступ…';
    try {
      const headers = {Authorization: 'Bearer ' + key};
      if (body) headers['Content-Type'] = 'application/json';
      const response = await fetch('/api/workspaces/v1/' + path, {
        method, headers, body, credentials: 'omit',
        redirect: 'error', cache: 'no-store', signal: req.signal
      });
      if (req !== active) return;
      if ([401,403].includes(response.status)) { reset(denied); return; }
      if (saving && response.status === 409) {
        choices.replaceChildren();
        modelInfo.textContent = 'Список или порядок изменился. Обновите список и выберите профиль заново.';
        return;
      }
      if (!response.ok) throw new Error();
      const value = await response.json();
      if (req === active) onSuccess(value);
    } catch {
      if (req !== active) return;
      if (activeCatalog) {
        choices.replaceChildren();
        modelInfo.textContent = saving ? 'Сохранение не подтверждено. Обновите список и проверьте порядок.' :
          'Не удалось получить список моделей. Проверьте связь и запросите список снова.';
        return;
      }
      const message = body
        ? 'Сервер не ответил. Запрос сохранён в этом окне. Проверьте связь и нажмите «Найти» ещё раз.'
        : 'Не удалось проверить доступ. Проверьте соединение и повторите вход.';
      if (!member) reset(message);
      else info.textContent = message;
    } finally {
      clearTimeout(timeout);
      if (req === active) {
        active = null;
        activeCatalog = false;
        button.disabled = searchButton.disabled = models.disabled = false;
        for (const choice of choices.querySelectorAll('button')) choice.disabled = false;
        // Кнопка выбора исчезает при замене строк. Вернуть фокус можно
        // только после разблокировки и пока пользователь не ушёл в другое поле.
        if ((saving || button === models) && !catalog.hidden && document.activeElement === document.body) {
          models.focus();
        }
      }
    }
  }
  function show(m) {
    if (!m || typeof m.workspace !== 'string' || !m.workspace || typeof m.account !== 'string' ||
      !m.account || !roles.has(m.role) || (m.expires != null && !(Date.parse(m.expires) > Date.now()))) {
      reset(denied);
      return;
    }
    member = m;
    $('space').textContent = m.workspace;
    $('account').textContent = m.account;
    $('role').textContent = roles.get(m.role);
    $('expires').textContent = m.expires ? new Date(m.expires).toLocaleString('ru-RU') : 'Без ограничения срока';
    profile.hidden = false;
    identity.hidden = true;
    info.textContent = 'Сверьте пространство и учётную запись до подключения.';
    checkTime();
    accept.focus();
  }
  identity.addEventListener('submit', event => {
    event.preventDefault();
    if (active) return;
    key = secret.value.trim();
    secret.value = '';
    if (!key || /[^\x21-\x7e]/.test(key)) { reset('Проверьте скопированный пропуск.'); return; }
    secret.disabled = true;
    send('self', identity.querySelector('button'), show);
  });
  accept.addEventListener('click', () => {
    send('self', accept, m => {
      if (!m || m.workspace !== member.workspace || m.account !== member.account ||
          m.role !== member.role || m.expires !== member.expires) { reset(denied); return; }
      accept.hidden = true;
      $('profile').querySelector('h2').textContent = 'Подключено';
      $('shared-work').hidden = false;
      lookup.hidden = catalog.hidden = false;
      info.textContent = 'Поиск ограничен правами этой учётной записи.';
      query.focus();
    });
  });
  function renderCatalog(rows, order) {
    if (!Array.isArray(rows) || !rows.every(row => row && typeof row.profile === 'string' &&
        typeof row.label === 'string' && typeof row.trusted === 'boolean') ||
        !order || order.key !== 'models.first_profile' || order.scope !== 'member' ||
        !Number.isSafeInteger(order.revision)) throw new Error();
    const groups = new Map();
    for (const row of rows) {
      if (!groups.has(row.profile)) groups.set(row.profile, []);
      groups.get(row.profile).push(row);
    }
    const names = [...groups.keys()].sort((a, b) => Number(b === order.effective) - Number(a === order.effective));
    const items = names.map(name => {
      const item = document.createElement('li');
      const title = document.createElement('strong');
      title.textContent = name;
      item.append(title);
      const first = name === order.effective;
      if (first) item.append(order.defined ? ' · ваш выбор' : ' · по выбору владельца');
      for (const row of groups.get(name)) {
        const p = document.createElement('p');
        p.textContent = row.label + (row.trusted ? ' · владелец доверяет модели' : ' · доверие не выдано');
        item.append(p);
      }
      if (!order.locked && (!first || order.defined)) {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'action';
        button.textContent = first ? 'Вернуть порядок владельца' : 'Показывать первым у меня';
        button.setAttribute('aria-label', button.textContent + ' · ' + name);
        button.addEventListener('click', () => {
          if (active || !member || catalog.hidden) return;
          const edit = {key: order.key, expected: order.revision};
          if (first) edit.reset = true;
          else edit.value = name;
          const body = JSON.stringify({schema: 1, scope: 'member', changes: [edit]});
          send(encodeURIComponent(member.workspace) + '/settings?include=models', button, result => {
            renderCatalog(result.models, result.items[0]);
            modelInfo.textContent = first ? 'Восстановлен порядок владельца.' : 'Только у вас первым будет профиль «' + name + '».';
          }, body, 'PUT');
        });
        item.append(button);
      }
      return item;
    });
    choices.replaceChildren(...items);
    models.textContent = 'Обновить список моделей';
    modelInfo.textContent = items.length ? 'Доступно вариантов — ' + rows.length :
      'Нет доступных моделей. Запросите доступ у владельца пространства.';
  }
  models.addEventListener('click', () => {
    if (active || !member || catalog.hidden) return;
    choices.replaceChildren();
    send(encodeURIComponent(member.workspace) + '/models?include=order', models, result => {
      renderCatalog(result.models, result.order);
    });
  });
  function clearSearch() {
    if (active && !activeCatalog) {
      active.abort();
      active = null;
      searchButton.disabled = models.disabled = false;
      for (const choice of choices.querySelectorAll('button')) choice.disabled = false;
    }
    $('results').replaceChildren();
    info.textContent = '';
  }
  query.addEventListener('input', clearSearch);
  lookup.addEventListener('submit', event => {
    event.preventDefault();
    if (active || !member || lookup.hidden) return;
    clearSearch();
    if (!query.value.trim()) { info.textContent = 'Введите слова для поиска.'; return; }
    send(encodeURIComponent(member.workspace) + '/search', lookup.querySelector('button'), hits => {
      const records = (hits || []).filter(r => Number.isSafeInteger(r.file || r.fact));
      info.textContent = records.length ? 'Найдено записей — ' + records.length :
        'Доступных записей не найдено. Измените запрос.';
      for (const r of records) {
        const item = document.createElement('li');
        item.textContent = r.file ? 'Файл №' + r.file : 'Факт №' + r.fact;
        $('results').append(item);
      }
    }, JSON.stringify({query: query.value.trim()}));
  });
  let refreshWork;
  function clearWork() {
    clearTimeout(refreshWork);
    $('work-results').replaceChildren();
    $('work-items').disabled = $('work-dates').disabled = false;
  }
  function loadWork(dates) {
    clearWork();
    if (active || !member || lookup.hidden || document.hidden) return;
    const button = $(dates ? 'work-dates' : 'work-items');
    const path = encodeURIComponent(member.workspace) + '/work' + (dates ? '?dates=1' : '');
    send(path, button, rows => {
      if (document.hidden || !Array.isArray(rows)) return;
      if (dates) rows.sort((a,b) => a.Due.localeCompare(b.Due));
      for (const row of rows) {
        const li = document.createElement('li');
        li.textContent = [row.Title, row.Due, row.Status, row.Body].filter(Boolean).join(' · ');
        $('work-results').append(li);
      }
      info.textContent = rows.length ? '' : 'Нет открытых материалов.';
      if (rows.length) refreshWork = setTimeout(() => loadWork(dates), 15000);
    });
  }
  $('work-items').addEventListener('click', () => loadWork(false));
  $('work-dates').addEventListener('click', () => loadWork(true));
  document.addEventListener('visibilitychange', () => { if (document.hidden) clearWork(); });
  addEventListener('offline', clearWork);
  $('exit').addEventListener('click', () => {
    reset('Вы вышли из пространства в этом окне.');
    secret.focus();
  });
  addEventListener('pagehide', () => reset('Подключитесь заново.'));
  reset('');
})();
