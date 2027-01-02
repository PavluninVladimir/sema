/* Календарный документ ядра используется в PWA и в приложении на Mac. */
(() => {
  'use strict';
  const hourHeight = 48;
  const minuteHeight = hourHeight / 60;
  const dayHeight = 24 * hourHeight;
  const minute = (text) => {
    const m = /^(\d{2}):(\d{2})$/.exec(text || '');
    if (!m) return null;
    const h = Number(m[1]), n = Number(m[2]);
    return n < 60 && (h < 24 || h === 24 && n === 0) ? 60 * h + n : null;
  };
  const time = (n) => String(Math.floor(n / 60)).padStart(2, '0') + ':' + String(n % 60).padStart(2, '0');
  const range = (text) => {
    const [a, b] = (text || '').split('–').map(minute);
    return a != null && b != null && a < b ? [a, b] : null;
  };
  function layout(rows) {
    const slots = rows.flatMap(row => {
      const span = range(row.text);
      return span ? [{row, start: span[0], end: span[1], lane: 0, lanes: 1}] : [];
    }).sort((a, b) => a.start - b.start || b.end - a.end);
    let ends = [], group = [];
    const finish = () => group.forEach(slot => { slot.lanes = ends.length; });
    for (const slot of slots) {
      if (ends.every(end => end <= slot.start)) {
        finish();
        ends = [];
        group = [];
      }
      const lane = ends.findIndex(end => end <= slot.start);
      slot.lane = lane < 0 ? ends.length : lane;
      ends[slot.lane] = slot.end;
      group.push(slot);
    }
    finish();
    return slots;
  }
  function gaps(rows, start, end) {
    let cursor = start;
    const free = [];
    const known = rows.map(row => range(row.text)).filter(Boolean)
      .filter(([a,b]) => a < end && b > start).sort((a,b) => a[0] - b[0]);
    for (const [a,b] of [...known, [end,end]]) {
      if (a - cursor >= 15) free.push([cursor, a]);
      cursor = Math.max(cursor, b);
    }
    return free;
  }
  function quickEntry(input, chosen, today, allowVenue = true) {
    const clean = input.trim();
    const venue = allowVenue ? /^(.*) в «([^«»]+)»$/.exec(clean) : null;
    const words = (venue ? venue[1] : clean).split(/\s+/).filter(Boolean);
    let at = chosen, when = '', place = '';
    const last = words.at(-1) || '';
    if (words.length>1 && (last.includes(':') || words.length>2 && words.at(-2).toLowerCase()==='в')) {
      const match = /^(\d{1,2})(?::(\d{2}))?$/.exec(last);
      const n = match ? minute(match[1].padStart(2,'0')+':'+(match[2]||'00')) : null;
      if (n != null && n<1440) {
        when='T'+time(n); words.pop();
        if (words.at(-1)?.toLowerCase()==='в') words.pop();
      }
    }
    if (venue && !when) return quickEntry(clean,chosen,today,false);
    if (venue) place=venue[2].trim();
    if (words.length>1) {
      const tail=words.at(-1).replace(/,$/,'').toLowerCase();
      const names=['воскресенье','понедельник','вторник','среду','четверг','пятницу','субботу'];
      const days={'сегодня':0,'завтра':1,'послезавтра':2};
      const current=new Date(today+'T12:00:00Z');
      let offset=days[tail];
      const index=names.indexOf(tail);
      const weekday=index>=0 && words.length>2 && ['в','во'].includes(words.at(-2).toLowerCase());
      if (weekday) offset=(index-current.getUTCDay()+7)%7;
      if (Number.isInteger(offset)) {
        current.setUTCDate(current.getUTCDate()+offset);
        at=current.toISOString().slice(0,10);
        words.pop();
        if (weekday) words.pop();
      }
    }
    const title=words.join(' ').replace(/,$/,'');
    return title ? {target:'calendar:new~'+at+when,title,place} : null;
  }
  function scheduleRows(rows, hidden) {
    const seen = new Set();
    return (rows || []).filter(row => {
      if (hidden.has(row.role)) return false;
      const target = row.actions?.[0]?.target;
      if (!target?.startsWith('calendar:event~')) return true;
      if (seen.has(target)) return false;
      seen.add(target);
      return true;
    }).sort((a, b) => (a.text === 'Весь день' ? -1 : range(a.text)?.[0] ?? 1440)
      - (b.text === 'Весь день' ? -1 : range(b.text)?.[0] ?? 1440));
  }
  function scheduleDate(agenda, selected, today) {
    const focus = agenda?.children?.find(d => d.level === 'selected' && d.style !== 'invitation-day');
    return focus?.id || (agenda?.id <= today && today < agenda?.meta ? today : selected);
  }
  function workGaps(rows, hours, now) {
    const [start, end] = (hours || '').split('-').map(minute);
    const earliest = now == null ? 0 : minute(now);
    if (start == null || end == null || earliest == null || start >= end ||
        rows.some(item => item.text !== 'Весь день' && !range(item.text))) return [];
    return gaps(rows, Math.max(start, earliest), end);
  }
  function planTargets(agenda, day, hidden) {
    const rows = agenda?.children?.find(item => item.id === day)?.children || [];
    return [...new Set(rows.filter(row => !hidden.has(row.role))
      .map(row => row.actions?.[0])
      .filter(action => action?.action === '$goto' && action.target?.startsWith('calendar:event~'))
      .map(action => action.target))].slice(0,40);
  }
  if (typeof module !== 'undefined') module.exports = {minute, range, layout, gaps, workGaps, quickEntry, scheduleRows, scheduleDate, planTargets};
  if (typeof document === 'undefined') return;

  const modes = new Set(['calendar', 'calendar:day', 'calendar:three', 'calendar:week', 'calendar:work', 'calendar:seven', 'calendar:month', 'calendar:year', 'calendar:agenda']);
  const preference = 'sema.calendar.presentation';
  const planAction = 'calendar_day_plan';
  const assetVersion = new URLSearchParams(document.currentScript?.src.split('?')[1]).get('v');
  const iconSheet = '/icon-interface.svg' + (assetVersion ? '?v='+encodeURIComponent(assetVersion) : '');
  const zone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  const id = (action) => (action?.target || '').replace(/^calendar:event~/, '');
  const locationFor = (screen) => '#screen=' + encodeURIComponent(screen);
  const localLink = (target) => {
    try {
      const u = new URL(target);
      return (u.protocol === 'https:' || u.protocol === 'http:') && !u.username && !u.password ? u.href : null;
    } catch {
      return target?.startsWith('/api/pwa/calendar/file/') ? target : null;
    }
  };
  function dom(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }
  function icon(name) {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns,'svg');
    svg.setAttribute('class','cp-icon ui-icon');
    svg.setAttribute('viewBox','0 0 24 24');
    svg.setAttribute('aria-hidden','true');
    const symbol = document.createElementNS(ns,'use');
    symbol.setAttribute('href',iconSheet+'#desk-'+name);
    svg.append(symbol);
    return svg;
  }
  function button(label, fn, cls = '') {
    const node = dom('button', 'cp-button ' + cls, label);
    node.type = 'button';
    node.addEventListener('click', fn);
    return node;
  }
  function link(label, screen, cls = '') {
    const node = dom('a', 'cp-button ' + cls, label);
    node.href = locationFor(screen);
    return node;
  }
  function restore() {
    try { return JSON.parse(sessionStorage.getItem(preference) || '{}'); } catch { return {}; }
  }
  let prefs = restore();
  let active;
  let previousTimeline = 'calendar';
  let quickSeed;
  let memoryHidden = new Set();
  async function sourceKey(source) {
    if (!crypto.subtle) return null;
    const bytes = await crypto.subtle.digest('SHA-256',new TextEncoder().encode(source));
    return Array.from(new Uint8Array(bytes), x => x.toString(16).padStart(2,'0')).join('');
  }
  const persist = () => {
    try { sessionStorage.setItem(preference, JSON.stringify(prefs)); } catch {}
  };
  const switchTo = (screen) => { if (location.hash !== locationFor(screen)) location.hash = locationFor(screen); };
  const titles = new Map([
    ['Accept', 'Принять'], ['Tentative', 'Под вопросом'], ['Decline', 'Отклонить'],
    ['NoResponseReceived', 'Без ответа'],
  ]);
  const colors = {
    red: ['#e65f59','Красный'], gold: ['#cda144','Золотой'], green: ['#52a375','Зелёный'],
    blue: ['#6082db','Синий'], purple: ['#9372c8','Фиолетовый'], pink: ['#ca6ea3','Розовый'],
  };
  async function request(screen, signal, data) {
    const headers = {'X-Sema-TZ': zone()};
    let method = 'GET', body;
    if (data) {
      method = 'POST';
      headers['HX-Request'] = 'true';
      headers['Content-Type'] = 'application/json';
      body = JSON.stringify({screen, ...data});
    }
    const first = !data && globalThis.semaFirstCalendar;
    if (first) {
      globalThis.semaFirstCalendar = undefined;
      if (first.screen === screen && first.zone === headers['X-Sema-TZ']) {
        try {
          const response = await first.response;
          signal?.throwIfAborted();
          if (response.ok) {
            const doc = await response.json();
            signal?.throwIfAborted();
            if (doc?.screen === screen) return doc;
          }
        } catch (error) {
          if (signal?.aborted) throw error;
        }
      }
    }
    const response = await fetch('/api/pwa/calendar?screen=' + encodeURIComponent(screen), {
      method, credentials: 'same-origin', headers, body, signal, cache: 'no-store', redirect: 'error',
    });
    if (response.status === 404) throw Error('Календарь недоступен по этому адресу. Проверьте обновление сервера и шлюза.');
    if (!response.ok) throw Error((await response.text()).trim() || 'Календарь недоступен');
    return response.json();
  }

  class Calendar {
    constructor(node, quickText = '') {
      this.node = node;
      this.screen = node.dataset.screen || 'calendar';
      this.quickText = quickText;
      this.hidden = new Set(memoryHidden);
      this.sourceKeys = new Map();
      this.compact = matchMedia('(max-width: 800px)');
      this.sidebar = !this.compact.matches && prefs.sidebar !== false;
      this.showList = this.screen.startsWith('calendar:agenda') || !!prefs.list;
      this.aborter = new AbortController();
      this.compact.addEventListener('change', () => {
        this.setSidebar(!this.compact.matches && prefs.sidebar !== false);
        if (this.nav) this.render(this.doc);
      }, {signal:this.aborter.signal});
      this.live = dom('div', 'cp-status', 'Загружаю календарь…');
      this.live.setAttribute('role', 'status');
      this.node.replaceChildren(this.live);
      this.update();
      this.auto = setInterval(() => {
        if (this.nav && !this.sending && !this.node.querySelector('form[data-typing], dialog[open]')) this.update(true);
      }, 60000);
    }
    dispose() {
      this.aborter.abort();
      this.bindRailToggle(false);
      clearTimeout(this.timer);
      clearInterval(this.auto);
      this.selection?.abort();
      this.planRequest?.abort();
    }
    async update(refresh = false) {
      if (!this.node.isConnected) return;
      if (this.busy) {
        this.refreshPending ||= refresh;
        return;
      }
      clearTimeout(this.timer);
      this.busy = true;
      try {
        this.doc = await request(this.screen, this.aborter.signal);
        if (!this.node.isConnected) return;
        this.nav = this.doc.components?.find(item => item.style === 'calendar-nav');
        const sources = this.nav?.children?.[1]?.children || [];
        await Promise.all(sources.map(async ({id}) => {
          const key = await sourceKey(id);
          if (key) this.sourceKeys.set(id,key);
          if (key && Array.isArray(prefs.hidden) && prefs.hidden.includes(key)) this.hidden.add(id);
        }));
        if (!this.node.isConnected) return;
        this.key = this.nav?.id || this.screen.split('~')[1]?.slice(0, 10) || '';
        this.calendarUnavailable = ['loading','error'].includes(this.nav?.level);
        if (!this.sending) {
          const status = this.calendarUnavailable ? this.nav.subtitle || 'Проверяю встречи…' : '';
          this.notice(status,this.nav?.level === 'error');
        }
        this.render(this.doc);
        const waiting = this.nav?.level === 'loading' || this.doc.components?.some(c => c.style === 'meeting-loading');
        if (waiting) this.timer = setTimeout(() => this.update(true), 2500);
      } catch (e) {
        if (e.name !== 'AbortError' && this.node.isConnected) {
          this.calendarUnavailable = true;
          if (!this.node.classList.contains('cp-ready')) this.node.classList.add('cp-fallback');
          this.node.querySelectorAll('.cp-gaps, .cp-gap').forEach(el => el.remove());
          this.notice(e.message, true);
        }
      } finally {
        this.busy = false;
        if (this.refreshPending && this.node.isConnected) {
          this.refreshPending = false;
          this.update(true);
        }
      }
    }
    notice(message, error = false) {
      this.live.textContent = message || '';
      this.live.classList.toggle('cp-error', error);
    }
    async mutate(action, params = {}) {
      if (this.sending) return false;
      this.sending = true;
      this.node.classList.add('cp-sending');
      this.notice('Сохраняю…');
      try {
        const res = await request(this.screen, this.aborter.signal, {action: action.action, target: action.target || '', params});
        if (!this.node.isConnected) return true;
        this.notice('');
        if (res.screen !== this.screen) switchTo(res.screen);
        else this.update(true);
        return true;
      } catch (e) {
        if (e.name !== 'AbortError') this.notice(e.message, true);
        return false;
      } finally {
        this.sending = false;
        this.node.classList.remove('cp-sending');
      }
    }
    action(action, label, cls) {
      if (action.action === '$goto') return link(label || action.label, action.target, cls);
      if (action.action === '$open') {
        const href = localLink(action.target);
        if (href) {
          const a = dom('a', 'cp-button ' + (cls || ''), label || action.label);
          a.href = href;
          a.target = '_blank';
          a.rel = 'noopener noreferrer';
          return a;
        }
      }
      return button(label || action.label, () => {
        if (action.confirm) this.confirm(action, {confirmed: 'true'});
        else this.mutate(action);
      }, cls);
    }
    render(doc) {
      if (this.node.querySelector('dialog[open], form[data-typing]:not(.cp-quick)')) return;
      const quickFocus = this.node.querySelector('.cp-quick input') === document.activeElement;
      const scroll = this.node.querySelector('.cp-scroll');
      if (scroll) {
        this.position = scroll.scrollTop;
        this.inlinePosition = scroll.scrollLeft;
      }
      if (this.nav) {
        previousTimeline = this.screen;
        this.node.replaceChildren(this.live, this.planner());
      } else {
        this.bindRailToggle(false);
        this.node.replaceChildren(this.live, this.detail(doc));
      }
      this.node.classList.add('cp-ready');
      this.node.classList.remove('cp-fallback');
      this.node.closest('#screen')?.classList.add('calendar-enhanced');
      const next = this.node.querySelector('.cp-scroll');
      if (next) {
        next.scrollTop = this.position ?? prefs.top ?? Math.max(0, (minute(this.grid?.meta?.split('-')[0]) ?? 540) - 60) * minuteHeight;
        next.scrollLeft = this.inlinePosition ?? 0;
      }
      if (quickFocus) this.focusQuick();
    }
    planner() {
      const [mini, sources, agenda] = this.nav.children || [];
      this.agenda = agenda;
      this.grid = this.doc.components.find(b => b.style === 'calendar-hours' || b.style === 'calendar-month' || b.style === 'calendar-year');
      const wrap = dom('div','cp-planner');
      if (this.bindRailToggle(this.grid?.style === 'calendar-hours')) wrap.classList.add('cp-has-rail-toggle');
      const main = dom('div','cp-main');
      const pane = dom('div','cp-pane');
      const content = dom('div','cp-planner-body');
      const dock = dom('div','cp-dock');
      const newEvent = this.doc.toolbarActions?.find(a => a.action === '$goto' && a.target?.startsWith('calendar:new'));
      this.planCommand = this.doc.toolbarActions?.find(a => a.action === planAction && a.target === this.nav.id);
      if (!this.planCommand && this.planOpen) this.closePlan(false);
      const panel = this.side(mini, sources, newEvent);
      panel.hidden = !this.sidebar;
      const head = dom('header','cp-planner-head');
      const toolbar = this.toolbar(this.nav, newEvent);
      head.append(toolbar);
      if (newEvent || this.planCommand) {
        const quick = dom('div','cp-quick-row');
        if (newEvent) quick.append(this.quickForm(newEvent));
        if (this.planCommand) {
          const toggle = button(this.planCommand.label, () => {
            if (this.planOpen) this.closePlan();
            else {
              this.planOpen = true;
              this.runPlan();
              const menu = toggle.closest('details');
              if (menu) menu.open = false;
              this.node.querySelector('.cp-plan h2')?.focus({preventScroll:true});
            }
          }, 'cp-plan-toggle');
          toggle.title = 'План по выбранным календарям';
          toggle.setAttribute('aria-controls','cp-plan');
          toggle.setAttribute('aria-expanded',String(!!this.planOpen));
          quick.append(toggle);
        }
        if (this.compact.matches) toolbar.querySelector('.cp-menu-items').append(quick);
        else head.append(quick);
      }
      main.append(head);
      if (this.planCommand) main.append(this.planPanel());
      if (this.showList) pane.append(this.agendaList(agenda));
      else if (this.grid?.style === 'calendar-hours') pane.append(this.hours(this.grid, agenda));
      else if (this.grid) pane.append(this.dateGrid(this.grid));
      else pane.append(this.agendaList(agenda));
      content.append(pane, dock);
      this.renderDock(dock);
      main.append(content);
      wrap.append(panel, main);
      return wrap;
    }
    today() {
      return new Intl.DateTimeFormat('sv-SE',{timeZone:this.doc.calendarZone || zone(),
        year:'numeric',month:'2-digit',day:'2-digit'}).format(Date.now());
    }
    openNewEvent(action) {
      const today = this.today();
      quickSeed = quickEntry(this.quickText || '', this.nav.id || today, today);
      this.quickText = '';
      switchTo(quickSeed?.target || action.target);
    }
    focusQuick() {
      const input = this.node.querySelector('.cp-quick input');
      if (!input) return false;
      const menu = input.closest('details');
      if (menu) menu.open = true;
      input.focus({preventScroll:true});
      return true;
    }
    quickForm(newEvent) {
      const form = dom('form','cp-quick');
      const field = dom('label','cp-quick-field');
      const input = dom('input');
      input.placeholder = 'Создать событие словами, например «Обед в субботу в 13»';
      input.setAttribute('aria-label','Создать событие словами');
      input.setAttribute('aria-keyshortcuts','C');
      input.value = this.quickText || '';
      const markTyping = () => {
        this.quickText = input.value;
        if (input.value) form.dataset.typing = 'true'; else delete form.dataset.typing;
      };
      input.addEventListener('input', markTyping);
      markTyping();
      const submit = dom('button','cp-button cp-quick-submit','Подробнее');
      submit.type = 'submit';
      field.append(icon('plus'),input);
      form.append(field, submit);
      form.addEventListener('submit', event => { event.preventDefault(); this.openNewEvent(newEvent); });
      return form;
    }
    bindRailToggle(enabled) {
      const toggle = enabled ? document.querySelector('[data-calendar-rail-toggle]') : null;
      if (toggle !== this.railToggle) {
        this.railListener?.abort();
        if (this.railToggle) this.railToggle.hidden = true;
        this.railToggle = toggle;
        if (toggle) {
          this.railListener = new AbortController();
          toggle.hidden = false;
          toggle.setAttribute('aria-controls','cp-calendar-sources');
          toggle.addEventListener('click', () => this.setSidebar(!this.sidebar, true), {signal:this.railListener.signal});
        }
      }
      this.updateRailToggle();
      return !!toggle;
    }
    updateRailToggle() {
      if (!this.railToggle) return;
      const label = this.sidebar ? 'Скрыть панель календаря' : 'Показать панель календаря';
      this.railToggle.title = label;
      this.railToggle.setAttribute('aria-label',label);
      this.railToggle.setAttribute('aria-expanded',String(this.sidebar));
    }
    setSidebar(visible, focus = false) {
      this.sidebar = visible;
      const side = this.node.querySelector('.cp-side');
      const toggle = this.node.querySelector('.cp-side-toggle');
      if (!side || !toggle) return;
      side.hidden = !visible;
      toggle.setAttribute('aria-expanded', String(visible));
      this.updateRailToggle();
      if (!this.compact.matches) {
        prefs.sidebar = visible;
        persist();
      } else if (focus) {
        const rail = this.railToggle && matchMedia('(min-width: 721px)').matches;
        const target = visible ? side.querySelector('.cp-close-side') : rail ? this.railToggle : toggle.closest('details')?.querySelector('summary') || toggle;
        target?.focus({preventScroll:true});
        target?.scrollIntoView({block:'nearest'});
      }
    }
    toolbar(nav, newEvent) {
      const compact = this.compact?.matches;
      const toolbar = dom('nav', 'cp-toolbar');
      toolbar.setAttribute('aria-label', 'Период календаря');
      const first = dom('div','cp-period');
      const toggle = button(compact ? 'Календари и приглашения' : '☰', () => {
        if (compact) settings.open = false;
        this.setSidebar(!this.sidebar, true);
      }, 'cp-side-toggle');
      toggle.setAttribute('aria-controls','cp-calendar-sources');
      toggle.setAttribute('aria-label','Панель календарей и приглашений');
      toggle.setAttribute('aria-expanded',String(this.sidebar));
      if (!compact) first.append(toggle);
      first.append(dom('strong','cp-month-title', nav.title || this.doc.heading));
      const [prev, today, next] = nav.actions || [];
      for (const [a, symbol] of [[prev,'chevron-left'],[today,''],[next,'chevron-right']]) {
        if (a) {
          const control = this.action(a,symbol ? undefined : 'Сегодня',symbol ? 'cp-period-arrow' : 'cp-period-today');
          if (symbol) control.replaceChildren(icon(symbol));
          control.setAttribute('aria-label', a.label);
          control.title = a.label;
          first.append(control);
        }
      }
      const modesRow = dom('div','cp-modes');
      const options = dom('div','cp-menu-items');
      if (compact) Object.assign(options.style, {width:'270px', minWidth:'0', maxHeight:'65vh', overflow:'auto'});
      for (const tab of (this.doc.tabs || []).filter(tab => !tab.id.startsWith('calendar:three'))) {
        const current = !this.showList && tab.id === this.doc.activeTab;
        const tabLink = link(tab.title, tab.id, current ? 'cp-selected' : '');
        if (current) tabLink.setAttribute('aria-current','page');
        tabLink.addEventListener('click', event => {
          if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
          prefs.list = false; persist();
          event.preventDefault();
          if (tab.id === this.screen) {
            this.showList = false;
            this.render(this.doc);
          } else {
            openScreen(tab.id, 0, tabLink);
          }
        });
        const secondary = tab.id === 'calendar:work' || tab.id === 'calendar:year';
        (compact && secondary ? options : modesRow).append(tabLink);
      }
      const list = button('Список', () => {
        this.showList = true; prefs.list = true; persist(); this.render(this.doc);
      }, this.showList ? 'cp-selected' : '');
      list.setAttribute('aria-pressed', String(this.showList));
      (compact ? options : modesRow).append(list);
      if (compact) options.append(toggle);
      const extras = dom('div','cp-tools');
      if (!this.showList && this.grid?.style === 'calendar-hours') {
        (compact ? options : extras).append(button('Расписание дня', () => {
          if (compact) settings.open = false;
          const dock = this.node.querySelector('.cp-dock');
          dock?.scrollIntoView({block:'nearest'});
          dock?.querySelector('h2, button')?.focus({preventScroll:true});
        }, 'cp-today-jump'));
      }
      const settings = dom('details','cp-menu');
      const summary = dom('summary','cp-button cp-settings-icon');
      summary.append(compact ? dom('span','','Ещё') : icon('settings'));
      summary.setAttribute('aria-label',compact ? 'Другие действия календаря' : 'Настройки календаря');
      summary.title = summary.getAttribute('aria-label');
      settings.append(summary);
      const workflows = [...(this.doc.toolbarActions || []), ...(this.doc.toolbarMenu || [])];
      for (const action of workflows) {
        if (action.action === 'desk_refresh_exchange' || action.action === 'calendar_google_refresh') {
          const refresh = this.action(action,compact ? action.label : '⟳');
          refresh.setAttribute('aria-label', action.label);
          (compact ? options : extras).append(refresh);
        } else if (action !== newEvent && action.action !== planAction) options.append(this.action(action));
      }
      settings.append(options);
      extras.append(settings);
      toolbar.append(first, modesRow, extras);
      return toolbar;
    }
    side(mini, sources, newEvent) {
      const side = dom('aside','cp-side');
      side.id = 'cp-calendar-sources';
      side.addEventListener('keydown', e => {
        if (e.key === 'Escape' && this.compact.matches && !e.defaultPrevented) {
          e.preventDefault();
          this.setSidebar(false, true);
        }
      });
      side.style.setProperty('--cp-side-width', Math.max(272, Math.min(Number(prefs.width) || 288, 480)) + 'px');
      const tabs = dom('nav','cp-side-tabs');
      const change = (invitations) => { prefs.invites = invitations; persist(); this.render(this.doc); };
      const segments = dom('div','cp-side-switch');
      const newInvites = new Set((this.agenda?.children || []).flatMap(day => day.children || [])
        .filter(row => row.style === 'invitation' && row.tint === 'NoResponseReceived' && !this.hidden.has(row.role) &&
          row.actions?.[0]?.target?.startsWith('calendar:event~') && id(row.actions[0]))
        .map(row => row.role+'\u0000'+id(row.actions[0])));
      const pending = newInvites.size +
        (sources?.children || []).filter(source => !this.hidden.has(source.id))
          .flatMap(source => source.children || []).filter(row => row.style === 'cancelled' && row.actions?.length).length;
      for (const [invites, label, name] of [[false,'Календарь','calendar'],[true,'Новые приглашения за выбранный период','inbox']]) {
        const selected = !!prefs.invites === invites;
        const control = button('', () => change(invites), selected ? 'cp-selected' : '');
        control.title = label;
        control.setAttribute('aria-label',invites && pending ? label+': '+pending : label);
        control.setAttribute('aria-pressed',String(selected));
        control.append(icon(name));
        if (invites && pending) control.append(dom('span','cp-invite-count',String(pending)));
        segments.append(control);
      }
      tabs.append(segments);
      tabs.append(button('Скрыть', () => this.setSidebar(false, true), 'cp-close-side'));
      side.append(tabs);
      if (newEvent) {
        const create = this.action(newEvent, 'Новое событие', 'cp-primary cp-create');
        create.addEventListener('click', event => {
          if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
          event.preventDefault();
          this.openNewEvent(newEvent);
        });
        const shortcut = dom('kbd','cp-shortcut','C');
        shortcut.setAttribute('aria-hidden','true');
        create.append(shortcut);
        side.append(create);
      }
      if (prefs.invites) {
        const all = (this.agenda?.children || []).flatMap(day => (day.children || [])
          .filter(row => row.style === 'invitation').map(row => ({row, day: day.id})));
        const picked = all.filter(({row}) => !this.hidden.has(row.role)
          && (!!prefs.answered === (row.tint !== 'NoResponseReceived')));
        const states = dom('div','cp-side-tabs');
        states.append(button('Новые', () => { prefs.answered = false; persist(); this.render(this.doc); }, !prefs.answered ? 'cp-selected' : ''),
          button('Обработанные', () => { prefs.answered = true; persist(); this.render(this.doc); }, prefs.answered ? 'cp-selected' : ''));
        side.append(states);
        for (const {row,day} of picked) side.append(this.eventRow(row,day,true));
        for (const source of sources?.children || []) {
          if (this.hidden.has(source.id)) continue;
          for (const cancelled of source.children || []) {
            const row = dom('div','cp-cancellation',cancelled.title);
            row.append(dom('span','cp-muted',cancelled.text));
            for (const action of cancelled.actions || []) {
              row.append(button(action.label, () => this.mutate(action,{version: cancelled.id})));
            }
            side.append(row);
          }
        }
        if (!picked.length) side.append(dom('p','cp-muted','Приглашений для этого периода нет.'));
      } else {
        if (mini) side.append(this.mini(mini));
        const choices = dom('section','cp-source-list');
        choices.append(dom('h2','cp-side-heading','Мои календари'));
        for (const source of sources?.children || []) {
          const label = dom('label','cp-source');
          label.dataset.source = this.sourceType(source.id);
          const input = dom('input');
          input.type = 'checkbox';
          input.checked = !this.hidden.has(source.id);
          input.addEventListener('change', () => {
            if (input.checked) this.hidden.delete(source.id); else this.hidden.add(source.id);
            if (this.planOpen) {
              this.planRequest?.abort();
              this.planRequest = null;
              this.planResult = {status:'Календари изменились. Обновите план.'};
            }
            memoryHidden = new Set(this.hidden);
            prefs.hidden = [...this.hidden].flatMap(id => this.sourceKeys.get(id) || []);
            persist(); this.render(this.doc);
            const newControl = [...this.node.querySelectorAll('.cp-source input')].find(el => el.value === source.id);
            newControl?.focus();
          });
          input.value = source.id;
          label.append(input, dom('span','',source.title), dom('small','cp-muted',source.caption));
          choices.append(label);
        }
        side.append(choices);
        side.append(link('Управление календарями','calendar:google','cp-manage'));
      }
      const handle = dom('button','cp-resize');
      handle.type = 'button';
      handle.setAttribute('aria-label','Изменить ширину панели календаря');
      const width = n => {
        prefs.width = Math.max(272, Math.min(Math.round(n),480));
        side.style.setProperty('--cp-side-width', prefs.width + 'px');
      };
      handle.addEventListener('pointerdown', e => {
        handle.setPointerCapture(e.pointerId);
        const start = e.clientX, original = side.getBoundingClientRect().width;
        handle.onpointermove = move => width(original + move.clientX - start);
        handle.onlostpointercapture = () => { handle.onpointermove = null; persist(); };
      });
      handle.addEventListener('keydown', e => {
        if (!['ArrowLeft','ArrowRight'].includes(e.key)) return;
        e.preventDefault();
        width(side.getBoundingClientRect().width + (e.key === 'ArrowLeft' ? -8 : 8)); persist();
      });
      side.append(handle);
      return side;
    }
    planPanel() {
      const panel = dom('section','cp-plan');
      panel.id = 'cp-plan';
      panel.hidden = !this.planOpen;
      panel.setAttribute('aria-labelledby','cp-plan-title');
      const title = dom('h2','','План дня');
      title.id = 'cp-plan-title';
      title.tabIndex = -1;
      const actions = dom('div','cp-plan-actions');
      const refresh = button('Обновить план', () => this.runPlan(), 'cp-plan-refresh');
      refresh.disabled = !!this.planRequest;
      actions.append(refresh, button('Закрыть', () => this.closePlan()));
      const status = dom('p','cp-plan-status');
      status.setAttribute('role','status');
      panel.append(title, actions, status, dom('div','cp-plan-result'));
      panel.addEventListener('keydown', event => {
        if (event.key === 'Escape' && !event.isComposing && !event.defaultPrevented) {
          event.preventDefault();
          event.stopPropagation();
          this.closePlan();
        }
      });
      this.paintPlan(panel);
      return panel;
    }
    paintPlan(panel = this.node.querySelector('.cp-plan')) {
      if (!panel) return;
      panel.hidden = !this.planOpen;
      panel.querySelector('.cp-plan-refresh').disabled = !!this.planRequest;
      const status = panel.querySelector('.cp-plan-status');
      const answer = this.planResult;
      status.textContent = this.planRequest ? 'Проверяю…' : answer?.status || '';
      const result = panel.querySelector('.cp-plan-result');
      result.replaceChildren();
      if (!this.planOpen || !answer) return;
      if (answer.text) {
        result.append(dom('p','cp-plan-text',answer.text));
        if (navigator.clipboard?.writeText) result.append(button('Скопировать', async () => {
          try { await navigator.clipboard.writeText(answer.text); status.textContent = 'План скопирован.'; }
          catch { status.textContent = 'Не удалось скопировать план.'; }
        }));
      }
      if (answer.sources?.length) {
        const list = dom('ul','cp-plan-sources');
        for (const [index, source] of answer.sources.entries()) {
          const row = dom('li','cp-plan-source');
          const detail = dom('div');
          detail.append(dom('strong','','['+(index+1)+'] '+source.title));
          if (source.detail) detail.append(dom('div','cp-muted',source.detail));
          row.append(detail);
          if (source.target?.startsWith('calendar:event~')) {
            const open = link('Открыть', source.target);
            open.setAttribute('aria-label','Открыть «'+source.title+'»');
            row.append(open);
          }
          list.append(row);
        }
        result.append(list);
      }
    }
    closePlan(focus = true) {
      this.planRequest?.abort();
      this.planRequest = null;
      this.planOpen = false;
      this.planResult = null;
      this.paintPlan();
      const toggle = this.node.querySelector('.cp-plan-toggle');
      toggle?.setAttribute('aria-expanded','false');
      if (focus) (toggle?.closest('details')?.querySelector('summary') || toggle)?.focus({preventScroll:true});
    }
    async runPlan() {
      if (!this.planOpen || !this.planCommand || this.planRequest) return;
      const controller = new AbortController();
      const day = this.planCommand.target;
      this.planRequest = controller;
      this.planResult = null;
      this.node.querySelector('.cp-plan-toggle')?.setAttribute('aria-expanded','true');
      this.paintPlan();
      try {
        const response = await request(this.screen,controller.signal,{
          action: planAction, target: day,
          params: {events: JSON.stringify(planTargets(this.agenda,day,this.hidden))},
        });
        if (this.planRequest === controller) this.planResult = response;
      } catch {
        if (this.planRequest === controller) this.planResult = {status:'Сёма не ответил. Повторите запрос.'};
      } finally {
        if (this.planRequest === controller) {
          this.planRequest = null;
          this.paintPlan();
        }
      }
    }
    mini(mini, year = false) {
      const box = dom('section','cp-mini');
      const head = dom('div','cp-mini-heading');
      head.append(dom('strong','',mini.title));
      for (const [i,a] of (mini.actions || []).entries()) {
        const control = this.action(a,year ? mini.title : undefined,'cp-mini-step');
        if (!year) control.replaceChildren(icon(i === 0 ? 'chevron-left' : 'chevron-right'));
        control.setAttribute('aria-label',a.label);
        control.title = a.label;
        head.append(control);
      }
      box.append(head);
      const table = dom('div','cp-mini-grid');
      for (const title of mini.columns || []) table.append(dom('span','cp-muted',title));
      for (const day of mini.children || []) {
        const cell = day.actions?.[0] ? link('',day.actions[0].target,'cp-mini-cell') : dom('span');
        const label = day.text || (day.actions?.[0] ? day.title : '');
        if (label) cell.append(dom('span','cp-mini-number',label));
        if (day.title) cell.setAttribute('aria-label',day.title);
        if (day.level === 'selected') cell.classList.add('cp-mini-active');
        if (day.level === 'selected' || day.level === 'period') cell.classList.add('cp-mini-period');
        if (day.style === 'today') cell.setAttribute('aria-current','date');
        if (year && day.id && this.dayRows(this.agenda,day.id).length) cell.classList.add('cp-has-events');
        if (day.props?.length) cell.title = day.props.map(p => p.value).filter(Boolean).join(' · ');
        table.append(cell);
      }
      box.append(table);
      return box;
    }
    sourceType(role) { return role?.startsWith('ews:') ? 'ews' : role?.startsWith('google:') ? 'google' : 'local'; }
    visible(rows) { return (rows || []).filter(row => !this.hidden.has(row.role)); }
    dayRows(agenda, day) { return this.visible(agenda?.children?.find(d => d.id === day)?.children); }
    hours(grid, agenda) {
      const days = grid.children || [];
      const table = dom('div','cp-timetable');
      table.style.setProperty('--cp-days', String(days.length || 1));
      const compact = this.compact?.matches;
      table.style.setProperty('--cp-axis-width', compact ? '44px' : '52px');
      table.style.setProperty('--cp-day-width', compact ? '44px' : '84px');
      const scroll = dom('div','cp-scroll');
      const header = dom('div','cp-grid cp-day-head');
      header.append(dom('span'));
      const pinned = dom('div','cp-grid cp-pinned');
      pinned.append(dom('span','cp-muted','Весь день'));
      let hasPinned = false;
      const timed = dom('div','cp-grid cp-timed');
      const axis = dom('div','cp-axis');
      const current = minute(this.nav.meta);
      const now = current != null && current < 1440 && days.some(day => day.style === 'today') ? current : null;
      const badgeTop = now == null ? null : Math.max(0,Math.min(now*minuteHeight-10,dayHeight-20));
      for (let h=0; h<24; h++) {
        const hourTop = h * hourHeight;
        const covered = badgeTop != null && badgeTop < hourTop+21 && badgeTop+20 > hourTop+1;
        axis.append(dom('div','',covered ? '' : time(h*60)));
      }
      timed.append(axis);
      const [start, end] = (grid.meta || '').split('-').map(minute);
      const canCreate = this.doc.toolbarActions?.some(action => action.action === '$goto' && action.target?.startsWith('calendar:new'));
      for (const [index, day] of days.entries()) {
        const title = day.actions?.[0] ? this.action(day.actions[0]) : dom('span','',day.title);
        if (compact) Object.assign(title.style, {flexDirection:'column', gap:'0', padding:'0'});
        title.replaceChildren(dom('span','cp-weekday',grid.columns?.[index] || ''), dom('span','cp-day-number',day.text || ''));
        if (day.title) title.setAttribute('aria-label',day.title);
        if (day.style === 'today') title.setAttribute('aria-current','date');
        if (day.level === 'selected') title.classList.add('cp-day-selected');
        header.append(title);
        const entries = this.dayRows(agenda, day.id);
        const allDay = dom('div','cp-all-day');
        for (const row of entries.filter(row => row.text === 'Весь день')) {
          hasPinned = true;
          allDay.append(this.eventRow(row,day.id));
        }
        pinned.append(allDay);
        const column = dom('div','cp-hour-column');
        if ([0,6].includes(new Date(day.id+'T12:00:00Z').getUTCDay())) column.classList.add('cp-weekend');
        if (day.style === 'today') column.classList.add('cp-today-column');
        const work = dom('div','cp-work-hours');
        work.style.setProperty('--cp-start',(start ?? 540) / 14.4 + '%');
        work.style.setProperty('--cp-duration',((end ?? 1080)-(start ?? 540)) / 14.4 + '%');
        column.append(work);
        for (let h=0; h<24; h++) {
          const hour = canCreate ? link('', 'calendar:new~'+day.id+'T'+time(h*60),'cp-hour') : dom('div','cp-hour');
          if (canCreate) {
            hour.setAttribute('aria-label','Создать событие: '+day.id+' '+time(h*60));
            hour.title = hour.getAttribute('aria-label');
          }
          column.append(hour);
        }
        const available = canCreate && !this.calendarUnavailable && !this.hidden.size;
        for (const [a,b] of (available ? workGaps(entries,grid.meta,day.style === 'today' ? this.nav.meta : null) : [])) {
          const gap = link('Свободно','calendar:new~'+day.id+'T'+time(a),'cp-gap');
          gap.title = time(a)+' – '+time(b);
          gap.style.top = a / 14.4 + '%';
          gap.style.height = (b-a) / 14.4 + '%';
          column.append(gap);
        }
        for (const slot of layout(entries)) {
          const card = this.eventRow(slot.row,day.id);
          const height = Math.max(6,(slot.end-slot.start)*minuteHeight-2);
          const inset = slot.lanes===1 ? 3 : 1;
          card.dataset.size = height < 34 ? 'short' : height < 45 ? 'normal' : height < 64 ? 'tall' : 'long';
          card.style.top = Math.min(slot.start*minuteHeight+1,dayHeight-height)+'px';
          card.style.height = height+'px';
          card.style.left = 'calc('+slot.lane / slot.lanes * 100+'% + '+inset+'px)';
          card.style.width = 'calc('+100 / slot.lanes+'% - '+2*inset+'px)';
          column.append(card);
        }
        column.addEventListener('dragover', event => {
          if (this.drag?.day === day.id) { event.preventDefault(); event.dataTransfer.dropEffect = 'move'; }
        });
        column.addEventListener('drop', event => {
          if (this.drag?.day !== day.id) return;
          event.preventDefault();
          const rect = column.getBoundingClientRect();
          const at = Math.max(0, Math.min(1425, Math.round((event.clientY-rect.top)/rect.height*96)*15));
          this.move(this.drag.row, day.id, at);
          this.drag = null;
        });
        timed.append(column);
      }
      if (now != null) {
        const marker = dom('div','cp-now');
        marker.style.top = badgeTop+'px';
        const lineTop = Math.max(0,Math.min(now*minuteHeight-1,dayHeight-2));
        marker.style.setProperty('--cp-now-line',lineTop-badgeTop+'px');
        marker.setAttribute('aria-hidden','true');
        marker.append(dom('span','',this.nav.meta));
        timed.append(marker);
      }
      pinned.dataset.empty = String(!hasPinned);
      const headings = dom('div','cp-timetable-head');
      headings.append(header,pinned);
      scroll.append(headings,timed);
      scroll.addEventListener('scroll', () => { prefs.top = scroll.scrollTop; persist(); }, {passive:true});
      table.append(scroll);
      return table;
    }
    dateGrid(grid) {
      if (grid.style === 'calendar-year') {
        const year = dom('div','cp-year');
        for (const month of grid.children || []) year.append(this.mini(month,true));
        return year;
      }
      const table = dom('div','cp-month');
      const compact = this.compact?.matches;
      if (compact) table.style.gridTemplateColumns = 'repeat(7,minmax(0,1fr))';
      for (const title of grid.columns || []) table.append(dom('span','cp-muted',title));
      for (const day of grid.children || []) {
        const cell = dom('div','cp-date');
        if (day.id) {
          if (day.actions?.[0]) {
            const date = this.action(day.actions[0],day.text || day.title,day.level === 'selected' ? 'cp-selected' : '');
            if (compact) Object.assign(date.style, {minWidth:'0',paddingInline:'0'});
            cell.append(date);
          }
          const rows = this.dayRows(this.agenda,day.id);
          for (const row of rows.slice(0,4)) {
            const event = this.eventRow(row,day.id);
            if (compact) {
              event.style.gridTemplateColumns = 'minmax(0,1fr)';
              const label = event.querySelector('.cp-event-name');
              if (label) label.style.minWidth = '0';
              const menu = event.querySelector('.cp-event-menu');
              if (menu) Object.assign(menu.style, {gridColumn:'1',gridRow:'3',minWidth:'0'});
            }
            cell.append(event);
          }
          if (rows.length > 4) {
            const more = link(compact ? '+'+(rows.length-4) : 'Ещё '+(rows.length-4),'calendar:day~'+day.id);
            more.setAttribute('aria-label','Ещё событий: '+(rows.length-4));
            if (compact) Object.assign(more.style, {minWidth:'0',paddingInline:'0'});
            cell.append(more);
          }
        }
        table.append(cell);
      }
      return table;
    }
    agendaList(agenda) {
      const list = dom('div','cp-agenda-list');
      for (const day of agenda?.children || []) {
        const rows = this.visible(day.children);
        if (!rows.length) continue;
        const section = dom('section','cp-agenda-day');
        const h = dom('h2');
        h.append(link(day.title || day.id,'calendar:day~'+day.id));
        section.append(h);
        for (const row of rows) section.append(this.eventRow(row,day.id));
        list.append(section);
      }
      if (!list.childElementCount) list.append(dom('p','cp-muted','В этом периоде нет событий.'));
      return list;
    }
    todayPanel() {
      const today = this.today();
      const date = scheduleDate(this.agenda, this.nav.id || today, today);
      const label = new Intl.DateTimeFormat('ru-RU',{timeZone:'UTC',day:'numeric',month:'long'})
        .format(new Date(date+'T12:00:00Z'));
      const box = dom('aside','cp-today');
      const heading = dom('h2','',date === today ? 'Сегодня, '+label : label);
      heading.id = 'cp-today-title';
      heading.tabIndex = -1;
      box.setAttribute('aria-labelledby',heading.id);
      box.append(heading);
      const day = this.agenda?.children?.find(item => item.id === date);
      const rows = scheduleRows(day?.children,this.hidden);
      if (!rows.length) box.append(dom('p','cp-muted','Нет событий'));
      else {
        const list = dom('ul','cp-today-list');
        for (const row of rows) {
          const item = dom('li','cp-today-row');
          const when = dom('span','cp-today-time',row.text?.split('–')[0] || '');
          const details = dom('div','cp-today-details');
          if (row.tint === 'NoResponseReceived') details.append(dom('span','cp-pending','Нет ответа'));
          details.append(this.eventLink(row,'cp-today-event'));
          if (row.caption) details.append(dom('div','cp-muted',row.caption));
          item.append(when,details);
          list.append(item);
        }
        box.append(list);
      }
      if (!this.calendarUnavailable && !this.hidden.size && day?.level === 'selected') {
        const free = workGaps(rows,this.grid?.meta,date === today ? this.nav.meta : null);
        if (free.length) {
          const section = dom('div','cp-gaps');
          const note = rows.some(row => row.text === 'Весь день') ? ' без учёта событий на весь день' : '';
          section.append(dom('p','cp-muted','Окна от 15 минут'+note),
            dom('p','',free.map(([a,b]) => time(a)+'–'+time(b)).join(', ')));
          box.append(section);
        }
      }
      return box;
    }
    eventLink(row, cls) {
      const event = row.actions?.[0];
      if (event?.action !== '$goto' || !event.target?.startsWith('calendar:event~')) return dom('strong',cls,row.title || row.subtitle);
      const label = link(row.title || row.subtitle,event.target,cls);
      label.addEventListener('click', e => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
        e.preventDefault();
        this.selectEvent(event.target, label);
      });
      return label;
    }
    eventRow(row,day,withDate=false) {
      const card = dom('div','cp-event');
      card.dataset.source = this.sourceType(row.role);
      const color=colors[row.badge]?.[0] || (/^#[0-9a-f]{6}$/i.test(row.badge || '') ? row.badge : '');
      if (color) card.style.setProperty('--cp-rule',color);
      const event = row.actions?.[0];
      const label = event?.target?.startsWith('calendar:event~') ? this.eventLink(row,'cp-event-name')
        : event ? this.action(event,row.title || row.subtitle,'cp-event-name') : dom('strong','cp-event-name',row.title);
      const response = {NoResponseReceived:'Нет ответа',Tentative:'Возможно',Decline:'Не пойду'}[row.tint];
      if (response) card.dataset.response = row.tint;
      card.append(dom('span','cp-event-time',(withDate ? day+' · ' : '') + (response && !withDate ? response : row.text || '')), label);
      card.title = [row.text,row.title,row.caption].filter(Boolean).join(' · ');
      const hasMenu = !!(row.menu?.length || row.level || row.style === 'invitation' || row.id && event);
      if (hasMenu) {
        const menu = button('⋯',() => this.eventMenu(row,day),'cp-event-menu');
        menu.setAttribute('aria-label','Действия: '+(row.title || 'встреча'));
        card.append(menu);
        card.addEventListener('contextmenu', e => { e.preventDefault(); this.eventMenu(row,day); });
      }
      if (row.level && range(row.text)) {
        card.draggable = true;
        card.addEventListener('dragstart', e => {
          if (e.target.closest('.cp-event-menu')) { e.preventDefault(); return; }
          this.drag = {row, day};
          e.dataTransfer.effectAllowed = 'move';
          e.dataTransfer.setData('application/x-sema-calendar','move');
        });
        card.addEventListener('dragend', () => { this.drag = null; });
      }
      return card;
    }
    async selectEvent(screen, trigger) {
      this.selection?.abort();
      const requestScope = new AbortController();
      this.selection = requestScope;
      this.selected = {screen, loading: true};
      this.trigger = trigger;
      this.showPreview(true);
      try {
        const details = await request(screen, requestScope.signal);
        if (!requestScope.signal.aborted && this.selected?.screen === screen) this.selected.doc = details;
      } catch (error) {
        if (!requestScope.signal.aborted && this.selected?.screen === screen) this.selected.error = error.message;
      } finally {
        if (!requestScope.signal.aborted && this.selected?.screen === screen) {
          this.selected.loading = false;
          this.showPreview(false);
        }
      }
    }
    showPreview(focus) {
      const dock = this.node.querySelector('.cp-dock');
      if (!dock) return;
      const restoreFocus = focus || dock.contains(document.activeElement);
      this.renderDock(dock);
      if (restoreFocus) dock.querySelector('button')?.focus();
    }
    renderDock(dock) {
      const body = this.selected ? this.preview() : !this.showList && this.grid?.style === 'calendar-hours' ? this.todayPanel() : null;
      dock.hidden = !body;
      dock.replaceChildren(...(body ? [body] : []));
    }
    preview() {
      const box = dom('aside','cp-preview');
      box.setAttribute('aria-label','Карточка встречи');
      box.append(button('Закрыть', () => {
        this.selection?.abort();
        this.selected = undefined;
        const dock = box.parentElement;
        this.renderDock(dock);
        const href = this.trigger?.getAttribute('href');
        const trigger = this.trigger?.isConnected ? this.trigger
          : [...dock.querySelectorAll('a[href]')].find(link => link.getAttribute('href') === href);
        (trigger || dock.querySelector('h2'))?.focus({preventScroll:true});
      }),link('Открыть полностью',this.selected.screen));
      const data = this.selected.doc;
      if (!data) box.append(dom('p',this.selected.error ? 'cp-error' : 'cp-muted',this.selected.error || 'Загружаю встречу…'));
      else {
        const heading = dom('h2','',data.heading);
        heading.tabIndex = -1;
        box.append(heading);
        if (data.subheading) box.append(dom('p','cp-muted',data.subheading));
        const blocks = (data.components || []).filter(item => item.type !== 'crumb' && item.type !== 'form');
        for (const item of blocks) box.append(this.block(item));
        if (data.components?.some(item => item.type === 'form')) {
          box.append(link('Изменить событие',this.selected.screen,'cp-primary'));
        }
      }
      return box;
    }

    dialog(title) {
      const d = dom('dialog','cp-dialog');
      const h = dom('h2','',title);
      d.append(h);
      d.addEventListener('close', () => d.remove(),{once:true});
      this.node.append(d);
      d.showModal();
      return d;
    }
    eventMenu(row,day) {
      const d = this.dialog(row.title || 'Встреча');
      const open = row.actions?.[0];
      if (open) d.append(this.action(open,'Открыть'));
      const project = row.props?.find(p => p.label === 'Проект');
      if (project && open) d.append(link('Проект и задачи · '+project.value,'calendar:links~'+id(open)));
      if (row.level && range(row.text)) d.append(button('Перенести…', () => { d.close(); this.move(row,day); }));
      if (row.style === 'invitation') {
        d.append(button('Занятость участников…', () => { d.close(); this.availability(row,day); }));
        for (const [answer,title] of titles) {
          if (answer !== 'NoResponseReceived' && answer !== row.tint) {
            d.append(button(title+'…', () => { d.close(); this.reply(row,day,answer); }));
          }
        }
        if (row.dot !== 'local' && range(row.text)) {
          d.append(button('Предложить время…', () => { d.close(); this.reply(row,day,'Tentative',true); }));
        }
      }
      if (row.id && open && this.nav?.props?.length) {
        const select = dom('select');
        select.setAttribute('aria-label','Цвет встречи');
        select.append(new Option('Цвет календаря','',false,!row.badge));
        for (const p of this.nav.props) select.append(new Option(p.value || colors[p.label]?.[1] || p.label,p.label,false,p.label===row.badge));
        select.addEventListener('change', async () => {
          const value = select.value;
          d.close();
          await this.mutate({action:'desk_calendar_color',target:id(open)}, {color:value,version:row.id});
        });
        d.append(select);
      }
      for (const action of row.menu || []) {
        d.append(button(action.label, () => {
          d.close();
          this.confirm(action,{confirmed:'true',version:row.id,scope:'single',mode:action.value || ''});
        },'cp-danger'));
      }
      d.append(button('Закрыть', () => d.close()));
    }
    availability(row,day) {
      const dialog = this.dialog('Занятость участников');
      const form = dom('form','cp-form');
      const label = dom('label','','День');
      const date = dom('input'); date.type='date'; date.required=true; date.value=day;
      label.append(date);
      const extras = dom('label','','Дополнительные адреса через запятую');
      const addresses = dom('input'); addresses.maxLength=4096;
      extras.append(addresses);
      const show = button('Проверить', () => {}, 'cp-primary');
      show.type='submit';
      form.append(label,extras,show);
      const result = dom('div','cp-availability');
      result.setAttribute('role','status');
      dialog.append(form,result,button('Закрыть', () => dialog.close()));
      let pending;
      dialog.addEventListener('close', () => pending?.abort(),{once:true});
      form.addEventListener('submit',async e => {
        e.preventDefault();
        pending?.abort();
        const job=new AbortController();
        pending=job;
        result.textContent='Проверяю календарь Exchange…';
        try {
          const answer=await request(this.screen,job.signal,{
            action:'calendar_availability',target:id(row.actions?.[0]),
            params:{version:row.id,day:date.value,extra:addresses.value},
          });
          if (job.signal.aborted) return;
          result.replaceChildren();
          if (answer.status) result.append(dom('p','cp-muted',answer.status));
          const names={'0':'Свободно','1':'Под вопросом','2':'Занято','3':'Нет на работе','4':'Работает в другом месте'};
          for (const entry of answer.sources || []) {
            const section=dom('section','cp-availability-row');
            section.append(dom('strong','',entry.title || entry.email));
            const slots=dom('div','cp-availability-slots');
            for (const [i,value] of [...(entry.slots || '')].entries()) {
              const name=names[value] || 'Нет данных';
              const slot=dom('span','cp-slot');
              slot.dataset.state=names[value] ? value : 'unknown';
              const label=time(i*15)+' · '+name;
              slot.title=label;
              slot.setAttribute('aria-label',label);
              slots.append(slot);
            }
            section.append(slots);
            result.append(section);
          }
        } catch (error) { if (!job.signal.aborted) result.textContent=error.message; }
      });
      form.requestSubmit();
    }

    confirm(action, params) {
      const d = this.dialog(action.label || 'Подтверждение');
      d.append(dom('p','',action.confirm || 'Подтвердите действие.'));
      d.append(button('Отмена', () => d.close()), button(action.confirmOk || 'Подтвердить', () => {
        d.close(); this.mutate(action, params);
      },action.style === 'destructive' ? 'cp-danger' : 'cp-primary'));
    }
    move(row,day,at) {
      const span = range(row.text);
      if (!span) return;
      const first = Math.min(at ?? span[0], 1439-(span[1]-span[0]));
      const initial = Math.max(0, first);
      const d = this.dialog('Перенести встречу');
      this.timeForm(d,day,initial,initial+(span[1]-span[0]),row.level === 'series',row.meta === 'notify' ?
        'Участники получат уведомление о переносе.' : '', params => this.mutate({
          action:'desk_calendar_move',target:id(row.actions?.[0]),
        },{...params,version:row.id,notify:String(row.meta === 'notify'),confirmed:'true'}),row.fields);
    }
    reply(row,day,answer,propose=false) {
      const d = this.dialog(propose ? 'Предложить новое время' : titles.get(answer));
      const action = {action:'desk_invitation_reply',target:id(row.actions?.[0])};
      const deliver = (params) => this.mutate(action,{...params,answer,version:row.id,delivery:row.dot === 'local' ? 'local' : 'send',confirmed:'true'});
      if (propose) {
        const [start,end] = range(row.text);
        this.timeForm(d,day,start,end,false,'Организатор получит предложение.',deliver);
        return;
      }
      const scope = this.scope(row.layout === 'occurrence' && row.dot !== 'local');
      if (row.dot === 'local') d.append(dom('p','cp-muted','Ящик только для чтения. Отметка останется у Сёмы.'));
      else d.append(dom('p','cp-muted','Организатор получит ответ.'));
      d.append(scope, button('Отмена', () => d.close()),button('Подтвердить', async () => {
        const success = await deliver({scope:scope.value});
        if (success) { d.close(); if (this.doc) this.update(true); }
      },'cp-primary'));
    }
    scope(series) {
      const scope = dom('select');
      scope.setAttribute('aria-label','Повторения');
      scope.append(new Option('Только это повторение','single'));
      if (series) scope.append(new Option('Вся серия','series'));
      return scope;
    }
    timeForm(dialog,day,start,end,series,hint,save,deadlines) {
      const form = dom('form','cp-form');
      const inputs = ['Начало','Окончание'].map((name,i) => {
        const label = dom('label','',name);
        const input = dom('input');
        input.type = 'time';
        input.required = true;
        input.value = time(i === 0 ? start : Math.min(end,1439));
        label.append(input);
        form.append(label);
        return input;
      });
      const date = dom('input');
      date.type = 'date';
      date.value = day;
      date.required = true;
      const taskChoices = [];
      if (deadlines) {
        const dateLabel = dom('label','','Дата встречи');
        dateLabel.append(date);
        form.prepend(dateLabel);
        for (const field of deadlines.filter(f => f.name.startsWith('shift_'))) {
          const label = dom('label','',field.label);
          const input = dom('input');
          input.type = 'checkbox';
          input.checked = true;
          label.append(input);
          form.append(label);
          taskChoices.push([field.name,input]);
        }
      }
      if (hint) form.append(dom('p','cp-muted',hint));
      const scope = this.scope(series);
      if (series) form.append(scope);
      const submit = button('Подтвердить', () => {}, 'cp-primary');
      submit.type = 'submit';
      form.append(button('Отмена', () => dialog.close()),submit);
      form.addEventListener('submit', async e => {
        e.preventDefault();
        if (await save({start:date.value+'T'+inputs[0].value,end:date.value+'T'+inputs[1].value,scope:scope.value,...Object.fromEntries(taskChoices.map(([key,input])=>[key,String(input.checked)]))})) {
          dialog.close();
          if (this.doc) this.update(true);
        }
      });
      dialog.append(form);
    }
    detail(doc) {
      const card = dom('article','cp-detail');
      const back = doc.components?.find(item => item.type === 'crumb')?.actions?.[0];
      card.append(link(back?.label || 'К календарю', back?.target || previousTimeline),dom('h1','',doc.heading));
      if (doc.subheading) card.append(dom('p','cp-muted',doc.subheading));
      for (const block of doc.components || []) if (block.type !== 'crumb') card.append(this.block(block));
      for (const action of doc.toolbarMenu || []) card.append(this.action(action));
      return card;
    }
    block(item) {
      if (item.type === 'form') return this.form(item);
      const group = dom(item.children?.length ? 'section' : 'div','cp-detail-block');
      if (item.title || item.subtitle) group.append(dom(item.children?.length ? 'h2' : 'strong','',item.title || item.subtitle));
      for (const content of [item.title ? item.subtitle : '',item.caption,item.text,item.detail]) {
        if (content) group.append(dom('p','',content));
      }
      for (const a of item.actions || []) group.append(this.action(a));
      for (const child of item.children || []) group.append(this.block(child));
      return group;
    }
    editorLookup(form,fields,attendees) {
      const area=dom('section','cp-editor-lookup');
      let control, active;
      const result=dom('div','cp-lookup-result');
      result.setAttribute('role','status');
      const preferred=()=>control?.value || '';
      const latest=async (action,params={}) => {
        active?.abort();
        const job=new AbortController();
        active=job;
        this.aborter.signal.addEventListener('abort',()=>job.abort(),{once:true,signal:job.signal});
        result.textContent='Проверяю Exchange…';
        try {
          const answer=await request(this.screen,job.signal,{action,params});
          if (job.signal.aborted) return;
          result.replaceChildren();
          if (answer.status) result.append(dom('p','cp-muted',answer.status));
          for (const match of answer.sources || []) {
            if (action==='calendar_people' && match.email) {
              result.append(button((match.title || match.email)+' · '+match.email,() => {
                const recipients=attendees.value.split(',').map(p=>p.trim()).filter(Boolean);
                if (recipients.length) recipients.pop();
                recipients.push(match.email);
                attendees.value=recipients.join(', ')+', ';
                form.dataset.typing='true';
                attendees.focus();
                result.replaceChildren();
              }));
            } else if (action==='calendar_attendees') {
              result.append(dom('p','',match.title+' · '+match.detail));
            }
          }
          if (action==='calendar_exchange_sources' && answer.accounts?.length) {
            control=dom('select');
            control.setAttribute('aria-label','Справочник Exchange');
            for (const account of answer.accounts) control.append(new Option(account,account));
            area.prepend(control);
            result.replaceChildren();
          }
        } catch (error) {
          if (!job.signal.aborted) result.textContent=error.message;
        }
      };
      const find=button('Найти участника',()=> {
        const query=attendees.value.split(',').at(-1).trim();
        if (query.length<2) { result.textContent='Введите фамилию или часть адреса.'; attendees.focus(); return; }
        latest('calendar_people',{query,account:preferred()});
      });
      const availability=button('Занятость участников',()=> {
        const params=Object.fromEntries(fields.map(f=>[f.name,f.type==='checkbox'?String(f.checked):f.value]));
        latest('calendar_attendees',{...params,account:preferred()});
      });
      area.append(button('Справочники',()=>latest('calendar_exchange_sources')),find,availability,result);
      form.append(area);
    }

    form(item) {
      const form = dom('form','cp-form');
      const fields = [];
      const more = dom('details','cp-form-extra');
      more.append(dom('summary','cp-button','Ещё'));
      const make = (name,label,node,value) => {
        const wrap = dom('label','',label);
        node.name = name;
        if (node.type === 'checkbox') node.checked = value === 'true'; else node.value = value || '';
        wrap.append(node);
        fields.push(node);
        return wrap;
      };
      for (const field of item.fields || []) {
        const type = field.type;
        let input = dom('input');
        let wrap;
        if (type === 'timespan') {
          const [a,b] = (field.value || '').split('-');
          const row = dom('div','cp-time-pair');
          const from = dom('input'), to = dom('input');
          from.type = 'time'; to.type = b === '24:00' ? 'text' : 'time';
          row.append(make(field.name+'_from',field.label+' с',from,a),make(field.name+'_to','До',to,b));
          form.append(row);
          continue;
        }
        if ((type === 'picker' || type === 'segments') && field.options?.length) {
          input = dom('select');
          for (const [i,option] of field.options.entries()) input.append(new Option(field.optionLabels?.[i] || option,option));
        } else if (type === 'textarea') input = dom('textarea');
        else input.type = ({toggle:'checkbox',date:'date',time:'time',number:'number',secure:'password'})[type] || 'text';
        if (field.min != null) input.min = field.min;
        if (field.max != null) input.max = field.max;
        const seed = quickSeed?.target === this.screen ? quickSeed[field.name] : undefined;
        wrap = make(field.name,field.label,input,seed || field.value);
        if (field.hint) wrap.append(dom('small','cp-muted',field.hint));
        if (field.more && !field.value) more.append(wrap); else form.append(wrap);
      }
      if (this.screen.startsWith('calendar:new')) quickSeed = undefined;
      if (more.childElementCount > 1) form.append(more);
      for (const action of item.actions || []) form.append(this.action(action));
      const attendees = fields.find(f => f.name==='attendees');
      if (attendees) this.editorLookup(form,fields,attendees);

      if (item.submit) {
        const submit = button(item.submit.label, () => {}, 'cp-primary');
        submit.type = 'submit';
        form.append(submit);
        form.addEventListener('submit', async e => {
          e.preventDefault();
          const params = Object.fromEntries(fields.map(f => [f.name,f.type === 'checkbox' ? String(f.checked) : f.value]));
          submit.disabled = true;
          if (await this.mutate(item.submit,params)) delete form.dataset.typing;
          submit.disabled = false;
        });
      }
      form.addEventListener('input', () => { form.dataset.typing = 'true'; });
      return form;
    }
  }

  function mount() {
    const node = document.querySelector('[data-calendar-parity]');
    if (active?.node === node) return;
    const quickText = node && modes.has((node.dataset.screen || 'calendar').split('~')[0]) ? active?.quickText : '';
    active?.dispose();
    active = node ? new Calendar(node, quickText) : undefined;
  }
  document.addEventListener('DOMContentLoaded', mount);
  document.addEventListener('htmx:after:swap', mount);
  document.addEventListener('htmx:after:settle', mount);
  if (document.readyState !== 'loading') mount();
  document.addEventListener('keydown', event => {
    if (!active?.nav || event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey ||
        event.target.closest('input, textarea, select, [contenteditable], dialog')) return;
    if (event.key.toLowerCase() === 'c' && modes.has(active.screen.split('~')[0]) && active.focusQuick()) event.preventDefault();
  });
  document.addEventListener('sema:refresh', () => {
    if (active && !active.node.querySelector('form[data-typing], dialog[open]')) active.update(true);
  });
})();
