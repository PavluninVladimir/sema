'use strict';
// Страница существует только на локальном стенде. Сравнение использует живой
// макет PWA и эталон того же экрана GPUI в одинаковых логических размерах.
const screens = {
  'calendar:week':'Календарь', 'agenda':'Все пространства', 'inbox':'Почта',
  'tasks:personal':'Задачи', 'tasks:personal~wiki':'Вики', 'chat:1':'Чат',
  'memory':'Память', 'memory:graph':'Граф памяти', 'memory:node:1':'Карточка узла',
  'files':'Файлы', 'settings:models':'Модели', 'settings:agents':'Агенты',
  'health':'Здоровье', 'notifications':'Уведомления'
};
const sizes = [[1680,914],[1280,820],[900,640],[430,932],[390,844],[320,640]];
// Дополнительное окно GPUI не меняет матрицу автоматических проверок.
const referenceSizes = [sizes[0], [1291,915]];
const options = [...referenceSizes,...sizes.slice(1)];
const more = ['mail-client:received~0~1~','mail-client:new','mail-client:folders','mail-client:drafts',
  'calendar:month','calendar:year','calendar:new','calendar:event~demo-meeting-1','tasks:personal~new',
  'tasks:personal~wiki:view:demo-wiki','tasks:personal~wiki:edit:demo-wiki','memory~areas',
  'settings:models~list','settings:models~providers','settings:agents~gateway','settings:access',
  'settings:system~monitor','scripts','modules','skills','queue','setup','settings'];
const el = id => document.getElementById(id);
const theme = el('theme'), section = el('section'), size = el('size'), stage = el('stage'), preview = el('preview');
const params = new URLSearchParams(location.search);
const referenceVersion = Date.now();
// В режиме снимка обе версии занимают одну и ту же область, без панелей стенда.
const capture = ['pwa','desk'].includes(params.get('capture')) ? params.get('capture') : '';
if (capture) document.body.classList.add('capture');
for (const [id,label] of Object.entries(screens)) section.add(new Option(label,id));
for (const [w,h] of options) size.add(new Option(w+' × '+h, w));
if (Object.hasOwn(screens, params.get('screen'))) section.value = params.get('screen');
let matchDesk = !options.some(s => s[0] === Number(params.get('width')));
if (!matchDesk) size.value = params.get('width');
// Только этот отдельный origin стенда. Используем штатный выбор темы PWA.
function applyTheme() {
  try { localStorage.setItem('sema.desk.theme', theme.value); } catch {}
}
if (['light','dark','night','system'].includes(params.get('theme'))) theme.value = params.get('theme');
applyTheme();
theme.onchange = () => {applyTheme(); display();};
function dimensions() {return options[size.selectedIndex];}
function scaleStage() {
  const [w,h] = dimensions();
  const scale = Math.min(1, document.querySelector('main').clientWidth / w, capture ? innerHeight / h : 1);
  el('display').style.width = w * scale + 'px';
  el('display').style.height = h * scale + 'px';
  stage.style.width = w + 'px';
  stage.style.height = h + 'px';
  stage.style.transform = 'scale('+scale+')';
}
function blend(percent) {
  el('blend').value = percent;
  el('desk').style.opacity = percent / 100;
  el('desk').style.visibility = percent > 0 ? 'visible' : 'hidden';
  preview.inert = percent > 0;
  el('native').setAttribute('aria-pressed',String(percent === 100));
  el('web').setAttribute('aria-pressed',String(percent === 0));
}
function loadFrame(frame, id, pair) {
  [frame.width,frame.height] = pair;
  frame.src = '/preview-frame?w='+pair[0]+'&section='+encodeURIComponent(id)+'#screen='+encodeURIComponent(id);
}
function display() {
  const id = section.value, desk = el('desk');
  blend(0);
  el('blend').disabled = el('native').disabled = true;
  el('hint').textContent = 'Загружаю снимок Desk…';
  desk.onload = () => {
    const ref = referenceSizes.find(([w,h]) => [1,2].some(k => desk.naturalWidth === w*k && desk.naturalHeight === h*k));
    if (!ref) {el('hint').textContent = 'Размер снимка приложения на Mac не поддерживается.'; return;}
    if (matchDesk && dimensions() !== ref) {
      size.value = String(ref[0]);
      scaleStage();
      loadFrame(preview, id, ref);
    }
    [desk.width,desk.height] = ref;
    const available = dimensions() === ref;
    el('blend').disabled = el('native').disabled = !available;
    el('hint').textContent = available ? 'Наложение доступно для начального экрана раздела.' : 'Для наложения выберите '+ref.join(' × ')+'.';
    blend(capture === 'desk' && available ? 100 : 0);
  };
  desk.src = '/reference/'+id.replaceAll(':','-').replaceAll('~','_')+'.png?v='+referenceVersion;
  el('screen-link').href = '/#screen='+encodeURIComponent(id);
  scaleStage();
  loadFrame(preview, id, dimensions());
}
function describe(target) {
  const short = (target.getAttribute('aria-label') || target.getAttribute('title') || target.textContent.trim()).slice(0,20);
  return [target.localName, target.classList[0], short].filter(Boolean).join('.');
}
function measure(doc) {
  const html = doc.documentElement;
  const small = new Map();
  const view = doc.defaultView;
  const mobile = view.innerWidth <= 720;
  const controls = doc.querySelectorAll('a[href],button,select,textarea,input:not([type=hidden]),summary,[role=button],[role=tab]');
  let count = 0;
  for (const control of controls) {
    if (control.disabled || control.closest('[inert],[hidden]')) continue;
    const target = control.labels?.[0] && control.matches('input[type=checkbox],input[type=radio]') ? control.labels[0] : control;
    const box = target.getBoundingClientRect();
    if (!box.width || !box.height || box.right <= 0 || box.left >= view.innerWidth || box.bottom <= 0 || box.top >= view.innerHeight) continue;
    if (!target.checkVisibility({opacityProperty:true,visibilityProperty:true}) && !target.matches('input.ap-date')) continue;
    const hit = doc.elementFromPoint(Math.max(0, Math.min(view.innerWidth-1,box.x+box.width/2)),Math.max(0, Math.min(view.innerHeight-1,box.y+box.height/2)));
    if (!target.contains(hit) && !control.contains(hit)) continue;
    count++;
    if (mobile && (box.width < 43.99 || box.height < 43.99)) {
      const key = target.localName + '.' + (target.classList[0] || '') + ' ' + Math.floor(box.width)+'×'+Math.floor(box.height);
      if (!small.has(key)) small.set(key, {n:0, label:describe(target), size:key.split(' ').pop()});
      small.get(key).n++;
    }
  }
  const major = ['.desk-rail','.desk-context','#panel','#screen','.cp-side','.cp-dock','.ap-page','#feed'];
  const geometry = major.map(sel => {
    const b = doc.querySelector(sel)?.getBoundingClientRect();
    return b?.width ? sel + ' ' + Math.round(b.width) : '';
  }).filter(Boolean).join(' · ');
  const screen = doc.getElementById('screen')?.dataset;
  const active = screen?.screen || (screen?.contentParity === 'setup' ? 'setup' : '');
  return {count, width:view.innerWidth, overflow:Math.max(0,html.scrollWidth-html.clientWidth),
    small:[...small.values()], geometry, theme:html.dataset.deskTheme, active};
}
async function sample(id,pair,exercise) {
  const frame = document.createElement('iframe');
  frame.title = screens[id] || id;
  loadFrame(frame,id,pair);
  let observer, timeout;
  try {
    const doc = await new Promise((resolve,reject) => {
      timeout = setTimeout(() => reject(new Error('Экран не загрузился')),20000);
      frame.onload = () => {
        const d = frame.contentDocument;
        if (!d || d.location.pathname !== '/preview-frame') return;
        function ready() {
          const screen = d.getElementById('screen');
          if (!screen || d.querySelector('#splash:not(.gone)')) return;
          if (id.startsWith('calendar:') && !screen.classList.contains('calendar-enhanced')) return;
          if (id === 'agenda' && !screen.classList.contains('agenda-enhanced')) return;
          observer.disconnect();
          resolve(d);
        }
        observer = new MutationObserver(ready);
        observer.observe(d, {subtree:true, childList:true, attributes:true, attributeFilter:['class']});
        ready();
      };
      el('samples').append(frame);
    });
    // Запрос геометрии запускает загрузку шрифтов до document.fonts.ready.
    doc.getElementById('screen').getBoundingClientRect();
    await doc.fonts.ready;
    const data = measure(doc);
    if (data.width !== pair[0] || !data.active || !data.count) throw new Error('Пустой экран или неправильный размер');
    // У старой ссылки «Области» есть канонический адрес настроек памяти.
    const target = id === 'memory~areas' ? 'settings:memory~guardrails' : id;
    if (data.active !== target) throw new Error('Открыт другой экран ' + data.active);
    if (id === 'settings:models') {
      // Общая ширина страницы не показывает, что текст внутри ячейки стал вертикальным.
      const buttons = doc.querySelectorAll('#screen .who .role-options-link');
      const label = buttons[0]?.querySelector('span');
      if (buttons.length !== 1 || !label || !label.clientWidth) throw new Error('Нет кнопки настроек классификатора');
      const range = doc.createRange();
      range.selectNodeContents(label);
      if (range.getClientRects().length !== 1 || label.scrollWidth > label.clientWidth + 1 ||
          buttons[0].scrollWidth > buttons[0].clientWidth + 1) {
        throw new Error('Не помещается подпись кнопки классификатора');
      }
    }
    if (exercise) await exercise(doc);
    return data;
  } finally {clearTimeout(timeout); observer?.disconnect(); frame.remove();}
}
function row(parent, values, fail) {
  const tr = parent.insertRow();
  if (fail) tr.className = 'fail';
  for (const value of values) tr.insertCell().textContent = value;
}
async function check() {
  el('run').disabled = el('test-graph').disabled = true;
  const widths = params.get('check') === 'mobile' ? sizes.filter(s => s[0] <= 430) : sizes;
  const ids = params.get('check') === 'more' ? more : ['all','mobile'].includes(params.get('check')) ? Object.keys(screens) : [...Object.keys(screens),...more];
  const selected = params.getAll('only');
  const jobs = ids.filter(id => !selected.length || selected.includes(id))
    .flatMap(id => widths.map(pair => ({id,pair})));
  if (!jobs.length) {
    el('status').textContent = 'Для выбранных экранов нет проверок.';
    el('run').disabled = el('test-graph').disabled = false;
    return;
  }
  const total = jobs.length;
  const report = el('report'), table = document.createElement('table');
  row(table.createTHead(),['Экран','Ширина','Кнопки и поля','За краем','Меньше 44 × 44 на телефоне','Ширина панелей']);
  const tbody = table.createTBody();
  report.replaceChildren(table);
  let done=0, failed=0, overflow=0, undersize=0;
  const status = () => {
    el('status').textContent = 'Проверено '+done+' из '+total+'. Ошибки загрузки '+failed+'. Выход за край '+overflow+'. Мелкие цели '+undersize+'.';
  };
  status();
  async function worker() {
    while (jobs.length) {
      const {id,pair} = jobs.shift();
      try {
        const d = await sample(id,pair);
        const summary = d.small.map(item => item.label+' '+item.size+' ('+item.n+')').join(', ');
        if (d.overflow) overflow++;
        undersize += d.small.reduce((n,item) => n+item.n,0);
        row(tbody,[id,d.width,d.count,d.overflow,summary || '—',d.geometry],d.overflow || summary);
      } catch (e) {
        failed++;
        row(tbody,[id,pair[0],e.message],true);
      }
      done++;
      status();
    }
  }
  await Promise.all(Array.from({length:5},worker));
  el('run').disabled = el('test-graph').disabled = false;
}
// Отдельный прогон в тех же изолированных кадрах, только с вымышленными записями.
// Проверяем переход по фактической цели нажатия и штатный обработчик клавиатуры.
async function openNode(doc, index, input) {
  const win = doc.defaultView;
  const links = doc.querySelectorAll('.graph .node[role=link][data-goto]');
  const link = links[index];
  if (links.length !== 4 || !link || link.tabIndex !== 0) throw new Error('Нет четырёх доступных ссылок');
  const address = link.dataset.goto;
  const name = link.getAttribute('aria-label');
  const hit = link.querySelector('.node-hit');
  if (!hit || !name || !/^memory:node:\d+$/.test(address)) throw new Error('Нет адреса, подписи или области нажатия');
  if (input === 'Enter') {
    link.dispatchEvent(new win.KeyboardEvent('keydown', {key:'Enter', bubbles:true, cancelable:true}));
  } else {
    hit.scrollIntoView({block:'center', inline:'center', behavior:'instant'});
    const box = hit.getBoundingClientRect();
    const target = doc.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2);
    if (box.width < 43.99 || box.height < 43.99 || !link.contains(target)) throw new Error('Центр перекрыт или область меньше 44 × 44');
    target.dispatchEvent(new win.MouseEvent('click', {bubbles:true, cancelable:true}));
  }
  await new Promise((resolve,reject) => {
    const observer = new MutationObserver(ready);
    const timeout = setTimeout(() => {
      if (ready()) return;
      observer.disconnect();
      reject(new Error('Не открыт ' + address + '. На экране ' + (doc.getElementById('screen')?.dataset.screen || 'нет данных')));
    }, 8000);
    function ready() {
      const screen = doc.getElementById('screen');
      if (screen?.dataset.screen !== address) return false;
      clearTimeout(timeout);
      observer.disconnect();
      const current = screen.querySelector('.graph .node[aria-current="page"]');
      if (current?.dataset.goto !== address || !screen.textContent.includes('Узел · ' + name)) {
        reject(new Error('Выделение и карточка не совпали'));
      } else resolve();
      return true;
    }
    // htmx может вернуть data-screen после подмены дочерних узлов.
    observer.observe(doc.body, {subtree:true, childList:true, attributes:true, attributeFilter:['data-screen']});
    ready();
  });
  return name;
}
async function checkGraph() {
  el('run').disabled = el('test-graph').disabled = true;
  const table = document.createElement('table');
  row(table.createTHead(), ['Узел','Ширина','Действие','Результат']);
  const results = table.createTBody();
  el('report').replaceChildren(table);
  let passed = 0, total = 0;
  try {
    await Promise.all([referenceSizes[1], sizes.at(-1), sizes.at(-2)].map(async pair => {
      for (const input of ['Enter','Нажатие']) {
        for (let index = 0; index < 4; index++) {
          el('status').textContent = 'Проверяю переходы по графу… ' + (++total);
          let name = String(index + 1);
          try {
            await sample('memory:graph', pair, async doc => {name = await openNode(doc, index, input);});
            row(results, [name, pair[0], input, 'Карточка и выделение совпали']);
            passed++;
          } catch (error) {
            row(results, [name, pair[0], input, error.message], true);
          }
        }
      }
    }));
    el('status').textContent = 'Граф памяти. Успешные переходы ' + passed + ' из ' + total + '.';
  } finally {el('run').disabled = el('test-graph').disabled = false;}
}
section.onchange = display;
size.onchange = () => {matchDesk = false; display();};
el('desk').onerror = () => {blend(0);el('native').disabled = el('blend').disabled = true;el('hint').textContent='Нет снимка для этого раздела.';};
el('blend').oninput = () => blend(+el('blend').value);
el('native').onclick = () => blend(100);
el('web').onclick = () => blend(0);
el('run').onclick = check;
el('test-graph').onclick = checkGraph;
window.addEventListener('resize',scaleStage);
display();
if (!capture && params.get('check') === 'graph') checkGraph();
if (!capture && ['all','mobile','more','full'].includes(params.get('check'))) check();
