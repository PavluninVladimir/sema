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
