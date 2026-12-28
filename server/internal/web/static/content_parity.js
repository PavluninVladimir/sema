/* Same split geometry as Workspace::view. Width is the only persisted preference. */
(() => {
  'use strict';
  const desktop = matchMedia('(min-width: 721px)');
  const key = 'sema.desk.mail.width';
  let chosen = 0, scrollTop = 0, restoreFocus = false, bound = null;
  let mailSearch = false, reopenSearchPanel = false;
  let folder = '', mailFilter = 'all';
  const expanded = new Set();
  const openSpamReview = new Set();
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
    const review = list.querySelector('[data-mail-spam-review]');
    if (review) {
      const currentFolder = list.dataset.mailFolder;
      review.open = openSpamReview.has(currentFolder);
      review.addEventListener('toggle', () => {
        if (!review.isConnected) return;
        if (review.open) openSpamReview.add(currentFolder);
        else openSpamReview.delete(currentFolder);
      });
    }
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
  const mailFonts = ['Arial, sans-serif', 'Georgia, serif', '"Courier New", monospace'];
  function mailJSON(raw) {
    try { return JSON.parse(raw) || {}; } catch { return {}; }
  }
  function mailOffsets(text, bytesToIndex) {
    let index = 0, bytes = 0;
    const offsets = new Map([[0, 0]]);
    for (const char of text) {
      const code = char.codePointAt(0);
      index += char.length;
      bytes += code < 128 ? 1 : code < 2048 ? 2 : char.length === 2 ? 4 : 3;
      offsets.set(bytesToIndex ? bytes : index, bytesToIndex ? index : bytes);
    }
    return offsets;
  }
  function pushMailRun(runs, start, end, mask) {
    if (!mask || start >= end) return;
    const last = runs.at(-1);
    if (last?.end === start && last.mask === mask) last.end = end;
    else runs.push({start, end, mask});
  }
  function readMailFormat(raw, text) {
    const saved = mailJSON(raw);
    const runs = [];
    if (Array.isArray(saved.runs) && saved.runs.length) {
      const offsets = mailOffsets(text, true);
      for (const run of saved.runs) {
        const start = offsets.get(run?.start), end = offsets.get(run?.end), mask = run?.mask;
        if (start >= (runs.at(-1)?.end || 0) && end > start && Number.isInteger(mask) && mask > 0 && mask <= 127)
          pushMailRun(runs, start, end, mask);
      }
    }
    return {runs, size: Number.isInteger(saved.size) && saved.size >= 9 && saved.size <= 32 ? saved.size : 12,
      face: [0, 1, 2].includes(saved.face) ? saved.face : 0, priority: [0, 1, 2].includes(saved.priority) ? saved.priority : 0};
  }
  function writeMailFormat(format, text) {
    const {runs, size, face, priority} = format;
    if (!runs.length && size === 12 && !face && !priority) return '';
    const offsets = runs.length ? mailOffsets(text, false) : new Map();
    return JSON.stringify({size, face, priority, runs: runs.map(({start, end, mask}) => ({start: offsets.get(start), end: offsets.get(end), mask}))});
  }
  function replaceMailRuns(runs, start, end, inserted, mask) {
    const next = [];
    const change = start + inserted - end;
    for (const run of runs) pushMailRun(next, run.start, Math.min(run.end, start), run.mask);
    pushMailRun(next, start, start + inserted, mask);
    for (const run of runs) pushMailRun(next, Math.max(run.start, end) + change, run.end + change, run.mask);
    return next;
  }
  const mailMaskAt = (runs, index) => runs.find(run => run.start <= index && index < run.end)?.mask || 0;
  function styleMailRange(runs, start, end, style) {
    const points = [...new Set([start, end, ...runs.flatMap(run => [run.start, run.end])])].sort((a, b) => a - b);
    const next = [];
    let i = 0;
    for (let j = 0; j + 1 < points.length; j++) {
      const a = points[j], b = points[j + 1];
      while (i < runs.length && runs[i].end <= a) i++;
      const mask = runs[i]?.start <= a ? runs[i].mask : 0;
      pushMailRun(next, a, b, a >= start && b <= end ? style(mask) : mask);
    }
    return next;
  }
  function changedMailRange(old, text, before) {
    const difference = text.length - old.length;
    if (before) {
      let {start, end} = before;
      if (start === end && difference < 0 && before.type.endsWith('Backward')) start = Math.max(0, start + difference);
      if (start === end && difference < 0 && before.type.endsWith('Forward')) end = Math.min(old.length, end - difference);
      if (end + difference >= start && old.slice(0, start) === text.slice(0, start) && old.slice(end) === text.slice(end + difference))
        return {start, end, inserted: end + difference - start};
    }
    let start = 0, end = old.length, right = text.length;
    while (start < end && start < right && old[start] === text[start]) start++;
    if (start > 0 && /[\uD800-\uDBFF]/.test(old[start - 1]) && /[\uDC00-\uDFFF]/.test(old[start] || '')) start--;
    while (end > start && right > start && old[end - 1] === text[right - 1]) { end--; right--; }
    if (/[\uDC00-\uDFFF]/.test(old[end] || '')) { end++; right++; }
    return {start, end, inserted: right - start};
  }
  const signatureText = raw => {
    const {text} = mailJSON(raw);
    return typeof text === 'string' && text ? '\n\n' + text.replace(/\r\n?/g, '\n') : '';
  };
  function mailSignatureMatches(text, start, signature) {
    const end = start + signature.length;
    return text.startsWith(signature, start) && (end === text.length || text[end] === '\n' || signature.endsWith('\n'));
  }
  function mailSignatureRange(text, signature, fresh) {
    if (!signature) return fresh || !text ? {start: 0, end: 0} : null;
    if (fresh && mailSignatureMatches(text, 0, signature)) return {start: 0, end: signature.length};
    let range = null;
    for (let start = text.indexOf(signature); start !== -1; start = text.indexOf(signature, start + 1)) {
      if (!mailSignatureMatches(text, start, signature)) continue;
      if (range) return null;
      range = {start, end: start + signature.length};
    }
    return range;
  }
  function shiftMailSignature(range, start, end, inserted) {
    if (!range) return null;
    if (end <= range.start) {
      const move = start + inserted - end;
      return {start: range.start + move, end: range.end + move};
    }
    return start >= range.end ? range : null;
  }
  function mailListEdits(text, start, end, numbered) {
    const from = text.lastIndexOf('\n', start - 1) + 1;
    const nextLine = text.indexOf('\n', end);
    const to = start !== end && text[end - 1] === '\n' ? end - 1 : nextLine < 0 ? text.length : nextLine;
    let position = start === 0 ? 0 : from;
    const lines = text.slice(position, to).split('\n');
    const pattern = numbered ? /^\d+\. / : /^• /;
    const remove = lines.every(line => pattern.test(line));
    return lines.map((line, i) => {
      const edit = {start: position, end: position + (line.match(/^(?:\d+\. |• )/)?.[0].length || 0),
        value: remove ? '' : numbered ? `${i + 1}. ` : '• '};
      position += line.length + 1;
      return edit;
    }).reverse();
  }
  function attachMailEditor(form) {
    const tools = form?.querySelector('[data-mail-format-tools][hidden]');
    const formatField = form?.querySelector('input[type=hidden][name=format]');
    const signatureField = form?.querySelector('input[type=hidden][name=signature]');
    const body = form?.querySelector('textarea[name=body]');
    if (!tools || !formatField || !body) return;
    const preview = form.querySelector('[data-mail-format-preview]');
    const output = preview.querySelector('[data-mail-formatted-body]');
    const status = tools.querySelector('[data-mail-format-status]');
    const sender = signatureField && form.querySelector('select[data-mail-signatures]');
    const controls = [...tools.querySelectorAll('[data-mail-mask]')];
    const brushButton = tools.querySelector('[data-mail-tool=brush]');
    let text = body.value, format = readMailFormat(formatField.value, text), before, paint, brush;
    const fresh = !form.closest('#screen')?.dataset.screen.startsWith('mail-client:draft~');
    let trackedSignature = signatureText(signatureField?.value);
    let signature = signatureField && mailSignatureRange(text, trackedSignature, fresh);
    const maskAtCaret = () => paint?.index === body.selectionStart ? paint.mask :
      mailMaskAt(format.runs, body.selectionStart - (body.selectionStart === body.selectionEnd && body.selectionStart > 0 ? 1 : 0));
    const updateButtons = () => {
      const mask = maskAtCaret();
      controls.forEach(button => button.setAttribute('aria-pressed', String(!!(mask & Number(button.dataset.mailMask)))));
      brushButton.setAttribute('aria-pressed', String(brush != null));
      brushButton.setAttribute('aria-label', brush == null ? 'Копировать оформление' : 'Применить скопированное оформление');
    };
    function renderPreview() {
      const fragment = document.createDocumentFragment();
      let position = 0;
      for (const {start, end, mask} of format.runs) {
        fragment.append(text.slice(position, start));
        const span = document.createElement('span');
        span.className = ['bold', 'italic', 'underline', 'strike', 'ink', 'mark', 'table']
          .filter((_, bit) => mask & (1 << bit)).map(name => 'mail-' + name).join(' ');
        span.textContent = text.slice(start, end);
        fragment.append(span);
        position = end;
      }
      fragment.append(text.slice(position));
      output.replaceChildren(fragment);
    }
    function sync(show = false) {
      if (trackedSignature && (!signature || !mailSignatureMatches(text, signature.start, trackedSignature))) {
        signature = null;
        trackedSignature = signatureField.value = '';
      }
      formatField.value = writeMailFormat(format, text);
      for (const el of [body, output]) {
        el.style.fontFamily = mailFonts[format.face];
        el.style.setProperty('--mail-format-size', format.size + 'pt');
      }
      if (show) preview.open = true;
      if (preview.open) renderPreview();
      updateButtons();
    }
    function edit(start, end, inserted, mask) {
      format.runs = replaceMailRuns(format.runs, start, end, inserted, mask);
      signature = shiftMailSignature(signature, start, end, inserted);
    }
    body.addEventListener('beforeinput', event => {
      before = {start: body.selectionStart, end: body.selectionEnd, type: event.inputType || ''};
    });
    body.addEventListener('input', () => {
      if (text !== body.value) {
        const {start, end, inserted} = changedMailRange(text, body.value, before);
        const mask = paint?.index === start ? paint.mask : mailMaskAt(format.runs, Math.max(0, start - (end === start ? 1 : 0)));
        edit(start, end, inserted, mask);
        if (paint?.index === start) paint.index = start + inserted;
        else paint = undefined;
        text = body.value;
        sync();
      }
      before = undefined;
    });
    body.addEventListener('select', updateButtons);
    body.addEventListener('keyup', updateButtons);
    body.addEventListener('pointerup', updateButtons);
    preview.addEventListener('toggle', () => { if (preview.open) renderPreview(); });
    const sizes = tools.querySelector('[data-mail-style=size]');
    if (![...sizes.options].some(option => Number(option.value) === format.size)) {
      const option = document.createElement('option');
      option.value = option.textContent = String(format.size);
      sizes.append(option);
    }
    for (const control of tools.querySelectorAll('[data-mail-style]')) {
      const key = control.dataset.mailStyle;
      control.value = String(format[key]);
      control.addEventListener('change', () => {
        format[key] = Number(control.value);
        sync(key !== 'priority');
        body.dispatchEvent(new Event('input', {bubbles: true}));
      });
    }
    tools.addEventListener('pointerdown', event => {
      if (event.button === 0 && event.target.closest('button')) event.preventDefault();
    });
    tools.addEventListener('click', event => {
      const tool = event.target.closest('[data-mail-mask], [data-mail-tool]');
      if (!tool) return;
      const start = body.selectionStart, end = body.selectionEnd;
      const mask = maskAtCaret(), bit = Number(tool.dataset.mailMask), op = tool.dataset.mailTool;
      if (op === 'brush' && brush == null) {
        brush = mask;
        updateButtons();
        return;
      }
      if (op === 'bullet' || op === 'number') {
        for (const change of mailListEdits(text, start, end, op === 'number')) {
          const inherited = mailMaskAt(format.runs, change.start);
          edit(change.start, change.end, change.value.length, inherited);
          body.setRangeText(change.value, change.start, change.end, 'preserve');
        }
        text = body.value;
        paint = undefined;
      } else if (op === 'table') {
        const prefix = start && text[start - 1] !== '\n' ? '\n' : '';
        const table = start === end ? 'Столбец 1\tСтолбец 2\nЯчейка 1\tЯчейка 2' :
          text.slice(start, end).split('\n').map(line => line.includes('\t') ? line : line + '\t ').join('\n');
        const value = prefix + table + '\n';
        edit(start, end, value.length, 64);
        body.setRangeText(value, start, end, 'select');
        text = body.value;
        paint = undefined;
      } else {
        const style = value => op === 'clear' ? value & 64 : op === 'brush' ? (value & 64) | (brush & 63) :
          mask & bit ? value & ~bit : value | bit;
        if (start === end) paint = {index: start, mask: style(mask)};
        else format.runs = styleMailRange(format.runs, start, end, style);
        if (op === 'brush') brush = undefined;
      }
      body.focus({preventScroll: true});
      sync(true);
      body.dispatchEvent(new Event('input', {bubbles: true}));
    });
    sender?.addEventListener('change', () => {
      const raw = sender.selectedOptions[0]?.dataset.mailSignature || '';
      const old = trackedSignature, next = signatureText(raw);
      if (!signature || old && !mailSignatureMatches(body.value, signature.start, old)) {
        signature = null;
        trackedSignature = signatureField.value = '';
        status.textContent = old || next ? 'Проверьте подпись после смены ящика.' : '';
        return;
      }
      const {start, end} = signature;
      if (old !== next) {
        edit(start, end, next.length, 0);
        body.setRangeText(next, start, end, 'preserve');
        text = body.value;
        signature = {start, end: start + next.length};
        paint = undefined;
      }
      trackedSignature = next;
      signatureField.value = raw;
      status.textContent = '';
      sync();
      if (old !== next) body.dispatchEvent(new Event('input', {bubbles: true}));
    });
    body.dataset.mailFormatBound = '';
    sync();
    tools.hidden = preview.hidden = false;
  }
  function attach() {
    syncMemoryReturn();
    syncMailWorkspace();
    const editor = document.querySelector('#screen form[data-mail-compose]:has(input[type=hidden][name=signature])');
    if (editor) attachMailEditor(editor);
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
  document.addEventListener('sema:format-editor', event => {
    if (event.target.matches?.('[data-mail-format-host]')) attachMailEditor(event.target);
  });
  desktop.addEventListener('change', measure);
  attach();
})();

/* Редактор общей с Desk книги подписей. */
(() => {
  'use strict';
  const maxLogoBytes = 256 * 1024;
  const maxBookBytes = 2 * 1024 * 1024;
  const editorSelector = 'form[data-signature-editor]';
  const fields = ['name', 'text', 'format', 'logo'];
  const mounted = new WeakSet();
  const fallbackName = 'Без названия';
  const removedDefault = (value, removed) => value === removed + 1 ? 0 : value > removed + 1 ? value - 1 : value;

  function readBook(raw) {
    const book = JSON.parse(raw);
    if (!Array.isArray(book?.items) || book.items.length > 16) throw Error('Не удалось открыть подписи ящика');
    const items = book.items.map(item => {
      if (!item || typeof item !== 'object') throw Error('Не удалось открыть подписи ящика');
      return Object.fromEntries(fields.map(key => [key, typeof item[key] === 'string' ? item[key] : '']));
    });
    const selection = value => Number.isInteger(value) && value >= 1 && value <= items.length ? value : 0;
    return {items, new: selection(book.new), reply: selection(book.reply)};
  }
  function logoURL(encoded) {
    if (!encoded || encoded.length > Math.ceil(maxLogoBytes / 3) * 4 || encoded.length % 4 ||
      !/^[A-Za-z0-9+/]+={0,2}$/.test(encoded)) return '';
    const mime = encoded.startsWith('iVBORw0KGgo') ? 'image/png' : encoded.startsWith('/9j/') ? 'image/jpeg' : '';
    return mime ? 'data:' + mime + ';base64,' + encoded : '';
  }
  async function readLogo(file) {
    if (file.size > maxLogoBytes) throw Error('Размер логотипа не должен превышать 256 КБ');
    const url = await new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result);
      reader.onerror = () => reject(Error('Не удалось прочитать логотип'));
      reader.readAsDataURL(file);
    });
    const encoded = String(url).slice(String(url).indexOf(',') + 1);
    const safeURL = logoURL(encoded);
    if (!safeURL) throw Error('Выберите PNG или JPEG');
    const image = new Image();
    image.src = safeURL;
    await image.decode().catch(() => { throw Error('Не удалось прочитать изображение'); });
    if (!image.naturalWidth || !image.naturalHeight || image.naturalWidth > 2048 || image.naturalHeight > 1200)
      throw Error('Максимальный размер логотипа 2048 × 1200 пикселей');
    return encoded;
  }
  function mount(form) {
    if (mounted.has(form)) return;
    mounted.add(form);
    const find = name => form.querySelector('[data-signature-' + name + ']');
    const status = find('status');
    function show(message = '', error = false) {
      status.textContent = message;
      status.hidden = !message;
      status.toggleAttribute('data-error', error);
    }
    let book;
    try { book = readBook(form.dataset.signatureBook); }
    catch { show('Не удалось открыть подписи ящика', true); return; }
    form.removeAttribute('data-signature-book');
    const controls = find('controls');
    const list = find('list');
    const empty = find('empty');
    const title = find('name');
    const add = find('add');
    const remove = find('remove');
    const rename = find('rename');
    const format = find('format');
    const formatTemplate = find('format-template');
    const logo = find('logo');
    const file = find('file');
    const preview = find('image');
    const logoLabel = find('logo-label');
    const clearLogo = find('clear-logo');
    const save = form.querySelector('button[type="submit"]');
    const defaults = [...form.querySelectorAll('[data-signature-default]')];
    const pending = new Map();
    let selected = book.items.length ? 0 : -1;
    let saving = false;
    let editor;
    const selectedItem = () => book.items[selected];
    const label = item => item.name.trim() || fallbackName;

    function stash() {
      if (!editor) return;
      const {item, body, data, initialText, initialFormat} = editor;
      item.name = title.value;
      if (body.value !== initialText || data.value !== initialFormat) {
        item.text = body.value;
        item.format = data.value;
      }
    }
    function updateLogo() {
      const src = logoURL(selectedItem()?.logo);
      logoLabel.textContent = src ? 'Заменить логотип' : 'Добавить логотип';
      clearLogo.hidden = !selectedItem()?.logo;
      preview.hidden = !src;
      if (src) preview.src = src;
      else preview.removeAttribute('src');
    }
    function updatePending() { save.disabled = pending.size > 0; }
    function render() {
      list.replaceChildren(...book.items.map((item, index) => {
        const row = document.createElement('button');
        row.type = 'button';
        row.className = 'action';
        row.setAttribute('aria-pressed', String(index === selected));
        row.textContent = label(item);
        row.addEventListener('click', () => {
          if (index === selected) return;
          stash();
          selected = index;
          render();
          list.children[index]?.focus();
        });
        return row;
      }));
      for (const select of defaults) {
        select.replaceChildren(new Option('Без подписи', '0'),
          ...book.items.map((item, index) => new Option(label(item), String(index + 1))));
        select.value = String(book[select.dataset.signatureDefault]);
        select.disabled = !book.items.length;
      }
      const item = selectedItem();
      empty.hidden = !!item;
      title.hidden = !item;
      logo.hidden = !item;
      add.disabled = book.items.length >= 16;
      remove.disabled = rename.disabled = !item;
      title.value = item?.name || '';
      file.value = '';
      updateLogo();
      updatePending();
      editor = null;
      format.replaceChildren();
      if (!item) return;
      const host = formatTemplate.content.firstElementChild.cloneNode(true);
      const body = host.querySelector('textarea[name="body"]');
      const data = host.querySelector('input[name="format"]');
      body.value = item.text;
      data.value = item.format;
      format.append(host);
      host.dispatchEvent(new Event('sema:format-editor', {bubbles: true}));
      const priority = host.querySelector('[data-mail-style="priority"]');
      if (priority) priority.closest('label').hidden = true;
      editor = {item, body, data, initialText: body.value, initialFormat: data.value};
    }

    title.addEventListener('input', () => {
      const item = selectedItem();
      if (!item) return;
      item.name = title.value;
      list.children[selected].textContent = label(item);
      for (const select of defaults) select.options[selected + 1].textContent = label(item);
    });
    for (const select of defaults) {
      select.addEventListener('change', () => { book[select.dataset.signatureDefault] = Number(select.value); });
    }
    add.addEventListener('click', () => {
      stash();
      let n = 1, name;
      do { name = ['Новое письмо', 'Ответ на письмо'][n - 1] || 'Подпись ' + n; n++; }
      while (book.items.some(item => item.name.trim().toLowerCase() === name.toLowerCase()));
      selected = book.items.push({name, text: '', format: '', logo: ''}) - 1;
      render();
      title.focus();
      title.select();
    });
    rename.addEventListener('click', () => { title.focus(); title.select(); });
    remove.addEventListener('click', () => {
      stash();
      pending.delete(selectedItem());
      book.items.splice(selected, 1);
      book.new = removedDefault(book.new, selected);
      book.reply = removedDefault(book.reply, selected);
      selected = Math.min(selected, book.items.length - 1);
      render();
      (list.children[selected] || add).focus();
    });
    clearLogo.addEventListener('click', () => {
      const item = selectedItem();
      if (!item) return;
      pending.delete(item);
      item.logo = '';
      updateLogo();
      updatePending();
      file.focus();
    });
    file.addEventListener('change', async () => {
      const item = selectedItem();
      const picked = file.files?.[0];
      file.value = '';
      if (!item || !picked) return;
      const upload = readLogo(picked);
      pending.set(item, upload);
      updatePending();
      try {
        const encoded = await upload;
        if (pending.get(item) !== upload) return;
        item.logo = encoded;
        if (item === selectedItem()) updateLogo();
        show();
      } catch (error) {
        if (pending.get(item) === upload) show(error.message, true);
      } finally {
        if (pending.get(item) === upload) pending.delete(item);
        updatePending();
      }
    });
    form.addEventListener('submit', async event => {
      event.preventDefault();
      event.stopPropagation();
      if (saving || pending.size) return;
      stash();
      const raw = JSON.stringify(book);
      if (new TextEncoder().encode(raw).length > maxBookBytes) {
        show('Общий размер подписей превышает 2 МБ', true);
        return;
      }
      saving = true;
      controls.disabled = true;
      show('Сохраняю…');
      try {
        const response = await fetch('/do', {
          method: 'POST', credentials: 'same-origin', cache: 'no-store', redirect: 'error',
          headers: {'HX-Request': 'true', 'X-Sema-Save': '1'},
          body: new URLSearchParams({action: 'desk_mail_signature', screen: form.dataset.signatureScreen,
            target: form.dataset.signatureAccount, book: raw}),
        });
        if (!response.ok) {
          show(response.status === 401 || response.status === 403 ? 'Нет доступа к подписям этого ящика' : 'Не удалось сохранить подписи', true);
          return;
        }
        const result = await response.json();
        if (result?.ок === true) show('Подписи сохранены');
        else show(typeof result?.ошибка === 'string' ? result.ошибка : 'Не удалось сохранить подписи', true);
      } catch { show('Не удалось сохранить подписи', true); }
      finally {
        controls.disabled = saving = false;
      }
    });
    render();
    controls.disabled = false;
  }

  if (typeof MutationObserver === 'undefined') return;
  for (const form of document.querySelectorAll(editorSelector)) mount(form);
  const observer = new MutationObserver(records => {
    for (const record of records) for (const node of record.addedNodes) {
      if (node.nodeType !== 1) continue;
      if (node.matches(editorSelector)) mount(node);
      for (const form of node.querySelectorAll(editorSelector)) mount(form);
    }
  });
  observer.observe(document.body, {childList: true, subtree: true});
})();
