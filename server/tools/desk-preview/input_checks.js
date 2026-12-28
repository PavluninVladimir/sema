// Проверки на отдельной копии со своим origin без записей пользователя.
async function exerciseEditing() {
  const panel = el('samples');
  panel.inert = false;
  panel.removeAttribute('aria-hidden');
  const log = document.createElement('pre');
  el('report').replaceChildren(log);
  const fields = {
    'mail-client:new':['fld-mail-editor-subject','fld-mail-editor-body'],
    'tasks:personal~wiki:edit:demo-wiki':['fld-wiki-page-title','fld-wiki-page-body'],
    'tasks:personal~new':['fld-personal-task-title'],
    'calendar:new':['.cp-form input[name=title]','.cp-form input[name=place]'],
    'chat:1':['input'],
  };
  const delay = n => new Promise(resolve => setTimeout(resolve, n));
  let passed=0, total=0;
  function report(screen, width, test, issues) {
    total++;
    if (!issues.length) passed++;
    log.textContent += [screen,width,test,issues.join(', ') || 'OK'].join('\t')+'\n';
    el('status').textContent = 'Пройдено '+passed+' из '+total;
  }
  for(const [screen,ids] of Object.entries(fields)) {
    for(const pair of [[1291,915],[390,844],[320,640]]) {
      const w=pair[0];
      try {
        await sample(screen,pair,async doc=>{
          const win=doc.defaultView, frame=win.frameElement;
          const query=id=>id.startsWith('.') ? doc.querySelector(id) : doc.getElementById(id);
          let submissions=0;
          doc.addEventListener('submit',e=>{ submissions++;e.preventDefault();e.stopImmediatePropagation() },true);
          const input=(field,value)=>{
            field.focus({preventScroll:true});
            field.value=value;
            field.dispatchEvent(new win.Event('input',{bubbles:true}));
          };
          const key=(target,key,extra={})=>target.dispatchEvent(new win.KeyboardEvent('keydown',{key,...extra,bubbles:true,cancelable:true}));
          const values=ids.map((id,i)=>'Черновик '+w+' — '+(i+1)+' для проверки');
          const last=ids.at(-1);
          if (screen === 'chat:1' && query(last)?.value) throw new Error('В чате уже есть текст');
          function setValues() {
            ids.forEach((id,i)=>{
              const field=query(id);
              if(field?.closest('details')) field.closest('details').open=true;
              if (!field || !field.clientWidth) throw new Error('Нет поля '+id);
              input(field,values[i]);
            });
            query(last).setSelectionRange(2,7);
            query(last).scrollIntoView({block:'center',behavior:'instant'});
          }
          function problems() {
            const result=[];
            for(const [i,id] of ids.entries()) if(query(id)?.value!==values[i]) result.push('текст '+id);
            if(doc.activeElement!==query(last)) result.push('фокус');
            if(query(last)?.selectionStart!==2 || query(last)?.selectionEnd!==7) result.push('выделение');
            if(query('screen')?.dataset.screen!==screen) result.push('экран');
            if(submissions) result.push('отправка');
            return result;
          }
          setValues();
          if (problems().length) throw new Error('Ввод — '+problems().join(', '));
          if(screen==='chat:1'){
            key(query(last),'Enter',{isComposing:true});
            key(query(last),'Enter',{shiftKey:true});
            report(screen,w,'IME и Shift+Enter',problems());
          }
          key(query(last),'k',{ctrlKey:true,code:'KeyK'});
          const opened=query('jump')?.open && query('jump').contains(doc.activeElement);
          if(opened) key(doc.activeElement,'Escape');
          await delay(120);
          const errors=problems();
          if (errors.length) errors.push('позиция '+query(last)?.selectionStart+'…'+query(last)?.selectionEnd);
          if(!opened || query('jump')?.open) errors.push('поиск');
          report(screen,w,'Ctrl+K и Escape',errors);
          setValues();
          frame.height=380;
          void win.innerHeight;
          win.dispatchEvent(new win.Event('resize'));
          const short=problems();
          const rect=query(last)?.getBoundingClientRect();
          if(win.innerHeight!==380) short.push('высота не изменилась');
          if(!rect || !rect.height || rect.bottom<1 || rect.top>=380) short.push('поле за экраном');
          report(screen,w,'Высота 380',short);
          frame.height=pair[1];
          void win.innerHeight;
          win.dispatchEvent(new win.Event('resize'));
          setValues();
          const target=w>720 ? 390 : 900;
          let resized=false;
          win.addEventListener('resize',()=>{if(win.innerWidth===target)resized=true;});
          let refreshed=0, swaps=0;
          doc.addEventListener('sema:refresh',()=>refreshed++,true);
          doc.addEventListener('htmx:after:swap',()=>swaps++,true);
          frame.width=target;
          void win.innerWidth;
          win.dispatchEvent(new win.Event('resize'));
          await delay(900);
          const after=problems();
          if(!resized || win.innerWidth!==target) after.push('не было resize');
          if (!refreshed || !swaps) after.push('нет обновления экрана');
          if (win.matchMedia('(max-width: 720px)').matches!==(target<=720)) after.push('старая раскладка');
          report(screen,w,'Ширина '+target+' ('+refreshed+'/'+swaps+')',after);
          if(screen==='chat:1' && query(last)) {input(query(last),'');await delay(60);}
        });
      } catch(e) {report(screen,w,'Запуск',[e.message]);}
    }
  }
  panel.inert=true;
  panel.setAttribute('aria-hidden','true');
  el('status').textContent='Готово '+passed+' из '+total;
}
if(params.get('check')==='edit') exerciseEditing();

// Имитируем ввод после начала запроса и отзыв права в штатном ответе htmx.
async function checkRefresh() {
  const panel = el('samples');
  panel.inert = false;
  const log = document.createElement('pre');
  el('report').replaceChildren(log);
  for (const screen of ['tasks:personal~new', 'tasks:personal~wiki:edit:demo-wiki', 'mail-client:new']) {
    for (const pair of [[390,844],[1291,915]]) {
      const results = [screen, pair[0]];
      try {
        await sample(screen, pair, async doc => {
          const win = doc.defaultView;
          const root = doc.getElementById('screen');
          const field = () => doc.querySelector('#feed form.form textarea, #feed form.form input[type=text]');
          async function refresh(type) {
            const start = field(), menu = doc.getElementById('menu');
            let edited = false, removed = false;
            await new Promise((ok, fail) => {
              const timer = setTimeout(() => fail(new Error('Нет подтверждения обновления')), 8000);
              if (type !== 'reset') doc.addEventListener('htmx:before:request', () => {
                start.value = 'Проверка черновика';
                start.dispatchEvent(new win.Event('input', {bubbles:true}));
                edited = true;
              }, {once:true});
              if (type === 'rights') doc.addEventListener('htmx:before:swap', evt => {
                const main = evt.detail.tasks.find(task => task.type === 'main');
                const action = main?.fragment.querySelector('form.form button[type=submit]');
                if (action) {action.disabled = true; removed = true;}
              }, {once:true, capture:true});
              doc.addEventListener('htmx:after:swap', () => {clearTimeout(timer); ok();}, {once:true});
              root.dispatchEvent(new win.CustomEvent('sema:refresh', {bubbles:true}));
            });
            if (type === 'draft') {
              results.push(edited && start === field() && field().value === 'Проверка черновика' ? 'OK' : 'ввод потерян');
              results.push(menu && !menu.isConnected && doc.getElementById('menu') ? 'OK' : 'нет нового меню');
            } else if (type === 'reset') {
              results.push(!start.isConnected && field() && field().value !== 'Проверка черновика' ? 'OK' : 'нет обновления');
            } else {
              results.push(edited && removed && !start.isConnected && field()?.form.querySelector('button[type=submit]:disabled') ? 'OK' : 'право не отозвано');
            }
          }
          await refresh('draft');
          field().form.reset();
          await refresh('reset');
          await refresh('rights');
        });
      } catch (e) {results.push(e.message);}
      log.textContent += results.join('\t') + '\n';
    }
  }
  panel.inert = true;
  el('status').textContent = 'Готово';
}
if (params.get('check') === 'late') checkRefresh();

async function checkCancel() {
  const panel = el('samples');
  panel.inert = false;
  const log = document.createElement('pre');
  el('report').replaceChildren(log);
  for (const pair of [[390,844],[1291,915]]) {
    for (const roundTrip of [false,true]) {
      const results = [pair[0], roundTrip ? 'Туда и обратно' : 'Смена раскладки'];
      try {
        await sample('settings:search', pair, async doc => {
          const win = doc.defaultView;
          // Фоновые вкладки Chrome откладывают resize до активации.
          win.dispatchEvent(new win.Event('resize'));
          await new Promise(resolve => setTimeout(resolve,900));
          const root = doc.getElementById('screen');
          const field = () => doc.querySelector('#feed input[name=read_links]');
          const old = field(), original = old.value;
          old.focus();
          old.value = '7';
          old.dispatchEvent(new win.Event('input', {bubbles:true}));
          const resize = width => {
            win.frameElement.width = width;
            if (win.innerWidth !== width) throw new Error('Ширина окна');
            win.dispatchEvent(new win.Event('resize'));
          };
          resize(pair[0] === 390 ? 1291 : 390);
          if (roundTrip) resize(pair[0]);
          await new Promise(resolve => setTimeout(resolve,300));
          results.push(field() === old && old.value === '7' && doc.activeElement === old ? 'OK' : 'Потерян ввод');
          doc.querySelector('#screen [data-save=revert]').click();
          await new Promise(resolve => setTimeout(resolve,1100));
          results.push(field()?.value === original ? 'OK' : 'Отмена');
          results.push(root.isConnected === roundTrip && !doc.querySelector('#screen[data-await-layout]') ? 'OK' : 'Раскладка');
        });
      } catch (e) {results.push(e.message);}
      log.textContent += results.join('\t')+'\n';
    }
  }
  panel.inert = true;
  el('status').textContent = 'Готово';
}
if (params.get('check') === 'cancel') checkCancel();

// Открываем только страницы локальной вымышленной базы. Формы не отправляем.
async function checkWorkspace() {
  const panel = el('samples'), log = document.createElement('pre');
  panel.inert = false;
  el('report').replaceChildren(log);
  const assert = (ok, message) => {if (!ok) throw new Error(message);};
  const visible = node => node?.getClientRects().length > 0;
  const checks = {
    'calendar:week'(doc) {
      if (doc.documentElement.clientWidth > 720) return;
      const box = doc.querySelector('#screen .header .phone-bell')?.getBoundingClientRect();
      assert(box?.width >= 44 && box.height >= 44, 'Нет кнопки уведомлений 44 × 44');
    },
    'notifications'(doc) {
      const text = doc.querySelector('#screen').innerText;
      const second = text.indexOf('Проверьте заметки к встрече');
      assert(text.includes('Запросы') && text.includes('История') && second >= 0 &&
        text.indexOf('Запланирована демонстрация') > second, 'Вкладки или порядок запросов');
    },
    'settings:models'(doc) {
      for (const id of ['decision-model','default-model']) {
        const row = doc.querySelector('[data-hl="r:'+id+'"]');
        assert(visible(row?.querySelector('select')), 'Нет выбора '+id);
      }
    },
    async inbox(doc) {
      const q = sel => doc.querySelector(sel);
      if (doc.documentElement.clientWidth > 720) {
        const compose = q('#desk-context [data-mail-compose-launch]');
        assert(visible(compose) && compose.matches('.primary[aria-keyshortcuts="C"]'), 'Нет основной команды «Написать»');
        const style = doc.defaultView.getComputedStyle(compose);
        assert(style.backgroundColor === style.borderTopColor && style.color !== style.backgroundColor &&
          style.justifyContent === 'space-between', 'Нет акцента или подсказка клавиши смещена');
      }
      q('[data-mail-section="day"]').click();
      q('[data-mail-day-tab="tasks"]').click();
      const link = '.mail-day-row[href*="demo-task-1"]';
      for (let i=0; i<50 && !q(link); i++) await new Promise(resolve => setTimeout(resolve, 50));
      assert(visible(q(link)) && q(link).textContent.includes('Подготовить заметки'), 'Нет открытой задачи');
      q('[data-mail-day-close]').click();
      assert(!visible(q(link)), 'Панель не закрылась');
    },
    'settings:mail@проба~signatures'(doc) {
      const editor = doc.querySelector('[data-signature-editor]');
      assert(editor && doc.querySelector('#screen').dataset.storable === '0', 'Книга доступна офлайн');
      editor.querySelector('[data-signature-add]').click();
      const body = editor.querySelector('textarea[name="body"]');
      assert(visible(body), 'Не открылся редактор подписи');
      body.value = 'Тестовая подпись';
      body.dispatchEvent(new doc.defaultView.Event('input', {bubbles:true}));
      const select = editor.querySelector('[data-signature-default="new"]');
      select.value = '1';
      select.dispatchEvent(new doc.defaultView.Event('change', {bubbles:true}));
      editor.querySelector('[data-signature-add]').click();
      editor.querySelector('[data-signature-list] button').click();
      assert(editor.querySelector('textarea[name="body"]').value === 'Тестовая подпись' &&
        select.value === '1' && editor.querySelector('[data-signature-default="reply"]').value === '0',
        'Потерян текст или раздельное назначение подписей');
      assert(editor.scrollWidth <= editor.clientWidth + 1, 'Подпись выходит за край');
    },
    'mail-client:new'(doc) {
      const form = doc.querySelector('form[data-mail-compose]');
      const body = form.querySelector('textarea[name="body"]');
      body.value = 'План 🚀';
      body.dispatchEvent(new doc.defaultView.Event('input', {bubbles:true}));
      body.focus();
      body.setSelectionRange(0,body.value.length);
      const bold = form.querySelector('[data-mail-mask="1"]');
      assert(visible(bold), 'Нет кнопки оформления');
      bold.click();
      const run = JSON.parse(form.elements.format.value || '{}').runs?.[0];
      assert(run?.mask === 1 && run.start === 0 && run.end === new TextEncoder().encode(body.value).length,
        'Потеряно выделение с кириллицей и эмодзи');
    }
  };
  let total = 0, passed = 0;
  for (const [id,exercise] of Object.entries(checks)) {
    for (const pair of [[1291,915],[390,844],[320,640]]) {
      if (id === 'calendar:week' && pair[0] > 720) continue;
      let result = 'OK';
      try {await sample(id,pair,exercise); passed++;}
      catch (error) {result = error.message;}
      log.textContent += [id,pair[0],result].join('\t')+'\n';
      el('status').textContent = 'Пройдено '+passed+' из '+(++total);
    }
  }
  panel.inert = true;
  el('status').textContent += ' · Готово';
}
if (params.get('check') === 'workspace') checkWorkspace();
