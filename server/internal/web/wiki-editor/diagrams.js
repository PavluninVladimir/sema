import {parse} from 'yaml'
import {draw} from './graph.js'
import {markdownLanguage} from '@codemirror/lang-markdown'
import {front} from './properties.js'

export const formats=new Map([
 ['swagger','Swagger'],['mermaid','Mermaid'],['bpmn','BPMN 2.0'],['drawio','draw.io'],['excalidraw','Excalidraw']
])
export const samples=new Map([
 ['swagger','{"openapi":"3.0.3","info":{"title":"Мой API","version":"1.0.0"},"paths":{"/status":{"get":{"summary":"Проверить состояние","responses":{"200":{"description":"OK"}}}}}}'],
 ['mermaid','flowchart LR\n    A[Начало] --> B[Действие] --> C[Конец]'],
 ['bpmn',`<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" targetNamespace="urn:sema">
  <process id="Process_1">
    <startEvent id="Start" name="Начало"/>
    <task id="Task" name="Действие"/>
    <endEvent id="End" name="Конец"/>
    <sequenceFlow id="Flow_1" sourceRef="Start" targetRef="Task"/>
    <sequenceFlow id="Flow_2" sourceRef="Task" targetRef="End"/>
  </process>
</definitions>`],
 ['drawio',`<mxGraphModel><root>
  <mxCell id="0"/><mxCell id="1" parent="0"/>
  <mxCell id="a" parent="1" vertex="1" value="Источник"><mxGeometry x="20" y="20" width="130" height="60" as="geometry"/></mxCell>
  <mxCell id="b" parent="1" vertex="1" value="Получатель"><mxGeometry x="240" y="20" width="130" height="60" as="geometry"/></mxCell>
  <mxCell id="link" parent="1" edge="1" source="a" target="b"><mxGeometry relative="1" as="geometry"/></mxCell>
</root></mxGraphModel>`],
 ['excalidraw',`{"type":"excalidraw","version":2,"source":"sema","elements":[
  {"id":"a","type":"rectangle","x":0,"y":0,"width":180,"height":80,"strokeColor":"#254dcc","backgroundColor":"transparent"},
  {"id":"t","type":"text","x":25,"y":25,"width":125,"height":26,"text":"Новый блок","fontSize":20,"containerId":"a"}
],"appState":{},"files":{}}`]
])
export function language(name){
 const key=name?.toLowerCase()
 return key==='openapi'?'swagger':key==='draw.io'?'drawio':key
}
export function insertion(body,pos,kind){
 if(!samples.has(kind)||pos<front(body).end||pos>body.length)return null
 const enclosing=blocks(body).find(v=>v.from<=pos&&pos<=v.from+v.code.length)
 if(enclosing){
   const close=body.indexOf('\n',enclosing.from+enclosing.code.length)
   if(close<0)return null
   const end=body.indexOf('\n',close+1)
   pos=end<0?body.length:end
 }
 const line=pos===0||body[pos-1]==='\n'?'':'\n'
 const prefix=line+'```'+kind+'\n', code=samples.get(kind)
 const anchor=pos+prefix.length
 return {changes:{from:pos,insert:prefix+code+'\n```\n'},selection:{anchor,head:anchor+code.length},scrollIntoView:true}
}
export function diagramBlock(node,slice){
 if(node.name!=='FencedCode')return
 const info=node.getChild('CodeInfo'),data=node.getChild('CodeText')
 if(!info||!data)return
 const kind=language(slice(info.from,info.to).trim().split(/\s/)[0])
 if(!formats.has(kind))return
 return {kind,from:data.from,code:slice(data.from,data.to)}
}
export function blocks(body){
 const out=[],offset=front(body).end
 const md=body.slice(offset)
 markdownLanguage.parser.parse(md).iterate({enter(cursor){
   if(cursor.name!=='FencedCode')return
   const item=diagramBlock(cursor.node,(a,b)=>md.slice(a,b))
   if(item)out.push({...item,from:offset+item.from})
   return false
 }})
 return out
}
export function parseXML(code){
 if(/<!DOCTYPE|<!ENTITY/i.test(code))throw Error()
 const doc=new DOMParser().parseFromString(code,'application/xml')
 if(doc.querySelector('parsererror'))throw Error()
 return doc
}
export async function expand(raw){
 const data=Uint8Array.from(atob(raw.trim()),c=>c.charCodeAt(0))
 const stream=new Blob([data]).stream().pipeThrough(new DecompressionStream('deflate-raw'))
 let text='',size=0
 for await(const part of stream){
   size+=part.length
   if(size>1048576)throw Error()
   text+=new TextDecoder().decode(part)
 }
 return decodeURIComponent(text)
}
export async function structure(kind,code){
 const nodes=new Map(),edges=[],shapes=new Map()
 function add(id,label){
   if(!id||typeof id!=='string')throw Error()
   if(label||!nodes.has(id))nodes.set(id,String(label||id))
   if(nodes.size>64)throw Error()
 }
 function edge(a,b,label=''){
   if(!a||!b||edges.length>=96)throw Error()
   edges.push([a,b,label])
 }
 if(code.length>524288)throw Error()
 if(kind==='swagger'){
   const api=parse(code,{maxAliasCount:0})
   add('api',api.info.title)
   for(const [path,methods] of Object.entries(api.paths||{})){
     for(const method of Object.keys(methods).filter(m=>/^(get|post|put|delete|patch|head|options|trace)$/.test(m))){
       const id=method.toUpperCase()+' '+path
       add(id,id);edge('api',id)
     }
   }
 }else if(kind==='mermaid'){
   const lines=code.split(/[;\n]/).map(s=>s.trim()).filter(s=>s&&!s.startsWith('%%'))
   if(!/^(?:graph|flowchart)(?:\s+(?:LR|RL|TB|TD|BT))?$/.test(lines.shift()))throw Error()
   for(const line of lines){
     let prev
     for(const token of line.split('-->')){
       const m=token.trim().match(/^(?:\|([^|]*)\|\s*)?([\p{L}\p{N}_-]+)(?:\[(.*)\]|\((.*)\)|\{(.*)\})?$/u)
       if(!m)throw Error()
       const [,caption,id,a,b,c]=m
       if(c!=null)shapes.set(id,"gate")
       add(id,(a??b??c??'').replace(/^"|"$/g,''))
       if(prev)edge(prev,id,caption)
       prev=id
     }
   }
 }else if(kind==='excalidraw'){
   for(const item of JSON.parse(code).elements){
     if(item.isDeleted)continue
     if(item.type==="diamond"||item.type==="ellipse")shapes.set(item.id,item.type==="diamond"?"gate":"event")
     if(item.type==='text')add(item.containerId||item.id,item.text)
     else if(['rectangle','diamond','ellipse'].includes(item.type))add(item.id)
     else if(['arrow','line'].includes(item.type))edge(item.startBinding?.elementId,item.endBinding?.elementId)
     else throw Error()
   }
 }else if(kind==='drawio'||kind==='bpmn'){
   let doc=parseXML(code)
   if(kind==='drawio'&&doc.documentElement.localName==='mxfile'){
     const sheets=doc.querySelectorAll('diagram')
     if(sheets.length!==1)throw Error()
     if(!sheets[0].firstElementChild)doc=parseXML(await expand(sheets[0].textContent))
   }
   for(const n of doc.getElementsByTagName('*')){
     const attr=k=>n.getAttribute(k),tag=n.localName
     if(kind==='bpmn'){
       if(tag.endsWith("Gateway"))shapes.set(attr("id"),"gate")
       if(["startEvent","endEvent"].includes(tag))shapes.set(attr("id"),"event")
       if(['sequenceFlow' ,'messageFlow'].includes(tag))edge(attr('sourceRef'),attr('targetRef'),attr('name'))
       else if(/(?:Task|Gateway|Event)$/.test(tag)||['task','subProcess','callActivity'].includes(tag))add(attr('id'),attr('name'))
     }else if(tag==='mxCell'){
       if(attr('vertex')==='1')add(attr('id'),attr('value'))
       if(attr('edge')==='1')edge(attr('source'),attr('target'),attr('value'))
     }
   }
 }
 if(!nodes.size||edges.some(([a,b])=>!nodes.has(a)||!nodes.has(b)))throw Error()
 return {nodes,edges,shapes}
}
function element(tag,value,cls){
 const el=document.createElement(tag)
 if(cls)el.className=cls
 el.textContent=value||''
 return el
}
export function diagramCard(kind,code,edit){
 const root=element('section','','wk-diagram'),header=element('div','','wk-diagram-header')
 const source=element('pre'),chart=element('div','','wk-diagram-chart')
 source.append(element('code',code))
 const button=(label,action)=>{
   const b=element('button',label,'wk-button')
   b.type='button';b.onclick=action;header.append(b);return b
 }
 header.append(element('strong',formats.get(kind)))
 const status=element('span','Исходник')
 header.append(status)
 const toggle=button('Код',()=>{
   source.hidden=!source.hidden
   chart.hidden=!source.hidden
   status.textContent=source.hidden?'Структура':'Исходник'
   toggle.textContent=source.hidden?'Код':'Схема'
 })
 toggle.hidden=true
 if(edit)button('Изменить схему',edit)
 root.append(header,chart,source)
 structure(kind,code).then(graph=>{
   draw(chart,graph)
   status.textContent='Структура'
   source.hidden=true;toggle.hidden=false
 }).catch(()=>{status.textContent='Нет упрощённого просмотра';chart.hidden=true;if(edit){source.hidden=true;toggle.hidden=false}})
 return root
}
export function readDiagrams(root,body,edit){
 const items=blocks(body.replace(/\r\n?/g,'\n'))
 for(const el of root.querySelectorAll('pre > code')){
   const kind=language([...el.classList].find(c=>c.startsWith('language-'))?.slice(9))
   if(!formats.has(kind))continue
   const code=el.textContent.replace(/\n$/,'')
   const i=items.findIndex(v=>v.kind===kind&&v.code===code)
   const item=i>=0?items.splice(i,1)[0]:null
   el.parentElement.replaceWith(diagramCard(kind,code,item&&edit?()=>edit(item):null))
 }
}

export function replacement(body,{from,kind,code},insert){
 if(!insert.trim()||body.slice(from,from+code.length)!==code)return null
 const to=from+code.length
 const next=body.slice(0,from)+insert+body.slice(to)
 if(!blocks(next).some(v=>v.from===from&&v.kind===kind&&v.code===insert))return null
 return {from,to,insert}
}
export function openDiagram(host,item,current,apply){
 const modal=element('dialog','','wk-graph-dialog')
 modal.setAttribute('aria-label','Изменить схему')
 const heading=element('strong','Изменить схему · '+formats.get(item.kind))
 const input=element('textarea')
 input.setAttribute('aria-label','Исходный код схемы')
 input.value=item.code;input.spellcheck=false
 const preview=element('div','','wk-diagram-chart')
 const footer=element('div','','wk-diagram-header')
 const status=element('span')
 status.setAttribute('role','status')
 const cancel=element('button','Отмена','wk-button'),save=element('button','Сохранить схему','wk-button wk-graph-primary')
 cancel.type=save.type='button'
 cancel.onclick=()=>modal.close()
 save.onclick=()=>{
   const change=replacement(current(),item,input.value)
   if(!change){status.textContent='Схема изменилась, пуста или содержит границу блока.';return}
   modal.close()
   if(item.code!==input.value)apply(change)
 }
 let timer,revision=0
 function render(){
   const token=++revision
   clearTimeout(timer)
   status.textContent='Обновляю…'
   timer=setTimeout(async()=>{
     try{
       const data=await structure(item.kind,input.value)
       if(token!==revision)return
       draw(preview,data)
       status.textContent=''
     }catch{
       if(token!==revision)return
       preview.replaceChildren()
       status.textContent='Нет структурного просмотра. Сохранится исходник.'
     }
   },140)
 }
 input.oninput=render
 footer.append(status,cancel,save)
 modal.append(heading,input,preview,footer)
 modal.onclose=()=>{clearTimeout(timer);revision++;modal.remove()}
 host.append(modal)
 modal.showModal()
 input.focus()
 render()
}
