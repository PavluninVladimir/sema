/* Same split geometry as Workspace::view. Width is the only persisted preference. */
(() => {
  'use strict';
  const desktop = matchMedia('(min-width: 721px)');
  const key = 'sema.desk.mail.width';
  let chosen = 0, scrollTop = 0, restoreFocus = false, bound = null;
  let mailSearch = false, reopenSearchPanel = false;
  let folder = '', mailFilter = 'all';
  const expanded = new Set();
  let sender = null;
  let lastContent = null, memoryOrigin = null;
  let mailWorkspace = null, mailReturn = null;
  let mailFoldersHidden = false;
  try {
    const saved = Number(localStorage.getItem(key));
    if (saved >= 248 && saved <= 620) chosen = saved;
    mailFoldersHidden = localStorage.getItem('sema.desk.mail.folders') === 'closed';
  } catch {}
  const panes = new ResizeObserver(measure);
  const clamp = (x, max) => Math.round(Math.max(248, Math.min(max, x)));
  function measure() {
    if (!bound) return;
    const {list, split, parent} = bound;
    const room = parent.clientWidth;
    const narrow = !desktop.matches || room < 568;
    split.hidden = narrow;
    parent.classList.toggle('mail-compact', desktop.matches && narrow);
    const max = Math.min(620, room - 320);
    const width = clamp(chosen || (room < 750 ? 268 : room < 940 ? 334 : 380), max);
    parent.style.setProperty('--letter-width', width + 'px');
    split.setAttribute('aria-valuenow', String(width));
    split.setAttribute('aria-valuemax', String(Math.max(248, max)));
    list.setAttribute('aria-label', list.querySelector('.panel-header .title')?.textContent || 'Почта');
    positionMailDay();
  }
  function setWidth(width, save) {
    if (!bound) return;
    chosen = width ? clamp(width, Math.min(620, bound.parent.clientWidth - 320)) : 0;
    measure();
    if (save) {
      try { localStorage.setItem(key, String(chosen)); } catch {}
    }
  }
  function bindMailRows(list) {
    const root = list.querySelector('.letter-rows');
    const bar = list.querySelector('.letter-tools-count');
    if (!root || !bar) return;
    if (folder !== list.dataset.mailFolder) {
      folder = list.dataset.mailFolder;
      mailFilter = 'all';
      expanded.clear();
    }
    const original = [...root.children];
    const letters = original.filter(row => row.matches('.letter'));
    const query = !!list.querySelector('#search')?.defaultValue;
    const groups = new Map();
    for (const row of letters) {
      const thread = row.dataset.mailThread;
      if (!thread) continue;
      if (!groups.has(thread)) groups.set(thread, []);
      groups.get(thread).push(row);
    }
    const predicates = {
      all: () => true,
      unread: row => row.hasAttribute('data-mail-unread'),
      starred: row => row.hasAttribute('data-mail-starred'),
      threads: row => (groups.get(row.dataset.mailThread)?.length || 0) > 1,
    };
    const labels = {all: 'Все', unread: 'Непрочитанные', starred: 'Со звездой', threads: 'Цепочки'};
    const matching = (row, mode) => {
      const items = !query && groups.get(row.dataset.mailThread);
      return items ? items.some(predicates[mode]) : predicates[mode](row);
    };
    const counts = Object.fromEntries(Object.keys(labels).map(mode => [mode, letters.filter(row => matching(row, mode)).length]));
    const filters = {};
    for (const [mode, label] of Object.entries(labels)) {
      if (mode !== 'all' && mode !== mailFilter && !counts[mode]) continue;
      const button = mode === 'all' ? bar.querySelector('[data-mail-filter="all"]') : document.createElement('button');
      button.type = 'button';
      button.className = 'action';
      button.dataset.mailFilter = mode;
      button.textContent = `${label} ${counts[mode]}`;
      button.addEventListener('click', () => { mailFilter = mode; refresh(); list.scrollTop = 0; });
      filters[mode] = button;
      if (mode !== 'all') bar.append(button);
    }
    const toggles = new Map();
    if (!query) for (const [thread, rows] of groups) {
      if (rows.length < 2) continue;
      const button = document.createElement('button');
      button.className = 'letter-thread-toggle';
      button.type = 'button';
      button.addEventListener('click', () => {
        if (!expanded.delete(thread)) expanded.add(thread);
        refresh();
        button.focus({preventScroll: true});
      });
      rows[0].append(button);
      toggles.set(thread, button);
    }
    if (!query) {
      const seen = new Set();
      for (const row of original) {
        const thread = row.dataset.mailThread;
        if (!thread) root.append(row);
        else if (!seen.has(thread)) {
          seen.add(thread);
          root.append(...groups.get(thread));
        }
      }
    }
    function refresh() {
      for (const [mode, button] of Object.entries(filters)) button.setAttribute('aria-pressed', String(mode === mailFilter));
      const empty = list.querySelector('.letter-filter-empty');
      if (empty) empty.hidden = !!counts[mailFilter] || mailFilter === 'all' && !query;
      let day = '';
      for (const row of root.children) {
        if (!row.matches('.letter')) continue;
        const thread = row.dataset.mailThread;
        const group = !query && groups.get(thread);
        const child = group && group[0] !== row;
        const open = expanded.has(thread);
        const toggle = toggles.get(thread);
        row.hidden = !matching(row, mailFilter) || !!child && !open;
        row.classList.toggle('mail-thread-child', !!child);
        const heading = row.querySelector('.letter-day');
        heading.hidden = row.hidden || child || !row.dataset.mailDay || day === row.dataset.mailDay;
        if (!heading.hidden) day = row.dataset.mailDay;
        if (group && !child && toggle) {
          toggle.setAttribute('aria-expanded', String(open));
          toggle.setAttribute('aria-label', open ? 'Свернуть переписку' : 'Развернуть переписку');
          toggle.textContent = `${open ? '⌄' : '›'} ${group.length}`;
          row.querySelector('.letter-unread').hidden = !row.hasAttribute('data-mail-unread') && (open || !group.some(predicates.unread));
          row.querySelector('.item').classList.toggle('selected', !!row.querySelector('[aria-current]') || !open && group.some(item => item.querySelector('[aria-current]')));
        }
      }
    }
    refresh();
  }
  function senderIsCurrent(state) {
    return sender === state && state.disclosure.isConnected && state.card.parentElement === state.disclosure &&
      document.getElementById('screen') === state.screen && state.screen.dataset.screen === state.address &&
      state.disclosure.dataset.senderKey === state.key;
  }
  function closeSender(focus = false) {
    if (!sender) return;
    const state = sender;
    const current = senderIsCurrent(state);
    sender = null;
    state.controller.abort();
    if (!current) return;
    state.card.hidden = true;
    state.toggle.setAttribute('aria-expanded', 'false');
    state.name.textContent = state.originalName;
    state.name.hidden = state.originalNameHidden;
    state.details.replaceChildren();
    state.details.hidden = true;
    state.status.textContent = '';
    state.status.hidden = true;
    state.photo.onerror = null;
    state.photo.hidden = true;
    state.photo.removeAttribute('src');
    state.initials.hidden = false;
    if (focus) state.toggle.focus({preventScroll: true});
  }
  const senderText = value => typeof value === 'string' ? value.trim().slice(0, 512) : '';
  function senderStatus(state, status) {
    state.status.textContent = status;
    state.status.hidden = !status;
  }
  function showSenderAnswer(state, answer) {
    const {name, details, email} = state;
    const contact = answer?.contact;
    name.textContent = senderText(contact?.name) || state.originalName;
    name.hidden = !name.textContent || name.textContent === email;
    const fields = [contact?.job, contact?.department, contact?.company, contact?.phone]
      .map(senderText).filter(Boolean).map(value => {
        const row = document.createElement('li');
        row.textContent = value;
        return row;
      });
    details.replaceChildren(...fields);
    details.hidden = !fields.length;
    senderStatus(state, senderText(answer?.status));
  }
  function showSenderPhoto(state, photo) {
    if (typeof photo !== 'string' || photo.length > 1024 * 1024 || photo.length % 4 ||
        !photo.startsWith('/9j/') || !/^[A-Za-z0-9+/]+={0,2}$/.test(photo)) return;
    state.photo.onerror = () => {
      if (!senderIsCurrent(state) || state.card.hidden) return;
      state.photo.hidden = true;
      state.photo.removeAttribute('src');
      state.initials.hidden = false;
    };
    state.photo.src = 'data:image/jpeg;base64,' + photo;
    state.photo.hidden = false;
    state.initials.hidden = true;
  }
  async function fetchSender(state, op) {
    try {
      const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
      const response = await fetch('/api/pwa/sender', {
        method: 'POST', credentials: 'same-origin', cache: 'no-store', redirect: 'error',
        headers: {'HX-Request': 'true', 'Content-Type': 'application/json', 'X-Sema-TZ': zone},
        body: JSON.stringify({op, screen: state.address, query: state.key}), signal: state.controller.signal,
      });
      if (!response.ok) throw Error();
      const answer = await response.json();
      if (!senderIsCurrent(state) || state.card.hidden) return;
      if (op === 'sender_photo') showSenderPhoto(state, answer?.photo);
      else showSenderAnswer(state, answer);
    } catch {
      if (op === 'sender_contact' && senderIsCurrent(state) && !state.card.hidden) senderStatus(state, 'Справочник Exchange недоступен');
    }
  }
  function openSender(disclosure, trusted) {
    const screen = disclosure.closest('#screen');
    const address = screen?.dataset.screen;
    if (!address || document.getElementById('screen') !== screen) return;
    closeSender();
    const card = disclosure.querySelector('#mail-sender-card');
    const name = card.querySelector('[data-sender-name]');
    sender = {
      disclosure, screen, address, card, name, key: disclosure.dataset.senderKey,
      originalName: name.textContent, originalNameHidden: name.hidden,
      email: card.querySelector('[data-sender-email]')?.textContent || '',
      toggle: disclosure.querySelector('[data-sender-toggle]'),
      photo: disclosure.querySelector('[data-sender-photo]'),
      initials: disclosure.querySelector('[data-sender-initials]'),
      details: card.querySelector('[data-sender-details]'),
      status: card.querySelector('[data-sender-status]'),
      controller: new AbortController(),
    };
    card.hidden = false;
    sender.toggle.setAttribute('aria-expanded', 'true');
    if (trusted && sender.key && disclosure.hasAttribute('data-sender-exchange')) {
      senderStatus(sender, 'Поиск в Exchange…');
      void fetchSender(sender, 'sender_contact');
      void fetchSender(sender, 'sender_photo');
    }
  }
  function syncMemoryReturn() {
    const screen = document.getElementById('screen');
    const address = screen?.dataset.screen || '';
    const buttons = document.querySelectorAll('[data-memory-return]');
    const memory = buttons.length > 0 && /^memory(?:$|[:@~/])/.test(address);
    if (!memory) {
      memoryOrigin = null;
    } else if (lastContent && !lastContent.memory) {
      const {address: from, search, filter} = lastContent;
      if (/^tasks:personal(?:$|[:@~/])/.test(from) && (from !== 'tasks:personal~wiki' || search)) {
        memoryOrigin = {address: from, search, filter};
      }
    }
    lastContent = {
      address, memory,
      search: screen?.querySelector('#search')?.defaultValue || '',
      filter: screen?.dataset.filter || '',
    };
    for (const button of buttons) {
      button.hidden = !memoryOrigin;
      if (memoryOrigin) {
        button.textContent = memoryOrigin.address.includes('@') ? '‹ К проекту'
          : memoryOrigin.address.startsWith('tasks:personal~wiki') ? '‹ Назад в Вики' : '‹ К задачам';
      }
    }
  }
  const mailDate = new Intl.DateTimeFormat('ru-RU', {day: 'numeric', month: 'long'});
  const mailDateID = date => [date.getFullYear(), date.getMonth() + 1, date.getDate()]
    .map(value => String(value).padStart(2, '0')).join('-');
  const mailTaskTarget = /^tasks:personal~(?:new|edit:[A-Za-z0-9_-]+)$/;
  const mailCalendarTarget = /^calendar:(?:new~\d{4}-\d{2}-\d{2}|event~[^\s#?&/]+)$/;
  function mailDayLinks(doc, tab, day) {
    const components = Array.isArray(doc?.components) ? doc.components : [];
    const calendar = tab === 'calendar';
    const allowed = calendar ? mailCalendarTarget : mailTaskTarget;
    const link = (entry, title, caption = '') => {
      const target = Array.isArray(entry?.actions) && entry.actions.find(action =>
        action?.action === '$goto' && typeof action.target === 'string' && allowed.test(action.target))?.target;
      return target && typeof title === 'string' && title ? {target, title, caption} : null;
    };
    const agenda = calendar && components.find(entry => entry?.style === 'calendar-agenda');
    const groups = calendar
      ? (Array.isArray(agenda?.children) ? agenda.children : []).filter(entry => entry?.id === day)
      : components.filter(entry => entry?.type === 'section');
    const rows = groups.map(group => ({
      title: calendar ? '' : group.title,
      rows: (Array.isArray(group.children) ? group.children : []).map(row => link(row, calendar ? row?.title : row?.subtitle, calendar ? row?.text : row?.caption)).filter(Boolean),
    })).filter(group => group.rows.length);
    const actions = (Array.isArray(doc?.toolbarActions) ? doc.toolbarActions : []).filter(action =>
      action?.target === (calendar ? 'calendar:new~' + day : 'tasks:personal~new'));
    return {rows, create: link({actions}, calendar ? 'Создать событие' : 'Добавить задачу')};
  }
  function mailContextLink({target, title, caption}, className) {
    const anchor = document.createElement('a');
    anchor.className = className;
    anchor.href = '#screen=' + encodeURIComponent(target);
    anchor.setAttribute('data-mail-context-link', '');
    anchor.textContent = title;
    if (typeof caption === 'string' && caption) {
      const meta = document.createElement('small');
      meta.textContent = caption;
      anchor.append(meta);
    }
    return anchor;
  }
  function positionMailDay() {
    if (mailWorkspace?.kind !== 'day') return;
    const {screen} = mailWorkspace;
    const header = screen.querySelector('.header');
    screen.style.setProperty('--mail-day-top', (header.offsetTop + header.offsetHeight) + 'px');
    screen.toggleAttribute('data-mail-day-docked', desktop.matches && screen.clientWidth >= 646);
  }
  async function loadMailDay(state) {
    state.pending?.abort();
    const request = new AbortController();
    state.pending = request;
    const {screen, tab, day} = state;
    const items = screen.querySelector('[data-mail-day-content]');
    const dates = screen.querySelector('[data-mail-dates]');
    dates.hidden = tab !== 'calendar';
    dates.querySelector('[data-mail-day-today]').textContent = mailDate.format(day);
    for (const button of screen.querySelectorAll('[data-mail-day-tab]')) {
      button.setAttribute('aria-pressed', String(button.dataset.mailDayTab === tab));
    }
    items.textContent = 'Загрузка…';
    items.setAttribute('aria-busy', 'true');
    const calendar = tab === 'calendar';
    const dayID = mailDateID(day);
    const path = calendar ? '/api/pwa/calendar?screen=calendar%3Aagenda~' + dayID : '/api/ui?screen=tasks%3Apersonal';
    const current = () => mailWorkspace === state && state.pending === request && state.kind === 'day' && screen.isConnected;
    try {
      const headers = calendar ? {'X-Sema-TZ': Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'} : {};
      const response = await fetch(path, {credentials: 'same-origin', cache: 'no-store', headers, signal: request.signal});
      if (!current()) return;
      if (!response.ok) {
        items.textContent = response.status === 401 || response.status === 403 ? 'Нет доступа' : 'Не удалось загрузить. Откройте панель снова.';
        return;
      }
      const links = mailDayLinks(await response.json(), tab, dayID);
      if (!current()) return;
      items.replaceChildren();
      if (links.create) items.append(mailContextLink(links.create, 'action'));
      for (const group of links.rows) {
        if (group.title) {
          const heading = document.createElement('h3');
          heading.textContent = group.title;
          items.append(heading);
        }
        items.append(...group.rows.map(link => mailContextLink(link, 'mail-day-row')));
      }
      if (!links.rows.length) {
        const empty = document.createElement('p');
        empty.textContent = calendar ? 'Нет событий на этот день' : 'Нет открытых задач';
        items.append(empty);
      }
    } catch {
      if (current()) items.textContent = 'Не удалось загрузить. Откройте панель снова.';
    } finally {
      if (current()) items.removeAttribute('aria-busy');
    }
  }
  function mailSection(state, kind, focus = false) {
    if (!state) return;
    state.pending?.abort();
    state.pending = null;
    const previous = state.kind;
    state.kind = kind;
    for (const button of state.screen.querySelectorAll('[data-mail-section]')) {
      const name = button.dataset.mailSection;
      const open = name === kind;
      button.setAttribute('aria-expanded', String(open));
      state.screen.querySelector('#mail-' + name).hidden = !open;
      if (focus && previous === name && !open) button.focus({preventScroll: true});
    }
    if (kind === 'day') {
      positionMailDay();
      if (focus) state.screen.querySelector('[data-mail-day-close]').focus({preventScroll: true});
      void loadMailDay(state);
    } else state.screen.removeAttribute('data-mail-day-docked');
  }
  function syncMailWorkspace() {
    const folders = document.getElementById('desk-mail-folders');
    const toggle = document.querySelector('[data-mail-folders]');
    if (folders && toggle) {
      folders.hidden = mailFoldersHidden;
      toggle.setAttribute('aria-expanded', String(!mailFoldersHidden));
      const label = mailFoldersHidden ? 'Развернуть ящики' : 'Свернуть ящики';
      toggle.setAttribute('aria-label', label);
      toggle.title = label;
    }
    const screen = document.getElementById('screen');
    const backAtMail = mailReturn?.opened && screen?.dataset.screen === mailReturn.address;
    if (screen !== mailWorkspace?.screen) {
      const previous = mailWorkspace;
      const keep = backAtMail ? mailReturn.panel : previous;
      previous?.pending?.abort();
      mailWorkspace = screen?.querySelector('#mail-day')
        ? {screen, kind: '', tab: keep?.tab || 'calendar', day: keep?.day || new Date(), pending: null}
        : null;
      if (mailWorkspace && keep?.kind === 'day') mailSection(mailWorkspace, 'day');
    }
    if (backAtMail) mailReturn = null;
    if (!mailReturn || !screen) return;
    const address = screen.dataset.screen || '';
    if (address === mailReturn.address) return;
    const related = address === mailReturn.target ||
      (mailReturn.target === 'ask' && (address.startsWith('chat:') || screen.dataset.contentParity === 'chat')) ||
      (mailReturn.target.startsWith('calendar:') && address.startsWith('calendar:')) ||
      (mailReturn.target.startsWith('tasks:personal') && address.startsWith('tasks:personal'));
    if (!related) { mailReturn = null; return; }
    mailReturn.opened = true;
    if (screen.querySelector('[data-mail-context-return]')) return;
    const back = document.createElement('button');
    back.type = 'button';
    back.className = 'action mail-context-return';
    back.setAttribute('data-mail-context-return', '');
    back.textContent = /mail-client:(received|letter)~/.test(mailReturn.address) ? '‹ К письму' : '‹ К почте';
    screen.prepend(back);
  }
  function mailClick(event) {
    if (event.target.closest('[data-mail-folders]')) {
      mailFoldersHidden = !mailFoldersHidden;
      try { localStorage.setItem('sema.desk.mail.folders', mailFoldersHidden ? 'closed' : 'open'); } catch {}
      syncMailWorkspace();
      return true;
    }
    const back = event.target.closest('[data-mail-context-return]');
    if (back && mailReturn) {
      const {address, search, filter, limit} = mailReturn;
      const params = new URLSearchParams({screen: address});
      if (search) params.set('search', search);
      if (filter) params.set('filter', filter);
      if (limit) params.set('limit', limit);
      htmx.ajax('GET', '/ui?' + params, {source: back, target: '#window', swap: 'innerHTML'});
      return true;
    }
    const state = mailWorkspace;
    if (!state) return false;
    const button = event.target.closest('[data-mail-section], [data-mail-day-close], [data-mail-day-tab], [data-mail-day-shift], [data-mail-day-today], [data-mail-context-link], [data-mail-search-focus]');
    if (!button || !state.screen.contains(button)) return false;
    const data = button.dataset;
    if (data.mailSection) mailSection(state, state.kind === data.mailSection ? '' : data.mailSection, true);
    else if (button.hasAttribute('data-mail-day-close')) mailSection(state, '', true);
    else if (button.hasAttribute('data-mail-search-focus')) {
      const list = document.querySelector('#panel.mail');
      const input = list?.querySelector('#search');
      if (input) {
        if ((!desktop.matches || bound?.parent.classList.contains('mail-compact')) && typeof sema !== 'undefined') sema.panel('panel', true);
        input.focus();
      }
    } else if (button.hasAttribute('data-mail-context-link')) {
      if (event.defaultPrevented || event.button || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return false;
      const target = new URLSearchParams(button.hash.slice(1)).get('screen');
      if (target !== 'ask' && !mailCalendarTarget.test(target || '') && !mailTaskTarget.test(target || '')) {
        event.preventDefault();
        return true;
      }
      const {screen} = state;
      mailReturn = {target, address: screen.dataset.screen, filter: screen.dataset.filter,
        limit: screen.dataset.limit, search: bound?.list.querySelector('#search')?.defaultValue || '',
        panel: {kind: state.kind, tab: state.tab, day: state.day}};
      event.preventDefault();
      htmx.ajax('GET', '/ui?' + new URLSearchParams({screen: target}), {source: button, target: '#window', swap: 'innerHTML'});
    } else {
      if (data.mailDayTab) state.tab = data.mailDayTab;
      else if (button.hasAttribute('data-mail-day-today')) state.day = new Date();
      else {
        const shifted = new Date(state.day);
        shifted.setDate(shifted.getDate() + Number(data.mailDayShift));
        state.day = shifted;
      }
      void loadMailDay(state);
    }
    return true;
  }
  function composeShortcut(event) {
    if (event.defaultPrevented || event.isComposing || event.repeat || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey ||
      !['c', 'с'].includes(event.key.toLowerCase()) ||
      event.target.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"], [aria-modal="true"]') ||
      document.querySelector('#desk-settings:not([hidden]), #window dialog[open], #window form[data-mail-compose]')) return;
    if (!document.querySelector('#screen[data-mail-workspace]')) return;
    const buttons = document.querySelectorAll('button[data-mail-compose-launch]');
    const compose = [...buttons].find(button => !button.disabled && button.getClientRects().length);
    if (!compose) return;
    event.preventDefault();
    compose.click();
  }
  function attach() {
    syncMemoryReturn();
    syncMailWorkspace();
    for (const viewport of document.querySelectorAll('.graph-viewport:not([data-positioned])')) {
      viewport.dataset.positioned = 'true';
      viewport.scrollLeft = (viewport.scrollWidth - viewport.clientWidth) / 2;
    }
    if (sender && (sender.card.hidden || !senderIsCurrent(sender))) closeSender();
    for (const avatar of document.querySelectorAll('.letter-avatar:not([data-tone])')) {
      const title = avatar.parentElement.querySelector('.letter-name .title, strong');
      if (!title) continue;
      const reader = title.matches('strong');
      const name = reader ? title.textContent.split('  ', 1)[0] : title.textContent;
      const initials = name.trim().split(/\s+/u).slice(0, 2)
        .map(word => word.match(/[\p{L}\p{N}]/u)?.[0] || '').join('').toUpperCase();
      if (!initials) continue;
      const label = avatar.querySelector('[data-sender-initials]') || avatar;
      label.textContent = initials;
      avatar.dataset.tone = reader ? 'accent' : ['accent', 'ok', 'warn'][initials.codePointAt(0) % 3];
    }
    const list = document.querySelector('#middle > #panel.mail');
    if (bound?.list === list) return;
    panes.disconnect();
    bound?.split.remove();
    bound?.parent.classList.remove('mail-compact');
    bound = null;
    if (!list) { scrollTop = 0; restoreFocus = false; mailSearch = false; reopenSearchPanel = false; return; }
    const parent = list.parentElement;
    const split = document.createElement('div');
    split.className = 'letter-split';
    split.tabIndex = 0;
    split.setAttribute('role','separator');
    split.setAttribute('aria-controls','panel');
    split.setAttribute('aria-orientation','vertical');
    split.setAttribute('aria-label','Ширина списка писем');
    split.setAttribute('aria-valuemin','248');
    list.after(split);
    bound = {list, split, parent};
    bindMailRows(list);
    measure();
    panes.observe(parent);
    list.scrollTop = scrollTop;
    const current = list.querySelector('.letter:not([hidden]) [aria-current], .letter:not([hidden]) .item.selected');
    if (mailSearch) {
      const reopen = reopenSearchPanel;
      queueMicrotask(() => {
        if (bound?.list !== list) return;
        if (reopen && typeof sema !== 'undefined') sema.panel('panel', true);
        list.querySelector('#search')?.focus({preventScroll: true});
      });
    } else if (current && !split.hidden) {
      if (restoreFocus) current.focus({preventScroll: true});
      current.scrollIntoView({block:'nearest'});
    }
    restoreFocus = false;
    mailSearch = false;
    reopenSearchPanel = false;
    split.addEventListener('keydown', (event) => {
      const current = list.getBoundingClientRect().width;
      const widths = {ArrowLeft: current - 12, ArrowRight: current + 12, Home: 248, End: 620, Enter: 0};
      if (!Object.hasOwn(widths, event.key)) return;
      event.preventDefault();
      setWidth(widths[event.key], true);
    });
    split.addEventListener('dblclick', () => setWidth(0, true));
    function resize(event, save) {
      if (!split.hasPointerCapture(event.pointerId)) return;
      setWidth(event.clientX - list.getBoundingClientRect().left, save);
    }
    split.addEventListener('pointerdown', event => {
      if (event.button === 0) split.setPointerCapture(event.pointerId);
    });
    split.addEventListener('pointermove', event => resize(event, false));
    split.addEventListener('pointerup', event => resize(event, true));
    list.addEventListener('keydown', event => {
      if (event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey) return;
      const rows = [...list.querySelectorAll('.letter:not([hidden]) button.item, .page button.item')];
      const index = rows.indexOf(event.target);
      if (index < 0) return;
      const next = {ArrowDown: index + 1, ArrowUp: index - 1, Home: 0, End: rows.length - 1}[event.key];
      if (typeof next !== 'number') return;
      event.preventDefault();
      rows[Math.max(0, Math.min(rows.length - 1, next))].focus();
    });
  }
  document.body.addEventListener('htmx:before:swap', event => {
    if (!bound) return;
    const source = event.detail?.ctx?.sourceElement;
    mailSearch = source?.id === 'search' && bound.list.contains(source);
    reopenSearchPanel = mailSearch && bound.list.classList.contains('open-sheet');
    scrollTop = mailSearch ? 0 : bound.list.scrollTop;
    restoreFocus = bound.list.contains(document.activeElement);
  });
  document.body.addEventListener('htmx:after:swap', attach);
  document.addEventListener('click', event => {
    if (mailClick(event)) return;
    const back = event.target.closest('[data-memory-return]');
    if (back) {
      if (!back.hidden && memoryOrigin && lastContent?.memory) {
        const {address, search, filter} = memoryOrigin;
        const params = new URLSearchParams({screen: address});
        if (search) params.set('search', search);
        if (filter) params.set('filter', filter);
        htmx.ajax('GET', '/ui?' + params, {source: back, target: '#window', swap: 'innerHTML'});
      }
      return;
    }
    const senderButton = event.target.closest('[data-sender-toggle], [data-sender-close]');
    if (senderButton) {
      const disclosure = senderButton.closest('.letter-sender-disclosure');
      if (!disclosure) return;
      if (sender?.disclosure === disclosure) closeSender(true);
      else if (senderButton.hasAttribute('data-sender-toggle')) openSender(disclosure, event.isTrusted);
      return;
    }
    const button = event.target.closest('[data-content-find], [data-content-clear]');
    if (!button) return;
    const input = button.closest('.filters-bar, .letter-search')?.querySelector('#search');
    if (!input) return;
    if (button.hasAttribute('data-content-clear')) input.value = '';
    input.dispatchEvent(new Event('content-find', { bubbles: true }));
  });
  document.addEventListener('keydown', event => {
    composeShortcut(event);
    if (event.key === 'Escape' && !event.defaultPrevented && mailWorkspace?.kind &&
      event.target.closest('.mail-assist, .mail-day, [data-mail-section]')) {
      event.preventDefault();
      mailSection(mailWorkspace, '', true);
      return;
    }
    if (event.isComposing || event.defaultPrevented || !['Enter', 'Escape'].includes(event.key)) return;
    if (event.key === 'Escape' && sender && sender.disclosure.contains(event.target)) {
      event.preventDefault();
      closeSender(true);
      return;
    }
    if (!event.target.matches('.letter-search #search, #screen:is([data-content-parity="files"],[data-content-parity="wiki"]) #search')) return;
    event.preventDefault();
    if (event.key === 'Escape') event.target.value = '';
    event.target.dispatchEvent(new Event('content-find', { bubbles: true }));
  });
  desktop.addEventListener('change', measure);
  attach();
})();
