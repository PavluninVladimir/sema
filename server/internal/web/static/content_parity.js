/* Same split geometry as Workspace::view. Width is the only persisted preference. */
(() => {
  'use strict';
  const desktop = matchMedia('(min-width: 721px)');
  const key = 'sema.desk.mail.width';
  let chosen = 0, scrollTop = 0, restoreFocus = false, bound = null;
  let mailSearch = false, reopenSearchPanel = false;
  let folder = '', mailFilter = 'all';
  const expanded = new Set();
  try {
    const saved = Number(localStorage.getItem(key));
    if (saved >= 248 && saved <= 620) chosen = saved;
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
  function attach() {
    for (const avatar of document.querySelectorAll('.letter-avatar:not([data-tone])')) {
      const title = avatar.parentElement.querySelector('.letter-name .title, strong');
      if (!title) continue;
      const reader = title.matches('strong');
      const name = reader ? title.textContent.split('  ', 1)[0] : title.textContent;
      const initials = name.trim().split(/\s+/u).slice(0, 2)
        .map(word => word.match(/[\p{L}\p{N}]/u)?.[0] || '').join('').toUpperCase();
      if (!initials) continue;
      avatar.textContent = initials;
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
    const button = event.target.closest('[data-content-find], [data-content-clear]');
    if (!button) return;
    const input = button.closest('.filters-bar, .letter-search')?.querySelector('#search');
    if (!input) return;
    if (button.hasAttribute('data-content-clear')) input.value = '';
    input.dispatchEvent(new Event('content-find', { bubbles: true }));
  });
  document.addEventListener('keydown', event => {
    if (event.isComposing || event.defaultPrevented || !['Enter', 'Escape'].includes(event.key)) return;
    if (!event.target.matches('.letter-search #search, #screen:is([data-content-parity="files"],[data-content-parity="wiki"]) #search')) return;
    event.preventDefault();
    if (event.key === 'Escape') event.target.value = '';
    event.target.dispatchEvent(new Event('content-find', { bubbles: true }));
  });
  desktop.addEventListener('change', measure);
  attach();
})();
