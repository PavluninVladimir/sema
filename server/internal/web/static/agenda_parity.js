/* Обзор объединяет только интервалы, отобранные каждым ядром для владельца. */
(() => {
  'use strict';
  const datePattern = /^\d{4}-\d{2}-\d{2}$/;
  const noncePattern = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
  const channel = 'sema-agenda-v1';
  function peerMessage(event, peer) {
    return !!(peer?.window && event.source === peer.window && event.origin === peer.origin &&
      event.data?.channel === channel && event.data?.nonce === peer.nonce && noncePattern.test(peer.nonce || ''));
  }
  const formatters = new Map();
  function civilDate(stamp, zone) {
    if (!formatters.has(zone)) {
      formatters.set(zone,new Intl.DateTimeFormat('sv-SE',{
        timeZone:zone,calendar:'gregory',numberingSystem:'latn',year:'numeric',month:'2-digit',day:'2-digit',
      }));
    }
    return formatters.get(zone).format(stamp);
  }
  function shift(date,n) {
    const d = new Date(date+'T12:00:00Z');
    d.setUTCDate(d.getUTCDate()+n);
    return d.toISOString().slice(0,10);
  }
  function midnight(date,zone) {
    const centre = Date.parse(date+'T00:00:00Z');
    let lo = centre-36*3600000, hi = centre+36*3600000;
    while (hi-lo>1000) {
      const mid = Math.floor((lo+hi)/2000)*1000;
      if (civilDate(mid,zone) < date) lo = mid; else hi = mid;
    }
    return hi;
  }
  function collect(replies,bounds) {
    const [dayStart,dayEnd] = bounds;
    const items = [], busy = [], missing = [];
    let pending = 0;
    for (const [label,reply] of replies) {
      if (!reply) { missing.push(label); continue; }
      const visibility = reply.settings?.visibility || reply.visibility;
      const tasks = reply.settings?.tasks ?? reply.tasks;
      let partial = reply.partial || visibility === 'hidden' || !['hidden','busy','details'].includes(visibility);
      pending += Math.max(0, Number(reply.pending)||0);
      for (const row of reply.items || []) {
        if (row.kind === 'task' && !tasks) continue;
        if (row.kind === 'event' && (visibility === 'hidden' || visibility === 'busy' && !row.busy)) continue;
        if (row.kind !== 'event' && row.kind !== 'task') continue;
        let start = Date.parse(row.start), end = Date.parse(row.end);
        if (row.kind === 'event' && !row.allDay) {
          if (Number.isFinite(start) && Number.isFinite(end) && start<end) {
            start = Math.max(start,dayStart);
            end = Math.min(end,dayEnd);
            if (start>=end) continue;
          } else if (row.busy) partial = true;
        }
        if (row.kind === 'event' && row.busy) {
          if (row.allDay) busy.push(bounds);
          else if (Number.isFinite(start) && Number.isFinite(end)) busy.push([start,end]);
        }
        const title = row.kind === 'event' && (visibility === 'busy' || row.technical) ? 'Занято' : row.title;
        items.push({...row,title,label,start,end});
      }
      if (partial) missing.push(label);
    }
    const group = row => row.kind === 'task' ? 0 : row.allDay || !Number.isFinite(row.start) ? 1 : 2;
    items.sort((a,b) => group(a)-group(b) || (a.start-b.start || 0));
    const free = [];
    if (!missing.length && replies.length) {
      let cursor = dayStart;
      for (const [from,to] of busy.sort((a,b) => a[0]-b[0])) {
        if (from>cursor) free.push([cursor,from]);
        cursor = Math.max(cursor,to);
      }
      if (cursor<dayEnd) free.push([cursor,dayEnd]);
    }
    return {items,missing,pending,free,full: replies.length-missing.length,total: replies.length};
  }
  if (typeof module !== 'undefined') module.exports = {civilDate,shift,midnight,collect,peerMessage};
  if (typeof document === 'undefined') return;

  const labelKey = 'sema.agenda.sources';
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  const hash = () => new URLSearchParams(location.hash.slice(1));
  const clock = new Intl.DateTimeFormat('ru-RU',{timeZone:zone,hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
  const dates = new Intl.DateTimeFormat('ru-RU',{timeZone:zone,weekday:'long',day:'numeric',month:'long',year:'numeric'});
  const ownName = 'Текущее пространство';
  let active;
  function node(tag,cls,text) {
    const el = document.createElement(tag);
    if (cls) el.className = cls;
    if (text != null) el.textContent = text;
    return el;
  }
  function btn(label,fn,cls='') {
    const el = node('button','ap-button '+cls,label);
    el.type='button';
    el.addEventListener('click',fn);
    return el;
  }
  function href(label,screen) {
    const a = node('a','ap-button',label);
    a.href = '#screen='+encodeURIComponent(screen);
    return a;
  }
  function trustworthy(address) {
    try {
      const q = new URL(address);
      if (q.username || q.password || q.search || q.hash || q.pathname !== '/') return null;
      if (q.protocol === 'https:' ||
          q.protocol === 'http:' && ['localhost','127.0.0.1','[::1]'].includes(q.hostname)) return q.origin;
    } catch {}
    return null;
  }
  function sourcesFromSession() {
    try {
      return (JSON.parse(sessionStorage.getItem(labelKey) || '[]') || []).flatMap(source => {
        const origin = trustworthy(source.origin);
        return origin && origin!==location.origin ? [{name:String(source.name).slice(0,80),origin}] : [];
      }).slice(0,16);
    } catch { return []; }
  }
  const peers = new Map(sourcesFromSession().map(peer => [peer.origin,peer]));
  function rememberSources() {
    try {sessionStorage.setItem(labelKey,JSON.stringify([...peers.values()].map(({name,origin}) => ({name,origin}))));} catch {}
  }
  async function own(date,timezone,signal,shared=false,settings,revision) {
    const q = new URLSearchParams({date,tz:timezone});
    if (shared) q.set('share','1');
    const config = {credentials:'same-origin',cache:'no-store',signal,redirect:'error'};
    if (settings) Object.assign(config,{method:'PUT',headers:{'HX-Request':'true','Content-Type':'application/json'},
      body:JSON.stringify({settings,revision})});
    const response = await fetch('/api/pwa/agenda?'+q,config);
    if (!response.ok) throw Error((await response.text()).trim() || 'Повестка недоступна');
    return response.json();
  }
  function replyData(data) {
    if (!data || !Array.isArray(data.items) || data.items.length > 10000 ||
        !['hidden','busy','details'].includes(data.visibility) || typeof data.tasks !== 'boolean' || typeof data.partial !== 'boolean') return null;
    const items = data.items.flatMap(row => {
      if (!row || !['task','event'].includes(row.kind) || typeof row.title !== 'string' || row.title.length > 4000) return [];
      if (row.kind==='task' && !data.tasks || row.kind==='event' && (data.visibility==='hidden' || data.visibility==='busy' && row.busy!==true)) return [];
      return [{
        kind:row.kind,title:row.kind==='event' && (data.visibility==='busy' || row.technical===true) ? 'Занято' : row.title,
        start:typeof row.start==='string' && row.start.length<48 ? row.start : undefined,
        end:typeof row.end==='string' && row.end.length<48 ? row.end : undefined,
        busy:row.busy===true,technical:row.technical===true,allDay:row.allDay===true,
      }];
    });
    return {visibility:data.visibility,tasks:data.tasks,partial:data.partial || items.length!==data.items.length,items,
      pending:Number.isSafeInteger(data.pending) && data.pending>=0 ? data.pending : 0};
  }

  window.addEventListener('message', event => {
    const peer = peers.get(event.origin), message = event.data;
    if (!peerMessage(event,peer)) return;
    if (message.kind==='granted') { peer.granted = true; active?.ask(peer); return; }
    if (message.kind==='revoked') { peer.granted=false; peer.result=null; active?.draw(); return; }
    if (message.kind!=='agenda' || !active || message.seq!==peer.seq || peer.date!==active.date) return;
    peer.result = replyData(message.result);
    active.draw();
  });

  function shareMode(marker) {
    const q = hash(), origin = trustworthy(q.get('viewer') || ''), nonce = q.get('nonce') || '';
    const session = window.opener;
    const box = node('section','ap-settings');
    box.append(node('h1','','Доступ к повестке этого пространства'));
    marker.closest('#screen')?.classList.add('agenda-enhanced');
    marker.replaceChildren(box);
    if (!origin || !noncePattern.test(nonce) || !session || origin===location.origin) {
      box.append(node('p','ap-warning','Связь с запрашивающим окном не подтверждена. Откройте подключение из общей повестки.'));
      return () => {};
    }
    let approved = false, pending;
    const lifecycle = new AbortController();
    const enforce = message => {
      try { session.postMessage({channel,nonce,...message},origin); } catch {}
    };
    const status = node('p','ap-muted','Запрашивает '+origin+'. Действуют настройки видимости и доступ к задачам этого пространства.');
    status.setAttribute('role','status');
    const permit = btn('Разрешить этому окну',() => {
      approved=true; permit.disabled=true; revoke.disabled=false;
      status.textContent='Доступ для '+origin+' действует, пока открыто это окно.';
      enforce({kind:'granted'});
    },'ap-primary');
    const revoke = btn('Отозвать доступ',() => {
      approved=false; pending?.abort(); permit.disabled=false; revoke.disabled=true;
      status.textContent='Доступ отозван.';
      enforce({kind:'revoked'});
    });
    revoke.disabled=true;
    box.append(status,permit,revoke);
    const stop = () => {
      if (approved) enforce({kind:'revoked'});
      approved=false; pending?.abort(); lifecycle.abort();
    };
    window.addEventListener('pagehide',stop,{once:true,signal:lifecycle.signal});
    window.addEventListener('message',async event => {
      const m = event.data;
      if (!approved || event.source!==session || event.origin!==origin || !m || m.channel!==channel || m.kind!=='read' ||
          m.nonce!==nonce || !Number.isSafeInteger(m.seq) || !datePattern.test(m.date || '') ||
          typeof m.tz!=='string' || m.tz.length>100) return;
      pending?.abort();
      const request = new AbortController();
      pending=request;
      try {
        const result = await own(m.date,m.tz,request.signal,true);
        if (approved && pending===request) enforce({kind:'agenda',seq:m.seq,result});
      } catch (error) {
        if (approved && pending===request && !request.signal.aborted) {
          status.textContent=error.message;
          enforce({kind:'agenda',seq:m.seq,result:null});
        }
      }
    },{signal:lifecycle.signal});
    return stop;
  }

  class Agenda {
    constructor(el) {
      this.el=el;
      const selected=hash().get('date');
      this.date=datePattern.test(selected || '') && Number.isFinite(Date.parse(selected))
        ? selected : civilDate(Date.now(),zone);
      this.settingsOpen=false;
      this.built=false;
      this.noticed='';
      this.make();
      this.refresh();
      this.timer=setInterval(() => { if (!this.saving) this.refresh(); },30000);
    }
    dispose() {
      this.disposed=true;
      this.abort?.abort();
      clearInterval(this.timer);
    }
    make() {
      const outer=node('div','ap-page');
      const heading=node('header','ap-header');
      heading.append(href('‹ Вернуться','calendar'),node('h1','','Все пространства'));
      const navigation=node('nav','ap-nav');
      navigation.setAttribute('aria-label','Дата повестки');
      const prior=btn('‹',() => this.select(shift(this.date,-1)));
      prior.setAttribute('aria-label','Предыдущий день');
      const next=btn('›',() => this.select(shift(this.date,1)));
      next.setAttribute('aria-label','Следующий день');
      this.picker=node('input','ap-date');
      this.picker.type='date'; this.picker.value=this.date; this.picker.setAttribute('aria-label','Выбранная дата');
      this.picker.addEventListener('change',() => this.select(this.picker.value));
      this.toggle=btn('Настройки',() => {
        this.settingsOpen=!this.settingsOpen; this.setting.hidden=!this.settingsOpen;
        this.toggle.setAttribute('aria-expanded',String(this.settingsOpen));
      });
      this.toggle.setAttribute('aria-expanded','false');
      navigation.append(prior,btn('Сегодня',() => this.select(civilDate(Date.now(),zone))),next,this.picker,
        btn('Обновить',() => this.refresh()),this.toggle);
      heading.append(navigation);
      this.meta=node('div','ap-meta');
      this.status=node('div','ap-status');
      this.status.setAttribute('role','status');
      const columns=node('div','ap-columns');
      this.list=node('section','ap-list');
      this.setting=node('aside','ap-settings'); this.setting.hidden=true;
      this.preferences=node('div');
      this.manage=node('section','ap-sources');
      this.setting.append(this.preferences,this.manage);
      columns.append(this.list,this.setting);
      outer.append(heading,this.meta,this.status,columns);
      this.el.replaceChildren(outer);
      this.el.closest('#screen')?.classList.add('agenda-enhanced');
      this.sourceSettings();
    }
    select(date) {
      if (this.saving || !datePattern.test(date) || this.date===date) return;
      this.date=date; this.picker.value=date; this.reply=null;
      history.replaceState(history.state,'','#screen=agenda&date='+encodeURIComponent(date));
      this.refresh();
    }
    ask(peer) {
      if (!peer.granted || !peer.window || peer.window.closed) {
        peer.granted=false; peer.result=null; return;
      }
      peer.seq=(peer.seq||0)+1;
      peer.date=this.date;
      peer.expiry=Date.now()+10000;
      peer.result=null;
      const seq=peer.seq;
      peer.window.postMessage({channel,kind:'read',nonce:peer.nonce,seq,date:this.date,tz:zone},peer.origin);
      setTimeout(() => {
        if (!this.disposed && peer.seq===seq && !peer.result) this.draw();
      },10010);
    }
    async refresh() {
      if (this.saving) return;
      this.abort?.abort();
      const job=new AbortController();
      this.abort=job;
      for (const peer of peers.values()) this.ask(peer);
      this.draw();
      try {
        const reply=await own(this.date,zone,job.signal);
        if (this.disposed || job.signal.aborted) return;
        this.reply=reply;
        if (!this.dirty) {
          this.draft=structuredClone(reply.settings);
          this.revision=reply.revision;
          this.renderSettings();
        } else {
          if (this.settingsSave) this.settingsSave.disabled=reply.revision!==this.revision;
          if (this.settingsSave?.disabled) this.notice('Разрешения изменились. Сбросьте черновик и проверьте настройки.',true);
        }
      } catch (error) {
        if (this.disposed || job.signal.aborted) return;
        this.reply=null;
        if (this.settingsSave) this.settingsSave.disabled=true;
        this.notice(error.message,true);
      }
      this.draw();
    }
    draw() {
      if (this.disposed) return;
      const bounds=[midnight(this.date,zone),midnight(shift(this.date,1),zone)];
      const result=collect([[ownName,this.reply],...[...peers.values()].map(p => [p.name,p.granted && !p.window?.closed && p.date===this.date ? p.result : null])],bounds);
      this.meta.replaceChildren(node('strong','',dates.format(bounds[0])),node('span','ap-muted',zone),
        node('span','ap-muted','Полные данные · '+result.full+' из '+result.total));
      this.list.replaceChildren();
      if (result.missing.length) {
        this.list.append(node('p','ap-warning','Неполные данные: '+result.missing.join(', ')+'. Общая доступность неизвестна.'));
      } else {
        const free=result.free.map(span => this.showTime(span[0],span[1],bounds));
        this.list.append(node('p','ap-free',free.length ? 'Свободно · '+free.join(' · ') : 'Свободных интервалов нет'));
      }
      if (result.pending) this.list.append(node('p','ap-muted','Резервы ожидают обработки: '+result.pending));
      if (!result.items.length) {
        this.list.append(node('p','ap-muted',result.missing.length ? 'Доступных записей на этот день нет' : 'На этот день записей нет'));
        return;
      }
      const rows=node('div','ap-rows');
      for (const item of result.items) {
        const row=node('div','ap-row');
        const date=item.kind==='task' ? 'Срок без времени' : item.allDay ? 'Весь день' :
          Number.isFinite(item.start) && Number.isFinite(item.end) ? this.showTime(item.start,item.end,bounds) : 'Время неизвестно';
        const space=node('span','ap-space');
        space.append(node('b','ap-badge',item.label.slice(0,1).toUpperCase()),node('span','',item.label));
        row.append(node('span','ap-muted',date),space,node('strong','',item.title || (item.kind==='task' ? 'Задача' : 'Занято')));
        rows.append(row);
      }
      this.list.append(rows);
    }
    showTime(start,end,bounds) {
      const formatter = offsetDiff(bounds) ? new Intl.DateTimeFormat('ru-RU',{
        timeZone:zone,hour:'2-digit',minute:'2-digit',hourCycle:'h23',timeZoneName:'shortOffset',
      }) : clock;
      return formatter.format(start)+' — '+(end===bounds[1] ? '24:00' : formatter.format(end));
    }
    notice(message,error=false) {
      this.status.textContent=message;
      this.status.classList.toggle('ap-error',error);
    }
    renderSettings() {
      const group=this.preferences;
      group.replaceChildren(node('h2','','Доступ к текущему пространству'));
      if (!this.draft || !this.reply) return;
      const setting=this.draft;
      const update=(field,value) => {
        this.dirty=true;
        setting[field]=value;
        if (field==='mode') {
          if (value==='local') setting.routes=[];
          else if (value==='normal') setting.routes=setting.routes.filter(route => !route.to.startsWith('remote:'));
        }
        this.renderSettings();
      };
      const choose=(heading,field,items) => {
        const block=node('section','ap-field');
        block.append(node('h3','',heading));
        const values=node('div','ap-segments');
        for (const [value,label] of items) {
          const choice=btn(label,() => {
            update(field,value);
            group.querySelector('[data-control="'+field+'-'+value+'"]')?.focus();
          },setting[field]===value ? 'ap-selected' : '');
          choice.dataset.control=field+'-'+value;
          choice.setAttribute('aria-pressed',String(setting[field]===value));
          values.append(choice);
        }
        block.append(values);
        return block;
      };
      group.append(choose('Обработка','mode',[['normal','Обычная'],['local','На устройстве'],['hybrid','Гибридная']]),
        choose('В общей повестке','visibility',[['hidden','Скрыть'],['busy','Занятость'],['details','Подробности']]));
      const tasks=node('label','ap-task');
      const checked=node('input'); checked.type='checkbox'; checked.checked=setting.tasks;
      checked.addEventListener('change',() => { update('tasks',checked.checked); group.querySelector('.ap-task input')?.focus(); });
      tasks.append(checked,document.createTextNode('Личные задачи'));
      group.append(tasks,this.routes());
      if (this.dirty) {
        this.settingsSave=btn('Сохранить',() => this.save(),'ap-primary');
        this.settingsSave.disabled=this.saving || this.revision!==this.reply.revision;
        group.append(this.settingsSave,btn('Сбросить',() => {
          this.dirty=false; this.draft=structuredClone(this.reply.settings); this.revision=this.reply.revision;
          this.notice(''); this.renderSettings();
        }));
      } else {
        this.settingsSave=undefined;
      }
    }
    routes() {
      const group=node('section','ap-field');
      group.append(node('h3','','Резервирование времени'));
      const list=this.reply.calendars || [];
      const names=new Map(list.map(c => [c.id,c.title]));
      const routes=this.draft.routes || (this.draft.routes=[]);
      for (const [i,r] of routes.entries()) {
        const row=node('div','ap-route', (names.get(r.from)||'Недоступный календарь')+' → '+(names.get(r.to)||'Недоступный календарь'));
        row.append(btn('Убрать',() => { routes.splice(i,1); this.dirty=true; this.renderSettings(); }));
        group.append(row);
      }
      if (this.draft.mode==='local') {
        group.append(node('p','ap-muted','Для режима «На устройстве» направления выключены.'));
        return group;
      }
      const from=node('select'), to=node('select');
      from.setAttribute('aria-label','Календарь-источник');
      to.setAttribute('aria-label','Календарь для резерва');
      from.append(new Option('Откуда',''));
      to.append(new Option('Куда',''));
      for (const calendar of list) {
        if (!calendar.id.startsWith('remote:')) from.append(new Option(calendar.title,calendar.id));
        if (calendar.writable && (this.draft.mode==='hybrid' || !calendar.id.startsWith('remote:'))) to.append(new Option(calendar.title,calendar.id));
      }
      const physical = id => id.startsWith('google:') ? 'google:'+id.split(':').slice(2).join(':') : id;
      const allowed=() => from.value && to.value && physical(from.value)!==physical(to.value) &&
        !routes.some(r => physical(r.from)===physical(from.value) && physical(r.to)===physical(to.value));
      const add=btn('Добавить направление',() => {
        if (!allowed()) return;
        routes.push({from:from.value,to:to.value});
        this.dirty=true; this.renderSettings();
      });
      add.disabled=true;
      for (const select of [from,to]) select.addEventListener('change',() => { add.disabled=!allowed(); });
      group.append(from,to,add);
      return group;
    }
    async save() {
      if (!this.dirty || this.saving || this.revision!==this.reply?.revision) return;
      this.saving=true;
      this.settingsSave.disabled=true;
      this.notice('Сохраняю настройки…');
      try {
        const response=await own(this.date,zone,undefined,false,this.draft,this.revision);
        if (!response.ok) throw Error('Сохранение не подтверждено.');
        this.dirty=false;
        this.notice('Настройки сохранены');
      } catch (error) { this.notice(error.message,true); }
      finally { this.saving=false; if (!this.disposed) this.refresh(); }
    }
    sourceSettings() {
      const section=this.manage;
      section.replaceChildren(node('h2','','Другие пространства'));
      for (const peer of peers.values()) {
        const row=node('div','ap-peer');
        row.append(node('strong','',peer.name),node('span','ap-muted',peer.origin));
        row.append(btn('Открыть доступ',() => this.connect(peer)),
          btn('Отключить',() => {
            peer.window?.close();
            peers.delete(peer.origin); rememberSources(); this.sourceSettings(); this.draw();
          }));
        section.append(row);
      }
      const form=node('form','ap-connect');
      const name=node('input'); name.required=true; name.maxLength=80; name.placeholder='Название пространства'; name.setAttribute('aria-label','Название пространства');
      const address=node('input'); address.required=true; address.type='url'; address.placeholder='https://sema.example.org'; address.setAttribute('aria-label','Адрес пространства');
      const submit=btn('Подключить окно',() => {}); submit.type='submit';
      form.append(name,address,submit);
      form.addEventListener('submit',e => {
        e.preventDefault();
        const origin=trustworthy(address.value);
        if (!origin || origin===location.origin || peers.size>=16 && !peers.has(origin)) {
          this.notice('Укажите отдельный HTTPS-адрес пространства.',true);
          return;
        }
        const peer=peers.get(origin) || {origin};
        peer.name=name.value.trim() || origin;
        peers.set(origin,peer); rememberSources(); this.connect(peer); this.sourceSettings(); this.draw();
      });
      section.append(form);
    }
    connect(peer) {
      if (typeof crypto.randomUUID !== 'function') { this.notice('Подключение окна требует защищённого адреса.',true); return; }
      peer.window?.close();
      peer.nonce=crypto.randomUUID();
      peer.granted=false; peer.result=null;
      const page=new URL(peer.origin);
      page.searchParams.set('agenda-share','1');
      page.hash=new URLSearchParams({screen:'agenda',viewer:location.origin,nonce:peer.nonce}).toString();
      peer.window=window.open(page,'_blank','popup,width=700,height=560');
      if (!peer.window) this.notice('Браузер заблокировал окно. Разрешите открыть его и повторите.',true);
      else this.notice('Подтвердите доступ в открывшемся окне пространства.');
      this.draw();
    }
  }
  function offsetDiff(bounds) {
    const fmt=new Intl.DateTimeFormat('en',{timeZone:zone,timeZoneName:'shortOffset'});
    return fmt.formatToParts(bounds[0]).find(p=>p.type==='timeZoneName')?.value !==
      fmt.formatToParts(bounds[1]-1).find(p=>p.type==='timeZoneName')?.value;
  }
  let sharing, stopSharing;
  function mount() {
    const el=document.querySelector('[data-agenda-parity]');
    if (sharing && sharing!==el) {
      stopSharing?.(); sharing=undefined; stopSharing=undefined;
    }
    if (!el) {
      active?.dispose(); active=undefined;
      return;
    }
    if (new URLSearchParams(location.search).get('agenda-share')==='1') {
      if (el!==sharing) { sharing=el; stopSharing=shareMode(el); }
      return;
    }
    if (active?.el===el) return;
    active?.dispose();
    active=new Agenda(el);
  }
  document.addEventListener('DOMContentLoaded',mount);
  document.addEventListener('htmx:after:swap',mount);
  document.addEventListener('htmx:after:settle',mount);
})();
