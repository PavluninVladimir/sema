import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'

const src = readFileSync(new URL('./static/app.js', import.meta.url), 'utf8')
const check = src.slice(src.indexOf('const BUILD ='), src.indexOf("document.body.addEventListener('htmx:after:request'", src.indexOf('const BUILD =')))
const tick = () => new Promise(resolve => setImmediate(resolve))

function setup(stored = '') {
  const events = {}, edits = [], timers = new Set(), sema = {}, draft = {value: ''}
  let reloads = 0, calls = 0, bar
  const on = (name, fn) => { events[name] = fn }
  const document = {
    addEventListener:on, querySelector:()=>null, querySelectorAll:()=>edits,
    getElementById:()=>draft, body:{appendChild(n){bar=n}},
    createElement(){return {setAttribute(){},append(a,b){this.firstChild=a;this.lastChild=b}}}
  }
  const reg = {update: async () => { calls++ }}
  const sw = {controller:{}, getRegistration:async()=>reg, addEventListener:on}
  const navigator = {serviceWorker:sw, onLine:true}
  const sessionStorage = {getItem:()=>stored, setItem(_,s){stored=s}}
  const mismatch = runInNewContext(check + '\n() => checkBuild({headers:{get:()=>"next"}})', {
    document, navigator, sessionStorage, sema, window: {addEventListener:on},
    setTimeout(fn){timers.add(fn);return fn}, clearTimeout(fn){timers.delete(fn)},
    location:{reload(){reloads++}}
  })
  return {mismatch, draft, reg, navigator, sema, events, edits, sessionStorage,
    timeout:()=>Array.from(timers).forEach(f=>f()),
    takeover(){sw.controller={};events.controllerchange()},
    get reloads(){return reloads}, get calls(){return calls},
    get button(){return bar?.lastChild}, get message(){return bar?.firstChild.textContent}}
}

test('Сборка меняется только один раз, повторное расхождение предлагает кнопку',async()=>{
  const a=setup()
  a.mismatch();a.mismatch();await tick()
  a.takeover();a.timeout()
  assert.equal(a.calls,1);assert.equal(a.reloads,1)
  const b=setup('next')
  b.mismatch();await tick()
  assert.equal(b.reloads,0);assert.equal(b.button.textContent,'Обновить')
  await b.button.onclick()
  assert.equal(b.reloads,1)
})

test('Ожидающий работник активируется без закрытия вкладок',async()=>{
  const a=setup('next')
  let op
  a.reg.waiting={postMessage(m){op=m.sema}}
  a.mismatch();await a.button.onclick();await a.button.onclick()
  assert.equal(op,'activate');assert.equal(a.reloads,0)
  a.takeover();a.timeout();assert.equal(a.reloads,1)
})

test('Черновик и правки во время установки остаются на экране',async()=>{
  const a=setup()
  a.reg.installing={}
  a.mismatch();await tick()
  a.draft.value='Текст'
  a.takeover()
  assert.equal(a.reloads,0);assert.equal(a.draft.value,'Текст')
  a.reg.installing=null;a.draft.value=''
  for(const key of ['unsaved','formPending','wikiPending']){
    a.sema[key]=()=>true
    await a.button.onclick()
    assert.equal(a.reloads,0)
    delete a.sema[key]
  }
  a.edits.push({files:['тест.pdf']})
  await a.button.onclick();assert.equal(a.reloads,0)
  a.edits.length=0
  await a.button.onclick();assert.equal(a.reloads,1)
})

test('Нет сети, отказ, таймаут и недоступное хранилище не зацикливают вход',async()=>{
  const a=setup()
  a.sessionStorage.getItem=()=>{throw Error()}
  a.mismatch();await tick();assert.equal(a.calls,0)
  a.navigator.onLine=false
  await a.button.onclick();assert.match(a.message,/Нет сети/)
  a.navigator.onLine=true
  a.reg.update=async()=>{throw Error()}
  await a.button.onclick();assert.equal(a.button.disabled,false)
  a.reg.installing={}
  await a.button.onclick();a.timeout()
  assert.equal(a.button.disabled,false);assert.equal(a.reloads,0)
})

test('Возврат в PWA проверяет обновление без ответа от интерфейса',async()=>{
  const a=setup()
  a.navigator.onLine=false
  await a.events.pageshow()
  assert.equal(a.calls,0)
  a.navigator.onLine=true
  await a.events.online()
  await a.events.visibilitychange()
  assert.equal(a.calls,1)
  a.draft.value='Не отправлено'
  a.takeover()
  assert.equal(a.reloads,0)
  assert.match(a.message,/Сохраните изменения/)
})

test('Кнопка в меню запускает обновление без сообщения о сборке',async()=>{
  const a=setup()
  a.events.click({target:{closest:()=>true}})
  await tick()
  assert.equal(a.calls,1)
  assert.equal(a.reloads,1)
})
