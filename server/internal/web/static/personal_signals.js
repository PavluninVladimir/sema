// Одноразовая проверка в активной вкладке. У зоны нет полей в форме задачи,
// записи в историю, сетевого транспорта, служебного работника или автозапуска.
(() => {
  'use strict';
  function zone(lat, lon, radius) {
    const number = raw => {
      const value = raw.trim().replace('−', '-').replace(',', '.');
      return /^[+-]?(?:\d+(?:\.\d+)?|\.\d+)$/.test(value) ? Number(value) : NaN;
    };
    const x = number(lat), y = number(lon), r = number(radius);
    if (!(Math.abs(x) <= 90 && Math.abs(y) <= 180 && r >= 10 && r <= 50000)) return null;
    return {x, y, r};
  }

  function position(target, coords) {
    const {latitude: x, longitude: y, accuracy} = coords;
    if (![x, y, accuracy].every(Number.isFinite) || Math.abs(x) > 90 || Math.abs(y) > 180 || accuracy < 0) return 'uncertain';
    const rad = Math.PI / 180;
    const h = Math.sin((x - target.x) * rad / 2) ** 2 +
      Math.cos(x * rad) * Math.cos(target.x * rad) * Math.sin((y - target.y) * rad / 2) ** 2;
    const meters = 12742000 * Math.asin(Math.sqrt(Math.min(1, h)));
    if (meters + accuracy <= target.r) return 'inside';
    return meters - accuracy > target.r ? 'outside' : 'uncertain';
  }

  function monitor(geo, target, visible, report) {
    let active = true, id;
    function stop(reason) {
      if (!active) return;
      active = false;
      if (id !== undefined) geo.clearWatch(id);
      report(reason, false);
    }
    function result(p) {
      if (!active) return;
      if (!visible()) return stop('stopped');
      const status = position(target, p.coords);
      if (status === 'inside') stop(status);
      else report(status, true);
    }
    if (!visible()) return stop('stopped');
    try {
      id = geo.watchPosition(result, err => stop(err.code === 1 ? 'denied' : 'unavailable'),
        {maximumAge: 0, timeout: 30000, enableHighAccuracy: true});
      if (!active) geo.clearWatch(id);
    } catch { stop('unavailable'); }
    return () => stop('stopped');
  }

  const messages = {
    inside: 'Вы в нужном месте. Пора выполнить задачу! Проверка завершена.',
    outside: 'Пока вне зоны. Проверка продолжается.',
    uncertain: 'Точности пока недостаточно. Жду следующего измерения.',
    stopped: 'Проверка остановлена.',
    denied: 'Браузер не разрешил доступ. Проверьте разрешение на геолокацию.',
    unavailable: 'Не удалось определить место. Попробуйте ещё раз.',
    starting: 'Ожидаю разрешения и координат…'
  };
  let current;
  function mount() {
    const screen = document.getElementById('screen');
    const address = screen?.dataset.screen || '';
    const form = address.startsWith('tasks:personal~edit:') && screen.querySelector('input[name="signal_time"]')?.form;
    if (current && current.form === form && current.host.isConnected && current.address === address) return;
    current?.dispose();
    current = null;
    if (!form) return;

    const element = (tag, text) => {
      const el = document.createElement(tag);
      if (text) el.textContent = text;
      return el;
    };
    const host = element('div');
    // Даже при сохранении HTML экрана браузерные поля не попадут в снимок.
    const root = host.attachShadow({mode:'closed'});
    const style = element('style', `
      :host{display:block;width:100%;margin:12px 0;color:var(--text);font:inherit}
      details{padding:14px;border:1px solid var(--border);border-radius:12px}
      summary{cursor:pointer;font-weight:600;line-height:1.55}
      p{font-size:14px;line-height:1.45;margin:10px 0;color:var(--text-muted)}
      section{display:flex;gap:12px;flex-wrap:wrap;align-items:end}
      label{font-size:14px;flex:1 1 124px}
      input,button{box-sizing:border-box;font:inherit;border:1px solid var(--border);border-radius:8px;
        min-height:42px;padding:8px 10px;color:inherit;background:transparent}
      input{display:block;width:100%;margin-top:5px;font-size:16px}
      button{cursor:pointer;color:var(--accent);font-weight:550}
      :focus-visible{outline:2px solid var(--accent);outline-offset:3px}
      [role=status]{color:inherit;margin-bottom:0}
      [role=status]:empty{display:none}
      [data-hit]{padding:10px;background:var(--accent-bg);font-weight:600;border-radius:8px}
    `);
    const panel = element('details'), summary = element('summary','Сигнал по месту · в этой вкладке');
    const info = element('p','Введите координаты места. Сёма не сохраняет и не отправляет координаты. Доступ запрашивает браузер. Проверка идёт, пока эта задача и вкладка открыты на экране.');
    const row = element('section'), status = element('p');
    status.setAttribute('role','status');
    const controls = ['Широта','Долгота','Радиус, м'].map((title, i) => {
      const label = element('label',title), input = element('input');
      input.autocomplete = 'off';
      input.spellcheck = false;
      input.inputMode = i === 2 ? 'numeric' : 'text';
      input.placeholder = ['−90 … 90','−180 … 180','10 … 50 000'][i];
      if (i === 2) input.value = '200';
      label.append(input);
      row.append(label);
      return input;
    });
    const button = element('button','Начать проверку');
    button.type = 'button';
    row.append(button);
    panel.append(summary,info,row,status);
    root.append(style,panel);
    form.after(host);
    let cancel;
    const stop = () => cancel?.();
    const visible = () => document.visibilityState === 'visible' && panel.open && host.isConnected &&
      form.isConnected && screen.dataset.screen === address;
    function report(code, active) {
      status.textContent = messages[code];
      status.toggleAttribute('data-hit',code === 'inside');
      summary.textContent = code === 'inside' ? 'Вы в зоне задачи' : active ? 'Сигнал по месту · проверка идёт' : 'Сигнал по месту · в этой вкладке';
      button.textContent = active ? 'Остановить' : 'Начать проверку';
      for (const input of controls) input.disabled = active;
      if (!active) cancel = null;
      if (code === 'inside') host.scrollIntoView({block:'nearest'});
    }
    button.onclick = () => {
      if (cancel) return stop();
      if (!visible()) return;
      status.toggleAttribute('data-hit',false);
      summary.textContent = 'Сигнал по месту · в этой вкладке';
      const target = zone(...controls.map(el => el.value));
      if (!target) {
        status.textContent = 'Проверьте широту от −90 до 90, долготу от −180 до 180 и радиус от 10 до 50 000 м.';
        return;
      }
      if (!window.isSecureContext || !navigator.geolocation) {
        status.textContent = 'Нужен браузер с геолокацией и защищённое подключение (HTTPS или localhost).';
        return;
      }
      report('starting',true);
      const finish = monitor(navigator.geolocation,target,visible,report);
      if (controls[0].disabled) cancel = finish;
    };
    panel.ontoggle = () => { if (!panel.open) stop(); };
    current = {host,form,address,stop,dispose() {
      stop();
      for (const input of controls) input.value = '';
      host.remove();
    }};
  }
  document.addEventListener('visibilitychange', () => { if (document.visibilityState !== 'visible') current?.stop(); });
  window.addEventListener('pagehide', () => current?.stop());
  window.addEventListener('hashchange', () => current?.stop());
  document.body.addEventListener('htmx:after:swap', mount);
  new MutationObserver(() => {
    if (current && (!current.form.isConnected || !current.host.isConnected)) mount();
  }).observe(document.body,{subtree:true,childList:true});
  mount();
})();
