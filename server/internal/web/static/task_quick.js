(() => {
  'use strict';
  const attached = new WeakSet();

  function attach(box) {
    if (!box || attached.has(box)) return;
    attached.add(box);
    const screen = box.closest('#screen').dataset.screen;
    const form = box.querySelector('form');
    const input = form.querySelector('input');
    const submit = form.querySelector('[type=submit]');
    const cancel = form.querySelector('[data-quick-cancel]');
    const summary = box.querySelector('summary');
    const output = form.querySelector('output');
    let timer, pending, preview, sending = false, revision = 0;

    function clear() {
      revision++;
      clearTimeout(timer);
      pending?.abort();
      pending = preview = null;
      output.replaceChildren();
      output.classList.remove('invalid');
      input.removeAttribute('aria-invalid');
      submit.disabled = !input.value.trim();
    }
    function close() {
      if (sending) return;
      input.value = '';
      clear();
      box.open = false;
      summary.focus();
    }
    function lock(value) {
      sending = value;
      cancel.disabled = input.readOnly = value;
      submit.disabled = value || !input.value.trim();
      form.setAttribute('aria-busy', String(value));
    }
    function show(data) {
      const parts = [data.title, data.projectName || 'Общий'];
      if (data.due) parts.push(new Date(data.due + 'T12:00:00').toLocaleDateString('ru-RU', {day:'numeric', month:'short', year:'numeric'}));
      if (data.time) parts.push('Сигнал ' + data.time + ' ' + data.zone);
      parts.push(['', 'Низкий', 'Средний', 'Высокий'][data.priority] + ' приоритет');
      for (const tag of data.tags || []) parts.push('#' + tag);
      output.replaceChildren(...parts.map(text => {
        const part = document.createElement('span');
        part.textContent = text;
        return part;
      }));
    }
    async function request(text, token, signal) {
      const response = await fetch('/api/tasks/quick', {
        method: 'POST', credentials: 'same-origin', signal,
        headers: {'HX-Request':'true', 'Content-Type':'application/json', 'X-Sema-TZ':Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'},
        body: JSON.stringify({screen, text, token})
      });
      const data = await response.json();
      if (!response.ok) {
        const error = new Error(data.error || 'Проверьте строку задачи.');
        error.status = response.status;
        throw error;
      }
      return data;
    }
    async function run(save) {
      clearTimeout(timer);
      const text = input.value;
      if (sending || !text.trim() || !box.open || !box.isConnected) return;
      const version = ++revision;
      let committed = false;
      const active = () => box.isConnected && box.open && revision === version && input.value === text;
      pending?.abort();
      pending = new AbortController();
      output.classList.remove('invalid');
      input.removeAttribute('aria-invalid');
      if (save) submit.disabled = true;
      try {
        if (!preview) {
          const data = await request(text, undefined, pending.signal);
          if (!active()) return;
          if (!data.token || data.saved) throw new Error();
          preview = data;
        }
        show(preview);
        if (!save) return;
        // The text stays editable until confirmation actually leaves the browser.
        lock(true);
        const result = await request(text, preview.token);
        if (!active()) return;
        if (!result.saved) throw new Error();
        committed = true;
        input.value = '';
        clear();
        output.textContent = 'Задача добавлена';
        const destination = result.screen || screen;
        await htmx.ajax('GET', '/ui?screen=' + encodeURIComponent(destination), {
          source: document.getElementById('window'), target: '#window', swap: 'innerHTML'
        });
        const next = document.querySelector('#screen .task-quick');
        if (next && next.closest('#screen').dataset.screen === destination) {
          next.open = true;
          next.querySelector('input').focus();
          next.querySelector('output').textContent = 'Задача добавлена';
        }
      } catch (error) {
        if (!active()) return;
        // Keep the idempotency token on network failures for a safe retry.
        if (error.status === 409 || error.status === 400) preview = null;
        output.classList.add('invalid');
        output.textContent = error.status ? error.message : 'Нет ответа сервера. Повторите попытку.';
        input.setAttribute('aria-invalid', 'true');
        input.focus();
      } finally {
        if (version === revision || committed) lock(false);
      }
    }

    box.addEventListener('toggle', () => {
      if (box.open) input.focus();
      else if (!sending) { input.value = ''; clear(); }
    });
    summary.addEventListener('click', event => {
      if (box.open) { event.preventDefault(); close(); }
    });
    box.addEventListener('keydown', event => {
      if (event.isComposing || event.keyCode === 229) return;
      if (event.key === 'Escape' && box.open) {
        event.preventDefault();
        event.stopPropagation();
        close();
      }
    });
    cancel.addEventListener('click', close);
    input.addEventListener('input', () => {
      clear();
      if (input.value.trim()) timer = setTimeout(() => run(false), 230);
    });
    // Native submit handles both Enter and the button, including mobile keyboards.
    form.addEventListener('submit', event => {
      event.preventDefault();
      run(true);
    });
  }

  function mount() { attach(document.querySelector('#screen .task-quick')); }
  document.body.addEventListener('htmx:after:swap', mount);
  mount();
})();
