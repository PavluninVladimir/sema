import test from 'node:test'
import assert from 'node:assert/strict'
import {atOffset,prepare,processJump,processKey,canvas} from './modules.js'
import {blocks,language,samples} from './diagrams.js'

test('Смещение UTF-8 после кириллицы и CRLF выбирает второй блок',()=>{
 const first='Тест 📓\r\n~~~openapi\r\n{}\r\n~~~\r\n~~~bpmn\r\n'
 const body=first+'<definitions/>\r\n~~~'
 assert.equal(atOffset(body,Buffer.byteLength(first)).code,'<definitions/>')
 assert.equal(atOffset(body,1),undefined)
 assert.equal(language('OpenAPI'),'swagger')
})
test('Вставка в середину документа сохраняет обе части, лимит учитывает байты и ограждение',()=>{
 for(const kind of ['bpmn','excalidraw','swagger','drawio']){
   const plan=prepare('АБ',kind,1)
   const {from,insert}=plan.change(samples.get(kind))
   assert.equal(from,1)
   assert.equal(blocks('А'+insert+'Б')[0].code,samples.get(kind))
   assert.equal(plan.limit,131072-Buffer.byteLength('А'+insert+'Б')+Buffer.byteLength(samples.get(kind)))
   assert.equal(plan.change('Я'.repeat(plan.limit)),undefined)
   assert.ok(!plan.change('x\n```\nвне схемы'))
 }
})
test('Сохранение меняет ровно один из одинаковых блоков',()=>{
 const body='~~~bpmn\n<a/>\n~~~\n'.repeat(2)
 const item=blocks(body)[1]
 const plan=prepare(body,'bpmn',0,item)
 assert.deepEqual(plan.change('<b/>'),{from:item.from,to:item.from+4,insert:'<b/>'})
 assert.ok(!prepare(body.replaceAll('a','c'),'bpmn',0,item).change('<b/>'))
})
test('Вызов, вложенный переход и возврат, отказ для пропавшей или неоднозначной цели',()=>{
 const catalog=['A','B','C'].map(PageID=>({PageID,ProcessID:'Main'}))
 const [a,b,c]=catalog.map(processKey)
 const child=processJump(catalog,[],b,a)
 const nested=processJump(catalog,child.history,c,b)
 assert.deepEqual(nested.history,[a,b])
 assert.deepEqual(processJump(catalog,nested.history,b,c),child)
 assert.deepEqual(processJump(catalog,child.history,a,b).history,[])
 assert.equal(processJump(catalog,[],'missing',a),undefined)
 assert.equal(processJump(catalog.concat(catalog),[],b,a),undefined)
})
test('Отмена не вызывает запись, сохранение по порту передаёт новый блок один раз',async t=>{
 const old=globalThis.document
 t.after(()=>{globalThis.document=old})
 let frame
 globalThis.document={createElement(tag){
   const el={setAttribute(){},append(){},showModal(){this.open=true},close(){this.open=false;this.onclose()},remove(){}}
   if(tag==='iframe')frame=el
   return el
 }}
 const writes=[]
 for(const type of ['cancel','save']){
   canvas({page:{append(){},isConnected:true},p:{},body:'',kind:'swagger',pos:0,processes:[],apply(change){writes.push(change);return true}})
   await new Promise(resolve=>{
     frame.contentWindow={postMessage({raw},origin,[port]){
       port.once('close',resolve)
       port.postMessage({type:'ready'})
       port.postMessage({type,data:raw})
     }}
     frame.onload()
   })
   assert.equal(writes.length,type==='cancel'?0:1)
 }
 assert.equal(blocks(writes[0].insert)[0].kind,'swagger')
})
