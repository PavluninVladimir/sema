/* Обзор объединяет только интервалы, отобранные каждым ядром для владельца. */
(() => {
  'use strict';
  const datePattern = /^\d{4}-\d{2}-\d{2}$/;
  const noncePattern = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
  const channel = 'sema-agenda-v1';
  const requestTimeout = 10000;
  const refreshInterval = 30000;
  const visibilities = ['hidden','busy','details'];
  const connectionNotices = {
    awaiting:'Подтвердите доступ в открывшемся окне пространства.',
    revoked:'Доступ отозван. В настройках нажмите «Открыть доступ».',
    closed:'Окно закрыто. В настройках нажмите «Открыть доступ».',
    blocked:'Браузер заблокировал окно. Разрешите открыть его и повторите.',
    insecure:'Подключение окна требует защищённого адреса.',
  };
  function validDate(date) {
    return typeof date==='string' && datePattern.test(date) && Number.isFinite(Date.parse(date)) &&
      new Date(date).toISOString().slice(0,10)===date;
  }
  function peerMessage(event, peer) {
    return !!(peer?.window && !peer.window.closed && event.source === peer.window && event.origin === peer.origin &&
      event.data?.channel === channel && event.data?.nonce === peer.nonce && noncePattern.test(peer.nonce || ''));
  }
  function clearPeer(peer) {
    peer.request=null;
    peer.result=null;
  }
  function requestPeer(peer,date,zone,now=Date.now()) {
    clearPeer(peer);
    if (!peer.granted || !peer.window || peer.window.closed) {
      peer.granted=false;
      return null;
    }
    const seq=peer.seq=(peer.seq||0)+1;
    const request={channel,kind:'read',nonce:peer.nonce,epoch:peer.epoch,seq,date,tz:zone};
    peer.request={...request, expires:now+requestTimeout};
    return request;
  }
  function expirePeer(peer,now=Date.now()) {
    if (peer.window?.closed || peer.granted && !peer.window) {
      peer.granted=false;
      peer.window=null;
      peer.connection='closed';
      clearPeer(peer);
      return true;
    }
    if (peer.request?.expires<=now || peer.result?.expires<=now) {
      clearPeer(peer);
      return true;
    }
    return false;
  }
  function receivePeer(event,peer,date,now=Date.now()) {
    if (!peerMessage(event,peer)) return null;
    const m=event.data;
    if (!Number.isSafeInteger(m.epoch) || m.epoch<=0) return null;
    if (m.kind==='granted' || m.kind==='revoked') {
      if (m.epoch<=(peer.epoch||0)) return null;
      peer.epoch=m.epoch;
      peer.granted=m.kind==='granted';
      peer.connection=peer.granted?'':'revoked';
      clearPeer(peer);
      return m.kind;
    }
    const request=peer.request;
    if (m.kind!=='agenda' || !peer.granted || !request || now>=request.expires ||
        m.epoch!==request.epoch || m.seq!==request.seq || m.date!==request.date || date!==request.date) return null;
    peer.request=null;
    peer.result={date,expires:now+refreshInterval,value:replyData(m.result)};
    return m.kind;
  }
  function readRequest(event,peer,access) {
    if (!access.approved || !peerMessage(event,peer)) return null;
    const m=event.data;
    if (m.kind!=='read' || m.epoch!==access.epoch || !Number.isSafeInteger(m.seq) || m.seq<=access.seq ||
        !validDate(m.date) || typeof m.tz!=='string' || m.tz.length===0 || m.tz.length>100) return null;
    access.seq=m.seq;
    return m;
  }
  function changeAccess(access,approved) {
    access.approved=approved;
    access.seq=0;
    return {kind:approved?'granted':'revoked',epoch:++access.epoch};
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
      const visibility = reply.visibility;
      const tasks = reply.tasks;
      if (!visibilities.includes(visibility)) { missing.push(label); continue; }
      let partial = reply.partial || visibility === 'hidden';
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
        const title = row.kind==='task' ? row.title || 'Задача' : row.technical ? 'Резерв времени' :
          visibility==='busy' || !row.title && row.busy ? 'Занято' : row.title || 'Событие';
        const at=Number.isFinite(start)?start:end;
        items.push({...row,title,label,start,end,at});
      }
      if (partial) missing.push(label);
    }
    const group = row => row.allDay || !Number.isFinite(row.at) ? row.kind==='task'?0:1 : 2;
    items.sort((a,b) => group(a)-group(b) || (group(a)===2?a.at-b.at:0));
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
  if (typeof module !== 'undefined') module.exports = {
    civilDate,shift,midnight,collect,replyData,peerMessage,requestPeer,expirePeer,receivePeer,readRequest,changeAccess,
  };
  if (typeof document === 'undefined') return;
  const labelKey = 'sema.agenda.sources';
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  const hash = () => new URLSearchParams(location.hash.slice(1));
  const clock = new Intl.DateTimeFormat('ru-RU',{timeZone:zone,hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
  const dates = new Intl.DateTimeFormat('ru-RU',{timeZone:zone,day:'numeric',month:'long',year:'numeric'});
  const ownName = 'Основное';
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
  let returnScreen='calendar';
  window.addEventListener('hashchange',event => {
    const previous=new URLSearchParams(new URL(event.oldURL).hash.slice(1)).get('screen');
    if (hash().get('screen')==='agenda' && previous && previous!=='agenda') returnScreen=previous;
  });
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
    if (!response.ok) {
      const error=Error((await response.text()).trim() || 'Повестка недоступна');
      error.status=response.status;
      throw error;
    }
    return response.json();
  }
  function replyData(data) {
    if (!data || !Array.isArray(data.items) || data.items.length > 10000 ||
        !visibilities.includes(data.visibility) || typeof data.tasks !== 'boolean' || typeof data.partial !== 'boolean') return null;
    let partial=data.partial;
    const items = [];
    for (const row of data.items) {
      if (!row || !['task','event'].includes(row.kind) || typeof row.title !== 'string' ||
          ['busy','technical','allDay'].some(key=>typeof row[key]!=='boolean')) {
        partial=true;
        continue;
      }
      if (row.kind==='task' && !data.tasks || row.kind==='event' && (data.visibility==='hidden' || data.visibility==='busy' && !row.busy)) continue;
      items.push({
        kind:row.kind,title:row.kind==='event' && (data.visibility==='busy' || row.technical) ? '' : row.title,
        start:typeof row.start==='string' && row.start.length<48 ? row.start : undefined,
        end:typeof row.end==='string' && row.end.length<48 ? row.end : undefined,
        busy:row.busy,technical:row.technical,allDay:row.allDay,
      });
    }
    return {visibility:data.visibility,tasks:data.tasks,partial,items,
      pending:Number.isSafeInteger(data.pending) && data.pending>=0 ? data.pending : 0};
  }

  window.addEventListener('message', event => {
    const peer = peers.get(event.origin);
    const received = receivePeer(event,peer,active?.date);
    if (!received) return;
    if (received==='granted') active?.ask(peer);
    active?.draw();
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
    const access={approved:false,epoch:0,seq:0};
    const peer={window:session,origin,nonce};
    let pending;
    const lifecycle = new AbortController();
    const enforce = message => {
      try { session.postMessage({channel,nonce,...message},origin); } catch {}
    };
    const status = node('p','ap-muted','Запрашивает '+origin+'. Действуют настройки видимости и доступ к задачам этого пространства.');
    status.setAttribute('role','status');
    const permit = btn('Разрешить этому окну',() => {
      permit.disabled=true; revoke.disabled=false;
      status.textContent='Доступ для '+origin+' действует, пока открыто это окно.';
      enforce(changeAccess(access,true));
    },'ap-primary');
    const withdraw = message => {
      pending?.abort();
      permit.disabled=false; revoke.disabled=true;
      status.textContent=message;
      if (access.approved) enforce(changeAccess(access,false));
    };
    const revoke = btn('Отозвать доступ',() => withdraw('Доступ отозван.'));
    revoke.disabled=true;
    box.append(status,permit,revoke);
    const stop = () => {
      withdraw('Откройте подключение заново из общей повестки.');
      permit.disabled=true;
      lifecycle.abort();
    };
    window.addEventListener('pagehide',stop,{once:true,signal:lifecycle.signal});
    window.addEventListener('message',async event => {
      const m = readRequest(event,peer,access);
      if (!m) return;
      pending?.abort();
      const request = new AbortController();
      pending=request;
      const timeout=setTimeout(() => request.abort(),requestTimeout);
      const current=() => access.approved && m.epoch===access.epoch && pending===request && !request.signal.aborted;
      const respond=result => enforce({kind:'agenda',epoch:m.epoch,seq:m.seq,date:m.date,result});
      try {
        const result = await own(m.date,m.tz,request.signal,true);
        if (current()) respond(replyData(result));
      } catch (error) {
        if (current() && (error.status===401 || error.status===403)) {
          withdraw(error.message);
        } else if (current()) {
          status.textContent=error.message;
          respond(null);
        }
      } finally {
        clearTimeout(timeout);
        if (pending===request) pending=null;
      }
    },{signal:lifecycle.signal});
    return stop;
  }

  class Agenda {
    constructor(el) {
      this.el=el;
      const selected=hash().get('date');
      this.date=validDate(selected) ? selected : civilDate(Date.now(),zone);
      this.settingsOpen=false;
      this.make();
      this.refresh();
      this.timer=setInterval(() => { if (!this.saving) this.refresh(); },refreshInterval);
      this.expire=setInterval(() => {
        let changed=false;
        for (const peer of peers.values()) if (expirePeer(peer)) changed=true;
        if (changed) this.draw();
      },1000);
    }
    dispose() {
      this.disposed=true;
      this.abort?.abort();
      clearInterval(this.timer);
      clearInterval(this.expire);
      for (const peer of peers.values()) clearPeer(peer);
    }
    make() {
      const outer=node('div','ap-page');
      const heading=node('header','ap-header');
      const title=node('div','ap-heading');
      const back=href('‹',returnScreen);
      back.classList.add('ap-back','ap-arrow');
      back.setAttribute('aria-label','Вернуться в текущее пространство');
      title.append(back,node('h1','','Все пространства'));
      heading.append(title);
      const navigation=node('nav','ap-nav');
      navigation.setAttribute('aria-label','Дата повестки');
      const days=node('div','ap-days');
      const prior=btn('‹',() => this.select(shift(this.date,-1)),'ap-arrow');
      prior.setAttribute('aria-label','Предыдущий день');
      const next=btn('›',() => this.select(shift(this.date,1)),'ap-arrow');
      next.setAttribute('aria-label','Следующий день');
      this.picker=node('input','ap-date');
      this.picker.type='date'; this.picker.value=this.date; this.picker.setAttribute('aria-label','Выбранная дата');
      this.picker.addEventListener('change',() => this.select(this.picker.value));
      this.toggle=btn('Настройки',() => {
        this.settingsOpen=!this.settingsOpen; this.setting.hidden=!this.settingsOpen;
        this.toggle.setAttribute('aria-expanded',String(this.settingsOpen));
        this.toggle.classList.toggle('ap-selected',this.settingsOpen);
      });
      this.toggle.setAttribute('aria-expanded','false');
      days.append(prior,btn('Сегодня',() => this.select(civilDate(Date.now(),zone))),next);
      this.reload=btn('Обновить',() => this.refresh());
      navigation.append(days,this.reload,this.toggle);
      heading.append(navigation);
      this.meta=node('div','ap-meta');
      this.dateLabel=node('strong');
      const dateControl=node('label','ap-date-control');
      dateControl.append(this.dateLabel,this.picker);
      this.coverage=node('span','ap-muted ap-coverage');
      this.meta.append(dateControl,node('span','ap-muted ap-zone',zone),this.coverage);
      this.status=node('div','ap-status');
      this.status.setAttribute('role','status');
      this.connectionStatus=node('div','ap-connection-status');
      this.connectionStatus.setAttribute('role','status');
      const columns=node('div','ap-columns');
      this.list=node('section','ap-list');
      this.setting=node('aside','ap-settings'); this.setting.hidden=true;
      this.preferences=node('div');
      this.manage=node('section','ap-sources');
      this.setting.append(this.preferences,this.manage);
      columns.append(this.list,this.setting);
      outer.append(heading,this.meta,this.status,this.connectionStatus,columns);
      this.el.replaceChildren(outer);
      this.el.closest('#screen')?.classList.add('agenda-enhanced');
      this.sourceSettings();
    }
    select(date) {
      if (this.saving || !validDate(date) || this.date===date) return;
      this.date=date; this.picker.value=date; this.reply=null;
      history.replaceState(history.state,'','#screen=agenda&date='+encodeURIComponent(date));
      this.refresh();
    }
    ask(peer) {
      const request=requestPeer(peer,this.date,zone);
      if (!request) return;
      try { peer.window.postMessage(request,peer.origin); }
      catch { clearPeer(peer); }
    }
    async refresh() {
      if (this.saving) return;
      this.abort?.abort();
      const job=new AbortController();
      this.abort=job;
      for (const peer of peers.values()) this.ask(peer);
      this.loading=true;
      this.reload.disabled=true;
      if (this.settingsSave) this.settingsSave.disabled=true;
      this.reply=null;
      this.draw();
      const timeout=setTimeout(() => job.abort('timeout'),requestTimeout);
      try {
        const reply=await own(this.date,zone,job.signal);
        if (this.disposed || this.abort!==job || job.signal.aborted) return;
        this.reply=reply;
        if (!this.dirty) {
          this.draft=structuredClone(reply.settings);
          this.revision=reply.revision;
          this.renderSettings();
        } else {
          if (!this.settingsSave?.isConnected) this.renderSettings();
          if (this.settingsSave) this.settingsSave.disabled=reply.revision!==this.revision;
          if (this.settingsSave?.disabled) this.notice('Разрешения изменились. Сбросьте черновик и проверьте настройки.',true);
        }
      } catch (error) {
        if (this.disposed || this.abort!==job) return;
        this.reply=null;
        this.renderSettings();
        this.notice(job.signal.reason==='timeout' ? 'Текущее пространство не ответило вовремя.' : error.message,true);
      } finally {
        clearTimeout(timeout);
        if (this.abort===job) {
          this.loading=false;
          this.reload.disabled=false;
          this.draw();
        }
      }
    }
    draw() {
      if (this.disposed) return;
      const bounds=[midnight(this.date,zone),midnight(shift(this.date,1),zone)];
      const local=this.reply && replyData({...this.reply,visibility:this.reply.settings?.visibility,tasks:this.reply.settings?.tasks});
      const result=collect([[ownName,local],...[...peers.values()].map(p => {
        expirePeer(p);
        return [p.name,p.granted && p.result?.date===this.date ? p.result.value : null];
      })],bounds);
      this.showConnections();
      this.dateLabel.textContent=dates.formatToParts(bounds[0]).filter(p=>p.type!=='literal').map(p=>p.value).join(' ');
      this.coverage.textContent=this.loading && !local ? '' : 'Полные данные · '+result.full+' из '+result.total;
      this.list.replaceChildren();
      if (this.loading && !local && !result.items.length) {
        this.list.append(node('p','ap-muted ap-empty','Проверяю пространства…'));
        return;
      }
      if (result.missing.length) {
        this.list.append(node('p','ap-warning','Неполные данные: '+result.missing.join(', ')+'. Общая доступность неизвестна.'));
      } else {
        const free=result.free.map(span => this.showTime(span[0],span[1],bounds));
        this.list.append(node('p','ap-free',free.length ? 'Свободно · '+free.join(' · ') : 'Свободных интервалов нет'));
      }
      if (result.pending) this.list.append(node('p','ap-muted','Резервы ожидают обработки: '+result.pending));
      if (!result.items.length) {
        this.list.append(node('p','ap-muted ap-empty',result.missing.length ? 'Доступных записей на этот день нет' : 'На этот день записей нет'));
        return;
      }
      const rows=node('div','ap-rows');
      for (const item of result.items) {
        const row=node('div','ap-row');
        const time=()=>this.timeFormat(bounds).format(item.at);
        const date=item.kind==='task' ? !item.allDay && Number.isFinite(item.at) ? 'Срок · '+time() : 'Срок без времени' :
          item.allDay ? 'Весь день' : Number.isFinite(item.start) && item.start<item.end ? this.showTime(item.start,item.end,bounds) :
          Number.isFinite(item.at) ? time() : 'Время неизвестно';
        const space=node('span','ap-space');
        const badge=node('b','ap-badge',item.label.slice(0,1).toUpperCase());
        badge.setAttribute('aria-hidden','true');
        space.append(badge,node('span','',item.label));
        row.append(node('span','ap-muted',date),space,node('strong','',item.title));
        rows.append(row);
      }
      this.list.append(rows);
    }
    timeFormat(bounds) {
      return offsetDiff(bounds) ? new Intl.DateTimeFormat('ru-RU',{
        timeZone:zone,hour:'2-digit',minute:'2-digit',hourCycle:'h23',timeZoneName:'shortOffset',
      }) : clock;
    }
    showTime(start,end,bounds) {
      const formatter=this.timeFormat(bounds);
      return formatter.format(start)+' — '+(end===bounds[1] ? '24:00' : formatter.format(end));
    }
    notice(message,error=false) {
      this.status.textContent=message;
      this.status.classList.toggle('ap-error',error);
    }
    showConnections() {
      const entries=[...peers.values()].filter(peer=>peer.connection).map(peer=>[peer.name,peer.connection]);
      const key=JSON.stringify(entries);
      if (key===this.connectionNoticesKey) return;
      this.connectionNoticesKey=key;
      this.connectionStatus.replaceChildren(...entries.map(([name,state]) =>
        node('div',state==='blocked' || state==='insecure' ? 'ap-error' : 'ap-muted',name+' · '+connectionNotices[state])));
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
          if (!this.reply) return;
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
      this.reload.disabled=true;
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
      if (typeof crypto.randomUUID !== 'function') {
        peer.connection='insecure'; this.draw(); return;
      }
      peer.window?.close();
      peer.nonce=crypto.randomUUID();
      peer.granted=false; peer.epoch=0; peer.seq=0;
      clearPeer(peer);
      const page=new URL(peer.origin);
      page.searchParams.set('agenda-share','1');
      page.hash=new URLSearchParams({screen:'agenda',viewer:location.origin,nonce:peer.nonce}).toString();
      peer.window=window.open(page,'_blank','popup,width=700,height=560');
      peer.connection=peer.window?'awaiting':'blocked';
      this.draw();
    }
  }
  function offsetDiff(bounds) {
    const fmt=new Intl.DateTimeFormat('en',{timeZone:zone,timeZoneName:'shortOffset'});
    return fmt.formatToParts(bounds[0]).find(p=>p.type==='timeZoneName')?.value !==
      fmt.formatToParts(bounds[1]-1).find(p=>p.type==='timeZoneName')?.value;
  }
  let sharing, stopSharing;
  window.addEventListener('pagehide',() => {
    if (!active) return;
    for (const peer of peers.values()) {
      peer.window?.close();
      peer.granted=false;
      clearPeer(peer);
    }
    active.dispose();
    active=undefined;
  });
  window.addEventListener('pageshow',mount);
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
  if (document.readyState === 'interactive' || document.readyState === 'complete') mount();
  document.addEventListener('htmx:after:swap',mount);
  document.addEventListener('htmx:after:settle',mount);
})();
