/* Same split geometry as Workspace::view. Width is the only persisted preference. */
(() => {
  'use strict';
  const desktop = matchMedia('(min-width: 721px)');
  const key = 'sema.desk.mail.width';
  let chosen = 0, scrollTop = 0, restoreFocus = false, bound = null;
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
  function attach() {
    const list = document.querySelector('#middle > #panel.mail');
    if (bound?.list === list) return;
    panes.disconnect();
    bound?.split.remove();
    bound?.parent.classList.remove('mail-compact');
    bound = null;
    if (!list) { scrollTop = 0; restoreFocus = false; return; }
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
    measure();
    panes.observe(parent);
    list.scrollTop = scrollTop;
    const current = list.querySelector('.letter [aria-current]');
    if (current && !split.hidden) {
      if (restoreFocus) current.focus({preventScroll: true});
      current.scrollIntoView({block:'nearest'});
    }
    restoreFocus = false;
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
      const rows = [...list.querySelectorAll('.letter button.item, .page button.item')];
      const index = rows.indexOf(event.target);
      if (index < 0) return;
      const next = {ArrowDown: index + 1, ArrowUp: index - 1, Home: 0, End: rows.length - 1}[event.key];
      if (typeof next !== 'number') return;
      event.preventDefault();
      rows[Math.max(0, Math.min(rows.length - 1, next))].focus();
    });
  }
  document.body.addEventListener('htmx:before:swap', () => {
    if (!bound) return;
    scrollTop = bound.list.scrollTop;
    restoreFocus = bound.list.contains(document.activeElement);
  });
  document.body.addEventListener('htmx:after:swap', attach);
  document.addEventListener('click', event => {
    const button = event.target.closest('[data-content-find], [data-content-clear]');
    if (!button) return;
    const input = button.closest('.filters-bar')?.querySelector('#search');
    if (!input) return;
    if (button.hasAttribute('data-content-clear')) input.value = '';
    input.dispatchEvent(new Event('content-find', { bubbles: true }));
  });
  document.addEventListener('keydown', event => {
    if (event.isComposing || event.defaultPrevented || !['Enter', 'Escape'].includes(event.key)) return;
    if (!event.target.matches('#screen:is([data-content-parity="files"],[data-content-parity="wiki"]) #search')) return;
    event.preventDefault();
    if (event.key === 'Escape') event.target.value = '';
    event.target.dispatchEvent(new Event('content-find', { bubbles: true }));
  });
  desktop.addEventListener('change', measure);
  attach();
})();
