import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'

// Запускается настоящий клиентский обработчик с макетом DOM, без сети,
// хранилищ, браузера и операционной геолокации.
const script=readFileSync(new URL('./static/personal_signals.js',import.meta.url),'utf8')
function setup(){
  const nodes=[],events={},cleared=[],watches=[]
  let observer
  const on=(key,fn)=>{events[key]=fn}
  function element(tag){
    const node={tag,children:[],isConnected:true,addEventListener:on,
      append(...items){this.children.push(...items)},
      remove(){this.isConnected=false},setAttribute(){},toggleAttribute(){},
      after(item){this.next=item},scrollIntoView(){this.shown=true},
      attachShadow({mode}){assert.equal(mode,'closed');return element('shadow')}}
    nodes.push(node)
    return node
  }
  const form=element('form')
  const screen={dataset:{screen:'tasks:personal~edit:ABC'},querySelector:()=>form.isConnected?{form}:null}
  const document={body:element('body'),getElementById:()=>screen,createElement:element,visibilityState:'visible',addEventListener:on}
  const window={isSecureContext:true,addEventListener:on}
  const geolocation={watchPosition(success,fail,options){assert.equal(options.maximumAge,0);watches.push({success,fail});return watches.length-1},clearWatch(id){cleared.push(id)}}
  const MutationObserver=class{constructor(f){observer=f}observe(){}}
  runInNewContext(script,{document,window,navigator:{geolocation},MutationObserver})
  const get=tag=>nodes.find(n=>n.tag===tag)
  const fields=nodes.filter(n=>n.tag==='input')
  assert.equal(fields.length,3)
  for(const f of fields)assert.ok(!f.name&&!f.form)
  const panel=get('details')
  panel.open=true
  function enter(x='0,0',y='0',r='200'){
    fields.forEach((f,i)=>f.value=[x,y,r][i])
    get('button').onclick()
  }
  function point(latitude,longitude,accuracy){
    watches.at(-1).success({coords:{latitude,longitude,accuracy}})
  }
  return {enter,point,events,watches,document,window,cleared,form,observer,panel,status:panel.children.at(-1),button:get('button')}
}

test('Нет автозапуска. Проверка радиуса, координат и защищённого контекста',()=>{
  const s=setup()
  assert.equal(s.watches.length,0)
  for(const args of [['','1'],['91','10'],['0','-181'],['0','0','9'],['0','0','NaN']])s.enter(...args)
  assert.equal(s.watches.length,0)
  s.window.isSecureContext=false;s.enter()
  assert.equal(s.watches.length,0)
})
test('Одно срабатывание с учётом точности на переходе через 180°',()=>{
  const s=setup()
  s.enter('0','179.9995')
  s.point(0,177,1)
  assert.match(s.status.textContent,/вне зоны/)
  s.point(0,-179.9995,110)
  assert.match(s.status.textContent,/недостаточно/)
  s.point(0,-179.9995,15)
  assert.match(s.status.textContent,/Вы в нужном месте/)
  s.point(0,165,1)
  assert.match(s.status.textContent,/Вы в нужном месте/)
  assert.deepEqual(s.cleared,[0])
})
test('Остановка при отказе, ручной отмене, скрытии, закрытии и смене задачи',()=>{
  for(const stop of [
    s=>s.watches[0].fail({code:1}),
    s=>s.button.onclick(),
    s=>{s.document.visibilityState='hidden';s.events.visibilitychange()},
    s=>{s.panel.open=false;s.panel.ontoggle()},
    s=>s.events.pagehide(),s=>s.events.hashchange(),
    s=>{s.form.isConnected=false;s.observer()}
  ]){
    const s=setup()
    s.enter()
    stop(s)
    s.point(0,0,1)
    assert.deepEqual(s.cleared,[0])
    s.document.visibilityState='visible';s.events.visibilitychange()
    assert.equal(s.watches.length,1)
    assert.doesNotMatch(s.status.textContent,/Вы в нужном месте/)
  }
})
