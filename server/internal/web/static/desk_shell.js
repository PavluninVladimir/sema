'use strict';

(() => {
  const root = document.documentElement;
  const systemTheme = matchMedia('(prefers-color-scheme: dark)');
  const phone = matchMedia('(max-width: 720px)');
  const compactCentre = matchMedia('(max-width: 1429px)');
  const compactWithPanel = matchMedia('(max-width: 1649px)');
  const themes = new Set(['system', 'light', 'dark', 'night']);
  const themeKey = 'sema.desk.theme';
  const sidebarKey = 'sema.desk.sidebar';

  function read(key) {
    try { return localStorage.getItem(key); } catch { return null; }
  }

  function store(key, value) {
    try { localStorage.setItem(key, value); } catch { /* Выбор остаётся в этом окне. */ }
  }

  function themeChoice(value) { return themes.has(value) ? value : 'system'; }
  let choice = themeChoice(read(themeKey));
  let sidebar = read(sidebarKey) !== 'closed';
  const contextOpen = new Map();

  function applyTheme() {
    const effective = choice === 'system' ? (systemTheme.matches ? 'dark' : 'light') : choice;
    root.dataset.deskTheme = effective;
    const themeColor = document.querySelectorAll('meta[name="theme-color"]');
    const palette = { light: '#FBFAF7', dark: '#1B1D22', night: '#0B0E15' };
    if (themeColor.length) {
      themeColor[0].removeAttribute('media');
      themeColor[0].content = palette[effective];
      Array.from(themeColor).slice(1).forEach((meta) => meta.remove());
    }
    document.querySelectorAll('[data-desk-theme-choice]').forEach((button) => {
      button.setAttribute('aria-pressed', String(button.dataset.deskThemeChoice === choice));
    });
  }

  function applySidebar() {
    root.dataset.deskSidebar = sidebar ? 'open' : 'closed';
    const hint = sidebar ? 'Скрыть боковое меню' : 'Показать боковое меню';
    document.querySelectorAll('[data-desk-menu-toggle]').forEach((button) => {
      button.title = hint;
      button.setAttribute('aria-label', hint);
      button.setAttribute('aria-expanded', String(sidebar));
      const controlled = Array.from(document.querySelectorAll('[data-desk-collapsible][id]'), (node) => node.id);
      if (controlled.length) button.setAttribute('aria-controls', controlled.join(' '));
    });
  }

  function closeMenu(menu) {
    menu.open = false;
    menu.querySelector('summary')?.focus({ preventScroll: true });
  }

  function keyboardItems(event, options) {
    if (!options.length || !['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return false;
    const step = ['ArrowUp', 'ArrowLeft'].includes(event.key) ? -1 : 1;
    const active = options.indexOf(document.activeElement);
    const index = event.key === 'Home' ? 0 : event.key === 'End' ? options.length - 1
      : (active + step + options.length) % options.length;
    options[index].focus();
    event.preventDefault();
    return true;
  }

  document.addEventListener('click', (event) => {
    const theme = event.target.closest('[data-desk-theme-choice]');
    if (theme) {
      choice = themeChoice(theme.dataset.deskThemeChoice);
      store(themeKey, choice);
      applyTheme();
      closeMenu(theme.closest('[data-desk-theme-menu]'));
      return;
    }
    if (event.target.closest('[data-desk-menu-toggle]')) {
      sidebar = !sidebar;
      applySidebar();
      store(sidebarKey, sidebar ? 'open' : 'closed');
    }
    document.querySelectorAll('[data-desk-theme-menu][open]').forEach((menu) => {
      if (!menu.contains(event.target)) menu.open = false;
    });
  });

  document.addEventListener('keydown', (event) => {
    if (event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey) return;
    const theme = event.target.closest('[data-desk-theme-menu][open]');
    if (theme && event.key === 'Escape') {
      closeMenu(theme);
      event.preventDefault();
      return;
    }
    if (theme && keyboardItems(event, Array.from(theme.querySelectorAll('button')))) return;
    const menu = event.target.closest('.row-menu[open]');
    if (menu && event.key === 'Escape') {
      closeMenu(menu);
      event.preventDefault();
      return;
    }
    if (menu) {
      const items = [...menu.querySelectorAll('.dropdown button:not(:disabled), .dropdown a[href]')];
      if (keyboardItems(event, items.filter((item) => item.getClientRects().length))) return;
    }
    if (event.key === 'Escape' && closeRolePreferences(event.target)) {
      event.preventDefault();
      return;
    }
    const tabs = event.target.closest('[role="tablist"]');
    if (tabs && event.target.matches('[role="tab"]') && ['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) {
      keyboardItems(event, Array.from(tabs.querySelectorAll('[role="tab"]:not([aria-disabled="true"])')));
    }
  });
  systemTheme.addEventListener('change', applyTheme);
  addEventListener('storage', (event) => {
    if (event.key === themeKey) { choice = themeChoice(event.newValue); applyTheme(); }
    if (event.key === sidebarKey) { sidebar = event.newValue !== 'closed'; applySidebar(); }
  });
  addEventListener('DOMContentLoaded', () => { applyTheme(); applySidebar(); });
  document.body.addEventListener('htmx:before:swap', () => {
    for (const group of document.querySelectorAll('[data-desk-context-key]')) {
      if (group.dataset.deskContextKey) contextOpen.set(group.dataset.deskContextKey, group.open);
    }
  });
  document.body.addEventListener('htmx:after:swap', () => {
    applyTheme();
    applySidebar();
    for (const group of document.querySelectorAll('[data-desk-context-key]')) {
      if (contextOpen.has(group.dataset.deskContextKey)) group.open = contextOpen.get(group.dataset.deskContextKey);
    }
  });
  applyTheme();
  applySidebar();

  const settingsAddress = (address) => typeof address === 'string' && /^settings(?:[:~@][^\r\n]*)?$/.test(address);
  const deskFragments = new Map([
    ['GET', new Set(['/ui'])],
    ['POST', new Set(['/do', '/upload'])],
  ]);
  let centre;

  function ownURL(raw, method) {
    if (!raw) return null;
    try {
      const url = new URL(raw, location.origin);
      return url.origin === location.origin && deskFragments.get(method)?.has(url.pathname) ? url : null;
    } catch { return null; }
  }

  function connectionAddress(raw) {
    try {
      const url = new URL(raw);
      if (url.username || url.password || url.search || url.hash || url.pathname !== '/') return null;
      const local = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname);
      if (url.protocol === 'https:' || (local && url.protocol === 'http:')) return url.origin;
    } catch { /* Адрес проверяется перед открытием другой вкладки. */ }
    return null;
  }

  function settingsFocus(scope, previous, sameAddress) {
    if (!previous) return null;
    if (sameAddress && scope.contains(previous)) return previous;
    if (previous.matches('[role="tab"]')) {
      const label = previous.closest('[role="tablist"]')?.getAttribute('aria-label');
      const list = Array.from(scope.querySelectorAll('[role="tablist"]')).find((item) => item.getAttribute('aria-label') === label);
      return list?.querySelector('[role="tab"][aria-selected="true"]');
    }
    if (!sameAddress) return null;
    if (previous.id) return scope.querySelector('#' + CSS.escape(previous.id));
    const attribute = previous.hasAttribute?.('hx-vals') ? 'hx-vals' : 'data-centre-hx-vals';
    const action = previous.getAttribute(attribute);
    if (action) {
      return Array.from(scope.querySelectorAll('[' + attribute + ']'))
        .find((item) => item.tagName === previous.tagName && item.name === previous.name &&
          item.getAttribute(attribute) === action);
    }
    if (previous.matches('button[type="submit"][name]')) {
      return Array.from(scope.querySelectorAll('button[type="submit"][name]'))
        .find((item) => item.name === previous.name && item.value === previous.value);
    }
    return null;
  }

  function settingsError(fragment) {
    // /do may return the same screen with a validation error and HTTP 200.
    return fragment.querySelector('.feed > .column > .error:first-child')?.textContent.trim();
  }

  function moveSettingsSearch(doc, fragment) {
    if (fragment.dataset.screen !== 'settings:models~list' && fragment.dataset.contentParity !== 'agents') return;
    const searchBox = doc.querySelector('#panel .panel-search');
    if (!searchBox) return;
    const filters = fragment.querySelector('.filters-bar');
    if (filters) {
      filters.prepend(searchBox);
    } else {
      const feed = fragment.querySelector('.feed');
      if (!feed) return;
      const bar = doc.createElement('div');
      bar.className = 'filters-bar';
      bar.append(searchBox);
      feed.before(bar);
    }
  }

  function settingsSearchURL(field, address) {
    const url = ownURL(field.getAttribute('data-centre-hx-get'), 'GET');
    if (url?.searchParams.get('screen') !== address) return null;
    const term = field.value.trim();
    if (term) url.searchParams.set('search', term);
    else url.searchParams.delete('search');
    return url;
  }

  function rememberRolePreferences(scope) {
    return new Set(Array.from(scope.querySelectorAll('details[data-role-preferences][open]'),
      (details) => details.dataset.rolePreferences));
  }

  function restoreRolePreferences(scope, expanded) {
    for (const details of scope.querySelectorAll('details[data-role-preferences]')) {
      details.open = expanded.has(details.dataset.rolePreferences);
    }
  }

  const confirmedRoleChoices = new WeakSet();
  async function confirmRoleChoice(event) {
    const field = event.target;
    if (!field.matches('select[data-role-confirm]') || confirmedRoleChoices.has(field)) return;
    event.stopImmediatePropagation();
    const previous = Array.from(field.options).find((option) => option.defaultSelected)?.value ?? '';
    const selected = field.value;
    if (previous === selected) return;
    const accepted = await sema.confirm(field.dataset.roleConfirm, 'Продолжить', false);
    if (!field.isConnected || field.value !== selected) return;
    field.focus({ preventScroll: true });
    if (!accepted) {
      field.value = previous;
      return;
    }
    confirmedRoleChoices.add(field);
    field.dispatchEvent(new Event('change', { bubbles: true }));
    confirmedRoleChoices.delete(field);
  }

  function closeRolePreferences(target) {
    const details = target.closest('details[data-role-preferences][open]');
    if (!details) return false;
    details.open = false;
    details.querySelector('summary').focus({ preventScroll: true });
    return true;
  }

  function setupCentre() {
    const template = document.getElementById('centre-template');
    if (!template) return null;
    const panel = template.content.firstElementChild.cloneNode(true);
    const find = (selector) => panel.querySelector(selector);
    const body = find('[data-centre-document]');
    const catalog = find('.desk-settings-catalog');
    const profile = find('.centre-profile');
    const agenda = find('[data-centre-agenda]');
    const list = find('[data-centre-list]');
    const searchForm = find('[data-centre-search]');
    const search = searchForm.querySelector('input');
    const back = find('[data-centre-back]');
    const info = find('[data-centre-state]');
    const retry = find('[data-centre-retry]');
    const scroller = find('.desk-settings-scroll');
    const heading = find('#centre-title');
    const close = find('[data-centre-close]');
    const background = document.getElementById('window');
    const viewport = window.visualViewport;
    let launch, address = 'settings', request, loading = false, writing = false, scrollPosition = 0;
    let searchTimer, screenSearchTimer, lastRetry, highlight, lastFocus;
    const partRequests = new WeakMap();
    const partSearchTimers = new WeakMap();

    function show(message = '', again = null) {
      info.textContent = message;
      retry.hidden = !again;
      lastRetry = again;
    }

    function fit() {
      if (panel.hidden) return;
      agenda.hidden = !background.querySelector('[data-centre-has-agenda]');
      const contextPanel = !!background.querySelector('#panel') || !!background.querySelector('.desk-context');
      root.toggleAttribute('data-desk-centre-panel', contextPanel);
      const overlay = compactCentre.matches || (contextPanel && compactWithPanel.matches);
      const recapture = overlay && !background.inert && background.contains(document.activeElement);
      background.inert = overlay;
      if (overlay) panel.setAttribute('role', 'dialog');
      else panel.removeAttribute('role');
      if (overlay) panel.setAttribute('aria-modal', 'true');
      else panel.removeAttribute('aria-modal');
      background.querySelectorAll('[data-centre-open]').forEach((button) => button.setAttribute('aria-expanded', 'true'));
      const fitViewport = overlay && viewport?.scale === 1;
      panel.style.top = fitViewport ? viewport.offsetTop + 'px' : '';
      panel.style.maxHeight = fitViewport ? viewport.height + 'px' : '';
      if (recapture) focusCentre();
      const active = document.activeElement;
      if (!fitViewport || !scroller.contains(active)) return;
      const clip = scroller.getBoundingClientRect();
      const box = active.getBoundingClientRect();
      if (box.bottom > clip.bottom - 8) scroller.scrollTop += box.bottom - clip.bottom + 8;
      else if (box.top < clip.top + 8) scroller.scrollTop -= clip.top + 8 - box.top;
    }

    function showCatalog(focus = false) {
      address = 'settings';
      highlight = '';
      lastFocus = null;
      body.hidden = true;
      catalog.hidden = false;
      profile.hidden = false;
      searchForm.hidden = false;
      back.hidden = true;
      heading.textContent = 'Настройки';
      scroller.scrollTop = 0;
      if (focus) search.focus();
    }

    async function catalogRequest() {
      request?.abort();
      const controller = new AbortController();
      request = controller;
      loading = true;
      list.replaceChildren();
      const query = search.value.trim();
      show('Загружаю доступные настройки…');
      try {
        const url = '/api/ui?' + new URLSearchParams({ screen: 'settings', search: query });
        const reply = await centreFetch(url, { signal: controller.signal });
        const doc = await reply.json();
        if (request !== controller) return;
        const seen = new Set();
        let lastGroup;
        function visit(block, title) {
          if (block.type === 'section' && block.title) title = block.title;
          for (const action of block.actions || []) {
            const label = block.subtitle || block.title || action.label;
            const key = query ? action.target + '\n' + label : action.target;
            if (action.action !== '$goto' || !settingsAddress(action.target) || seen.has(key)) continue;
            if (title && title !== lastGroup) {
              const label = document.createElement('h3');
              label.textContent = title;
              list.append(label);
            }
            lastGroup = title;
            seen.add(key);
            const link = document.createElement('a');
            link.href = '#screen=' + encodeURIComponent(action.target);
            link.dataset.centreRoute = action.target;
            link.textContent = label;
            list.append(link);
          }
          (block.children || []).forEach((child) => visit(child, title));
        }
        for (const block of doc.components || []) {
          if (query || block.id === 'settings-catalog') visit(block, '');
        }
        if (query && doc.components?.some((part) => part.id === 'index-building')) {
          show('Сёма обновляет каталог. Повторите поиск через несколько секунд.', catalogRequest);
        } else {
          show(seen.size ? '' : query ? 'Ничего не нашлось. Измените запрос или очистите поиск.' : 'Нет доступных разделов.');
        }
      } catch {
        if (request === controller && !controller.signal.aborted) {
          show('Не удалось получить настройки. Проверьте связь и права.', catalogRequest);
        }
      } finally {
        if (request === controller) { request = null; loading = false; }
      }
    }

    function prepareDocument(fragment) {
      const ids = new Map();
      for (const node of fragment.querySelectorAll('[id]')) {
        const old = node.id;
        node.id = 'desk-centre-' + old;
        ids.set(old, node.id);
      }
      for (const node of [fragment, ...fragment.querySelectorAll('*')]) {
        for (const name of ['for', 'aria-controls', 'aria-labelledby', 'aria-describedby', 'aria-errormessage']) {
          if (node.hasAttribute(name)) {
            const tokens = node.getAttribute(name).split(/\s+/).map((token) => ids.get(token) || token);
            node.setAttribute(name, tokens.join(' '));
          }
        }
        for (const name of ['hx-get', 'hx-post', 'hx-vals', 'hx-trigger', 'hx-target', 'hx-include', 'data-confirm', 'data-prompt', 'data-action', 'data-goto']) {
          if (!node.hasAttribute(name)) continue;
          let value = node.getAttribute(name);
          if (name === 'hx-target' && ids.has(value.slice(1))) value = '#' + ids.get(value.slice(1));
          node.setAttribute('data-centre-' + name, value);
          node.removeAttribute(name);
        }
      }
      fragment.querySelectorAll('[data-centre-open], #desk-centre-leave').forEach((node) => node.remove());
      return fragment;
    }

    async function centreFetch(url, init = {}) {
      const reply = await fetch(url, { ...init, credentials: 'same-origin', cache: 'no-store', redirect: 'error' });
      if (reply.status === 401) {
        location.assign('/login');
        throw new Error('Войдите заново.');
      }
      if (reply.status === 403) throw new Error('Нет доступа к действию.');
      if (!reply.ok) throw new Error('Сёма не выполнил запрос.');
      return reply;
    }

    function screenHeaders(form, url) {
      const headers = { 'HX-Request': 'true', 'HX-Request-Type': 'partial', 'HX-Current-Screen': encodeURIComponent(address) };
      if (phone.matches) headers['X-Sema-Phone'] = '1';
      if (form && url.pathname === '/do') form.set('screen', address);
      return headers;
    }

    function draftForms() { return Array.from(body.querySelectorAll('form.deferred')); }
    function formDirty(form) {
      return Array.from(form.elements).some((field) => {
        if (!field.name || field.type === 'hidden' || field.type === 'submit') return false;
        if (field.type === 'checkbox' || field.type === 'radio') return field.checked !== field.defaultChecked;
        if (field.tagName === 'SELECT') return Array.from(field.options).some((item) => item.selected !== item.defaultSelected);
        return field.value !== field.defaultValue;
      });
    }
    function dirty(scope = body) { return Array.from(scope.querySelectorAll('form')).some(formDirty); }

    function revealSetting() {
      if (highlight && !panel.hidden && sema.revealSetting(body, highlight, true)) highlight = '';
    }

    function keepDrafts(fragment) {
      for (const draft of draftForms().filter(formDirty)) {
        const fresh = fragment.querySelector('form.deferred[data-form="' + CSS.escape(draft.dataset.form) + '"]');
        if (fresh === draft) continue;
        if (fresh) {
          sema.deskSettingsForms.syncRevisions(draft, fragment);
          fresh.replaceWith(draft);
          continue;
        }
        const part = draft.closest('details.fragment');
        if (!part || !body.contains(part)) continue;
        const freshPart = fragment.querySelector('details.fragment[data-fragment="' + CSS.escape(part.dataset.fragment) + '"]');
        if (freshPart) freshPart.replaceWith(part);
      }
    }

    async function loadPart(details, { search, more = false, reload = false } = {}) {
      if (!body.contains(details)) return;
      const target = details.querySelector('.fragment-body');
      const part = details.dataset.fragment;
      if (!target || !part) return;
      const previous = partRequests.get(details);
      if (search === undefined && !more && !reload && previous) return;
      if (dirty(target)) return;
      previous?.controller.abort();
      const controller = new AbortController();
      const query = search ?? previous?.query ?? '';
      const limit = more ? (previous?.limit || 20) * 2 : search === undefined ? previous?.limit || 0 : 0;
      const state = { controller, query, limit };
      partRequests.set(details, state);
      const params = new URLSearchParams({ screen: address, part });
      if (query) params.set('search', query);
      if (limit) params.set('limit', String(limit));
      try {
        const reply = await centreFetch('/ui?' + params, { headers: screenHeaders(), signal: controller.signal });
        const markup = await reply.text();
        if (!body.contains(details) || state !== partRequests.get(details) || dirty(target)) return;
        const doc = new DOMParser().parseFromString(markup, 'text/html');
        prepareDocument(doc.body);
        target.replaceChildren(...doc.body.childNodes);
        if (previous?.retry && previous.retry === lastRetry) show();
        updateSaveBar();
        revealSetting();
      } catch {
        if (!controller.signal.aborted && body.contains(details) && state === partRequests.get(details)) {
          state.retry = () => loadPart(details, { reload: true });
          show('Не удалось загрузить раздел настроек.', state.retry);
        }
      }
    }

    function updateSaveBar() {
      const bar = body.querySelector('.save-bar');
      if (!bar) return;
      const count = draftForms().reduce((sum, form) => sum + sema.deskSettingsForms.changed(form).length, 0);
      bar.hidden = count === 0;
      bar.querySelector('.what').textContent = count ? 'Изменено ' + count : '';
    }

    async function syncSavedRevisions(saved) {
      const byPart = new Map();
      for (const form of saved) {
        const part = form.closest('details.fragment')?.dataset.fragment || '';
        if (!byPart.has(part)) byPart.set(part, []);
        byPart.get(part).push(form);
      }
      const results = await Promise.allSettled(Array.from(byPart, async ([part, forms]) => {
        const params = new URLSearchParams({ screen: address });
        if (part) params.set('part', part);
        const reply = await centreFetch('/ui?' + params, { headers: screenHeaders() });
        const doc = new DOMParser().parseFromString(await reply.text(), 'text/html');
        return forms.map((form) => sema.deskSettingsForms.syncRevisions(form, doc)).every(Boolean);
      }));
      return results.every((result) => result.status === 'fulfilled' && result.value);
    }

    async function writeDrafts(forms = draftForms()) {
      if (writing) return;
      writing = true;
      show('Сохраняю настройки…');
      let success = true;
      const savedWithRevisions = [];
      try {
        for (const form of forms) {
          if (sema.deskSettingsForms.changed(form).length) {
            const saved = await sema.deskSettingsForms.save(form, address, () => writeDrafts([form]));
            if (saved && form.querySelector('[data-revision]')) savedWithRevisions.push(form);
            success = saved && success;
          }
        }
        const synced = await syncSavedRevisions(savedWithRevisions);
        if (!success) show('Часть настроек требует проверки.');
        else if (synced) show('Настройки сохранены');
        else show('Настройки сохранены. Не удалось обновить версии полей.', async () => {
          if (await syncSavedRevisions(savedWithRevisions)) show('Настройки сохранены');
        });
      } finally {
        writing = false;
        updateSaveBar();
      }
    }

    async function openDocument(url, method = 'GET', data = null, search = false) {
      if (writing) return;
      request?.abort();
      const controller = new AbortController();
      request = controller;
      loading = true;
      writing = method === 'POST';
      const reload = method === 'GET' ? () => openDocument(url, method, data, search) : null;
      show(writing ? 'Сохраняю…' : 'Открываю настройки…');
      try {
        const response = await centreFetch(url, { method, body: data, headers: screenHeaders(data, url), signal: controller.signal });
        const result = await response.text();
        if (controller !== request) return;
        if (search && dirty()) {
          show('Сохраните или отмените изменения перед поиском.');
          return;
        }
        const doc = new DOMParser().parseFromString(result, 'text/html');
        const fragment = doc.getElementById('screen');
        if (!fragment || !settingsAddress(fragment.dataset.screen)) throw new Error('Раздел настроек недоступен.');
        const failure = writing && settingsError(fragment);
        if (failure) throw new Error(failure);
        let options = {};
        try { options = JSON.parse(doc.getElementById('option-sets')?.textContent || '{}'); } catch { /* Список остаётся с текущим значением. */ }
        const changedAddress = address !== fragment.dataset.screen;
        address = fragment.dataset.screen;
        highlight = fragment.dataset.highlight || '';
        moveSettingsSearch(doc, fragment);
        fragment.removeAttribute('id');
        fragment.removeAttribute('data-highlight');
        fragment.classList.add('desk-settings-document');
        fragment.dataset.deskSettingsDocument = '';
        sema.registerSettingsOptions(fragment, options || {});
        sema.closeSettingsPicker(panel);
        prepareDocument(fragment);
        sema.labelSettingsOptions(fragment);
        const active = document.activeElement;
        const hadFocus = panel.contains(active);
        const focus = hadFocus ? active : lastFocus;
        if (!changedAddress) restoreRolePreferences(fragment, rememberRolePreferences(body));
        if (writing && !changedAddress) keepDrafts(fragment);
        body.replaceChildren(fragment);
        body.hidden = false;
        catalog.hidden = true;
        profile.hidden = true;
        searchForm.hidden = true;
        back.hidden = false;
        heading.textContent = 'Настройки';
        show(writing ? 'Настройки сохранены' : '');
        if (changedAddress) scroller.scrollTop = 0;
        const next = settingsFocus(body, focus, !changedAddress);
        lastFocus = next || body.querySelector('h1');
        if (!panel.hidden && !highlight && hadFocus) focusCentre();
        body.querySelectorAll('details.fragment[open]').forEach((details) => loadPart(details));
        revealSetting();
        updateSaveBar();
      } catch (error) {
        if (request === controller && !controller.signal.aborted) show(error.message, reload);
      } finally {
        if (request === controller) { request = null; loading = false; writing = false; }
      }
    }

    async function navigate(target, url) {
      clearTimeout(searchTimer);
      clearTimeout(screenSearchTimer);
      if (writing || (dirty() && !await sema.confirm('В этом разделе остались несохранённые изменения.', 'Перейти без сохранения', true))) return;
      if (target === 'settings') {
        sema.closeSettingsPicker(panel);
        body.replaceChildren();
        showCatalog(true);
        await catalogRequest();
        return;
      }
      await openDocument(url || ownURL('/ui?' + new URLSearchParams({ screen: target }), 'GET'));
    }

    function focusCentre() {
      const target = lastFocus?.isConnected && !lastFocus.matches(':disabled, [aria-disabled="true"]') &&
        lastFocus.getClientRects().length ? lastFocus : (body.hidden ? search : close);
      target.focus({ preventScroll: true });
    }

    function open(origin) {
      if (origin.hasAttribute('data-desk-space')) {
        // Keep the open settings document and its unsaved edits in place.
        if (!panel.hidden && profile.hidden) scrollPosition = scroller.scrollTop;
        launch = origin;
        launch.setAttribute('aria-expanded', 'true');
        find('[data-centre-owner-label]').textContent = origin.dataset.centreOwner ? ' · ' + origin.dataset.centreOwner : '';
        root.dataset.deskCentre = 'open';
        panel.hidden = false;
        profile.hidden = false;
        profile.open = true;
        fit();
        scroller.scrollTop = 0;
        profile.querySelector('summary').focus({ preventScroll: true });
        if (!loading && body.hidden && !list.firstElementChild) catalogRequest();
        return;
      }
      if (!panel.hidden) { focusCentre(); return; }
      launch = origin;
      launch.setAttribute('aria-expanded', 'true');
      find('[data-centre-owner-label]').textContent = origin.dataset.centreOwner ? ' · ' + origin.dataset.centreOwner : '';
      root.dataset.deskCentre = 'open';
      panel.hidden = false;
      fit();
      scroller.scrollTop = scrollPosition;
      focusCentre();
      revealSetting();
      const visibleScreen = document.getElementById('screen');
      if (!loading && body.hidden && !dirty() && visibleScreen?.dataset.contentParity === 'memory') {
        navigate('settings:memory');
      } else if (!loading && body.hidden && !list.firstElementChild) {
        catalogRequest();
      }
    }

    function hide() {
      if (panel.hidden) return;
      if (!body.hidden && !profile.hidden) profile.hidden = true;
      else scrollPosition = scroller.scrollTop;
      sema.closeSettingsPicker(panel);
      panel.hidden = true;
      root.removeAttribute('data-desk-centre');
      background.inert = false;
      background.querySelectorAll('[data-centre-open]').forEach((button) => button.setAttribute('aria-expanded', 'false'));
      launch?.setAttribute('aria-expanded', 'false');
      const target = launch?.isConnected ? launch : background.querySelector('[data-centre-open]');
      const trigger = target?.closest('.row-menu')?.querySelector('summary') || target;
      trigger?.focus({ preventScroll: true });
    }

    panel.addEventListener('focusin', (event) => {
      if (body.contains(event.target) || event.target === search) lastFocus = event.target;
    });

    function collect(source, form, submitter) {
      const data = form ? new FormData(form, submitter || undefined) : new FormData();
      if (!form && source.name) {
        if (source.files) for (const file of source.files) data.append(source.name, file);
        else data.append(source.name, source.value);
      }
      for (const control of [form, source]) {
        if (!control) continue;
        let values = {};
        try { values = JSON.parse(control.getAttribute('data-centre-hx-vals') || '{}'); } catch { /* Необязательные данные. */ }
        Object.entries(values || {}).forEach(([name, value]) => { if (!data.has(name)) data.append(name, value); });
      }
      for (const field of form?.querySelectorAll('[data-revision]') || []) {
        const input = field.querySelector('input[name], select[name], textarea[name]');
        if (input && input.value !== input.defaultValue) data.set('_rev.' + input.name, field.dataset.revision);
      }
      return data;
    }

    async function action(source, form, submitter) {
      if (writing) return;
      const url = ownURL(source.getAttribute('data-centre-hx-post'), 'POST');
      if (!url) return;
      const data = collect(source, form, submitter);
      const prompt = source.getAttribute('data-centre-data-prompt');
      const confirmation = source.getAttribute('data-centre-data-confirm');
      if (prompt) {
        const value = await sema.ask(prompt, source.dataset.value || '', !!source.dataset.masked, source.dataset.confirmOk || 'Сохранить');
        if (value === null) return;
        data.set('value', value);
      } else if (confirmation && !await sema.confirm(confirmation, source.dataset.confirmOk || 'Да', !!source.dataset.danger)) {
        return;
      }
      if (confirmation && ['space_profile_allow', 'space_profile_revoke', 'space_full_profile_allow', 'space_full_profile_revoke', 'space_full_profile_enable', 'space_full_profile_disable'].includes(data.get('action'))) {
        data.set('confirmed', 'true');
      }
      await openDocument(url, 'POST', data);
    }

    panel.addEventListener('keydown', (event) => {
      if (event.isComposing || event.defaultPrevented) return;
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        const menu = event.target.closest('.row-menu[open]');
        if (menu) closeMenu(menu);
        else if (!closeRolePreferences(event.target)) hide();
      } else if (event.key === 'Tab' && panel.getAttribute('aria-modal') === 'true') {
        const stops = Array.from(panel.querySelectorAll('button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), a[href], summary'))
          .filter((node) => node.getClientRects().length > 0 && node.tabIndex >= 0);
        if (!stops.length) return;
        if (event.shiftKey && document.activeElement === stops[0] || !event.shiftKey && document.activeElement === stops.at(-1)) {
          (event.shiftKey ? stops.at(-1) : stops[0]).focus();
          event.preventDefault();
        }
      }
    });
    panel.addEventListener('click', (event) => {
      const target = event.target.closest('button, a[href], input[data-centre-hx-get], [data-centre-data-action], [data-centre-data-goto]');
      if (!target || target.disabled) return;
      if (target === close) { hide(); return; }
      if (target === retry) { lastRetry?.(); return; }
      if (target === back) { navigate('settings'); return; }
      if (target === agenda && !agenda.hidden) {
        event.preventDefault();
        hide();
        openScreen('agenda');
        return;
      }
      if (target.dataset.centreRoute) { event.preventDefault(); navigate(target.dataset.centreRoute); return; }
      if (!body.contains(target)) return;
      const clickRoute = target.getAttribute('data-centre-data-goto') ||
        (target.hash?.startsWith('#screen=') ? new URLSearchParams(target.hash.slice(1)).get('screen') : '');
      const url = ownURL(target.getAttribute('data-centre-hx-get'), 'GET');
      const next = url?.searchParams.get('screen');
      if (settingsAddress(next)) {
        event.preventDefault();
        event.stopPropagation();
        navigate(next, url);
        return;
      }
      if (settingsAddress(clickRoute)) {
        event.preventDefault();
        event.stopPropagation();
        navigate(clickRoute);
        return;
      }
      const clientAction = target.getAttribute('data-centre-data-action');
      if (clientAction) {
        event.preventDefault();
        const where = target.dataset.target || '';
        if (clientAction === '$file' && where) sema.openFile('/api/files/' + where);
        else if (clientAction === '$open' && /^https?:\/\//.test(where)) window.open(where, '_blank', 'noopener');
        else if (clientAction === '$copy') navigator.clipboard?.writeText(where);
        else if (clientAction === '$copy_field') {
          const field = Array.from(body.querySelectorAll('textarea[name], input[name]')).find((input) => input.name === where);
          if (field) navigator.clipboard?.writeText(field.value);
        } else if (clientAction === '$more' || clientAction === '$refresh_fragment') {
          const part = target.closest('details.fragment');
          if (part) {
            loadPart(part, { more: clientAction === '$more', reload: clientAction === '$refresh_fragment' });
            return;
          }
          if (clientAction !== '$more') return;
          const limit = Number(body.querySelector('[data-desk-settings-document]')?.dataset.limit) || 50;
          const url = ownURL('/ui?' + new URLSearchParams({ screen: address, limit: limit * 2 }), 'GET');
          if (!dirty()) openDocument(url);
        } else if (clientAction === '$push') sema.push(target);
        else if (clientAction === '$push_later') sema.offerDismiss();
        return;
      }
      if (target.dataset.save === 'save') { event.preventDefault(); event.stopPropagation(); writeDrafts(); return; }
      if (target.dataset.save === 'revert') {
        event.preventDefault();
        event.stopPropagation();
        draftForms().forEach((form) => { form.reset(); sema.deskSettingsForms.clear(form); });
        updateSaveBar();
        return;
      }
      if (target.hasAttribute('data-centre-hx-post')) {
        event.preventDefault();
        event.stopPropagation();
        action(target, target.getAttribute('data-centre-hx-include') === 'closest form' ? target.closest('form') : null, null);
      }
    });
    panel.addEventListener('input', (event) => {
      const field = event.target;
      if (!body.contains(field)) return;
      updateSaveBar();
      if (field.matches('.filters-bar .panel-search input') && !writing) {
        clearTimeout(screenSearchTimer);
        const url = settingsSearchURL(field, address);
        if (!url) return;
        if (dirty()) {
          show('Сохраните или отмените изменения перед поиском.');
          return;
        }
        request?.abort();
        screenSearchTimer = setTimeout(() => {
          if (!body.contains(field)) return;
          if (dirty()) show('Сохраните или отмените изменения перед поиском.');
          else openDocument(url, 'GET', null, true);
        }, 350);
        return;
      }
      if (!field.matches('.fragment-search input')) return;
      const details = field.closest('details.fragment');
      if (!details) return;
      clearTimeout(partSearchTimers.get(details));
      partSearchTimers.set(details, setTimeout(() => loadPart(details, { search: field.value.trim() }), 350));
    });
    panel.addEventListener('change', (event) => {
      const node = event.target;
      if (!body.contains(node)) return;
      updateSaveBar();
      if (node.hasAttribute('data-centre-hx-post')) {
        action(node, node.getAttribute('data-centre-hx-include') === 'closest form' ? node.form : null, null);
      }
    });
    panel.addEventListener('submit', (event) => {
      if (event.target === searchForm) {
        event.preventDefault();
        clearTimeout(searchTimer);
        catalogRequest();
      } else if (body.contains(event.target)) {
        event.preventDefault();
        event.stopPropagation();
        action(event.target, event.target, event.submitter);
      }
    });
    panel.addEventListener('toggle', (event) => {
      const details = event.target;
      if (details.open && details.matches('details.fragment')) loadPart(details);
    }, true);
    search.addEventListener('input', () => {
      clearTimeout(searchTimer);
      searchTimer = setTimeout(catalogRequest, 180);
    });
    find('[data-centre-host]').textContent = location.host;
    const addressForm = find('[data-centre-address]');
    const result = find('[data-centre-address-result]');
    addressForm.addEventListener('input', () => result.replaceChildren());
    addressForm.addEventListener('submit', (event) => {
      event.preventDefault();
      const origin = connectionAddress(addressForm.querySelector('input').value.trim());
      result.textContent = origin ? 'Сверьте адрес с приглашением. Введите пропуск только на знакомом сервере. ' : 'Укажите адрес HTTPS без логина, пути, параметров и пропуска.';
      if (origin) {
        const link = document.createElement('a');
        link.href = origin + '/workspace.html';
        link.target = '_blank';
        link.rel = 'noopener noreferrer';
        link.textContent = 'Открыть ' + origin + ' ↗';
        result.append(link);
      }
    });
    addEventListener('resize', fit);
    viewport?.addEventListener('resize', fit);
    viewport?.addEventListener('scroll', fit);
    document.body.addEventListener('htmx:after:swap', fit);
    document.body.append(panel);
    return { open, hide };
  }

  document.addEventListener('change', confirmRoleChoice, true);
  let rolesBeforeSwap;
  document.body.addEventListener('htmx:before:swap', () => {
    const screen = document.querySelector('#screen[data-content-parity="models"]');
    if (!screen) { rolesBeforeSwap = null; return; }
    const focus = document.activeElement;
    rolesBeforeSwap = {
      address: screen.dataset.screen, expanded: rememberRolePreferences(screen),
      focus: screen.contains(focus) && focus.closest('[data-role-preferences], select[data-role-confirm], [data-hl="r:image-model"]') ? focus : null,
    };
  });
  document.body.addEventListener('htmx:after:swap', () => {
    const screen = document.querySelector('#screen[data-content-parity="models"]');
    const state = rolesBeforeSwap;
    rolesBeforeSwap = null;
    if (!screen || !state || state.address !== screen.dataset.screen) return;
    restoreRolePreferences(screen, state.expanded);
    settingsFocus(screen, state.focus, true)?.focus({ preventScroll: true });
  });

  document.addEventListener('click', (event) => {
    const launch = event.target.closest('[data-centre-open], [data-desk-space]');
    if (!launch) return;
    event.preventDefault();
    centre ??= setupCentre();
    centre?.open(launch);
  });
  document.addEventListener('keydown', (event) => {
    if (event.defaultPrevented || event.isComposing || event.key !== ',' || !(event.metaKey || event.ctrlKey) || event.altKey) return;
    const launches = [...document.querySelectorAll('#screen [data-centre-open], #panel [data-centre-open]')];
    const launch = launches.find((node) => (node.closest('.row-menu') || node).getClientRects().length) || launches[0];
    if (!launch) return;
    event.preventDefault();
    centre ??= setupCentre();
    centre?.open(launch);
  });
})();
