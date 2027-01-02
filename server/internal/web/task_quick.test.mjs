import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'

const source = readFileSync(new URL('./static/task_quick.js', import.meta.url), 'utf8')
const tick = () => new Promise(resolve => setImmediate(resolve))
const line = 'Согласовать релиз завтра в 15:00 #Сёма !1'
const data = {title:'Согласовать релиз',projectName:'Сёма',tags:['работа'],priority:3,due:'2026-12-31',time:'15:00',zone:'Europe/Samara',token:'v1'}

function setup() {
  const calls = [], refresh = []
  let timer, focus
  function node() {
    return {
      value:'', isConnected:true, events:{}, classList:{add(){},remove(){}},
      addEventListener(name,fn){this.events[name]=fn},
      focus(){focus=this},
      replaceChildren(...items){this.items=items;this.textContent=''},
      setAttribute(){},removeAttribute(){},
      querySelector(selector){return nodes[selector]},
      closest(){return {dataset:{screen:'tasks:personal@p'}}}
    }
  }
  const input=node(), output=node(), form=node(), box=node(), summary=node()
  const nodes = {input,output,form,summary,'[type=submit]':node(),'[data-quick-cancel]':node()}
  const document = {body:node(),querySelector:()=>box,getElementById:node,createElement:node}
  const fetch = (path,options) => new Promise((resolve,reject) => {
    calls.push({path,body:JSON.parse(options.body),options,reject,
      respond:(payload,status=200)=>resolve({ok:status===200,status,json:async()=>payload})})
  })
  const htmx={ajax:async(method,url)=>refresh.push(url)}
  runInNewContext(source,{fetch,document,htmx,AbortController,setTimeout(fn){timer=fn},clearTimeout(){timer=null}})
  box.open=true
  box.events.toggle()
  return {calls,refresh,input,output,box,summary,focus:()=>focus,
    text(value){input.value=value;input.events.input()},
    preview(){timer()},
    enter(){form.events.submit({preventDefault(){}})},
    escape(){box.events.keydown({key:'Escape',preventDefault(){},stopPropagation(){}})}}
}

test('preview, native submit and focus after list refresh',async()=>{
  const ui=setup()
  assert.equal(ui.focus(),ui.input)
  ui.text(line)
  ui.preview()
  const req=ui.calls[0]
  assert.equal(req.path,'/api/tasks/quick')
  assert.equal(req.options.headers['HX-Request'],'true')
  assert.deepEqual(req.body,{screen:'tasks:personal@p',text:line})
  req.respond(data)
  await tick()
  const labels=ui.output.items.map(n=>n.textContent)
  for(const label of [data.title,'Сёма','Сигнал 15:00 Europe/Samara','Высокий приоритет','#работа']) assert.ok(labels.includes(label))
  ui.enter()
  ui.enter()
  assert.equal(ui.calls.length,2)
  assert.deepEqual(ui.calls[1].body,{...req.body,token:'v1'})
  ui.calls[1].respond({saved:true,screen:'tasks:personal@p'})
  await tick()
  assert.deepEqual(ui.refresh,['/ui?screen=tasks%3Apersonal%40p'])
  assert.equal(ui.input.value,'')
  assert.equal(ui.focus(),ui.input)
})

test('Escape before confirmation drops outstanding preview and returns focus',async()=>{
  const ui=setup()
  ui.text(line)
  ui.enter()
  ui.escape()
  ui.calls[0].respond(data)
  await tick()
  assert.equal(ui.calls.length,1)
  assert.equal(ui.box.open,false)
  assert.equal(ui.focus(),ui.summary)
  assert.equal(ui.input.value,'')
})

test('late preview cannot replace new text or unlock an in-flight save',async()=>{
  const ui=setup()
  ui.text('старый')
  ui.preview()
  ui.text(line)
  ui.enter()
  ui.calls[1].respond(data)
  await tick()
  ui.calls[0].respond({...data,token:'old'})
  await tick()
  assert.equal(ui.input.readOnly,true)
  ui.calls[2].reject(new Error('offline'))
  await tick()
  assert.equal(ui.input.value,line)
  ui.enter()
  assert.equal(ui.calls[3].body.token,'v1')
  ui.calls[3].respond({error:'Контекст изменён'},409)
  await tick()
  assert.equal(ui.output.textContent,'Контекст изменён')
  ui.enter()
  assert.equal(ui.calls[4].body.token,undefined)
})
